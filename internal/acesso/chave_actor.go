package acesso

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mclovin137/Iris/internal/perfil"
)

var (
	ErrNome      = errors.New("informe -cliente com letras minúsculas, números e hífen")
	ErrTipo      = errors.New("tipo deve ser produto, leitura ou operacao")
	ErrSoProduto = errors.New("só chave de produto tem perfis e webhook")
)

// ChaveDAO guarda as chaves, só pelo hash.
type ChaveDAO interface {
	CriarCliente(ctx context.Context, c Cliente, hash string) error
}

type RevogacaoDAO interface {
	RevogarCliente(ctx context.Context, nome string, soAntigas bool) (int, error)
}

// CadastroWebhook confere o endereço e devolve o segredo com que o cliente valida as entregas.
type CadastroWebhook interface {
	Cadastrar(cliente, endereco string) (segredo string, err error)
}

// CriarChaveActor emite uma chave. O valor só existe na resposta; o banco recebe o hash.
type CriarChaveActor struct {
	DAO     ChaveDAO
	Config  *perfil.Config
	Webhook CadastroWebhook
}

// NovoAcesso é o que o dono pede para um sistema.
type NovoAcesso struct {
	Nome, Tipo, Webhook string
	Perfis              []string
	// Validade zero não expira.
	Validade time.Duration
}

// ChaveEmitida aparece uma vez. SegredoWebhook só vem com webhook.
type ChaveEmitida struct{ Valor, SegredoWebhook string }

func (a *CriarChaveActor) Executar(ctx context.Context, n NovoAcesso) (ChaveEmitida, error) {
	c, err := a.cliente(n)
	if err != nil {
		return ChaveEmitida{}, err
	}
	var segredo string
	if c.Webhook != "" {
		if segredo, err = a.Webhook.Cadastrar(c.Nome, c.Webhook); err != nil {
			return ChaveEmitida{}, err
		}
	}
	valor, hash := NovaChave()
	if err := a.DAO.CriarCliente(ctx, c, hash); err != nil {
		return ChaveEmitida{}, err
	}
	return ChaveEmitida{valor, segredo}, nil
}

// cliente confere o pedido e troca apelidos pelo nome canônico do perfil.
func (a *CriarChaveActor) cliente(n NovoAcesso) (Cliente, error) {
	if !ReCliente.MatchString(n.Nome) {
		return Cliente{}, ErrNome
	}
	c := Cliente{Nome: n.Nome, Tipo: n.Tipo, Webhook: n.Webhook}
	if n.Validade > 0 {
		expira := time.Now().Add(n.Validade)
		c.ExpiraEm = &expira
	}
	switch n.Tipo {
	case Leitura, Operacao:
		if len(n.Perfis) > 0 || n.Webhook != "" {
			return Cliente{}, ErrSoProduto
		}
		return c, nil
	case Produto:
	default:
		return Cliente{}, ErrTipo
	}
	if len(n.Perfis) == 0 {
		return Cliente{}, errors.New("chave de produto precisa de -perfis")
	}
	for _, p := range n.Perfis {
		canonico, _, ok := a.Config.Perfil(strings.TrimSpace(p))
		if !ok {
			return Cliente{}, fmt.Errorf("perfil %q não existe na configuração", p)
		}
		c.Perfis = append(c.Perfis, canonico)
	}
	return c, nil
}

// RevogarChaveActor derruba as chaves de um cliente.
type RevogarChaveActor struct{ DAO RevogacaoDAO }

// Executar devolve quantas caíram; nenhuma é ErrAusente.
func (a *RevogarChaveActor) Executar(ctx context.Context, nome string, soAntigas bool) (int, error) {
	if !ReCliente.MatchString(nome) {
		return 0, ErrNome
	}
	n, err := a.DAO.RevogarCliente(ctx, nome, soAntigas)
	if err == nil && n == 0 {
		err = ErrAusente
	}
	return n, err
}
