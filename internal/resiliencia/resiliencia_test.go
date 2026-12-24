package resiliencia

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDisjuntor(t *testing.T) {
	agora := time.Unix(0, 0)
	d := NovosDisjuntores(3, 10*time.Second)
	d.Agora = func() time.Time { return agora }
	for range 2 {
		d.Falha("m")
	}
	d.Sucesso("m") // sucesso zera a conta
	for range 2 {
		d.Falha("m")
	}
	if !d.Permitir("m") {
		t.Fatal("abriu antes do limite")
	}
	d.Falha("m")
	if d.Permitir("m") || !d.Bloqueados()["m"] {
		t.Fatal("deveria abrir na terceira falha seguida")
	}
	agora = agora.Add(10 * time.Second)
	if d.Bloqueados()["m"] {
		t.Fatal("depois da espera a rota pode tentar de novo")
	}
	if !d.Permitir("m") || d.Permitir("m") {
		t.Fatal("só uma sonda por vez")
	}
	d.Neutro("m")
	if !d.Permitir("m") {
		t.Fatal("sonda devolvida deveria liberar a vez")
	}
	d.Falha("m")
	if d.Permitir("m") {
		t.Fatal("sonda com falha reabre")
	}
	agora = agora.Add(10 * time.Second)
	d.Permitir("m")
	d.Sucesso("m")
	if d.Saude("m").Situacao != "fechado" {
		t.Fatal(d.Saude("m"))
	}
	d.Pausar("m", 5*time.Second)
	if d.Permitir("m") || d.Saude("m").PausaAte == nil {
		t.Fatal("pausa de cota deveria bloquear")
	}
	agora = agora.Add(5 * time.Second)
	if !d.Permitir("m") {
		t.Fatal("a pausa acabou")
	}
}

func esperando(f *Filas, n int) bool {
	for range 500 {
		if f.Estado()["q"].Esperando == n {
			return true
		}
		time.Sleep(time.Millisecond)
	}
	return false
}

func TestFilaRespeitaPrioridade(t *testing.T) {
	f := NovasFilas(10)
	sair, _ := f.Entrar(t.Context(), "q", 1, 0)
	ordem := make(chan int, 3)
	var wg sync.WaitGroup
	for i, p := range []int{0, 0, 10} {
		wg.Go(func() {
			s, err := f.Entrar(t.Context(), "q", 1, p)
			if err != nil {
				t.Error(err)
				return
			}
			ordem <- i
			s()
		})
		if !esperando(f, i+1) {
			t.Fatal("não entrou na espera")
		}
	}
	sair()
	sair() // sair duas vezes não abre vaga a mais
	wg.Wait()
	if a, b, c := <-ordem, <-ordem, <-ordem; a != 2 || b != 0 || c != 1 {
		t.Fatal(a, b, c)
	}
}

func TestFilaCheiaECancelada(t *testing.T) {
	f := NovasFilas(1)
	sair, _ := f.Entrar(t.Context(), "q", 1, 0)
	ctx, cancelar := context.WithCancel(t.Context())
	erro := make(chan error)
	go func() { _, err := f.Entrar(ctx, "q", 1, 0); erro <- err }()
	esperando(f, 1)
	if _, err := f.Entrar(t.Context(), "q", 1, 0); !errors.Is(err, ErrCheia) {
		t.Fatal(err)
	}
	cancelar()
	if err := <-erro; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	sair()
	if o := f.Estado()["q"]; o != (Ocupacao{}) {
		t.Fatal("vazou vaga", o)
	}
}

func TestFilaNuncaPassaDoLimite(t *testing.T) {
	f := NovasFilas(1000)
	var dentro, maximo atomic.Int32
	var wg sync.WaitGroup
	for i := range 400 {
		wg.Go(func() {
			ctx, cancelar := context.WithTimeout(t.Context(), time.Duration(i%7)*time.Millisecond+time.Microsecond)
			defer cancelar()
			s, err := f.Entrar(ctx, "q", 3, i%3)
			if err != nil {
				return
			}
			n := dentro.Add(1)
			for m := maximo.Load(); n > m && !maximo.CompareAndSwap(m, n); m = maximo.Load() {
			}
			time.Sleep(200 * time.Microsecond)
			dentro.Add(-1)
			s()
		})
	}
	wg.Wait()
	if maximo.Load() > 3 || f.Estado()["q"] != (Ocupacao{}) {
		t.Fatal(maximo.Load(), f.Estado())
	}
}
