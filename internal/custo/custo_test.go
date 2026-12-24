package custo

import (
	"encoding/json"
	"math"
	"os"
	"testing"
	"time"
)

func TestCustosDoPuckIA(t *testing.T) {
	tab, err := LerArquivo("testdata/tabela.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var x struct {
		Casos []struct {
			Modelo, Dia, Situacao string
			Uso                   [4]*int
			USD                   *float64
		}
	}
	b, err := os.ReadFile("testdata/custos.json")
	if err != nil || json.Unmarshal(b, &x) != nil || len(x.Casos) == 0 {
		t.Fatal("casos ausentes", err)
	}
	for i, c := range x.Casos {
		dia, _ := time.Parse(time.DateOnly, c.Dia)
		usd, s := tab.Calcular(c.Modelo, Uso{c.Uso[0], c.Uso[1], c.Uso[2], c.Uso[3]}, dia.Add(12*time.Hour))
		if s != c.Situacao || (usd == nil) != (c.USD == nil) || (usd != nil && math.Abs(*usd-*c.USD) > 1.01e-6) /* empate no arredondamento da 6ª casa */ {
			t.Fatalf("caso %d %+v: deu %v %s", i, c, usd, s)
		}
	}
}

func TestTabelaDoRepositorio(t *testing.T) {
	tab, err := LerArquivo("../../config/precos.yaml")
	if err != nil {
		t.Fatal(err)
	}
	quando := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	if v, ok := tab.Estimar("gemini-lite", 1_000_000, 0, quando); !ok || v != 0.3 {
		t.Fatal(v, ok)
	}
	if _, ok := tab.Estimar("gemma-nuvem", 1, 1, quando); ok {
		t.Fatal("modelo sem preço não pode ter estimativa")
	}
}

func TestTabelaRuim(t *testing.T) {
	for _, s := range []string{"version: 2", "version: 1\nmoeda: BRL\nunidade: por_milhao_tokens", "x: 1"} {
		if _, err := Ler([]byte(s)); err == nil {
			t.Error("deveria recusar", s)
		}
	}
}
