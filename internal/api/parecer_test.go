package api_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mclovin137/Iris/internal/banco/bancoteste"
	"github.com/mclovin137/Iris/internal/job"
)

// Regressões do parecer de segurança de 24/12/2026.

func TestUmClienteNaoAbreODisjuntorDosOutros(t *testing.T) {
	a := montar(t, p("suporte", "vazio, bom", ""))
	for range 8 {
		a.conversar("suporte", "oi", false)
	}
	if s := a.disj.Saude("vazio"); s.Situacao != "fechado" {
		t.Fatal(s)
	}
}

func TestQuemPerdeuACorridaContaNaCota(t *testing.T) {
	a := montar(t, p("suporte", "lento, bom", "segunda_tentativa: 30ms"))
	a.falso.Demora = 400 * time.Millisecond
	a.conversar("suporte", "oi", true)
	c := a.ultima(1)
	if len(c.Tentativas) != 2 || c.Tentativas[1].Resultado != "cancelado" || c.Tentativas[1].Tokens == 0 {
		t.Fatalf("%+v", c.Tentativas)
	}
}

func TestCorposGrandesTemTeto(t *testing.T) {
	a := montar(t, p("suporte", "bom", ""))
	status := make(chan int, 10)
	// Corpo sem tamanho declarado reserva 4 MiB.
	abrir := func(cliente string) *io.PipeWriter {
		l, e := io.Pipe()
		go func() {
			r, _ := http.NewRequest("POST", a.url+"/v1/chat/completions", l)
			r.Header.Set("Authorization", "Bearer "+a.chaves[cliente])
			if resp, err := http.DefaultClient.Do(r); err == nil {
				resp.Body.Close()
				status <- resp.StatusCode
			}
		}()
		_, _ = e.Write([]byte(`{"model":"suporte",`))
		return e
	}
	grande := func(cliente string) int {
		corpo := strings.Replace(msg("suporte", "oi", false), "oi", strings.Repeat("x", 100<<10), 1)
		return a.pedir(t.Context(), cliente, "POST", "/v1/chat/completions", corpo).StatusCode
	}
	abertos := []*io.PipeWriter{abrir("outro"), abrir("outro")}
	for range 200 {
		if grande("outro") == 503 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if s := grande("outro"); s != 503 {
		t.Fatal("um cliente passou da parte dele", s)
	}
	if s := grande("horatio"); s != 200 {
		t.Fatal("um cliente parado barrou o outro", s)
	}
	if r := a.pedir(t.Context(), "outro", "POST", "/v1/chat/completions", msg("suporte", "oi", false)); r.StatusCode != 200 {
		t.Fatal("conversa comum tem faixa própria", r.StatusCode)
	}
	for _, e := range abertos {
		_, _ = e.Write([]byte(`"messages":[{"role":"user","content":"oi"}]}`))
		e.Close()
		if s := <-status; s != 200 {
			t.Fatal(s)
		}
	}
	for range 200 {
		if grande("outro") == 200 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("não devolveu a memória")
}

func TestEntradaRuimNaoVira503(t *testing.T) {
	pg := bancoteste.Novo(t)
	a := montar(t, p("suporte", "bom", ""))
	a.servidor.Jobs = &job.Trabalhadores{Fila: &job.Fila{DB: pg.DB}}
	for texto, status := range map[string]int{`o\u0000i`: 400, `\ud800`: 400, `\\u0000`: 202} {
		if r := a.pedir(t.Context(), "horatio", "POST", "/api/v1/jobs", `{"pedido":`+strings.Replace(msg("suporte", "oi", false), "oi", texto, 1)+`}`); r.StatusCode != status {
			t.Error(texto, r.StatusCode)
		}
	}
	if r := a.pedir(t.Context(), "horatio", "POST", "/api/v1/jobs", `{"pedido":{"model":"suporte","seed":1e999999,"messages":[{"role":"user","content":"oi"}]}}`); r.StatusCode != 400 {
		t.Error(r.StatusCode)
	}
	if r := a.pedir(t.Context(), "horatio", "GET", "/api/v1/jobs/%00", ""); r.StatusCode != 404 {
		t.Error(r.StatusCode)
	}
}

func TestValidarPeloMCPNaoLeOAmbiente(t *testing.T) {
	a := montar(t, p("suporte", "bom", ""))
	t.Setenv("IRIS_TESTE_PORTA", "abc")
	c := a.servidor.Consultas
	for _, v := range []string{"IRIS_TESTE_PORTA", "IRIS_TESTE_AUSENTE"} {
		r := c.Validar(fmt.Sprintf("versao: 1\nprovedores: {x: {url: \"https://h/${%s}/v1\"}}\nmodelos: {m: {provedor: x, nome: m, janela: 1000}}\nperfis: {p: {prazo_total: 1s, saida_de_dados: livre, cadeia: [m], max_saida: 1, reserva: {tipo: erro}}}\n", v))
		if !r.Valido {
			t.Fatal(v, r.Erro)
		}
		porta := c.Validar(fmt.Sprintf("versao: 1\nprovedores: {x: {url: \"https://h:${%s}/v1\"}}\nmodelos: {m: {provedor: x, nome: m, janela: 1000}}\nperfis: {}\n", v))
		if porta.Valido {
			t.Fatal(v)
		}
	}
	t.Setenv("IRIS_TESTE_PORTA", "443")
	if c.Validar("versao: 1\nprovedores: {x: {url: \"https://h:${IRIS_TESTE_PORTA}/v1\"}}\nmodelos: {m: {provedor: x, nome: m, janela: 1000}}\nperfis: {p: {prazo_total: 1s, saida_de_dados: livre, cadeia: [m], max_saida: 1, reserva: {tipo: erro}}}\n").Valido {
		t.Fatal("a resposta mudou conforme o ambiente")
	}
}
