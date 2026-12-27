package api_test

import (
	"strings"
	"testing"
)

// Os endereços de antes de /api/v1 respondem igual e apontam o novo.
func TestRotasAntigasAindaRespondem(t *testing.T) {
	a := montar(t, p("suporte", "bom", ""))
	r, _ := a.conversar("suporte", "oi", false)
	avaliacao := `{"id":"` + r.Header.Get("X-Iris-Id") + `","util":true}`
	a.ultima(1)
	const semJob = "0123456789abcdef0123456789abcdef"
	for _, x := range []struct{ cliente, metodo, caminho, corpo string }{
		{"horatio", "POST", "/v1/feedback", avaliacao},
		{"horatio", "POST", "/v1/jobs", `{}`},
		{"horatio", "GET", "/v1/jobs/" + semJob, ""},
		{"operacao", "GET", "/v1/operacao/uso?dias=1", ""},
		{"operacao", "GET", "/v1/operacao/saude", ""},
		{"operacao", "GET", "/v1/operacao/perfis", ""},
	} {
		antiga := a.pedir(t.Context(), x.cliente, x.metodo, x.caminho, x.corpo)
		nova := a.pedir(t.Context(), x.cliente, x.metodo, "/api"+x.caminho, x.corpo)
		if c := ler(antiga); antiga.StatusCode != nova.StatusCode || c != ler(nova) {
			t.Error(x.caminho, antiga.StatusCode, nova.StatusCode, c)
		}
		caminho, _, _ := strings.Cut(x.caminho, "?")
		if antiga.Header.Get("Link") != "</api"+caminho+`>; rel="successor-version"` || antiga.Header.Get("Deprecation") == "" {
			t.Error(x.caminho, antiga.Header)
		}
		if nova.Header.Get("Deprecation") != "" {
			t.Error("a rota nova não está obsoleta", x.caminho)
		}
		if r := a.pedir(t.Context(), "", x.metodo, x.caminho, x.corpo); r.StatusCode != 401 {
			t.Error("o apelido abriu sem chave", x.caminho, r.StatusCode)
		}
	}
	// O contrato da OpenAI não ganha um segundo endereço.
	for _, c := range []string{"/api/v1/chat/completions", "/api/v1/models"} {
		if r := a.pedir(t.Context(), "horatio", "POST", c, "{}"); r.StatusCode != 404 {
			t.Error(c, r.StatusCode)
		}
	}
}
