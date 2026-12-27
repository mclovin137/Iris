package banco

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/mclovin137/Iris/internal/registro"
)

type perfilModelo struct{ perfil, modelo string }

// Uso agrupa como o ChamadaDAO.Uso; TestMemoriaEPostgresConcordam garante que os dois batem.
func (m *Memoria) Uso(_ context.Context, dias int) ([]registro.Uso, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	grupos := map[perfilModelo]*agregado{}
	corte := time.Now().AddDate(0, 0, -dias)
	for _, c := range m.chamadas {
		if !c.Inicio.After(corte) {
			continue
		}
		k := perfilModelo{c.Perfil, c.Modelo}
		if grupos[k] == nil {
			grupos[k] = &agregado{uso: registro.Uso{Perfil: k.perfil, Modelo: k.modelo}}
		}
		grupos[k].somar(c)
		if util, ok := m.avaliacao[c.ID]; ok {
			grupos[k].avaliar(util)
		}
	}
	r := make([]registro.Uso, 0, len(grupos))
	for _, g := range grupos {
		r = append(r, g.fechar())
	}
	slices.SortFunc(r, func(a, b registro.Uso) int {
		return cmp.Or(cmp.Compare(a.Perfil, b.Perfil), cmp.Compare(a.Modelo, b.Modelo))
	})
	return r, nil
}

// agregado acumula as chamadas de um perfil e modelo.
type agregado struct {
	uso             registro.Uso
	total, primeiro []float64
}

func (a *agregado) somar(c registro.Chamada) {
	a.uso.Pedidos++
	a.contar(c)
	if c.PrimeiroTokenMS != nil {
		a.primeiro = append(a.primeiro, float64(*c.PrimeiroTokenMS))
	}
	a.uso.TokensEntrada += valor(c.Uso.Entrada) + valor(c.Uso.CacheLeitura)
	a.uso.TokensSaida += valor(c.Uso.Saida)
	a.custear(c)
}

func (a *agregado) contar(c registro.Chamada) {
	switch c.Resultado {
	case registro.OK:
		a.uso.Sucessos++
		a.total = append(a.total, float64(c.TotalMS))
	case registro.DoCache:
		a.uso.Sucessos++
	case registro.Degradado:
		a.uso.Degradados++
	case registro.Cancelado:
		a.uso.Cancelados++
	}
}

// custear deixa o custo nulo enquanto nenhuma chamada teve preço.
func (a *agregado) custear(c registro.Chamada) {
	if c.CustoUSD == nil {
		if c.Modelo != "" {
			a.uso.SemCusto++
		}
		return
	}
	soma := *c.CustoUSD
	if a.uso.CustoUSD != nil {
		soma += *a.uso.CustoUSD
	}
	a.uso.CustoUSD = &soma
}

func (a *agregado) avaliar(util bool) {
	a.uso.Avaliacoes++
	if util {
		a.uso.Uteis++
	}
}

func (a *agregado) fechar() registro.Uso {
	u := a.uso
	u.P50MS, u.P95MS, u.PrimeiroP95MS = percentil(a.total, .5), percentil(a.total, .95), percentil(a.primeiro, .95)
	u.Aprovacao = registro.Aprovar(u.Uteis, u.Avaliacoes)
	return u
}

func valor(n *int) int64 {
	if n == nil {
		return 0
	}
	return int64(*n)
}

// percentil interpola como o percentile_cont do PostgreSQL.
func percentil(v []float64, q float64) *float64 {
	if len(v) == 0 {
		return nil
	}
	slices.Sort(v)
	x := q * float64(len(v)-1)
	i := int(x)
	r := v[i]
	if i+1 < len(v) {
		r += (x - float64(i)) * (v[i+1] - v[i])
	}
	return &r
}
