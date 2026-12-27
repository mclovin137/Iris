package job

import (
	"sync"
	"time"
)

const (
	guardaResultado = time.Hour
	maxResultados   = 1000
	maxBytesTexto   = 16 << 20
)

// Resultados guarda o texto dos jobs concluídos, só em memória (ADR 0004).
//
// Dono: ProcessarJobActor, o único que escreve. Chave: ID e posse, para um trabalhador atrasado não
// trocar o texto do atual. Prazo: uma hora, ou antes se passar de 1.000 textos ou 16 MiB. Não há
// invalidação: job concluído não muda.
type Resultados struct {
	mu    sync.Mutex
	m     map[posseDe]guardado
	bytes int
}

type posseDe struct {
	id    string
	posse int64
}

type guardado struct {
	texto string
	ate   time.Time
}

func NovosResultados() *Resultados { return &Resultados{m: map[posseDe]guardado{}} }

func (r *Resultados) guardar(id string, posse int64, texto string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k := range r.m {
		if len(r.m) < maxResultados && r.bytes+len(texto) <= maxBytesTexto {
			break
		}
		r.tirar(k)
	}
	r.m[posseDe{id, posse}] = guardado{texto, time.Now().Add(guardaResultado)}
	r.bytes += len(texto)
}

func (r *Resultados) ler(id string, posse int64) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	g, ok := r.m[posseDe{id, posse}]
	return g.texto, ok && time.Now().Before(g.ate)
}

func (r *Resultados) tirar(k posseDe) {
	r.bytes -= len(r.m[k].texto)
	delete(r.m, k)
}

func (r *Resultados) esquecerVencidos() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, v := range r.m {
		if time.Now().After(v.ate) {
			r.tirar(k)
		}
	}
}
