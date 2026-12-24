package acesso

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mclovin137/Iris/internal/perfil"
)

type fonte struct {
	m   map[string]Cliente
	n   int
	err error
}

func (f *fonte) ClientePorHash(_ context.Context, h string) (Cliente, error) {
	f.n++
	if f.err != nil {
		return Cliente{}, f.err
	}
	c, ok := f.m[h]
	if !ok {
		return c, ErrAusente
	}
	return c, nil
}

func TestPorteiro(t *testing.T) {
	agora := time.Unix(1000, 0)
	boa, hBoa := NovaChave()
	vencida, hVencida := NovaChave()
	passado := agora.Add(-time.Second)
	f := &fonte{m: map[string]Cliente{hBoa: {Nome: "horatio", Tipo: Produto, Perfis: []string{"suporte"}},
		hVencida: {Nome: "x", ExpiraEm: &passado}}}
	p := NovoPorteiro(f)
	p.Agora = func() time.Time { return agora }

	for _, ruim := range []string{"", "iris_curta", "sk-" + boa[5:], boa + "x", vencida} {
		if _, err := p.Conferir(t.Context(), ruim); !errors.Is(err, ErrChave) {
			t.Errorf("%q: %v", ruim, err)
		}
	}
	f.n = 0
	c, err := p.Conferir(t.Context(), boa)
	if err != nil || !c.PodeUsar("suporte") || c.PodeUsar("relatorio") {
		t.Fatal(c, err)
	}
	f.m[hBoa] = Cliente{Nome: "horatio", Revogada: true}
	if _, err := p.Conferir(t.Context(), boa); err != nil || f.n != 1 {
		t.Fatal("dentro da validade não consulta de novo", err, f.n)
	}
	agora = agora.Add(validadeMem)
	if _, err := p.Conferir(t.Context(), boa); !errors.Is(err, ErrChave) {
		t.Fatal("revogação não valeu", err)
	}
	f.err = errors.New("banco fora")
	outra, _ := NovaChave()
	if _, err := p.Conferir(t.Context(), outra); err == nil || errors.Is(err, ErrChave) {
		t.Fatal("banco fora não é chave inválida", err)
	}
	if (Cliente{Tipo: Leitura, Perfis: []string{"suporte"}}).PodeUsar("suporte") {
		t.Fatal("chave de leitura não faz pedido")
	}
}

type consumo struct {
	mu sync.Mutex
	n  int64
}

func (c *consumo) LerConsumo(context.Context, ChaveCota) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n, nil
}
func (c *consumo) SomarConsumo(_ context.Context, _ ChaveCota, n int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n += n
	return nil
}

func TestCotaDeTokensComPedidosSimultaneos(t *testing.T) {
	cs := &consumo{n: 100}
	c := NovasCotas(cs)
	var aceitos atomic.Int64
	var wg sync.WaitGroup
	for range 200 {
		wg.Go(func() {
			r, err := c.Reservar(t.Context(), "a", "p", perfil.Cota{TokensMes: 1000}, 100)
			if err != nil {
				return
			}
			aceitos.Add(1)
			time.Sleep(time.Millisecond)
			_ = r.Acertar(t.Context(), 100)
			_ = r.Acertar(t.Context(), 100) // repetir não cobra duas vezes
		})
	}
	wg.Wait()
	if aceitos.Load() != 9 || cs.n != 1000 {
		t.Fatal("aceitos", aceitos.Load(), "consumo", cs.n)
	}
	// Outro processo lê do armazenamento o que já foi gasto.
	if _, err := NovasCotas(cs).Reservar(t.Context(), "a", "p", perfil.Cota{TokensMes: 1000}, 1); !errors.Is(err, ErrTokens) {
		t.Fatal(err)
	}
}

func TestPedidosPorMinutoEMes(t *testing.T) {
	agora := time.Date(2026, 12, 31, 23, 59, 30, 0, time.UTC)
	c := NovasCotas(&consumo{})
	c.Agora = func() time.Time { return agora }
	l := perfil.Cota{PedidosMinuto: 2, TokensMes: 10}
	for range 2 {
		if _, err := c.Reservar(t.Context(), "a", "p", l, 1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.Reservar(t.Context(), "a", "p", l, 1); !errors.Is(err, ErrPedidos) {
		t.Fatal(err)
	}
	if _, err := c.Reservar(t.Context(), "b", "p", l, 1); err != nil {
		t.Fatal("um cliente não gasta a cota do outro", err)
	}
	agora = agora.Add(time.Minute)
	if _, err := c.Reservar(t.Context(), "a", "p", l, 10); err != nil {
		t.Fatal("mês novo, cota nova", err)
	}
}

func TestLimiteDe(t *testing.T) {
	p := perfil.Perfil{Cotas: map[string]perfil.Cota{"padrao": {PedidosMinuto: 1}, "a": {PedidosMinuto: 9}}}
	if LimiteDe(p, "a").PedidosMinuto != 9 || LimiteDe(p, "b").PedidosMinuto != 1 {
		t.Fatal()
	}
}
