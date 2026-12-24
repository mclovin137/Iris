package proxy

import (
	"strings"
	"testing"

	"github.com/mclovin137/Iris/internal/perfil"
)

// Confere a última barreira antes da rede: o corpo que iria para cada tipo de provedor.
func TestCorpoPorTipoDeSaida(t *testing.T) {
	cfg, err := perfil.Ler([]byte(`
versao: 1
provedores: {local: {url: "http://127.0.0.1:1/v1"}, fora: {url: "https://api.exemplo.com/v1"}}
modelos: {a: {provedor: local, nome: m, janela: 9000}, b: {provedor: fora, nome: m, janela: 9000}}
perfis: {p: {prazo_total: 2s, saida_de_dados: livre, cadeia: [a, b], max_saida: 10, reserva: {tipo: erro}}}`))
	if err != nil {
		t.Fatal(err)
	}
	ped, err := LerPedido([]byte(`{"model":"p","messages":[{"role":"user","content":"cpf 529.982.247-25"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		saida  perfil.Saida
		modelo string
		espera string // vazio: não pode sair
	}{
		{perfil.SaidaProibida, "a", "529.982"}, {perfil.SaidaProibida, "b", ""},
		{perfil.SaidaMascarada, "a", "529.982"}, {perfil.SaidaMascarada, "b", "[cpf]"},
		{perfil.SaidaLivre, "b", "529.982"},
	} {
		pf := cfg.Perfis["p"]
		pf.SaidaDeDados = x.saida
		a := &atendimento{cfg: cfg, pf: pf, p: ped, maxSaida: 10}
		c, err := a.corpo(x.modelo)
		if x.espera == "" {
			if err == nil {
				t.Errorf("%+v: saiu %s", x, c)
			}
			continue
		}
		if err != nil || !strings.Contains(string(c), x.espera) || (x.espera == "[cpf]" && strings.Contains(string(c), "529")) {
			t.Errorf("%+v: %s %v", x, c, err)
		}
	}
}

func TestLerPedido(t *testing.T) {
	p, err := LerPedido([]byte(`{"model":"p","messages":[{"role":"system","content":"s"},{"role":"user","content":[{"type":"text","text":"oi"},{"type":"image_url","image_url":{"url":"x"}}]}]}`))
	if err != nil || p.SoTexto || p.Ultima != "oi" || !p.Unica || p.Tokens < 20 {
		t.Fatalf("%+v %v", p, err)
	}
	for _, s := range []string{`[]`, `{"model":1}`, `{"model":"p","messages":"x"}`, `{"messages":[{}]}`} {
		if _, err := LerPedido([]byte(s)); err == nil {
			t.Error("aceitou", s)
		}
	}
}

func FuzzLerPedido(f *testing.F) {
	f.Add([]byte(`{"model":"p","messages":[{"role":"user","content":null}],"stream_options":null}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		if p, err := LerPedido(b); err == nil {
			_, _ = p.Corpo("m", 1, true, true, true)
			_, _ = p.Assinatura(1, true)
		}
	})
}
