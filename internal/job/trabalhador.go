package job

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/mclovin137/Iris/internal/perfil"
	"github.com/mclovin137/Iris/internal/resiliencia"
)

// Trabalhadores é a rotina: tira jobs da fila e entrega cada um ao actor.
type Trabalhadores struct {
	*ProcessarJobActor
	Fila      FilaDAO
	Vigia     *perfil.Vigia
	N         int
	Intervalo time.Duration

	mu        sync.Mutex
	porPerfil map[string]int
}

// Rodar bloqueia até o contexto acabar e os jobs em andamento serem devolvidos.
func (t *Trabalhadores) Rodar(ctx context.Context) {
	t.mu.Lock()
	t.porPerfil, t.filas = map[string]int{}, resiliencia.NovasFilas(1000)
	t.mu.Unlock()
	var wg sync.WaitGroup
	for range t.N {
		wg.Go(func() { t.lacar(ctx) })
	}
	wg.Go(func() {
		relogio := time.NewTicker(t.Posse / 2)
		defer relogio.Stop()
		for {
			if n, err := t.Fila.EncerrarVencidos(ctx); err != nil && ctx.Err() == nil {
				slog.Error("não foi possível encerrar jobs vencidos", "erro", err)
			} else if n > 0 {
				slog.Warn("jobs encerrados por posse vencida", "quantidade", n)
			}
			t.Resultados.esquecerVencidos()
			select {
			case <-ctx.Done():
				return
			case <-relogio.C:
			}
		}
	})
	wg.Wait()
	t.entregas.Wait()
}

func (t *Trabalhadores) lacar(ctx context.Context) {
	for ctx.Err() == nil {
		j, err := t.assumir(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("não foi possível assumir um job", "erro", err)
		}
		if j == nil {
			select {
			case <-ctx.Done():
			case <-time.After(t.Intervalo):
			}
			continue
		}
		t.processar(ctx, j)
		t.contar(j.Perfil, -1)
	}
}

func (t *Trabalhadores) contar(p string, n int) {
	t.mu.Lock()
	t.porPerfil[p] += n
	t.mu.Unlock()
}

// assumir segura a trava para dois trabalhadores não passarem juntos do limite do perfil.
func (t *Trabalhadores) assumir(ctx context.Context) (*Job, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var cheios []string
	for nome, p := range t.Vigia.Atual().Perfis {
		if p.Simultaneos > 0 && t.porPerfil[nome] >= p.Simultaneos {
			cheios = append(cheios, nome)
		}
	}
	j, err := t.Fila.Assumir(ctx, t.Posse, cheios)
	if j != nil {
		t.porPerfil[j.Perfil]++
	}
	return j, err
}
