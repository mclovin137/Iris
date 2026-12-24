package banco

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/registro"
)

// Memoria serve ao uso local, sem PostgreSQL. As medidas somem ao reiniciar e não há jobs.
type Memoria struct {
	mu        sync.Mutex
	clientes  map[string]acesso.Cliente
	consumo   map[acesso.ChaveCota]int64
	chamadas  []registro.Chamada
	avaliacao map[string]bool
}

const maxChamadas = 10_000

func NovaMemoria() *Memoria {
	return &Memoria{clientes: map[string]acesso.Cliente{}, consumo: map[acesso.ChaveCota]int64{}, avaliacao: map[string]bool{}}
}

// LerClientes carrega o arquivo local, que guarda só o hash das chaves.
func (m *Memoria) LerClientes(caminho string) error {
	b, err := os.ReadFile(caminho)
	if err != nil {
		return err
	}
	var x struct {
		Clientes []struct {
			Hash   string     `yaml:"chave_hash"`
			Nome   string     `yaml:"nome"`
			Tipo   string     `yaml:"tipo"`
			Perfis []string   `yaml:"perfis"`
			Expira *time.Time `yaml:"expira_em"`
		} `yaml:"clientes"`
	}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if err := d.Decode(&x); err != nil {
		return fmt.Errorf("arquivo de clientes inválido: %w", err)
	}
	for _, c := range x.Clientes {
		if len(c.Hash) != 64 || !acesso.ReCliente.MatchString(c.Nome) {
			return errors.New("arquivo de clientes: chave_hash ou nome inválido")
		}
		m.clientes[c.Hash] = acesso.Cliente{Nome: c.Nome, Tipo: c.Tipo, Perfis: c.Perfis, ExpiraEm: c.Expira}
	}
	return nil
}

func (m *Memoria) ClientePorHash(_ context.Context, h string) (acesso.Cliente, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.clientes[h]
	if !ok {
		return c, acesso.ErrAusente
	}
	return c, nil
}

func (m *Memoria) ClientePorNome(_ context.Context, nome string) (acesso.Cliente, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.clientes {
		if c.Nome == nome && c.Tipo == acesso.Produto && !c.Revogada {
			return c, nil
		}
	}
	return acesso.Cliente{}, acesso.ErrAusente
}

func (m *Memoria) CriarCliente(_ context.Context, c acesso.Cliente, h string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clientes[h] = c
	return nil
}

// RevogarCliente derruba todas: o arquivo local não guarda a data de criação.
func (m *Memoria) RevogarCliente(_ context.Context, nome string, _ bool) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for h, c := range m.clientes {
		if c.Nome == nome && !c.Revogada {
			c.Revogada = true
			m.clientes[h] = c
			n++
		}
	}
	return n, nil
}

func (m *Memoria) ListarClientes(context.Context) ([]acesso.Cliente, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := make([]acesso.Cliente, 0, len(m.clientes))
	for _, c := range m.clientes {
		r = append(r, c)
	}
	sort.Slice(r, func(i, j int) bool { return r[i].Nome < r[j].Nome })
	return r, nil
}

func (m *Memoria) LerConsumo(_ context.Context, k acesso.ChaveCota) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.consumo[k], nil
}

func (m *Memoria) SomarConsumo(_ context.Context, k acesso.ChaveCota, n int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.consumo[k] += n
	return nil
}

func (m *Memoria) Gravar(c registro.Chamada) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.chamadas) >= maxChamadas {
		for _, v := range m.chamadas[:maxChamadas/10] {
			delete(m.avaliacao, v.ID)
		}
		m.chamadas = append([]registro.Chamada(nil), m.chamadas[maxChamadas/10:]...)
	}
	m.chamadas = append(m.chamadas, c)
}

// Chamadas copia o histórico, para testes.
func (m *Memoria) Chamadas() []registro.Chamada {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]registro.Chamada(nil), m.chamadas...)
}

func (m *Memoria) Avaliar(_ context.Context, cliente string, a registro.Avaliacao) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.chamadas {
		if c.ID == a.ChamadaID && c.Cliente == cliente && c.Modelo != "" {
			m.avaliacao[c.ID] = a.Util
			return nil
		}
	}
	return ErrChamada
}

func (m *Memoria) Uso(_ context.Context, dias int) ([]registro.Uso, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	type k struct{ p, m string }
	grupos := map[k][]registro.Chamada{}
	corte := time.Now().AddDate(0, 0, -dias)
	for _, c := range m.chamadas {
		if c.Inicio.After(corte) {
			grupos[k{c.Perfil, c.Modelo}] = append(grupos[k{c.Perfil, c.Modelo}], c)
		}
	}
	r := []registro.Uso{}
	for g, cs := range grupos {
		u := registro.Uso{Perfil: g.p, Modelo: g.m, Pedidos: len(cs)}
		var total, primeiro []float64
		for _, c := range cs {
			switch c.Resultado {
			case registro.OK:
				u.Sucessos++
				total = append(total, float64(c.TotalMS))
			case registro.DoCache:
				u.Sucessos++
			case registro.Degradado:
				u.Degradados++
			case registro.Cancelado:
				u.Cancelados++
			}
			if c.PrimeiroTokenMS != nil {
				primeiro = append(primeiro, float64(*c.PrimeiroTokenMS))
			}
			for _, n := range []*int{c.Uso.Entrada, c.Uso.CacheLeitura} {
				if n != nil {
					u.TokensEntrada += int64(*n)
				}
			}
			if c.Uso.Saida != nil {
				u.TokensSaida += int64(*c.Uso.Saida)
			}
			if c.CustoUSD != nil {
				soma := *c.CustoUSD
				if u.CustoUSD != nil {
					soma += *u.CustoUSD
				}
				u.CustoUSD = &soma
			} else if c.Modelo != "" {
				u.SemCusto++
			}
			if util, ok := m.avaliacao[c.ID]; ok {
				u.Avaliacoes++
				if util {
					u.Uteis++
				}
			}
		}
		u.P50MS, u.P95MS, u.PrimeiroP95MS = percentil(total, .5), percentil(total, .95), percentil(primeiro, .95)
		u.Aprovacao = registro.Aprovar(u.Uteis, u.Avaliacoes)
		r = append(r, u)
	}
	sort.Slice(r, func(i, j int) bool {
		if r[i].Perfil != r[j].Perfil {
			return r[i].Perfil < r[j].Perfil
		}
		return r[i].Modelo < r[j].Modelo
	})
	return r, nil
}

// percentil interpola como o percentile_cont do PostgreSQL.
func percentil(v []float64, q float64) *float64 {
	if len(v) == 0 {
		return nil
	}
	sort.Float64s(v)
	x := q * float64(len(v)-1)
	i := int(x)
	r := v[i]
	if i+1 < len(v) {
		r += (x - float64(i)) * (v[i+1] - v[i])
	}
	return &r
}

func (m *Memoria) Pronto(context.Context) error { return nil }
func (m *Memoria) Perdidos() int64              { return 0 }
func (m *Memoria) Limpar(context.Context) error { return nil }
func (m *Memoria) Fechar()                      {}
