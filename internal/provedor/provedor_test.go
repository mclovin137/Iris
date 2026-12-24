package provedor

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mclovin137/Iris/internal/perfil"
)

func servidor(t *testing.T, status int, corpo string, cab ...string) perfil.Provedor {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for i := 0; i < len(cab); i += 2 {
			w.Header().Set(cab[i], cab[i+1])
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, corpo)
	}))
	t.Cleanup(s.Close)
	return perfil.Provedor{URL: s.URL}
}

func TestClassificacao(t *testing.T) {
	for _, x := range []struct {
		status int
		corpo  string
		tipo   string
	}{
		{429, "", Cota}, {500, "", Indisponivel}, {503, "", Indisponivel}, {400, "", Recusado}, {404, "", Credencial}, {401, "", Credencial},
		{302, "", Indisponivel}, {200, `{"choices":[]}`, Vazio}, {200, `{"choices":[{"message":{"content":""}}]}`, Vazio},
		{200, `{"choices":[{"message":{"content":null}}]}`, Vazio}, {200, `oi`, Indisponivel}, {200, `{"error":{"message":"x"}}`, Indisponivel},
		{200, `{"choices":[{"message":{"content":"oi"}}]}`, ""}, {200, `{"choices":[{"message":{"content":null,"tool_calls":[{}]}}]}`, ""},
	} {
		_, err := NovosClientes().Inteira(t.Context(), servidor(t, x.status, x.corpo), nil)
		var e *Erro
		if (x.tipo == "") != (err == nil) || (err != nil && (!errors.As(err, &e) || e.Tipo != x.tipo)) {
			t.Errorf("%d %s: %v", x.status, x.corpo, err)
		}
	}
}

func TestFluxo(t *testing.T) {
	const oi = `data: {"choices":[{"delta":{"content":"oi"}}]}` + "\n\n"
	for nome, x := range map[string]struct {
		corpo   string
		eventos int
		erro    string
	}{
		"com fim":                 {": comentário\r\n" + oi + "data: [DONE]\n\n", 1, ""},
		"sem DONE, com motivo":    {oi + `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}` + "\n\n", 2, ""},
		"última linha sem quebra": {strings.TrimSpace(oi), 1, Interrompido},
		"cortado":                 {oi, 1, Interrompido},
		"erro no meio":            {oi + `data: {"error":{"message":"x"}}` + "\n\n", 1, Interrompido},
		"json quebrado":           {oi + "data: {\n\n", 1, Interrompido},
		"linha gigante":           {"data: " + strings.Repeat("x", maxLinha+10), 0, Interrompido},
	} {
		t.Run(nome, func(t *testing.T) {
			f, err := NovosClientes().Abrir(t.Context(), servidor(t, 200, x.corpo), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Fechar()
			n := 0
			for {
				if _, err = f.Proximo(); err != nil {
					break
				}
				n++
			}
			var e *Erro
			if n != x.eventos || (x.erro == "") != (err == io.EOF) || (x.erro != "" && (!errors.As(err, &e) || e.Tipo != x.erro)) {
				t.Fatal(n, err)
			}
		})
	}
}

func TestInternoNaoAlcancaEnderecoPublico(t *testing.T) {
	for end, ok := range map[string]bool{"127.0.0.1:80": true, "10.0.0.5:80": true, "[::1]:80": true, "[::ffff:10.0.0.5]:80": true,
		"8.8.8.8:443": false, "[2606:4700::1]:443": false, "169.254.169.254:80": false, "x": false} {
		if (SoEnderecoPrivado("tcp", end, nil) == nil) != ok {
			t.Error(end)
		}
	}
	p := perfil.Provedor{URL: "http://8.8.8.8/v1", Interno: true}
	if _, err := NovosClientes().Inteira(t.Context(), p, nil); err == nil || !strings.Contains(errors.Unwrap(err).Error(), "endereço público") {
		t.Fatal(err)
	}
}

func TestEsperar(t *testing.T) {
	for v, d := range map[string]time.Duration{"7": 7 * time.Second, "0.2": time.Second, "": time.Minute, "x": time.Minute, "999999": time.Hour, "-5": time.Second} {
		if esperar(v) != d {
			t.Error(v, esperar(v))
		}
	}
}

func TestUsoComCache(t *testing.T) {
	r, err := NovosClientes().Inteira(t.Context(), servidor(t, 200,
		`{"choices":[{"message":{"content":"oi"}}],"usage":{"prompt_tokens":100,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":80}}}`), nil)
	if err != nil || *r.Uso.Entrada != 20 || *r.Uso.CacheLeitura != 80 || *r.Uso.Saida != 5 {
		t.Fatal(r, err)
	}
}
