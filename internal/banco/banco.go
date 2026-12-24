// Package banco guarda clientes, medidas, avaliações e consumo no PostgreSQL ou, no uso local, em memória.
package banco

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/registro"
)

//go:embed migracoes/*.sql
var migracoes embed.FS

// Prazos de guarda.
const (
	DiasFeedback = 90
	DiasChamada  = 365
	DiasJob      = 30
)

// ErrChamada cobre chamada inexistente e chamada de outro cliente: a resposta não diz qual.
var ErrChamada = errors.New("chamada não encontrada")

// Repositorio é o que a API e a ponte precisam.
type Repositorio interface {
	acesso.Fonte
	acesso.Consumo
	registro.Gravador
	Avaliar(ctx context.Context, cliente string, a registro.Avaliacao) error
	Uso(ctx context.Context, dias int) ([]registro.Uso, error)
	CriarCliente(ctx context.Context, c acesso.Cliente, hash string) error
	RevogarCliente(ctx context.Context, nome string, soAntigas bool) (int, error)
	ListarClientes(ctx context.Context) ([]acesso.Cliente, error)
	ClientePorNome(ctx context.Context, nome string) (acesso.Cliente, error)
	Pronto(ctx context.Context) error
	Perdidos() int64
	Limpar(ctx context.Context) error
	Fechar()
}

// Postgres grava as chamadas em lote, fora do caminho do pedido.
type Postgres struct {
	DB       *pgxpool.Pool
	fila     chan registro.Chamada
	esvaziar chan chan struct{}
	parar    chan struct{}
	fim      chan struct{}
	uma      sync.Once
	perdidos atomic.Int64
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
	b := &Postgres{DB: db, fila: make(chan registro.Chamada, 4096), esvaziar: make(chan chan struct{}),
		parar: make(chan struct{}), fim: make(chan struct{})}
	go b.gravar()
	return b, nil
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

// Gravar nunca bloqueia. Com a fila cheia, a medida se perde e o contador mostra.
func (b *Postgres) Gravar(c registro.Chamada) {
	select {
	case b.fila <- c:
	default:
		b.perdidos.Add(1)
	}
}

func (b *Postgres) Perdidos() int64 { return b.perdidos.Load() }

func (b *Postgres) gravar() {
	defer close(b.fim)
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	var lote []registro.Chamada
	descarregar := func() {
		if len(lote) > 0 {
			b.inserir(lote)
			lote = lote[:0]
		}
	}
	resto := func() {
		for {
			select {
			case c := <-b.fila:
				lote = append(lote, c)
			default:
				descarregar()
				return
			}
		}
	}
	for {
		select {
		case c := <-b.fila:
			if lote = append(lote, c); len(lote) >= 200 {
				descarregar()
			}
		case <-t.C:
			descarregar()
		case pronto := <-b.esvaziar:
			resto()
			close(pronto)
		case <-b.parar:
			resto()
			return
		}
	}
}

func (b *Postgres) inserir(cs []registro.Chamada) {
	ctx, cancelar := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelar()
	lote := &pgx.Batch{}
	for _, c := range cs {
		t, _ := json.Marshal(c.Tentativas)
		lote.Queue(`INSERT INTO chamada (id, cliente, perfil, versao, modelo, tentativas, inicio, primeiro_token_ms, total_ms,
			tokens_entrada, tokens_saida, tokens_cache, tokens_estimados, resultado, custo_usd, custo_situacao, canario, origem)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18) ON CONFLICT DO NOTHING`,
			c.ID, c.Cliente, c.Perfil, c.Versao, c.Modelo, t, c.Inicio, c.PrimeiroTokenMS, c.TotalMS, c.Uso.Entrada, c.Uso.Saida,
			c.Uso.CacheLeitura, c.TokensEstimados, c.Resultado, c.CustoUSD, c.CustoSituacao, c.Canario, c.Origem)
	}
	if err := b.DB.SendBatch(ctx, lote).Close(); err != nil {
		b.perdidos.Add(int64(len(cs)))
		slog.Error("medidas perdidas", "quantidade", len(cs), "erro", err)
	}
}

// Esvaziar espera o que já entrou na fila chegar ao banco.
func (b *Postgres) Esvaziar(ctx context.Context) {
	pronto := make(chan struct{})
	select {
	case b.esvaziar <- pronto:
		select {
		case <-pronto:
		case <-ctx.Done():
		}
	case <-b.fim:
	case <-ctx.Done():
	}
}

// Fechar grava o que falta e encerra. Chame depois de parar de atender.
func (b *Postgres) Fechar() {
	b.uma.Do(func() { close(b.parar); <-b.fim; b.DB.Close() })
}

func (b *Postgres) Pronto(ctx context.Context) error { return b.DB.Ping(ctx) }

const colunasCliente = `nome, tipo, perfis, webhook, expira_em, revogada_em IS NOT NULL`

func lerCliente(l pgx.Row) (acesso.Cliente, error) {
	var c acesso.Cliente
	err := l.Scan(&c.Nome, &c.Tipo, &c.Perfis, &c.Webhook, &c.ExpiraEm, &c.Revogada)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, acesso.ErrAusente
	}
	return c, err
}

func (b *Postgres) ClientePorHash(ctx context.Context, hash string) (acesso.Cliente, error) {
	return lerCliente(b.DB.QueryRow(ctx, `SELECT `+colunasCliente+` FROM cliente WHERE chave_hash = $1`, hash))
}

// ClientePorNome devolve a chave de produto ativa mais nova.
func (b *Postgres) ClientePorNome(ctx context.Context, nome string) (acesso.Cliente, error) {
	return lerCliente(b.DB.QueryRow(ctx, `SELECT `+colunasCliente+` FROM cliente
		WHERE nome = $1 AND tipo = 'produto' AND revogada_em IS NULL AND (expira_em IS NULL OR expira_em > now())
		ORDER BY criada_em DESC LIMIT 1`, nome))
}

func (b *Postgres) CriarCliente(ctx context.Context, c acesso.Cliente, hash string) error {
	if c.Perfis == nil {
		c.Perfis = []string{}
	}
	_, err := b.DB.Exec(ctx, `INSERT INTO cliente (chave_hash, nome, tipo, perfis, webhook, expira_em) VALUES ($1,$2,$3,$4,$5,$6)`,
		hash, c.Nome, c.Tipo, c.Perfis, c.Webhook, c.ExpiraEm)
	return err
}

// RevogarCliente derruba as chaves ativas; com soAntigas, mantém a mais nova.
func (b *Postgres) RevogarCliente(ctx context.Context, nome string, soAntigas bool) (int, error) {
	r, err := b.DB.Exec(ctx, `UPDATE cliente SET revogada_em = now() WHERE nome = $1 AND revogada_em IS NULL
		AND NOT ($2 AND chave_hash = (SELECT chave_hash FROM cliente WHERE nome = $1 AND revogada_em IS NULL
			ORDER BY criada_em DESC LIMIT 1))`, nome, soAntigas)
	return int(r.RowsAffected()), err
}

func (b *Postgres) ListarClientes(ctx context.Context) ([]acesso.Cliente, error) {
	ls, err := b.DB.Query(ctx, `SELECT `+colunasCliente+` FROM cliente ORDER BY nome, criada_em`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(ls, func(l pgx.CollectableRow) (acesso.Cliente, error) { return lerCliente(l) })
}

func (b *Postgres) LerConsumo(ctx context.Context, k acesso.ChaveCota) (int64, error) {
	var n int64
	err := b.DB.QueryRow(ctx, `SELECT tokens FROM cota WHERE cliente = $1 AND perfil = $2 AND mes = $3`, k.Cliente, k.Perfil, k.Mes).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

func (b *Postgres) SomarConsumo(ctx context.Context, k acesso.ChaveCota, tokens int64) error {
	_, err := b.DB.Exec(ctx, `INSERT INTO cota (cliente, perfil, mes, tokens) VALUES ($1,$2,$3,$4)
		ON CONFLICT (cliente, perfil, mes) DO UPDATE SET tokens = cota.tokens + excluded.tokens`, k.Cliente, k.Perfil, k.Mes, tokens)
	return err
}

// Avaliar guarda uma avaliação por chamada; mandar de novo troca a anterior.
func (b *Postgres) Avaliar(ctx context.Context, cliente string, a registro.Avaliacao) error {
	b.Esvaziar(ctx) // a avaliação pode chegar antes de o lote ser gravado
	r, err := b.DB.Exec(ctx, `INSERT INTO feedback (chamada_id, util)
		SELECT id, $3 FROM chamada WHERE id = $1 AND cliente = $2 AND modelo <> ''
		ON CONFLICT (chamada_id) DO UPDATE SET util = excluded.util, criado_em = now()`, a.ChamadaID, cliente, a.Util)
	if err == nil && r.RowsAffected() == 0 {
		return ErrChamada
	}
	return err
}

func (b *Postgres) Uso(ctx context.Context, dias int) ([]registro.Uso, error) {
	ls, err := b.DB.Query(ctx, `SELECT c.perfil, c.modelo, count(*)::int,
		count(*) FILTER (WHERE resultado IN ('ok', 'cache'))::int, count(*) FILTER (WHERE resultado = 'degradado')::int,
		count(*) FILTER (WHERE resultado = 'cancelado')::int,
		percentile_cont(0.5) WITHIN GROUP (ORDER BY total_ms) FILTER (WHERE resultado = 'ok'),
		percentile_cont(0.95) WITHIN GROUP (ORDER BY total_ms) FILTER (WHERE resultado = 'ok'),
		percentile_cont(0.95) WITHIN GROUP (ORDER BY primeiro_token_ms),
		coalesce(sum(tokens_entrada::bigint + coalesce(tokens_cache, 0)), 0)::bigint, coalesce(sum(tokens_saida), 0)::bigint,
		sum(custo_usd)::float8, count(*) FILTER (WHERE modelo <> '' AND custo_usd IS NULL)::int,
		count(*) FILTER (WHERE f.util)::int, count(f.chamada_id)::int
		FROM chamada c LEFT JOIN feedback f ON f.chamada_id = c.id
		WHERE inicio >= now() - make_interval(days => $1) GROUP BY 1, 2 ORDER BY 1, 3 DESC, 2`, dias)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(ls, func(l pgx.CollectableRow) (u registro.Uso, err error) {
		err = l.Scan(&u.Perfil, &u.Modelo, &u.Pedidos, &u.Sucessos, &u.Degradados, &u.Cancelados, &u.P50MS, &u.P95MS,
			&u.PrimeiroP95MS, &u.TokensEntrada, &u.TokensSaida, &u.CustoUSD, &u.SemCusto, &u.Uteis, &u.Avaliacoes)
		u.Aprovacao = registro.Aprovar(u.Uteis, u.Avaliacoes)
		return u, err
	})
}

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
