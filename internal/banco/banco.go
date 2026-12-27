// Package banco guarda clientes, medidas, avaliações e consumo no PostgreSQL ou, no uso local, em memória.
package banco

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migracoes/*.sql
var migracoes embed.FS

// Prazos de guarda.
const (
	DiasFeedback = 90
	DiasChamada  = 365
	DiasJob      = 30
)

// Postgres reúne os DAOs de um banco. Só este pacote fala SQL (scripts/ci/architecture-review.sh).
type Postgres struct {
	DB *pgxpool.Pool
	*ClienteDAO
	*CotaDAO
	*ChamadaDAO
	Jobs *JobDAO
	uma  sync.Once
}

// AbrirPostgres conecta, migra e inicia o gravador.
func AbrirPostgres(ctx context.Context, url string) (*Postgres, error) {
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, errors.New("IRIS_BANCO_URL inválida") // o erro original repete a senha
	}
	if err := Migrar(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return &Postgres{DB: db, ClienteDAO: &ClienteDAO{db}, CotaDAO: &CotaDAO{db}, ChamadaDAO: novoChamadaDAO(db), Jobs: &JobDAO{db}}, nil
}

// Migrar aplica o que falta, uma instância por vez.
func Migrar(ctx context.Context, db *pgxpool.Pool) error {
	nomes, err := fs.Glob(migracoes, "migracoes/*.sql")
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7311)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS migracao (nome text PRIMARY KEY, em timestamptz NOT NULL DEFAULT now())`); err != nil {
			return err
		}
		for _, n := range nomes {
			m, err := tx.Exec(ctx, `INSERT INTO migracao (nome) VALUES ($1) ON CONFLICT DO NOTHING`, n)
			if err != nil {
				return err
			}
			if m.RowsAffected() == 0 {
				continue
			}
			sql, err := migracoes.ReadFile(n)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("%s: %w", n, err)
			}
		}
		return nil
	})
}

// Fechar grava o que falta e encerra. Chame depois de parar de atender.
func (b *Postgres) Fechar() {
	b.uma.Do(func() { b.fechar(); b.DB.Close() })
}

func (b *Postgres) Pronto(ctx context.Context) error { return b.DB.Ping(ctx) }

// Limpar aplica os prazos de guarda.
func (b *Postgres) Limpar(ctx context.Context) error {
	for _, x := range []struct {
		sql  string
		dias int
	}{
		{`DELETE FROM feedback WHERE criado_em < now() - make_interval(days => $1)`, DiasFeedback},
		{`DELETE FROM chamada WHERE inicio < now() - make_interval(days => $1)`, DiasChamada},
		{`DELETE FROM job WHERE terminado_em < now() - make_interval(days => $1)`, DiasJob},
	} {
		if _, err := b.DB.Exec(ctx, x.sql, x.dias); err != nil {
			return err
		}
	}
	return nil
}
