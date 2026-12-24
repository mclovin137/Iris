package registro

import (
	"testing"
)

func uso(modelo string, uteis, total int) Uso {
	return Uso{Perfil: "p", Modelo: modelo, Uteis: uteis, Avaliacoes: total, Aprovacao: Aprovar(uteis, total)}
}

func TestComparar(t *testing.T) {
	for nome, x := range map[string]struct {
		usos     []Uso
		situacao string
		melhor   string
	}{
		"diferença clara":              {[]Uso{uso("a", 95, 100), uso("b", 50, 100)}, "decidido", "a"},
		"faixas se cruzam":             {[]Uso{uso("a", 33, 40), uso("b", 30, 40)}, "empate", ""},
		"3 de 3 não prova nada":        {[]Uso{uso("a", 3, 3), uso("b", 50, 100)}, "amostra_insuficiente", ""},
		"um modelo só":                 {[]Uso{uso("a", 95, 100)}, "amostra_insuficiente", ""},
		"sem avaliação":                {[]Uso{uso("a", 0, 0), uso("b", 0, 0)}, "amostra_insuficiente", ""},
		"a reserva não conta (modelo)": {[]Uso{uso("a", 95, 100), uso("b", 50, 100), uso("", 0, 0)}, "decidido", "a"},
	} {
		v := Comparar(x.usos)
		if len(v) != 1 || v[0].Situacao != x.situacao || v[0].Melhor != x.melhor {
			t.Errorf("%s: %+v", nome, v)
		}
	}
	if v := Comparar([]Uso{uso("a", 95, 100), uso("b", 50, 100), uso("novo", 1, 1)}); v[0].Melhor != "a" || len(v[0].SemAmostra) != 1 {
		t.Errorf("modelo novo não trava a comparação, mas aparece como sem amostra: %+v", v)
	}
	if Aprovar(0, 0) != nil {
		t.Error("sem avaliação não é 0%")
	}
	if f := Aprovar(10, 10); f.Minimo > .75 || f.Maximo != 1 {
		t.Error("10 de 10 ainda tem incerteza", f)
	}
}

func TestID(t *testing.T) {
	antes := ""
	for range 1000 {
		id := NovoID()
		if !IDValido(id) || id[:12] < antes {
			t.Fatal(id, antes)
		}
		antes = id[:12]
	}
	if IDValido("../x") || IDValido("") {
		t.Fatal("ID inválido aceito")
	}
}
