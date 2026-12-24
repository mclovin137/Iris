package registro

import "math"

// AmostraMinima de avaliações por modelo para comparar.
const AmostraMinima = 30

// Faixa é a proporção com intervalo de 95% (Wilson), que não exagera em amostra pequena.
type Faixa struct {
	Valor  float64 `json:"valor"`
	Minimo float64 `json:"minimo"`
	Maximo float64 `json:"maximo"`
}

// Aprovar calcula a faixa; sem avaliação devolve nil, não zero.
func Aprovar(uteis, total int) *Faixa {
	if total <= 0 {
		return nil
	}
	const z = 1.96
	n, p := float64(total), float64(uteis)/float64(total)
	centro := (p + z*z/(2*n)) / (1 + z*z/n)
	meia := z / (1 + z*z/n) * math.Sqrt(p*(1-p)/n+z*z/(4*n*n))
	return &Faixa{p, max(0, centro-meia), min(1, centro+meia)}
}

// Veredito responde qual modelo atende melhor um perfil.
type Veredito struct {
	Perfil    string `json:"perfil"`
	Melhor    string `json:"melhor,omitempty"`
	Situacao  string `json:"situacao"` // decidido, empate, amostra_insuficiente
	Avaliacao int    `json:"avaliacoes"`
	// SemAmostra lista os modelos que ficaram fora da comparação.
	SemAmostra []string `json:"sem_amostra,omitempty"`
}

// Comparar só aponta um melhor quando as faixas não se cruzam. É relatório: nada muda sozinho.
func Comparar(usos []Uso) []Veredito {
	var ordem []string
	por := map[string][]Uso{}
	for _, u := range usos {
		if u.Modelo == "" {
			continue
		}
		if _, ok := por[u.Perfil]; !ok {
			ordem = append(ordem, u.Perfil)
		}
		por[u.Perfil] = append(por[u.Perfil], u)
	}
	r := []Veredito{}
	for _, p := range ordem {
		v := Veredito{Perfil: p, Situacao: "amostra_insuficiente"}
		var bons []Uso
		for _, u := range por[p] {
			v.Avaliacao += u.Avaliacoes
			if u.Avaliacoes >= AmostraMinima && u.Aprovacao != nil {
				bons = append(bons, u)
			} else {
				v.SemAmostra = append(v.SemAmostra, u.Modelo)
			}
		}
		if len(bons) >= 2 {
			melhor := bons[0]
			for _, u := range bons[1:] {
				if u.Aprovacao.Valor > melhor.Aprovacao.Valor {
					melhor = u
				}
			}
			v.Situacao = "decidido"
			for _, u := range bons {
				if u.Modelo != melhor.Modelo && u.Aprovacao.Maximo >= melhor.Aprovacao.Minimo {
					v.Situacao = "empate"
				}
			}
			if v.Situacao == "decidido" {
				v.Melhor = melhor.Modelo
			}
		}
		r = append(r, v)
	}
	return r
}
