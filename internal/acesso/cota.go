package acesso

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/mclovin137/Iris/internal/perfil"
)

var (
	ErrPedidos = errors.New("limite de pedidos por minuto atingido")
	ErrTokens  = errors.New("limite de tokens do mês atingido")
)

// ChaveCota é o consumo de um cliente em um perfil, em um mês (AAAA-MM, UTC).
type ChaveCota struct{ Cliente, Perfil, Mes string }

// Consumo guarda os tokens do mês fora do processo.
type Consumo interface {
	LerConsumo(ctx context.Context, k ChaveCota) (int64, error)
	SomarConsumo(ctx context.Context, k ChaveCota, tokens int64) error
}

type conta struct {
	lido      bool
	usado     int64
	reservado int64
	minuto    int64
	pedidos   int
}

// Cotas reserva antes e acerta depois, para que pedidos simultâneos não passem juntos do limite.
// Vale para uma instância; com duas, o contador precisa sair da memória (ADR 0003).
type Cotas struct {
	Consumo Consumo
	Agora   func() time.Time

	mu sync.Mutex
	m  map[ChaveCota]*conta
}

func NovasCotas(c Consumo) *Cotas {
	return &Cotas{Consumo: c, Agora: time.Now, m: map[ChaveCota]*conta{}}
}

// LimiteDe devolve a cota do cliente ou a "padrao" do perfil.
func LimiteDe(p perfil.Perfil, cliente string) perfil.Cota {
	if q, ok := p.Cotas[cliente]; ok {
		return q
	}
	return p.Cotas["padrao"]
}

// Reserva é o espaço separado para um pedido.
type Reserva struct {
	cotas    *Cotas
	k        ChaveCota
	estimado int64
	uma      sync.Once
}

// Reservar conta o pedido e separa os tokens estimados.
func (c *Cotas) Reservar(ctx context.Context, cliente, nome string, limite perfil.Cota, estimado int64) (*Reserva, error) {
	agora := c.Agora().UTC()
	k := ChaveCota{cliente, nome, agora.Format("2006-01")}
	c.mu.Lock()
	q := c.m[k]
	if q == nil {
		q = &conta{}
		c.m[k] = q
	}
	lido := q.lido
	c.mu.Unlock()
	if !lido {
		n, err := c.Consumo.LerConsumo(ctx, k)
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		if !q.lido {
			q.usado, q.lido = q.usado+n, true
		}
		c.mu.Unlock()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if m := agora.Unix() / 60; q.minuto != m {
		q.minuto, q.pedidos = m, 0
	}
	if limite.PedidosMinuto > 0 && q.pedidos >= limite.PedidosMinuto {
		return nil, ErrPedidos
	}
	if limite.TokensMes > 0 && q.usado+q.reservado+estimado > limite.TokensMes {
		return nil, ErrTokens
	}
	q.pedidos++
	q.reservado += estimado
	return &Reserva{cotas: c, k: k, estimado: estimado}, nil
}

// Acertar troca a reserva pelo consumo real. Só a primeira chamada vale.
func (r *Reserva) Acertar(ctx context.Context, real int64) error {
	if r == nil {
		return nil
	}
	var err error
	r.uma.Do(func() {
		r.cotas.mu.Lock()
		q := r.cotas.m[r.k]
		q.reservado -= r.estimado
		q.usado += real
		r.cotas.mu.Unlock()
		if real > 0 {
			err = r.cotas.Consumo.SomarConsumo(ctx, r.k, real)
		}
	})
	return err
}
