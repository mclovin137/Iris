package rota

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/mclovin137/Iris/internal/perfil"
)

const base = `
versao: 1
provedores:
  local: {url: "http://127.0.0.1:1/v1"}
  fora: {url: "https://api.exemplo.com/v1"}
modelos:
  pequeno: {provedor: local, nome: m, janela: 1000}
  grande: {provedor: fora, nome: m, janela: 100000}
  novo: {provedor: fora, nome: m, janela: 100000}
perfis:
  p:
    prazo_total: 2s
    saida_de_dados: %s
    cadeia: [pequeno%s]
    max_saida: 100
    custo_maximo_usd: 0.01
    reserva: {tipo: erro}
%s`

func config(t *testing.T, saida, resto, extra string) *perfil.Config {
	t.Helper()
	c, err := perfil.Ler(fmt.Appendf(nil, base, saida, resto, extra))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func preco(v float64, ok bool) func(string, int, int) (float64, bool) {
	return func(string, int, int) (float64, bool) { return v, ok }
}

func TestDecidir(t *testing.T) {
	c := config(t, "mascarada", ", grande", "")
	for _, x := range []struct {
		nome   string
		e      Entrada
		cadeia string
		motivo string
	}{
		{"tudo certo", Entrada{TokensEntrada: 10, MaxSaida: 100, SoTexto: true, Custo: preco(0, true)}, "[pequeno grande]", "[]"},
		{"sem janela", Entrada{TokensEntrada: 901, MaxSaida: 100, SoTexto: true, Custo: preco(0, true)}, "[grande]", "[{pequeno sem_janela}]"},
		{"no limite da janela", Entrada{TokensEntrada: 900, MaxSaida: 100, SoTexto: true, Custo: preco(0, true)}, "[pequeno grande]", "[]"},
		{"bloqueado", Entrada{SoTexto: true, Bloqueados: map[string]bool{"pequeno": true}, Custo: preco(0, true)}, "[grande]", "[{pequeno bloqueado}]"},
		{"caro", Entrada{SoTexto: true, Custo: preco(1, true)}, "[pequeno]", "[{grande caro}]"},
		{"sem preço não vira grátis", Entrada{SoTexto: true, Custo: preco(0, false)}, "[pequeno]", "[{grande custo_incerto}]"},
		{"imagem não é mascarável", Entrada{Custo: preco(0, true)}, "[pequeno]", "[{grande conteudo_nao_mascaravel}]"},
		{"sem chave", Entrada{SoTexto: true, SemChave: map[string]bool{"fora": true}}, "[pequeno]", "[{grande sem_chave}]"},
	} {
		t.Run(x.nome, func(t *testing.T) {
			d := Decidir(c, "p", x.e)
			if fmt.Sprint(d.Cadeia) != x.cadeia || fmt.Sprint(d.Removidos) != x.motivo || d.Versao != c.Hash {
				t.Fatal(d)
			}
		})
	}
}

// Mesmo com uma configuração montada à mão, sem passar pela validação, o externo sai da cadeia.
func TestProibidoNuncaTemExterno(t *testing.T) {
	c := config(t, "livre", ", grande", "")
	for _, s := range []perfil.Saida{perfil.SaidaProibida, "", "PROIBIDA"} {
		p := c.Perfis["p"]
		p.SaidaDeDados = s
		c.Perfis["p"] = p
		if d := Decidir(c, "p", Entrada{SoTexto: true, Custo: preco(0, true)}); fmt.Sprint(d.Cadeia) != "[pequeno]" || d.Removidos[0].Motivo != SaidaProibida {
			t.Fatal(s, d)
		}
	}
}

func TestCanarioPorConversa(t *testing.T) {
	c := config(t, "livre", "", "    canario: {modelo: novo, porcento: 20}\n")
	no, total := 0, 5000
	for i := range total {
		e := Entrada{SoTexto: true, Conversa: fmt.Sprint("conversa-", i), Custo: preco(0, true)}
		d := Decidir(c, "p", e)
		for range 3 {
			if Decidir(c, "p", e).Canario != d.Canario {
				t.Fatal("a conversa mudou de modelo")
			}
		}
		if d.Canario {
			no++
			if fmt.Sprint(d.Cadeia) != "[novo pequeno]" {
				t.Fatal(d.Cadeia)
			}
		}
	}
	if f := float64(no) / float64(total); f < .17 || f > .23 {
		t.Fatalf("canário recebeu %.1f%%, esperado perto de 20%%", f*100)
	}
	if Decidir(c, "p", Entrada{SoTexto: true, Custo: preco(0, true)}).Canario {
		t.Fatal("sem conversa não há canário")
	}
}

func TestTentativasDoPuckIA(t *testing.T) {
	var x struct {
		Casos []struct {
			Candidatos, Feitas []string
			Pausas             map[string]int64
			Agora              int64
			Parcial            bool
			Espera             *string
		}
	}
	b, err := os.ReadFile("testdata/tentativas.json")
	if err != nil || json.Unmarshal(b, &x) != nil || len(x.Casos) == 0 {
		t.Fatal("casos ausentes", err)
	}
	lista := func(s []string) (r []Candidato) {
		for _, v := range s {
			r = append(r, Candidato{v, v})
		}
		return r
	}
	for i, c := range x.Casos {
		e := Estado{Tentativas: lista(c.Feitas), PausaAte: map[string]time.Time{}, EscritaParcial: c.Parcial}
		for k, v := range c.Pausas {
			e.PausaAte[k] = time.Unix(v, 0)
		}
		r, ok := Proximo(lista(c.Candidatos), e, time.Unix(c.Agora, 0), Politica{MaxTentativas: 3, MaxPorProvedor: 2})
		if ok != (c.Espera != nil) || (ok && r.Modelo != *c.Espera) {
			t.Fatalf("caso %d: %+v deu %v %v", i, c, r, ok)
		}
	}
}

func TestNaoRepeteModelo(t *testing.T) {
	cs := []Candidato{{"a", "x"}, {"b", "x"}, {"c", "y"}}
	var e Estado
	var ordem string
	for {
		c, ok := Proximo(cs, e, time.Now(), PoliticaPadrao)
		if !ok {
			break
		}
		ordem += c.Modelo
		e.Tentativas = append(e.Tentativas, c)
	}
	if ordem != "abc" {
		t.Fatal(ordem)
	}
}
