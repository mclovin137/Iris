package job_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/banco/bancoteste"
	"github.com/mclovin137/Iris/internal/job"
)

// Regressões do parecer de segurança de 24/12/2026.

func cadeia(niveis int) string {
	defs := []string{fmt.Sprintf(`"n%d":{"type":"object"}`, niveis)}
	for i := range niveis {
		defs = append(defs, fmt.Sprintf(`"n%d":{"allOf":[{"$ref":"#/$defs/n%d"},{"$ref":"#/$defs/n%d"}]}`, i, i+1, i+1))
	}
	return `{"$ref":"#/$defs/n0","$defs":{` + strings.Join(defs, ",") + `}}`
}

func TestEsquemaCaroERecusado(t *testing.T) {
	for nome, s := range map[string]string{
		"outra caixa": strings.ReplaceAll(cadeia(40), "$ref", "$REF"), "outra caixa 2": strings.ReplaceAll(cadeia(40), "$ref", "$Ref"),
		"defs em outra caixa": strings.ReplaceAll(strings.ReplaceAll(cadeia(40), `"$defs"`, `"$Defs"`), "$ref", "$rEf"),
		"dobra a cada nível":  cadeia(40), "cíclico": `{"$ref":"#/$defs/a","$defs":{"a":{"properties":{"x":{"$ref":"#/$defs/a"}}}}}`,
		"raiz": `{"properties":{"x":{"$ref":"#"}}}`, "externo": `{"$ref":"http://127.0.0.1/x"}`, "dinâmico": `{"$dynamicRef":"#a"}`,
		"apelido": `{"$id":"http://x/y"}`, "grande": `{"description":"` + strings.Repeat("x", 40<<10) + `"}`,
		"fundo": strings.Repeat(`{"not":`, 100) + `{}` + strings.Repeat(`}`, 100), "largo": `{"anyOf":[` + strings.Repeat(`{},`, 3000) + `{}]}`,
	} {
		t0 := time.Now()
		if _, err := job.Validador(json.RawMessage(s)); !errors.Is(err, job.ErrEsquema) {
			t.Errorf("%s: %v", nome, err)
		}
		if d := time.Since(t0); d > time.Second {
			t.Errorf("%s: demorou %s para recusar", nome, d)
		}
	}
	// O formato que o Pydantic gera continua valendo, inclusive no maior custo aceito.
	v, err := job.Validador(json.RawMessage(`{"properties":{"itens":{"type":"array","items":{"$ref":"#/$defs/I"}}},"$defs":{"I":{"type":"object","required":["n"]}}}`))
	if err != nil || v(`{"itens":[{"n":1}]}`) != nil || v(`{"itens":[{}]}`) == nil {
		t.Fatal(err)
	}
	if v, err = job.Validador(json.RawMessage(cadeia(6))); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	_ = v(`{}`)
	if d := time.Since(t0); d > time.Second {
		t.Fatal(d)
	}
}

func TestTetoDeJobsPorCliente(t *testing.T) {
	b := bancoteste.Novo(t)
	f := &job.Fila{DB: b.DB}
	var aceitos, lotados atomic.Int32
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Go(func() {
			for i := range 30 {
				_, _, err := f.Criar(context.Background(), novo(fmt.Sprint(w, "-", i)))
				if errors.Is(err, job.ErrLotado) {
					lotados.Add(1)
				} else if err == nil {
					aceitos.Add(1)
				} else {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if aceitos.Load() != job.MaxAtivos || lotados.Load() != 40 {
		t.Fatal(aceitos.Load(), lotados.Load())
	}
	outro := novo("")
	outro.Cliente = "juno"
	outro.Entrada = json.RawMessage(`"` + strings.Repeat("x", 9<<20) + `"`)
	for i := range 3 {
		if _, _, err := f.Criar(t.Context(), outro); errors.Is(err, job.ErrLotado) != (i == 2) {
			t.Fatal("teto em bytes", i, err)
		}
	}
}

func TestTentativaDescartadaContaNaCota(t *testing.T) {
	a := montar(t, rel("bom", "{tipo: erro}"), "")
	a.iniciar(t)
	n := novo("")
	n.Esquema = json.RawMessage(`{"not":{}}`)
	id, _, _ := a.f.Criar(t.Context(), n)
	if s := a.esperar(t, id); s.Situacao != job.Falhou {
		t.Fatalf("%+v", s)
	}
	k := acesso.ChaveCota{Cliente: "ariel", Perfil: "relatorio", Mes: time.Now().UTC().Format("2006-01")}
	// O provedor falso informa 20 tokens por resposta.
	if usado, _ := a.b.LerConsumo(t.Context(), k); usado != int64(20*len(a.falso.Recebidos())) || usado == 0 {
		t.Fatal(usado, len(a.falso.Recebidos()))
	}
}

func TestWebhookLentoNaoParaOsOutros(t *testing.T) {
	solta := make(chan struct{})
	var chegaram atomic.Int32
	rec := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { chegaram.Add(1); <-solta }))
	defer rec.Close()
	a := montar(t, rel("bom", "{tipo: erro}"), rec.URL)
	_, h := acesso.NovaChave()
	if err := a.b.CriarCliente(t.Context(), acesso.Cliente{Nome: "juno", Tipo: acesso.Produto, Perfis: []string{"relatorio"}}, h); err != nil {
		t.Fatal(err)
	}
	a.iniciar(t)
	var ids []string
	for range 12 {
		n := novo("")
		n.TemWebhook = true
		id, _, _ := a.f.Criar(t.Context(), n)
		ids = append(ids, id)
	}
	for chegaram.Load() < 4 {
		time.Sleep(time.Millisecond)
	}
	n := novo("")
	n.Cliente = "juno"
	id, _, _ := a.f.Criar(t.Context(), n)
	fim := time.Now().Add(3 * time.Second)
	for {
		if s, _ := a.f.Ver(t.Context(), "juno", id); s.Situacao == job.Concluido {
			break
		}
		if time.Now().After(fim) {
			t.Fatal("o destino lento de um cliente parou o outro")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if chegaram.Load() != 4 {
		t.Fatal("um cliente passou do limite de entregas", chegaram.Load())
	}
	close(solta)
	for _, id := range ids {
		if s := a.esperar(t, id); s.Webhook != "entregue" || s.Tentativas != 1 {
			t.Fatalf("%+v", s)
		}
	}
}

func TestSemSegredoNaoEntrega(t *testing.T) {
	bateu := false
	rec := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { bateu = true }))
	defer rec.Close()
	for _, s := range []string{"", "curto"} {
		e := job.NovoEntregador([]byte(s), func() []string { return []string{"127.0.0.1"} }, true)
		if e.Entregar(t.Context(), "a", rec.URL, nil) == nil || bateu {
			t.Fatal("entregou com assinatura forjável")
		}
	}
}
