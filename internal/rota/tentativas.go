package rota

import "time"

// Politica limita as tentativas de um pedido. Vem do router/fallback.py do Puck IA.
type Politica struct {
	MaxTentativas  int
	MaxPorProvedor int
	// SemRepetir não tenta o mesmo modelo duas vezes no mesmo pedido.
	SemRepetir bool
}

// PoliticaPadrao vale para os pedidos da Íris. Como nenhum modelo se repete, três modelos diferentes do
// mesmo provedor podem ser tentados; o Puck IA repete o provedor e por isso para em dois.
var PoliticaPadrao = Politica{MaxTentativas: 3, MaxPorProvedor: 3, SemRepetir: true}

type Candidato struct{ Modelo, Provedor string }

// Estado é o histórico de um pedido. EscritaParcial trava a troca: o cliente já recebeu texto.
type Estado struct {
	Tentativas     []Candidato
	PausaAte       map[string]time.Time
	EscritaParcial bool
}

// Proximo escolhe o próximo candidato; ok falso encerra as tentativas.
func Proximo(cs []Candidato, e Estado, agora time.Time, p Politica) (Candidato, bool) {
	if e.EscritaParcial || len(e.Tentativas) >= p.MaxTentativas {
		return Candidato{}, false
	}
	for _, c := range cs {
		if e.PausaAte[c.Provedor].After(agora) {
			continue
		}
		noProvedor, repetido := 0, false
		for _, t := range e.Tentativas {
			if t.Provedor == c.Provedor {
				noProvedor++
			}
			repetido = repetido || t.Modelo == c.Modelo
		}
		if noProvedor >= p.MaxPorProvedor || (p.SemRepetir && repetido) {
			continue
		}
		return c, true
	}
	return Candidato{}, false
}
