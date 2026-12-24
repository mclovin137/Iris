package perfil

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const valida = `
versao: 1
provedores:
  local: {url: "http://127.0.0.1:1/v1"}
  fora: {url: "https://api.exemplo.com/v1", chave_env: CHAVE}
modelos:
  a: {provedor: local, nome: m, janela: 1000}
  b: {provedor: fora, nome: m, janela: 1000}
perfis:
  p:
    prazo_total: 2s
    saida_de_dados: mascarada
    cadeia: [a, b]
    max_saida: 10
    reserva: {tipo: erro}
`

// Os casos vêm do gateway do Puck: o que ele recusa, a Íris recusa.
func TestPoliticaDoPuck(t *testing.T) {
	var x struct {
		Casos []struct {
			Nome   string
			Config json.RawMessage
			Valida bool
		}
	}
	b, err := os.ReadFile("testdata/politica.json")
	if err != nil || json.Unmarshal(b, &x) != nil || len(x.Casos) == 0 {
		t.Fatal("casos ausentes", err)
	}
	for _, c := range x.Casos {
		t.Run(c.Nome, func(t *testing.T) {
			_, err := Ler(c.Config)
			if (err == nil) != c.Valida {
				t.Fatalf("válida=%v, erro=%v", c.Valida, err)
			}
		})
	}
}

func TestRecusas(t *testing.T) {
	if _, err := Ler([]byte(valida)); err != nil {
		t.Fatal(err)
	}
	for nome, troca := range map[string][2]string{
		"perfil proibido com provedor externo": {"mascarada", "proibida"},
		"saída sem valor":                      {"saida_de_dados: mascarada", ""},
		"externo sem https":                    {"https://api", "http://api"},
		"chave no arquivo":                     {"chave_env: CHAVE", "chave: abc"},
		"cadeia repetida":                      {"[a, b]", "[a, a]"},
		"prazo errado":                         {"2s", "2 segundos"},
		"primeiro token maior que o total":     {"prazo_total: 2s", "prazo_total: 2s\n    prazo_primeiro_token: 3s"},
		"canário já na cadeia":                 {"max_saida: 10", "max_saida: 10\n    canario: {modelo: a, porcento: 5}"},
		"cache por semelhança frouxo":          {"max_saida: 10", "max_saida: 10\n    cache: {validade: 1m, semantico: true, modelo_vetor: a, semelhanca: 0.5}"},
		"reserva sem texto":                    {"tipo: erro", "tipo: mensagem"},
		"dois documentos":                      {"versao: 1", "versao: 1\n---\nversao: 1"},
		"webhook com caminho":                  {"versao: 1", "versao: 1\nhosts_webhook: [\"a.com/x\"]"},
	} {
		t.Run(nome, func(t *testing.T) {
			s := strings.Replace(valida, troca[0], troca[1], 1)
			if s == valida {
				t.Fatal("a troca não mudou nada")
			}
			if _, err := Ler([]byte(s)); err == nil {
				t.Fatal("deveria recusar")
			}
		})
	}
	if _, err := Ler([]byte(valida + "#" + strings.Repeat("x", MaxBytes))); err == nil {
		t.Fatal("deveria recusar arquivo grande")
	}
}

func TestVariavelNaURL(t *testing.T) {
	s := strings.Replace(valida, "exemplo.com/v1", "exemplo.com/${IRIS_TESTE_CONTA}/v1", 1)
	c, err := Ler([]byte(s))
	if err != nil || !c.Provedores["fora"].Incompleto {
		t.Fatal("sem a variável, o provedor deve ficar incompleto", err)
	}
	t.Setenv("IRIS_TESTE_CONTA", "ab/../c")
	c, err = Ler([]byte(s))
	if err != nil || c.Provedores["fora"].Incompleto || c.Provedores["fora"].URL != "https://api.exemplo.com/ab%2F..%2Fc/v1" {
		t.Fatal(c.Provedores["fora"], err)
	}
}

func TestTrocaSemReiniciar(t *testing.T) {
	arq := filepath.Join(t.TempDir(), "c.yaml")
	gravar := func(s string) {
		if err := os.WriteFile(arq, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gravar(valida)
	v, err := NovoVigia(arq)
	if err != nil {
		t.Fatal(err)
	}
	antes := v.Atual()
	gravar("versao: 9")
	if trocou, err := v.Recarregar(); trocou || err == nil || v.Atual() != antes || v.UltimoErro() == "" {
		t.Fatal("arquivo inválido não pode entrar em vigor")
	}
	gravar(strings.Replace(valida, "2s", "3s", 1))
	if trocou, err := v.Recarregar(); !trocou || err != nil || v.Atual().Hash == antes.Hash || v.UltimoErro() != "" {
		t.Fatal("arquivo válido deveria entrar", err)
	}
	if antes.Perfis["p"].PrazoTotal.D().Seconds() != 2 {
		t.Fatal("a versão antiga mudou no meio do caminho")
	}
}

func TestArquivosDoRepositorio(t *testing.T) {
	arqs, _ := filepath.Glob("../../config/*.yaml")
	n := 0
	for _, a := range arqs {
		if filepath.Base(a) == "precos.yaml" {
			continue
		}
		n++
		if _, err := LerArquivo(a); err != nil {
			t.Error(a, err)
		}
	}
	if n < 3 {
		t.Fatal("faltam configurações", arqs)
	}
	c, _ := LerArquivo("../../config/local.yaml")
	for _, apelido := range []string{"puck/local", "puck/leve"} {
		if nome, _, ok := c.Perfil(apelido); !ok || nome != "desenvolvimento" {
			t.Error("apelido do Puck não resolve:", apelido)
		}
	}
}
