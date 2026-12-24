// Package bancoteste cria um banco vazio por teste.
package bancoteste

import (
	"context"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mclovin137/Iris/internal/banco"
	"github.com/mclovin137/Iris/internal/registro"
)

// Novo usa IRIS_TESTE_BANCO. Sem ela o teste é pulado, menos com IRIS_EXIGIR_BANCO=1, que a CI define.
func Novo(t *testing.T) *banco.Postgres {
	t.Helper()
	base := os.Getenv("IRIS_TESTE_BANCO")
	if base == "" {
		if os.Getenv("IRIS_EXIGIR_BANCO") == "1" {
			t.Fatal("IRIS_TESTE_BANCO é obrigatória aqui")
		}
		t.Skip("defina IRIS_TESTE_BANCO para rodar os testes com PostgreSQL")
	}
	ctx := context.Background()
	adm, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	nome := "iris_" + registro.NovoID()
	if _, err := adm.Exec(ctx, "CREATE DATABASE "+nome); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + nome
	b, err := banco.AbrirPostgres(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		b.Fechar()
		if _, err := adm.Exec(ctx, "DROP DATABASE "+nome+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
		_ = adm.Close(ctx)
	})
	return b
}
