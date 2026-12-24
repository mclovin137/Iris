// Package ponte expõe a Íris aos agentes do Puck por MCP. Todas as ferramentas são de leitura.
package ponte

import (
	"context"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mclovin137/Iris/internal/consulta"
)

type vazio struct{}

type validarEntrada struct {
	YAML string `json:"yaml" jsonschema:"arquivo de configuração completo da Íris"`
}

type simularEntrada struct {
	Perfil        string `json:"perfil" jsonschema:"nome ou apelido do perfil"`
	TokensEntrada int    `json:"tokens_entrada" jsonschema:"tamanho estimado do pedido em tokens"`
	MaxSaida      int    `json:"max_saida,omitempty" jsonschema:"máximo de tokens na resposta; vazio usa o do perfil"`
	TemImagem     bool   `json:"tem_imagem,omitempty" jsonschema:"o pedido tem imagem ou áudio"`
}

type usoEntrada struct {
	Dias int `json:"dias,omitempty" jsonschema:"período de 1 a 90 dias; vazio usa 7"`
}

// Servidor monta as cinco ferramentas.
func Servidor(c *consulta.Consultas, versao string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "iris", Version: versao}, nil)
	fechado := false
	leitura := func(nome, descricao string) *mcp.Tool {
		return &mcp.Tool{Name: nome, Description: descricao, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &fechado}}
	}
	mcp.AddTool(s, leitura("iris_perfis", "Lista os perfis, a versão em vigor, os prazos e se os dados podem sair."),
		func(context.Context, *mcp.CallToolRequest, vazio) (*mcp.CallToolResult, any, error) {
			return nil, c.Perfis(), nil
		})
	mcp.AddTool(s, leitura("iris_validar_perfil", "Diz se um YAML de configuração é válido. Não grava nada."),
		func(_ context.Context, _ *mcp.CallToolRequest, e validarEntrada) (*mcp.CallToolResult, any, error) {
			return nil, c.Validar(e.YAML), nil
		})
	mcp.AddTool(s, leitura("iris_simular_rota", "Mostra qual modelo seria escolhido e por que os outros saíram. Não chama modelo."),
		func(_ context.Context, _ *mcp.CallToolRequest, e simularEntrada) (*mcp.CallToolResult, any, error) {
			if e.TokensEntrada < 0 || e.MaxSaida < 0 {
				return nil, nil, errors.New("tokens não podem ser negativos")
			}
			r, ok := c.Simular(e.Perfil, e.TokensEntrada, e.MaxSaida, !e.TemImagem)
			if !ok {
				return nil, nil, errors.New("perfil não encontrado; use iris_perfis para ver os nomes")
			}
			return nil, r, nil
		})
	mcp.AddTool(s, leitura("iris_saude", "Estado dos modelos, disjuntores, filas e jobs."),
		func(ctx context.Context, _ *mcp.CallToolRequest, _ vazio) (*mcp.CallToolResult, any, error) {
			return nil, c.Saude(ctx), nil
		})
	mcp.AddTool(s, leitura("iris_uso", "Pedidos, tokens, custo e aprovação por perfil e modelo, com o tamanho da amostra."),
		func(ctx context.Context, _ *mcp.CallToolRequest, e usoEntrada) (*mcp.CallToolResult, any, error) {
			u, err := c.Uso(ctx, e.Dias)
			if err != nil {
				return nil, nil, errors.New("não foi possível ler o uso agora")
			}
			return nil, u, nil
		})
	return s
}

// Handler atende sem sessão: cada chamada traz a própria chave.
func Handler(s *mcp.Server) http.Handler {
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true,
			// A chave no cabeçalho já impede DNS rebinding, e um túnel na mesma máquina chega por 127.0.0.1.
			DisableLocalhostProtection: true})
}
