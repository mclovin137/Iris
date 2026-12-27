// Package job é a fila no banco para pedidos demorados. O texto só existe na linha enquanto o job está
// ativo; o resultado vai pelo webhook e fica em memória por pouco tempo.
//
// Rotina: Trabalhadores. Casos de uso: *Actor. Regra: dominio.go e esquema.go. Dados: as interfaces de
// dao.go, atendidas por banco.JobDAO. Integração: Entregador.
package job

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

// Situações de um job.
const (
	NaFila     = "fila"
	Executando = "executando"
	Concluido  = "concluido"
	Falhou     = "falhou"
)

// Situações da entrega.
const (
	SemWebhook      = "sem_webhook"
	WebhookPendente = "pendente"
	WebhookEntregue = "entregue"
	WebhookFalhou   = "falhou"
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
	ID, Perfil, Situacao string
	Tentativas           int
	Modelo, ChamadaID    string
	Degradado            bool
	Motivo, Webhook      string
	CriadoEm             time.Time
	TerminadoEm          *time.Time
	// Posse liga a linha ao texto que o trabalhador dono dela deixou em memória.
	Posse     int64
	Resultado *string
	// ResultadoExpirado avisa que o texto já saiu da memória.
	ResultadoExpirado bool
}

// Novo descreve um job a criar.
type Novo struct {
	Cliente, Perfil, Idempotencia string
	Entrada, Esquema              json.RawMessage
	MaxTentativas                 int
	TemWebhook                    bool
}

// Teto por cliente, só de jobs ativos.
const (
	MaxAtivos      = 200
	MaxBytesAtivos = 20 << 20
)

// Ocupacao soma os jobs ativos de um cliente.
type Ocupacao struct{ Jobs, Bytes int64 }

func (o Ocupacao) cabe(tamanho int64) bool {
	return o.Jobs < MaxAtivos && o.Bytes+tamanho <= MaxBytesAtivos
}

// Tamanho é o que o texto ocupa no banco até o job terminar.
func (n Novo) Tamanho() int64 { return int64(len(n.Entrada) + len(n.Esquema)) }

// Hash compara dois pedidos com a mesma chave de idempotência sem guardar o texto.
func (n Novo) Hash() string {
	soma := sha256.New()
	for _, b := range [][]byte{[]byte(n.Perfil), n.Entrada, n.Esquema} {
		soma.Write(b)
		soma.Write([]byte{0})
	}
	return hex.EncodeToString(soma.Sum(nil))
}

// Webhook inicial de um job.
func (n Novo) Webhook() string {
	if n.TemWebhook {
		return WebhookPendente
	}
	return SemWebhook
}
