// Package rota decide a cadeia de modelos. É função pura: não mede tempo nem acessa rede.
package rota

import (
	"hash/fnv"

	"github.com/mclovin137/Iris/internal/perfil"
)

// Motivos de remoção de um modelo da cadeia.
const (
	SemJanela     = "sem_janela"
	SaidaProibida = "saida_proibida"
	NaoMascaravel = "conteudo_nao_mascaravel"
	SemChave      = "sem_chave"
	Bloqueado     = "bloqueado"
	Caro          = "caro"
	CustoIncerto  = "custo_incerto"
	ForaDoSorteio = "fora_do_sorteio"
)

// Entrada traz tudo que a decisão precisa; quem chama observa o mundo.
type Entrada struct {
	TokensEntrada int
	MaxSaida      int
	// SoTexto é falso quando há imagem ou áudio, que não dá para mascarar.
	SoTexto bool
	// Conversa identifica a conversa para o canário; vazia deixa o pedido fora do sorteio.
	Conversa string
	// Bloqueados são os modelos com disjuntor aberto ou em pausa de cota.
	Bloqueados map[string]bool
	// SemChave são os provedores sem credencial no ambiente.
	SemChave map[string]bool
	// Custo devolve a estimativa em USD; ok falso quando não há preço vigente.
	Custo func(modelo string, entrada, saida int) (usd float64, ok bool)
}

type Removido struct {
	Modelo string `json:"modelo"`
	Motivo string `json:"motivo"`
}

type Decisao struct {
	Perfil    string     `json:"perfil"`
	Versao    string     `json:"versao"`
	Cadeia    []string   `json:"cadeia"`
	Removidos []Removido `json:"removidos"`
	Canario   bool       `json:"canario"`
}

// Decidir filtra a cadeia do perfil na ordem declarada e registra por que cada modelo saiu.
func Decidir(c *perfil.Config, nome string, e Entrada) Decisao {
	p := c.Perfis[nome]
	d := Decisao{Perfil: nome, Versao: c.Hash, Cadeia: []string{}, Removidos: []Removido{}}
	candidatos := p.Cadeia
	if k := p.Canario; k != nil {
		if e.Conversa != "" && Sorteio(nome, k.Modelo, e.Conversa) < k.Porcento {
			candidatos = append([]string{k.Modelo}, p.Cadeia...)
		} else {
			d.Removidos = append(d.Removidos, Removido{k.Modelo, ForaDoSorteio})
		}
	}
	for _, id := range candidatos {
		if m := motivo(c, p, id, e); m != "" {
			d.Removidos = append(d.Removidos, Removido{id, m})
			continue
		}
		d.Cadeia = append(d.Cadeia, id)
	}
	d.Canario = p.Canario != nil && len(d.Cadeia) > 0 && d.Cadeia[0] == p.Canario.Modelo
	return d
}

func motivo(c *perfil.Config, p perfil.Perfil, id string, e Entrada) string {
	m := c.Modelos[id]
	externo := !c.Provedores[m.Provedor].Local()
	switch {
	case externo && p.SaidaDeDados != perfil.SaidaLivre && p.SaidaDeDados != perfil.SaidaMascarada:
		return SaidaProibida
	case externo && p.SaidaDeDados == perfil.SaidaMascarada && !e.SoTexto:
		return NaoMascaravel
	case e.TokensEntrada+e.MaxSaida > m.Janela:
		return SemJanela
	case e.SemChave[m.Provedor]:
		return SemChave
	case e.Bloqueados[id]:
		return Bloqueado
	}
	if p.CustoMaximoUSD != nil && externo {
		if e.Custo == nil {
			return CustoIncerto
		}
		usd, ok := e.Custo(id, e.TokensEntrada, e.MaxSaida)
		if !ok {
			return CustoIncerto
		}
		if usd > *p.CustoMaximoUSD {
			return Caro
		}
	}
	return ""
}

// Sorteio devolve de 0 a 99, sempre o mesmo para a mesma conversa.
func Sorteio(partes ...string) int {
	h := fnv.New64a()
	for _, s := range partes {
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	x := h.Sum64()
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	x ^= x >> 33
	return int(x % 100)
}
