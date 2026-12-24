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
	var abertos []*io.PipeWriter
	status := make(chan int, 10)
	// Quatro corpos sem tamanho declarado, de até 4 MiB, ocupam os 16 MiB.
	for range 4 {
		l, e := io.Pipe()
		abertos = append(abertos, e)
		go func() {
			r, _ := http.NewRequest("POST", a.url+"/v1/chat/completions", l)
			r.Header.Set("Authorization", "Bearer "+a.chaves["horatio"])
			if resp, err := http.DefaultClient.Do(r); err == nil {
				resp.Body.Close()
				status <- resp.StatusCode
			}
		}()
		_, _ = e.Write([]byte(`{"model":"suporte",`))
	}
	ocupado := false
	for range 200 {
		if r, _ := a.conversar("suporte", "oi", false); r.StatusCode == 503 {
			ocupado = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !ocupado {
		t.Fatal("aceitou além do teto")
	}
	for _, e := range abertos {
		_, _ = e.Write([]byte(`"messages":[{"role":"user","content":"oi"}]}`))
		e.Close()
	}
	for range 4 {
		if s := <-status; s != 200 {
			t.Fatal(s)
		}
	}
	if r, _ := a.conversar("suporte", "oi", false); r.StatusCode != 200 {
		t.Fatal("não devolveu a memória", r.StatusCode)
	}
}

func TestEntradaRuimNaoVira503(t *testing.T) {
	pg := bancoteste.Novo(t)
	a := montar(t, p("suporte", "bom", ""))
	a.servidor.Jobs = &job.Trabalhadores{Fila: &job.Fila{DB: pg.DB}}
	if r := a.pedir(t.Context(), "horatio", "POST", "/v1/jobs", `{"pedido":`+strings.Replace(msg("suporte", "oi", false), "oi", `o\u0000i`, 1)+`}`); r.StatusCode != 400 {
		t.Error(r.StatusCode)
	}
	if r := a.pedir(t.Context(), "horatio", "GET", "/v1/jobs/%00", ""); r.StatusCode != 404 {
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
