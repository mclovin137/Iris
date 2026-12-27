package banco_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/banco"
	"github.com/mclovin137/Iris/internal/banco/bancoteste"
	"github.com/mclovin137/Iris/internal/consulta"
	"github.com/mclovin137/Iris/internal/custo"
	"github.com/mclovin137/Iris/internal/registro"
)

func ptr[T any](v T) *T { return &v }

func chamadas() []registro.Chamada {
	var cs []registro.Chamada
	for i := range 40 {
		c := registro.Chamada{ID: registro.NovoID(), Cliente: "horatio", Perfil: "suporte", Versao: "v", Modelo: "a", Inicio: time.Now(),
			PrimeiroTokenMS: ptr(int64(i * 3)), TotalMS: int64(i * 10), Uso: custo.Uso{Entrada: ptr(10), Saida: ptr(5), CacheLeitura: ptr(1)},
			Resultado: registro.OK, CustoUSD: ptr(0.001), Tentativas: []registro.Tentativa{{Modelo: "a", Resultado: "ok"}}, Origem: "chat"}
		switch i % 4 {
		case 1:
			c.Modelo, c.CustoUSD = "b", nil
		case 2:
			c.Resultado, c.Modelo, c.PrimeiroTokenMS, c.Uso, c.CustoUSD = registro.Degradado, "", nil, custo.Uso{}, nil
		}
		cs = append(cs, c)
	}
	return cs
}

type medidas interface {
	registro.Gravador
	registro.AvaliacaoDAO
	consulta.UsoDAO
	Perdidos() int64
}

// Os dois repositórios precisam responder igual.
func TestMemoriaEPostgresConcordam(t *testing.T) {
	pg, mem := bancoteste.Novo(t), banco.NovaMemoria()
	cs := chamadas()
	var saidas []string
	for _, r := range []medidas{pg, mem} {
		for _, c := range cs {
			r.Gravar(c)
		}
		for i, c := range cs[:20] {
			err := r.Avaliar(t.Context(), "horatio", registro.Avaliacao{ChamadaID: c.ID, Util: i%3 != 0})
			if (c.Modelo == "") != errors.Is(err, registro.ErrChamada) {
				t.Fatal(i, err)
			}
		}
		if err := r.Avaliar(t.Context(), "outro", registro.Avaliacao{ChamadaID: cs[0].ID}); !errors.Is(err, registro.ErrChamada) {
			t.Fatal("outro cliente avaliou", err)
		}
		u, err := r.Uso(t.Context(), 7)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]registro.Uso{}
		for _, x := range u {
			if x.CustoUSD != nil {
				x.CustoUSD = ptr(float64(int(*x.CustoUSD*1e6+.5)) / 1e6)
			}
			m[x.Perfil+x.Modelo] = x
		}
		b, _ := json.Marshal(m)
		saidas = append(saidas, string(b))
		if r.Perdidos() != 0 {
			t.Fatal("perdeu medidas")
		}
	}
	if saidas[0] != saidas[1] {
		t.Fatalf("\npostgres %s\nmemória  %s", saidas[0], saidas[1])
	}
}

func TestClientesECotas(t *testing.T) {
	b := bancoteste.Novo(t)
	ctx := t.Context()
	_, h := acesso.NovaChave()
	c := acesso.Cliente{Nome: "horatio", Tipo: acesso.Produto, Perfis: []string{"suporte"}}
	if err := b.CriarCliente(ctx, c, h); err != nil {
		t.Fatal(err)
	}
	if v, err := b.ClientePorHash(ctx, h); err != nil || fmt.Sprint(v.Perfis) != "[suporte]" || v.Revogada {
		t.Fatal(v, err)
	}
	_, nova := acesso.NovaChave()
	if err := b.CriarCliente(ctx, c, nova); err != nil {
		t.Fatal(err)
	}
	if n, err := b.RevogarCliente(ctx, "horatio", true); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if v, _ := b.ClientePorHash(ctx, nova); v.Revogada {
		t.Fatal("a chave mais nova deveria continuar")
	}
	if n, err := b.RevogarCliente(ctx, "horatio", false); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if v, _ := b.ClientePorHash(ctx, h); !v.Revogada {
		t.Fatal("não revogou")
	}
	if _, err := b.ClientePorNome(ctx, "horatio"); !errors.Is(err, acesso.ErrAusente) {
		t.Fatal("chave revogada ainda serve para jobs", err)
	}
	k := acesso.ChaveCota{Cliente: "a", Perfil: "p", Mes: "2026-12"}
	for range 3 {
		if err := b.SomarConsumo(ctx, k, 5); err != nil {
			t.Fatal(err)
		}
	}
	if n, _ := b.LerConsumo(ctx, k); n != 15 {
		t.Fatal(n)
	}
}

func TestMigrarDeNovoELimpar(t *testing.T) {
	b := bancoteste.Novo(t)
	if err := banco.Migrar(t.Context(), b.DB); err != nil {
		t.Fatal(err)
	}
	velha, nova := chamadas()[0], chamadas()[0]
	velha.Inicio = time.Now().AddDate(-2, 0, 0)
	b.Gravar(velha)
	b.Gravar(nova)
	for _, c := range []registro.Chamada{velha, nova} {
		if err := b.Avaliar(t.Context(), "horatio", registro.Avaliacao{ChamadaID: c.ID, Util: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.Limpar(t.Context()); err != nil {
		t.Fatal(err)
	}
	var c, f int
	if err := b.DB.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM chamada), (SELECT count(*) FROM feedback)`).Scan(&c, &f); err != nil || c != 1 || f != 1 {
		t.Fatal(c, f, err)
	}
}

func TestFecharGravaOQueFalta(t *testing.T) {
	b := bancoteste.Novo(t)
	for _, c := range chamadas() {
		b.Gravar(c)
	}
	b.Esvaziar(t.Context())
	var n int
	if err := b.DB.QueryRow(t.Context(), `SELECT count(*) FROM chamada`).Scan(&n); err != nil || n != 40 {
		t.Fatal(n, err)
	}
}
