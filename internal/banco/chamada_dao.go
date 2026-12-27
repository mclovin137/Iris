package banco

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mclovin137/Iris/internal/registro"
)

// ChamadaDAO grava as medidas em lote, fora do caminho do pedido, e guarda a avaliação de cada uma.
type ChamadaDAO struct {
	db       *pgxpool.Pool
	fila     chan registro.Chamada
	esvaziar chan chan struct{}
	parar    chan struct{}
	fim      chan struct{}
	perdidos atomic.Int64
}

func novoChamadaDAO(db *pgxpool.Pool) *ChamadaDAO {
	d := &ChamadaDAO{db: db, fila: make(chan registro.Chamada, 4096), esvaziar: make(chan chan struct{}),
		parar: make(chan struct{}), fim: make(chan struct{})}
	go d.gravar()
	return d
}

// Gravar nunca bloqueia. Com a fila cheia, a medida se perde e o contador mostra.
func (d *ChamadaDAO) Gravar(c registro.Chamada) {
	select {
	case d.fila <- c:
	default:
		d.perdidos.Add(1)
	}
}

func (d *ChamadaDAO) Perdidos() int64 { return d.perdidos.Load() }

func (d *ChamadaDAO) gravar() {
	defer close(d.fim)
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	var lote []registro.Chamada
	descarregar := func() {
		if len(lote) > 0 {
			d.inserir(lote)
			lote = lote[:0]
		}
	}
	resto := func() {
		for {
			select {
			case c := <-d.fila:
				lote = append(lote, c)
			default:
				descarregar()
				return
			}
		}
	}
	for {
		select {
		case c := <-d.fila:
			if lote = append(lote, c); len(lote) >= 200 {
				descarregar()
			}
		case <-t.C:
			descarregar()
		case pronto := <-d.esvaziar:
			resto()
			close(pronto)
		case <-d.parar:
			resto()
			return
		}
	}
}

func (d *ChamadaDAO) inserir(cs []registro.Chamada) {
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
	if err := d.db.SendBatch(ctx, lote).Close(); err != nil {
		d.perdidos.Add(int64(len(cs)))
		slog.Error("medidas perdidas", "quantidade", len(cs), "erro", err)
	}
}

// Esvaziar espera o que já entrou na fila chegar ao banco.
func (d *ChamadaDAO) Esvaziar(ctx context.Context) {
	pronto := make(chan struct{})
	select {
	case d.esvaziar <- pronto:
		select {
		case <-pronto:
		case <-ctx.Done():
		}
	case <-d.fim:
	case <-ctx.Done():
	}
}

// fechar grava o que falta. Chame depois de parar de atender.
func (d *ChamadaDAO) fechar() { close(d.parar); <-d.fim }

// Avaliar guarda uma avaliação por chamada; mandar de novo troca a anterior.
func (d *ChamadaDAO) Avaliar(ctx context.Context, cliente string, a registro.Avaliacao) error {
	d.Esvaziar(ctx) // a avaliação pode chegar antes de o lote ser gravado
	r, err := d.db.Exec(ctx, `INSERT INTO feedback (chamada_id, util)
		SELECT id, $3 FROM chamada WHERE id = $1 AND cliente = $2 AND modelo <> ''
		ON CONFLICT (chamada_id) DO UPDATE SET util = excluded.util, criado_em = now()`, a.ChamadaID, cliente, a.Util)
	if err == nil && r.RowsAffected() == 0 {
		return registro.ErrChamada
	}
	return err
}

func (d *ChamadaDAO) Uso(ctx context.Context, dias int) ([]registro.Uso, error) {
	ls, err := d.db.Query(ctx, `SELECT c.perfil, c.modelo, count(*)::int,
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
