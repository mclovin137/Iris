// Package job é a fila no banco para pedidos demorados. O texto só existe na linha enquanto o job está
// ativo; o resultado vai pelo webhook e fica em memória por pouco tempo.
package job

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mclovin137/Iris/internal/registro"
)

// Situações de um job.
const (
	NaFila     = "fila"
	Executando = "executando"
	Concluido  = "concluido"
	Falhou     = "falhou"
)

var (
	ErrAusente = errors.New("job não encontrado")
	// ErrConflito: mesma chave de idempotência com outro pedido.
	ErrConflito = errors.New("chave de idempotência já usada com outro pedido")
	// ErrLotado: o cliente já tem jobs demais esperando. O texto fica no banco até terminar.
	ErrLotado = errors.New("há jobs demais na fila deste cliente")
	// ErrEntrada: JSON válido que o banco não representa (caractere nulo, meio par substituto, número enorme).
	ErrEntrada = errors.New("o pedido tem um caractere ou número que não pode ser guardado")
	// ErrPerdeuPosse: outro trabalhador assumiu; este não pode gravar.
	ErrPerdeuPosse = errors.New("a posse do job mudou")
)

// Job é uma linha assumida por um trabalhador.
type Job struct {
	ID, Cliente, Perfil string
	Posse               int64
	Tentativas, Max     int
	Entrada, Esquema    json.RawMessage
}

// Situacao é o que o dono do job pode ver.
type Situacao struct {
	ID          string     `json:"id"`
	Perfil      string     `json:"perfil"`
	Situacao    string     `json:"situacao"`
	Tentativas  int        `json:"tentativas"`
	Modelo      string     `json:"modelo,omitempty"`
	ChamadaID   string     `json:"chamada_id,omitempty"`
	Degradado   bool       `json:"degradado"`
	Motivo      string     `json:"motivo,omitempty"`
	Webhook     string     `json:"webhook"`
	CriadoEm    time.Time  `json:"criado_em"`
	TerminadoEm *time.Time `json:"terminado_em,omitempty"`
	Resultado   *string    `json:"resultado"`
	// ResultadoExpirado avisa que o texto já saiu da memória.
	ResultadoExpirado bool `json:"resultado_expirado,omitempty"`
	posse             int64
}

// Novo descreve um job a criar.
type Novo struct {
	Cliente, Perfil, Idempotencia string
	Entrada, Esquema              json.RawMessage
	MaxTentativas                 int
	TemWebhook                    bool
}

// Fila tem as transições. Toda gravação de trabalhador confere a posse.
type Fila struct{ DB *pgxpool.Pool }

// Teto por cliente, só de jobs ativos.
const (
	MaxAtivos      = 200
	MaxBytesAtivos = 20 << 20
)

// Criar é idempotente por cliente e chave; repetido devolve o mesmo ID.
func (f *Fila) Criar(ctx context.Context, n Novo) (id string, repetido bool, err error) {
	soma := sha256.New()
	for _, b := range [][]byte{[]byte(n.Perfil), n.Entrada, n.Esquema} {
		soma.Write(b)
		soma.Write([]byte{0})
	}
	hash := hex.EncodeToString(soma.Sum(nil))
	var chave *string
	if n.Idempotencia != "" {
		chave = &n.Idempotencia
	}
	webhook := "sem_webhook"
	if n.TemWebhook {
		webhook = "pendente"
	}
	id = registro.NovoID()
	var criou bool
	err = pgx.BeginFunc(ctx, f.DB, func(tx pgx.Tx) error {
		// Uma criação por vez por cliente, para o teto valer com pedidos simultâneos.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7312, hashtext($1))`, n.Cliente); err != nil {
			return err
		}
		if chave != nil {
			var existe bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM job WHERE cliente = $1 AND idempotencia = $2)`, n.Cliente, *chave).Scan(&existe); err != nil || existe {
				return err
			}
		}
		var ativos, bytes int64
		if err := tx.QueryRow(ctx, `SELECT count(*), coalesce(sum(tamanho), 0) FROM job
			WHERE cliente = $1 AND situacao IN ('fila', 'executando')`, n.Cliente).Scan(&ativos, &bytes); err != nil {
			return err
		}
		tamanho := int64(len(n.Entrada) + len(n.Esquema))
		if ativos >= MaxAtivos || bytes+tamanho > MaxBytesAtivos {
			return ErrLotado
		}
		criou = true
		_, err := tx.Exec(ctx, `INSERT INTO job (id, cliente, perfil, max_tentativas, entrada, esquema, idempotencia, entrada_hash, webhook, tamanho)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			id, n.Cliente, n.Perfil, n.MaxTentativas, n.Entrada, nulo(n.Esquema), chave, hash, webhook, tamanho)
		return err
	})
	if pg := (*pgconn.PgError)(nil); errors.As(err, &pg) && strings.HasPrefix(pg.Code, "22") {
		return "", false, ErrEntrada
	}
	if err != nil || criou {
		return id, false, err
	}
	var antigo *string
	if err := f.DB.QueryRow(ctx, `SELECT id, entrada_hash FROM job WHERE cliente = $1 AND idempotencia = $2`,
		n.Cliente, n.Idempotencia).Scan(&id, &antigo); err != nil {
		return "", false, err
	}
	// Depois do fim o hash já foi apagado e não há o que comparar.
	if antigo != nil && *antigo != hash {
		return "", false, ErrConflito
	}
	return id, true, nil
}

func nulo(b json.RawMessage) any {
	if len(b) == 0 {
		return nil
	}
	return b
}

// Assumir pega o próximo job livre ou com posse vencida, pulando os perfis cheios.
func (f *Fila) Assumir(ctx context.Context, posse time.Duration, cheios []string) (*Job, error) {
	if cheios == nil {
		cheios = []string{}
	}
	j := &Job{}
	err := f.DB.QueryRow(ctx, `UPDATE job SET situacao = 'executando', posse = posse + 1, tentativas = tentativas + 1,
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

func (f *Fila) comPosse(ctx context.Context, j *Job, sql string, args ...any) error {
	r, err := f.DB.Exec(ctx, `UPDATE job SET `+sql+` WHERE id = $1 AND posse = $2 AND situacao = 'executando'`,
		append([]any{j.ID, j.Posse}, args...)...)
	if err == nil && r.RowsAffected() == 0 {
		return ErrPerdeuPosse
	}
	return err
}

// Renovar estende a posse de quem ainda está trabalhando.
func (f *Fila) Renovar(ctx context.Context, j *Job, posse time.Duration) error {
	return f.comPosse(ctx, j, `vence_em = now() + $3::interval`, posse)
}

// Adiar devolve o job para nova tentativa.
func (f *Fila) Adiar(ctx context.Context, j *Job, em time.Duration, motivo string) error {
	return f.comPosse(ctx, j, `situacao = 'fila', vence_em = NULL, disponivel_em = now() + $3::interval, motivo = $4`, em, motivo)
}

// Devolver libera sem gastar tentativa: a Íris está desligando ou a cota do minuto acabou.
func (f *Fila) Devolver(ctx context.Context, j *Job, em time.Duration) error {
	return f.comPosse(ctx, j, `situacao = 'fila', vence_em = NULL, disponivel_em = now() + $3::interval,
		tentativas = greatest(tentativas - 1, 0)`, em)
}

const apagar = `entrada = NULL, esquema = NULL, entrada_hash = NULL, vence_em = NULL, terminado_em = now()`

// Concluir apaga o texto na mesma gravação que encerra o job.
func (f *Fila) Concluir(ctx context.Context, j *Job, chamada, modelo string, degradado bool, webhook string) error {
	return f.comPosse(ctx, j, `situacao = 'concluido', motivo = '', chamada_id = $3, modelo = $4, degradado = $5, webhook = $6, `+apagar,
		chamada, modelo, degradado, webhook)
}

func (f *Fila) Falhar(ctx context.Context, j *Job, motivo, webhook string) error {
	return f.comPosse(ctx, j, `situacao = 'falhou', motivo = $3, webhook = $4, `+apagar, motivo, webhook)
}

// EncerrarVencidos fecha o job cujo trabalhador morreu na última tentativa.
func (f *Fila) EncerrarVencidos(ctx context.Context) (int64, error) {
	r, err := f.DB.Exec(ctx, `UPDATE job SET situacao = 'falhou', motivo = 'posse_vencida', posse = posse + 1,
		webhook = CASE webhook WHEN 'pendente' THEN 'falhou' ELSE webhook END, `+apagar+`
		WHERE situacao = 'executando' AND vence_em < now() AND tentativas >= max_tentativas`)
	return r.RowsAffected(), err
}

// Ver só mostra o job ao próprio cliente.
func (f *Fila) Ver(ctx context.Context, cliente, id string) (Situacao, error) {
	var s Situacao
	err := f.DB.QueryRow(ctx, `SELECT id, perfil, situacao, tentativas, modelo, coalesce(chamada_id, ''), degradado, motivo, webhook,
		criado_em, terminado_em, posse FROM job WHERE id = $1 AND cliente = $2`, id, cliente).
		Scan(&s.ID, &s.Perfil, &s.Situacao, &s.Tentativas, &s.Modelo, &s.ChamadaID, &s.Degradado, &s.Motivo, &s.Webhook, &s.CriadoEm, &s.TerminadoEm, &s.posse)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, ErrAusente
	}
	return s, err
}

// Contagem por situação dos jobs ativos, para o painel.
func (f *Fila) Contagem(ctx context.Context) (map[string]int, error) {
	r := map[string]int{NaFila: 0, Executando: 0}
	ls, err := f.DB.Query(ctx, `SELECT situacao, count(*) FROM job WHERE situacao IN ('fila', 'executando') GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	var s string
	var n int
	_, err = pgx.ForEachRow(ls, []any{&s, &n}, func() error { r[s] = n; return nil })
	return r, err
}
