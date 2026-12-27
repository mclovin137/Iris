package api_test

import (
	"encoding/json"
	"flag"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/mclovin137/Iris/internal/api"
	"github.com/mclovin137/Iris/internal/banco/bancoteste"
	"github.com/mclovin137/Iris/internal/consulta"
	"github.com/mclovin137/Iris/internal/job"
)

// O contrato é gerado dos DTOs. Para regravar: go test ./internal/api -run TestOpenAPI -atualizar
var atualizar = flag.Bool("atualizar", false, "regrava docs/api/openapi.json")

const arquivoOpenAPI = "../../docs/api/openapi.json"

type (
	mapa     = map[string]any
	operacao struct {
		metodo, caminho, id, resumo, chave string
		parametros                         []any
		entrada                            reflect.Type
		status                             string
		saida                              reflect.Type
		erros                              []string
	}
)

func parametro(onde, nome, descricao string, esquema mapa) mapa {
	return mapa{"in": onde, "name": nome, "required": onde == "path", "description": descricao, "schema": esquema}
}

var operacoes = []operacao{
	{metodo: "post", caminho: "/api/v1/feedback", id: "avaliarResposta", resumo: "Avalia uma resposta como útil ou não útil", chave: "produto",
		entrada: reflect.TypeFor[api.AvaliacaoDTO](), status: "204", erros: []string{"400", "404", "413"}},
	{metodo: "post", caminho: "/api/v1/jobs", id: "criarJob", resumo: "Enfileira um pedido demorado", chave: "produto",
		parametros: []any{parametro("header", "Idempotency-Key", "Repetida, devolve o mesmo job", mapa{"type": "string", "maxLength": 128})},
		entrada:    reflect.TypeFor[api.CriarJobDTO](), status: "202", saida: reflect.TypeFor[api.JobCriadoDTO](), erros: []string{"400", "409", "413", "429"}},
	{metodo: "get", caminho: "/api/v1/jobs/{id}", id: "verJob", resumo: "Mostra um job do próprio cliente", chave: "produto",
		parametros: []any{parametro("path", "id", "ID do job", mapa{"type": "string", "pattern": "^[0-9a-f]{32}$"})},
		status:     "200", saida: reflect.TypeFor[api.JobDTO](), erros: []string{"404"}},
	{metodo: "get", caminho: "/api/v1/operacao/uso", id: "verUso", resumo: "Resume o uso por perfil e modelo", chave: "operacao",
		parametros: []any{parametro("query", "dias", "Período em dias", mapa{"type": "integer", "minimum": 1, "maximum": 90, "default": 7})},
		status:     "200", saida: reflect.TypeFor[consulta.UsoDTO](), erros: []string{"400"}},
	{metodo: "get", caminho: "/api/v1/operacao/saude", id: "verSaude", resumo: "Mostra modelos, filas e jobs ativos", chave: "operacao",
		status: "200", saida: reflect.TypeFor[consulta.SaudeDTO]()},
	{metodo: "get", caminho: "/api/v1/operacao/perfis", id: "verPerfis", resumo: "Lista os perfis em vigor", chave: "operacao",
		status: "200", saida: reflect.TypeFor[consulta.PerfisDTO]()},
}

// esquema sai do tipo Go. As listas nunca saem nulas, e quem lê precisa aceitar campo novo.
func esquema(t *testing.T, tipo reflect.Type) *jsonschema.Schema {
	t.Helper()
	s, err := jsonschema.ForType(tipo, &jsonschema.ForOptions{TypeSchemas: map[reflect.Type]*jsonschema.Schema{
		reflect.TypeFor[json.RawMessage](): {Type: "object"}}})
	if err != nil {
		t.Fatal(err)
	}
	ajustar(s)
	switch tipo {
	case reflect.TypeFor[api.AvaliacaoDTO]():
		s.Properties["util"].Type, s.Properties["util"].Types = "boolean", nil
	case reflect.TypeFor[api.CriarJobDTO]():
		s.Properties["max_tentativas"].Minimum, s.Properties["max_tentativas"].Maximum = jsonschema.Ptr(1.0), jsonschema.Ptr(20.0)
	}
	return s
}

func ajustar(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if len(s.Types) == 2 && s.Types[1] == "array" {
		s.Type, s.Types = "array", nil
	}
	if s.Properties != nil {
		s.AdditionalProperties = nil
	}
	for _, p := range s.Properties {
		ajustar(p)
	}
	ajustar(s.Items)
	ajustar(s.AdditionalProperties)
}

func gerar(t *testing.T) []byte {
	t.Helper()
	esquemas, caminhos := mapa{"ErroDTO": esquema(t, reflect.TypeFor[api.ErroDTO]())}, mapa{}
	conteudo := func(tipo reflect.Type) mapa {
		esquemas[tipo.Name()] = esquema(t, tipo)
		return mapa{"application/json": mapa{"schema": mapa{"$ref": "#/components/schemas/" + tipo.Name()}}}
	}
	for _, o := range operacoes {
		respostas := mapa{}
		for _, e := range append([]string{"401", "403", "503"}, o.erros...) {
			respostas[e] = mapa{"description": http.StatusText(numero(e)), "content": conteudo(reflect.TypeFor[api.ErroDTO]())}
		}
		certa := mapa{"description": http.StatusText(numero(o.status))}
		if o.saida != nil {
			certa["content"] = conteudo(o.saida)
		}
		respostas[o.status] = certa
		op := mapa{"operationId": o.id, "summary": o.resumo, "description": "Pede chave do tipo " + o.chave + ".", "responses": respostas}
		if o.parametros != nil {
			op["parameters"] = o.parametros
		}
		if o.entrada != nil {
			op["requestBody"] = mapa{"required": true, "content": conteudo(o.entrada)}
		}
		if caminhos[o.caminho] == nil {
			caminhos[o.caminho] = mapa{}
		}
		caminhos[o.caminho].(mapa)[o.metodo] = op
	}
	b, err := json.MarshalIndent(mapa{"openapi": "3.1.0",
		"info":  mapa{"title": "Íris", "version": "v1", "description": "Rotas próprias da Íris. POST /v1/chat/completions e GET /v1/models seguem o contrato da OpenAI; as diferenças estão em docs/api.md."},
		"paths": caminhos, "security": []any{mapa{"chave": []any{}}},
		"components": mapa{"schemas": esquemas, "securitySchemes": mapa{"chave": mapa{"type": "http", "scheme": "bearer"}}}}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

func numero(s string) (n int) { _ = json.Unmarshal([]byte(s), &n); return n }

func TestOpenAPIIgualAoCodigo(t *testing.T) {
	novo := gerar(t)
	if *atualizar {
		if err := os.WriteFile(arquivoOpenAPI, novo, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	guardado, err := os.ReadFile(arquivoOpenAPI)
	if err != nil || string(guardado) != string(novo) {
		t.Fatal("docs/api/openapi.json difere do código; rode go test ./internal/api -run TestOpenAPI -atualizar", err)
	}
	// Toda operação descrita existe no roteador e pede chave.
	a := montar(t, p("suporte", "bom", ""))
	for _, o := range operacoes {
		r := a.pedir(t.Context(), "", strings.ToUpper(o.metodo), strings.Replace(o.caminho, "{id}", "x", 1), "")
		if c := ler(r); r.StatusCode != 401 || !strings.Contains(c, "chave_ausente") {
			t.Error(o.metodo, o.caminho, r.StatusCode, c)
		}
	}
}

// As respostas de verdade, inclusive as de erro, passam nos esquemas publicados.
func TestRespostasSeguemOOpenAPI(t *testing.T) {
	pg := bancoteste.Novo(t)
	a := montar(t, p("suporte", "bom", "cotas: {padrao: {tokens_mes: 90000}}\ncanario: {modelo: lento, porcento: 5}"),
		p("classificacao", "fora", "cache: {validade: 1m}\nreserva:\n  tipo: palavras_chave\n  texto: outros\n  regras:\n    - {contem: [cobrança], resposta: financeiro}"))
	fila := &job.Fila{DB: pg.DB}
	a.servidor.Jobs, a.servidor.Consultas.Jobs = &job.Trabalhadores{Fila: fila}, fila
	a.conversar("suporte", "oi", false)
	a.conversar("classificacao", "oi", false)
	a.ultima(2)
	conferir := func(tipo reflect.Type, cliente, metodo, caminho, corpo string, status int) string {
		t.Helper()
		r := a.pedir(t.Context(), cliente, metodo, caminho, corpo)
		c := ler(r)
		var v any
		if r.StatusCode != status || json.Unmarshal([]byte(c), &v) != nil {
			t.Fatal(caminho, r.StatusCode, c)
		}
		s := esquema(t, tipo)
		fechar(s)
		x, err := s.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := x.Validate(v); err != nil {
			t.Error(caminho, err, c)
		}
		return c
	}
	var criado api.JobCriadoDTO
	_ = json.Unmarshal([]byte(conferir(reflect.TypeFor[api.JobCriadoDTO](), "horatio", "POST", "/api/v1/jobs", `{"pedido":`+msg("suporte", "oi", false)+`}`, 202)), &criado)
	conferir(reflect.TypeFor[api.JobDTO](), "horatio", "GET", "/api/v1/jobs/"+criado.ID, "", 200)
	conferir(reflect.TypeFor[consulta.UsoDTO](), "operacao", "GET", "/api/v1/operacao/uso", "", 200)
	conferir(reflect.TypeFor[consulta.PerfisDTO](), "operacao", "GET", "/api/v1/operacao/perfis", "", 200)
	if c := conferir(reflect.TypeFor[consulta.SaudeDTO](), "operacao", "GET", "/api/v1/operacao/saude", "", 200); !strings.Contains(c, `"jobs":{"executando":0,"fila":1}`) {
		t.Error(c)
	}
	conferir(reflect.TypeFor[api.ErroDTO](), "horatio", "POST", "/api/v1/jobs", `{}`, 400)
}

// fechar recusa campo que o contrato não cita.
func fechar(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if s.Properties != nil {
		s.AdditionalProperties = &jsonschema.Schema{Not: &jsonschema.Schema{}}
	}
	for _, p := range s.Properties {
		fechar(p)
	}
	fechar(s.Items)
	if s.Properties == nil {
		fechar(s.AdditionalProperties)
	}
}
