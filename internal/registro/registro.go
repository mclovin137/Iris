// Package registro descreve o que a Íris guarda de cada pedido: medidas, nunca texto.
package registro

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"regexp"
	"time"

	"github.com/mclovin137/Iris/internal/custo"
)

// Resultados de uma chamada.
const (
	OK           = "ok"
	Degradado    = "degradado"
	Falhou       = "erro"
	Cancelado    = "cancelado"
	Interrompido = "interrompido"
	DoCache      = "cache"
)

type Tentativa struct {
	Modelo    string `json:"modelo"`
	Resultado string `json:"resultado"`
	DuracaoMS int64  `json:"duracao_ms"`
	// Tokens gastos por uma tentativa que não serviu; entram na cota, não no custo.
	Tokens int `json:"tokens,omitempty"`
}

type Chamada struct {
	ID              string
	Cliente         string
	Perfil          string
	Versao          string
	Modelo          string
	Tentativas      []Tentativa
	Inicio          time.Time
	PrimeiroTokenMS *int64
	TotalMS         int64
	Uso             custo.Uso
	// TokensEstimados vale quando o provedor não informou o uso.
	TokensEstimados bool
	Resultado       string
	CustoUSD        *float64
	CustoSituacao   string
	Canario         bool
	Origem          string // chat ou job
}

// Gravador recebe as chamadas sem segurar o pedido.
type Gravador interface{ Gravar(Chamada) }

// Avaliacao é útil ou não útil, sem texto livre.
type Avaliacao struct {
	ChamadaID string
	Util      bool
}

// Uso resume um perfil e um modelo em um período.
type Uso struct {
	Perfil        string   `json:"perfil"`
	Modelo        string   `json:"modelo"`
	Pedidos       int      `json:"pedidos"`
	Sucessos      int      `json:"sucessos"`
	Degradados    int      `json:"degradados"`
	Cancelados    int      `json:"cancelados"`
	P50MS         *float64 `json:"p50_ms"`
	P95MS         *float64 `json:"p95_ms"`
	PrimeiroP95MS *float64 `json:"primeiro_token_p95_ms"`
	TokensEntrada int64    `json:"tokens_entrada"`
	TokensSaida   int64    `json:"tokens_saida"`
	CustoUSD      *float64 `json:"custo_usd"`
	SemCusto      int      `json:"pedidos_sem_custo"`
	Uteis         int      `json:"uteis"`
	Avaliacoes    int      `json:"avaliacoes"`
	Aprovacao     *Faixa   `json:"aprovacao"`
}

var reID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// IDValido evita consultar o banco com qualquer texto.
func IDValido(s string) bool { return reID.MatchString(s) }

// NovoID é ordenável por tempo (formato do UUIDv7, sem hífens).
func NovoID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	var ms [8]byte
	binary.BigEndian.PutUint64(ms[:], uint64(time.Now().UnixMilli()))
	copy(b[:6], ms[2:])
	b[6] = b[6]&0x0f | 0x70
	b[8] = b[8]&0x3f | 0x80
	return hex.EncodeToString(b[:])
}
