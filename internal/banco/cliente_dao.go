package banco

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mclovin137/Iris/internal/acesso"
)

// ClienteDAO guarda as chaves de acesso, só pelo hash.
type ClienteDAO struct{ db *pgxpool.Pool }

const colunasCliente = `nome, tipo, perfis, webhook, expira_em, revogada_em IS NOT NULL`

func lerCliente(l pgx.Row) (acesso.Cliente, error) {
	var c acesso.Cliente
	err := l.Scan(&c.Nome, &c.Tipo, &c.Perfis, &c.Webhook, &c.ExpiraEm, &c.Revogada)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, acesso.ErrAusente
	}
	return c, err
}

func (d *ClienteDAO) ClientePorHash(ctx context.Context, hash string) (acesso.Cliente, error) {
	return lerCliente(d.db.QueryRow(ctx, `SELECT `+colunasCliente+` FROM cliente WHERE chave_hash = $1`, hash))
}

// ClientePorNome devolve a chave de produto ativa mais nova.
func (d *ClienteDAO) ClientePorNome(ctx context.Context, nome string) (acesso.Cliente, error) {
	return lerCliente(d.db.QueryRow(ctx, `SELECT `+colunasCliente+` FROM cliente
		WHERE nome = $1 AND tipo = 'produto' AND revogada_em IS NULL AND (expira_em IS NULL OR expira_em > now())
		ORDER BY criada_em DESC LIMIT 1`, nome))
}

func (d *ClienteDAO) CriarCliente(ctx context.Context, c acesso.Cliente, hash string) error {
	if c.Perfis == nil {
		c.Perfis = []string{}
	}
	_, err := d.db.Exec(ctx, `INSERT INTO cliente (chave_hash, nome, tipo, perfis, webhook, expira_em) VALUES ($1,$2,$3,$4,$5,$6)`,
		hash, c.Nome, c.Tipo, c.Perfis, c.Webhook, c.ExpiraEm)
	return err
}

// RevogarCliente derruba as chaves ativas; com soAntigas, mantém a mais nova.
func (d *ClienteDAO) RevogarCliente(ctx context.Context, nome string, soAntigas bool) (int, error) {
	r, err := d.db.Exec(ctx, `UPDATE cliente SET revogada_em = now() WHERE nome = $1 AND revogada_em IS NULL
		AND NOT ($2 AND chave_hash = (SELECT chave_hash FROM cliente WHERE nome = $1 AND revogada_em IS NULL
			ORDER BY criada_em DESC LIMIT 1))`, nome, soAntigas)
	return int(r.RowsAffected()), err
}

func (d *ClienteDAO) ListarClientes(ctx context.Context) ([]acesso.Cliente, error) {
	ls, err := d.db.Query(ctx, `SELECT `+colunasCliente+` FROM cliente ORDER BY nome, criada_em`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(ls, func(l pgx.CollectableRow) (acesso.Cliente, error) { return lerCliente(l) })
}
