// Package resiliencia tem o disjuntor por modelo e as filas por prioridade. Não conhece HTTP.
package resiliencia

import (
	"sync"
	"time"
)

type situacao int

const (
	fechado situacao = iota
	aberto
	meioAberto
)

func (s situacao) String() string { return [...]string{"fechado", "aberto", "meio_aberto"}[s] }

type estado struct {
	situacao situacao
	falhas   int
	desde    time.Time
	sonda    bool
	pausaAte time.Time
}

// Disjuntores guarda um disjuntor por modelo.
type Disjuntores struct {
	// Limite de falhas seguidas que abre o disjuntor; Espera é o tempo até a sonda.
	Limite int
	Espera time.Duration
	Agora  func() time.Time

	mu sync.Mutex
	m  map[string]*estado
}

func NovosDisjuntores(limite int, espera time.Duration) *Disjuntores {
	return &Disjuntores{Limite: limite, Espera: espera, Agora: time.Now, m: map[string]*estado{}}
}

func (d *Disjuntores) de(modelo string) *estado {
	e := d.m[modelo]
	if e == nil {
		e = &estado{}
		d.m[modelo] = e
	}
	return e
}

func (d *Disjuntores) bloqueado(e *estado) bool {
	agora := d.Agora()
	if e.pausaAte.After(agora) {
		return true
	}
	switch e.situacao {
	case aberto:
		return agora.Sub(e.desde) < d.Espera
	case meioAberto:
		return e.sonda
	}
	return false
}

// Bloqueados devolve os modelos que a rota deve pular agora, sem consumir a sonda.
func (d *Disjuntores) Bloqueados() map[string]bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	r := map[string]bool{}
	for nome, e := range d.m {
		if d.bloqueado(e) {
			r[nome] = true
		}
	}
	return r
}

// Permitir reserva a vez. Com o disjuntor vencido, só uma chamada passa como sonda.
func (d *Disjuntores) Permitir(modelo string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	e := d.de(modelo)
	if d.bloqueado(e) {
		return false
	}
	if e.situacao != fechado {
		e.situacao, e.sonda = meioAberto, true
	}
	return true
}

func (d *Disjuntores) Sucesso(modelo string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	*d.de(modelo) = estado{}
}

func (d *Disjuntores) Falha(modelo string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	e := d.de(modelo)
	e.falhas++
	if e.situacao == meioAberto || e.falhas >= d.Limite {
		e.situacao, e.desde, e.sonda = aberto, d.Agora(), false
	}
}

// Neutro devolve a vez sem julgar o modelo (cliente saiu, pedido recusado).
func (d *Disjuntores) Neutro(modelo string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.de(modelo).sonda = false
}

// Pausar tira o modelo da rota até o prazo, por erro de cota (429).
func (d *Disjuntores) Pausar(modelo string, por time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	e := d.de(modelo)
	e.sonda = false
	e.pausaAte = d.Agora().Add(por)
}

type Saude struct {
	Situacao string     `json:"situacao"`
	Falhas   int        `json:"falhas_seguidas"`
	PausaAte *time.Time `json:"pausa_ate,omitempty"`
}

// Saude fotografa o estado de um modelo.
func (d *Disjuntores) Saude(modelo string) Saude {
	d.mu.Lock()
	defer d.mu.Unlock()
	e, ok := d.m[modelo]
	if !ok {
		return Saude{Situacao: fechado.String()}
	}
	s := Saude{Situacao: e.situacao.String(), Falhas: e.falhas}
	if e.pausaAte.After(d.Agora()) {
		ate := e.pausaAte
		s.PausaAte = &ate
		s.Situacao = "em_pausa"
	}
	return s
}
