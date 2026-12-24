package resiliencia

import (
	"container/heap"
	"context"
	"errors"
	"sync"
)

// ErrCheia indica que a espera já está no limite; recusar cedo é melhor que esperar à toa.
var ErrCheia = errors.New("fila cheia")

type espera struct {
	prioridade int
	ordem      uint64
	vez        chan struct{}
	indice     int
}

type monte []*espera

func (m monte) Len() int { return len(m) }
func (m monte) Less(i, j int) bool {
	if m[i].prioridade != m[j].prioridade {
		return m[i].prioridade > m[j].prioridade
	}
	return m[i].ordem < m[j].ordem
}
func (m monte) Swap(i, j int) {
	m[i], m[j] = m[j], m[i]
	m[i].indice, m[j].indice = i, j
}
func (m *monte) Push(x any) { e := x.(*espera); e.indice = len(*m); *m = append(*m, e) }
func (m *monte) Pop() any {
	v := *m
	e := v[len(v)-1]
	*m = v[:len(v)-1]
	e.indice = -1
	return e
}

type fila struct {
	emUso, ordem int
	esperando    monte
}

// Filas limita o uso simultâneo por nome. Quem tem prioridade maior passa na frente; no empate, vale
// a ordem de chegada. O limite vem em cada chamada, então a troca de configuração vale na hora.
type Filas struct {
	MaxEspera int

	mu sync.Mutex
	m  map[string]*fila
}

func NovasFilas(maxEspera int) *Filas { return &Filas{MaxEspera: maxEspera, m: map[string]*fila{}} }

// Entrar espera a vez e devolve a função que libera. Limite 0 não limita.
func (f *Filas) Entrar(ctx context.Context, nome string, limite, prioridade int) (func(), error) {
	if limite <= 0 {
		return func() {}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	q := f.m[nome]
	if q == nil {
		q = &fila{}
		f.m[nome] = q
	}
	if q.emUso < limite && len(q.esperando) == 0 {
		q.emUso++
		f.mu.Unlock()
		return f.saida(q, limite), nil
	}
	if len(q.esperando) >= f.MaxEspera {
		f.mu.Unlock()
		return nil, ErrCheia
	}
	q.ordem++
	e := &espera{prioridade: prioridade, ordem: uint64(q.ordem), vez: make(chan struct{})}
	heap.Push(&q.esperando, e)
	f.mu.Unlock()

	select {
	case <-e.vez:
		return f.saida(q, limite), nil
	case <-ctx.Done():
		f.mu.Lock()
		if e.indice >= 0 {
			heap.Remove(&q.esperando, e.indice)
			f.mu.Unlock()
			return nil, ctx.Err()
		}
		f.mu.Unlock()
		// A vez chegou junto com o cancelamento: devolve para o próximo.
		f.saida(q, limite)()
		return nil, ctx.Err()
	}
}

func (f *Filas) saida(q *fila, limite int) func() {
	var uma sync.Once
	return func() {
		uma.Do(func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			q.emUso--
			for q.emUso < limite && len(q.esperando) > 0 {
				e := heap.Pop(&q.esperando).(*espera)
				q.emUso++
				close(e.vez)
			}
		})
	}
}

type Ocupacao struct {
	EmUso     int `json:"em_uso"`
	Esperando int `json:"esperando"`
}

// Estado fotografa as filas já usadas.
func (f *Filas) Estado() map[string]Ocupacao {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := make(map[string]Ocupacao, len(f.m))
	for n, q := range f.m {
		r[n] = Ocupacao{q.emUso, len(q.esperando)}
	}
	return r
}
