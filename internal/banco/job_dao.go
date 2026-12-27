package banco

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mclovin137/Iris/internal/job"
)

// JobDAO tem as transições da fila. Toda gravação de trabalhador confere a posse.
type JobDAO struct{ db *pgxpool.Pool }

// Criando abre a transação de criação. Um cliente cria um job por vez, para o teto valer com pedidos
// simultâneos.
func (d *JobDAO) Criando(ctx context.Context, cliente string, fn func(job.CriacaoDAO) error) error {
	err := pgx.BeginFunc(ctx, d.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7312, hashtext($1))`, cliente); err != nil {
			return err
		}
		return fn(criacaoDAO{tx})
	})
	if pg := (*pgconn.PgError)(nil); errors.As(err, &pg) && strings.HasPrefix(pg.Code, "22") {
		return job.ErrEntrada
	}
	return err
}

type criacaoDAO struct{ tx pgx.Tx }

func (d criacaoDAO) PorIdempotencia(ctx context.Context, cliente, chave string) (id string, hash *string, err error) {
	err = d.tx.QueryRow(ctx, `SELECT id, entrada_hash FROM job WHERE cliente = $1 AND idempotencia = $2`, cliente, chave).Scan(&id, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, job.ErrAusente
	}
	return id, hash, err
}

func (d criacaoDAO) Ocupacao(ctx context.Context, cliente string) (o job.Ocupacao, err error) {
	err = d.tx.QueryRow(ctx, `SELECT count(*), coalesce(sum(tamanho), 0) FROM job
		WHERE cliente = $1 AND situacao IN ('fila', 'executando')`, cliente).Scan(&o.Jobs, &o.Bytes)
	return o, err
}

func (d criacaoDAO) Inserir(ctx context.Context, id string, n job.Novo) error {
	var chave *string
	if n.Idempotencia != "" {
		chave = &n.Idempotencia
	}
	_, err := d.tx.Exec(ctx, `INSERT INTO job (id, cliente, perfil, max_tentativas, entrada, esquema, idempotencia, entrada_hash, webhook, tamanho)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		id, n.Cliente, n.Perfil, n.MaxTentativas, n.Entrada, nulo(n.Esquema), chave, n.Hash(), n.Webhook(), n.Tamanho())
	return err
}

func nulo(b json.RawMessage) any {
	if len(b) == 0 {
		return nil
	}
	return b
}

// Assumir pega o próximo job livre ou com posse vencida, pulando os perfis cheios.
func (d *JobDAO) Assumir(ctx context.Context, posse time.Duration, cheios []string) (*job.Job, error) {
	if cheios == nil {
		cheios = []string{}
	}
	j := &job.Job{}
	err := d.db.QueryRow(ctx, `UPDATE job SET situacao = 'executando', posse = posse + 1, tentativas = tentativas + 1,
			vence_em = now() + $1::interval
		WHERE id = (SELECT id FROM job
			WHERE ((situacao = 'fila' AND disponivel_em <= now())
				OR (situacao = 'executando' AND vence_em < now() AND tentativas < max_tentativas))
				AND NOT perfil = ANY($2)
			ORDER BY disponivel_em, id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, cliente, perfil, posse, tentativas, max_tentativas, entrada, esquema`, posse, cheios).
		Scan(&j.ID, &j.Cliente, &j.Perfil, &j.Posse, &j.Tentativas, &j.Max, &j.Entrada, &j.Esquema)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return j, nil
}

func (d *JobDAO) comPosse(ctx context.Context, j *job.Job, sql string, args ...any) error {
	r, err := d.db.Exec(ctx, `UPDATE job SET `+sql+` WHERE id = $1 AND posse = $2 AND situacao = 'executando'`,
		append([]any{j.ID, j.Posse}, args...)...)
	if err == nil && r.RowsAffected() == 0 {
		return job.ErrPerdeuPosse
	}
	return err
}

// Renovar estende a posse de quem ainda está trabalhando.
func (d *JobDAO) Renovar(ctx context.Context, j *job.Job, posse time.Duration) error {
	return d.comPosse(ctx, j, `vence_em = now() + $3::interval`, posse)
}

// Adiar devolve o job para nova tentativa.
func (d *JobDAO) Adiar(ctx context.Context, j *job.Job, em time.Duration, motivo string) error {
	return d.comPosse(ctx, j, `situacao = 'fila', vence_em = NULL, disponivel_em = now() + $3::interval, motivo = $4`, em, motivo)
}

// Devolver libera sem gastar tentativa: a Íris está desligando ou a cota do minuto acabou.
func (d *JobDAO) Devolver(ctx context.Context, j *job.Job, em time.Duration) error {
	return d.comPosse(ctx, j, `situacao = 'fila', vence_em = NULL, disponivel_em = now() + $3::interval,
		tentativas = greatest(tentativas - 1, 0)`, em)
}

const apagar = `entrada = NULL, esquema = NULL, entrada_hash = NULL, vence_em = NULL, terminado_em = now()`

// Concluir apaga o texto na mesma gravação que encerra o job.
func (d *JobDAO) Concluir(ctx context.Context, j *job.Job, chamada, modelo string, degradado bool, webhook string) error {
	return d.comPosse(ctx, j, `situacao = 'concluido', motivo = '', chamada_id = $3, modelo = $4, degradado = $5, webhook = $6, `+apagar,
		chamada, modelo, degradado, webhook)
}

func (d *JobDAO) Falhar(ctx context.Context, j *job.Job, motivo, webhook string) error {
	return d.comPosse(ctx, j, `situacao = 'falhou', motivo = $3, webhook = $4, `+apagar, motivo, webhook)
}

// EncerrarVencidos fecha o job cujo trabalhador morreu na última tentativa.
func (d *JobDAO) EncerrarVencidos(ctx context.Context) (int64, error) {
	r, err := d.db.Exec(ctx, `UPDATE job SET situacao = 'falhou', motivo = 'posse_vencida', posse = posse + 1,
		webhook = CASE webhook WHEN 'pendente' THEN 'falhou' ELSE webhook END, `+apagar+`
		WHERE situacao = 'executando' AND vence_em < now() AND tentativas >= max_tentativas`)
	return r.RowsAffected(), err
}

// Ver só mostra o job ao próprio cliente.
func (d *JobDAO) Ver(ctx context.Context, cliente, id string) (job.Situacao, error) {
	var s job.Situacao
	err := d.db.QueryRow(ctx, `SELECT id, perfil, situacao, tentativas, modelo, coalesce(chamada_id, ''), degradado, motivo, webhook,
		criado_em, terminado_em, posse FROM job WHERE id = $1 AND cliente = $2`, id, cliente).
		Scan(&s.ID, &s.Perfil, &s.Situacao, &s.Tentativas, &s.Modelo, &s.ChamadaID, &s.Degradado, &s.Motivo, &s.Webhook, &s.CriadoEm, &s.TerminadoEm, &s.Posse)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, job.ErrAusente
	}
	return s, err
}

// Contagem por situação dos jobs ativos, para o painel.
func (d *JobDAO) Contagem(ctx context.Context) (map[string]int, error) {
	r := map[string]int{job.NaFila: 0, job.Executando: 0}
	ls, err := d.db.Query(ctx, `SELECT situacao, count(*) FROM job WHERE situacao IN ('fila', 'executando') GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	var s string
	var n int
	_, err = pgx.ForEachRow(ls, []any{&s, &n}, func() error { r[s] = n; return nil })
	return r, err
}
