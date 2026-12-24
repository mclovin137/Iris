package mascara

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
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
		"meu cpf é 529.982.247-25":               "meu cpf é [cpf]",
		"cpf 52998224725 ok":                     "cpf [cpf] ok",
		"cpf digitado errado 529.982.247-99":     "cpf digitado errado [cpf]",
		"cnpj 11.222.333/0001-81":                "cnpj [cnpj]",
		"cnpj novo 12.ABC.345/01DE-35":           "cnpj novo [cnpj]",
		"mande para ana.silva+x@empresa.com.br!": "mande para [email]!",
		"ligue (62) 99876-5432 hoje":             "ligue [telefone] hoje",
		"+55 62 3451-1234":                       "[telefone]",
		"cartão 4111 1111 1111 1111":             "cartão [cartao]",
		"CEP 75790-000":                          "CEP [cep]",
		"pedido 12345678901 atrasou":             "pedido 12345678901 atrasou",
		"são 1.500 caixas em 24/12/2026":         "são 1.500 caixas em 24/12/2026",
		"embarque BR-2026-000123, valor 1234,56": "embarque BR-2026-000123, valor 1234,56",
	} {
		if r := Texto(entrada); r != espera {
			t.Errorf("%q\n  deu %q\n  esperado %q", entrada, r, espera)
		}
	}
}

func TestMensagens(t *testing.T) {
	r, err := Mensagens([]byte(`[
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
	if _, err := Mensagens([]byte(`[{"role":`)); err == nil {
		t.Fatal("JSON ilegível deve dar erro, não passar sem máscara")
	}
}

func FuzzMensagens(f *testing.F) {
	f.Add("cpf 529.982.247-25")
	f.Fuzz(func(t *testing.T, s string) {
		b, _ := json.Marshal([]map[string]string{{"role": "user", "content": s + " 529.982.247-25 ana@x.com"}})
		r, err := Mensagens(b)
		if err != nil || strings.Contains(string(r), "ana@x.com") {
			t.Fatal(err, string(r))
		}
	})
}
