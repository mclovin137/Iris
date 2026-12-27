package banco

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mclovin137/Iris/internal/acesso"
)

// CotaDAO soma os tokens do mês por cliente e perfil.
type CotaDAO struct{ db *pgxpool.Pool }

func (d *CotaDAO) LerConsumo(ctx context.Context, k acesso.ChaveCota) (int64, error) {
	var n int64
	err := d.db.QueryRow(ctx, `SELECT tokens FROM cota WHERE cliente = $1 AND perfil = $2 AND mes = $3`, k.Cliente, k.Perfil, k.Mes).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

func (d *CotaDAO) SomarConsumo(ctx context.Context, k acesso.ChaveCota, tokens int64) error {
	_, err := d.db.Exec(ctx, `INSERT INTO cota (cliente, perfil, mes, tokens) VALUES ($1,$2,$3,$4)
		ON CONFLICT (cliente, perfil, mes) DO UPDATE SET tokens = cota.tokens + excluded.tokens`, k.Cliente, k.Perfil, k.Mes, tokens)
	return err
}
