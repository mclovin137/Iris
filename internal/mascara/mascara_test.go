package mascara

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSegredosDoPuckIA(t *testing.T) {
	var x struct {
		Casos []struct {
			Entrada []string
			Espera  string
		}
	}
	b, err := os.ReadFile("testdata/segredos.json")
	if err != nil || json.Unmarshal(b, &x) != nil || len(x.Casos) == 0 {
		t.Fatal("casos ausentes", err)
	}
	for _, c := range x.Casos {
		if e := strings.Join(c.Entrada, ""); Segredos(e) != c.Espera {
			t.Errorf("entrada %q\n  deu %q\n  esperado %q", e, Segredos(e), c.Espera)
		}
	}
}

func TestTexto(t *testing.T) {
	for entrada, espera := range map[string]string{
		"meu cpf é 529.982.247-25":                       "meu cpf é [cpf]",
		"cpf 52998224725 ok":                             "cpf [cpf] ok",
		"cpf digitado errado 529.982.247-99":             "cpf digitado errado [cpf]",
		"cnpj 11.222.333/0001-81":                        "cnpj [cnpj]",
		"cpf52998224725 e CPF_52998224725":               "cpf[cpf] e CPF_[cpf]",
		"529-982-247-25 ou 529.982.247 - 25":             "[cpf] ou [cpf]",
		"529.982.247–25 e 529\u00a0982\u00a0247\u00a025": "[cpf] e [cpf]",
		"512 529.982.247-25":                             "512 [cpf]",
		"cnpj11222333000181, 11 222 333 0001 81":         "cnpj[cnpj], [cnpj]",
		"tel11987654321":                                 "tel[telefone]",
		"4111 1111 1111 1111 123":                        "[cartao] 123",
		"4111111111111111 12/28":                         "[cartao] 12/28",
		"4111.1111.1111.1111 e 529.982.247/25":           "[cartao] e [cpf]",
		"senha: abc123 ok":                               "[redigido] ok",
		"josé@exemplo.com":                               "[email]",
		"cnpj novo 12.ABC.345/01DE-35":                   "cnpj novo [cnpj]",
		"mande para ana.silva+x@empresa.com.br!":         "mande para [email]!",
		"ligue (62) 99876-5432 hoje":                     "ligue [telefone] hoje",
		"+55 62 3451-1234":                               "[telefone]",
		"cartão 4111 1111 1111 1111":                     "cartão [cartao]",
		"CEP 75790-000":                                  "CEP [cep]",
		"pedido 12345678901 atrasou":                     "pedido 12345678901 atrasou",
		"são 1.500 caixas em 24/12/2026":                 "são 1.500 caixas em 24/12/2026",
		"embarque BR-2026-000123, valor 1234,56":         "embarque BR-2026-000123, valor 1234,56",
	} {
		if r := Texto(entrada); r != espera {
			t.Errorf("%q\n  deu %q\n  esperado %q", entrada, r, espera)
		}
	}
}

func TestJSON(t *testing.T) {
	r, err := JSON([]byte(`[
		{"role":"user","content":"cpf 529.982.247-25","name":"ana@x.com"},
		{"role":"user","content":[{"type":"text","text":"mail ana@x.com"}]},
		{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{\"cpf\":52998224725,\"n\":3,\"type\":\"ana@x.com\"}"}}]},
		{"role":"tool","tool_call_id":"c1","content":"telefone (62) 99876-5432"}]`))
	if err != nil {
		t.Fatal(err)
	}
	for _, proibido := range []string{"529", "ana@", "99876"} {
		if strings.Contains(string(r), proibido) {
			t.Fatalf("%q escapou: %s", proibido, r)
		}
	}
	var v []map[string]any
	if json.Unmarshal(r, &v) != nil || v[0]["role"] != "user" || v[2]["content"] != nil {
		t.Fatal("a estrutura mudou", string(r))
	}
	f := v[2]["tool_calls"].([]any)[0].(map[string]any)
	var arg map[string]any
	if f["type"] != "function" || json.Unmarshal([]byte(f["function"].(map[string]any)["arguments"].(string)), &arg) != nil || arg["n"] != 3.0 {
		t.Fatal("os argumentos deixaram de ser JSON válido", string(r))
	}
	if _, err := JSON([]byte(`[{"role":`)); err == nil {
		t.Fatal("JSON ilegível deve dar erro, não passar sem máscara")
	}
}

func FuzzJSON(f *testing.F) {
	f.Add("cpf 529.982.247-25")
	f.Fuzz(func(t *testing.T, s string) {
		b, _ := json.Marshal([]map[string]string{{"role": "user", "content": s + " 529.982.247-25 ana@x.com"}})
		r, err := JSON(b)
		if err != nil || strings.Contains(string(r), "ana@x.com") {
			t.Fatal(err, string(r))
		}
	})
}

func TestNomeDeCampoTambemEMascarado(t *testing.T) {
	r, err := JSON([]byte(`{"529.982.247-25":1,"ana@x.com":2,"bia@x.com":3}`))
	var m map[string]int
	if err != nil || json.Unmarshal(r, &m) != nil || len(m) != 3 || strings.Contains(string(r), "529") || strings.Contains(string(r), "@") {
		t.Fatal(string(r), err)
	}
}

func TestAchadoEmQualquerPosicao(t *testing.T) {
	for n := range 1200 {
		if r := Texto(strings.Repeat("é ", n/2) + "529.982.247-25 e 4111 1111 1111 1111"); !strings.HasSuffix(r, "[cpf] e [cartao]") {
			t.Fatal(n, r[max(0, len(r)-60):])
		}
	}
}

func TestMuitasChavesNoMesmoMarcador(t *testing.T) {
	var b strings.Builder
	b.WriteString("{")
	const n = 10_000
	for i := range n {
		fmt.Fprintf(&b, `"529.982.%03d-%02d":%d,`, i/100, i%100, i)
	}
	b.WriteString(`"[cpf]_7":"original"}`)
	s := b.String()
	t0 := time.Now()
	r, err := JSON([]byte(s))
	var m map[string]any
	if err != nil || json.Unmarshal(r, &m) != nil || len(m) != n+1 || m["[cpf]_7"] != "original" {
		t.Fatal(len(m), m["[cpf]_7"], err)
	}
	if d := time.Since(t0); d > 5*time.Second {
		t.Fatal(d)
	}
}

func TestNumeroDeEsquemaContinuaNumero(t *testing.T) {
	r, err := Esquema([]byte(`{"maximum":2147483647,"default":52998224725}`))
	if err != nil || string(r) != `{"default":"[cpf]","maximum":2147483647}` {
		t.Fatal(string(r), err)
	}
}
