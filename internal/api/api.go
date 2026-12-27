// Package api traduz HTTP para o serviço da Íris.
package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/consulta"
	"github.com/mclovin137/Iris/internal/job"
	"github.com/mclovin137/Iris/internal/proxy"
	"github.com/mclovin137/Iris/internal/registro"
	"github.com/mclovin137/Iris/internal/telemetria"
)

// Limites do corpo. O de job é menor porque fica no banco enquanto espera.
const (
	maxCorpo    = 4 << 20
	maxCorpoJob = job.MaxEntrada
	maxPequeno  = 4 << 10
)

// Prontidao diz se dá para atender agora.
type Prontidao interface {
	Pronto(ctx context.Context) error
}

// Servidor reúne o que as rotas usam. CriarJob e VerJob são nil sem banco.
type Servidor struct {
	Servico   *proxy.Servico
	Porteiro  *acesso.Porteiro
	Banco     Prontidao
	Avaliar   *registro.AvaliarRespostaActor
	CriarJob  *job.CriarJobActor
	VerJob    *job.VerJobActor
	Consultas *consulta.Consultas
	Metricas  *telemetria.Metricas
	MCP       http.Handler
	Painel    http.Handler
	// OrigemPainel libera a leitura do painel hospedado em outro endereço.
	OrigemPainel string

	memoria memoria
}

// Rotas monta o roteador. O que é da Íris fica em /api/v1; /v1/chat/completions e /v1/models são o
// contrato da OpenAI. Só /saude, /pronto e os arquivos do painel dispensam chave.
func (s *Servidor) Rotas() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /saude", func(w http.ResponseWriter, _ *http.Request) { responder(w, 200, SituacaoDTO{Status: "ok"}) })
	m.HandleFunc("GET /pronto", s.pronto)
	m.Handle("POST /v1/chat/completions", s.exigir(acesso.Produto, s.conversa))
	m.Handle("GET /v1/models", s.exigir(acesso.Produto, s.modelos))
	m.Handle("POST /api/v1/feedback", s.exigir(acesso.Produto, s.avaliar))
	m.Handle("POST /api/v1/jobs", s.exigir(acesso.Produto, s.criarJob))
	m.Handle("GET /api/v1/jobs/{id}", s.exigir(acesso.Produto, s.verJob))
	m.Handle("GET /api/v1/operacao/uso", s.painel(s.uso))
	m.Handle("GET /api/v1/operacao/saude", s.painel(s.saude))
	m.Handle("GET /api/v1/operacao/perfis", s.painel(s.perfis))
	m.Handle("OPTIONS /api/v1/operacao/", s.painel(nil))
	s.apelidos(m)
	m.Handle("GET /metricas", s.exigir(acesso.Operacao, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		s.Metricas.Escrever(w)
	}))
	if s.MCP != nil {
		m.Handle("/mcp", s.exigir(acesso.Leitura, s.MCP.ServeHTTP))
	}
	if s.Painel != nil {
		m.Handle("GET /painel/", http.StripPrefix("/painel/", s.Painel))
	}
	return cabecalhos(m)
}

func cabecalhos(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := w.Header()
		c.Set("X-Content-Type-Options", "nosniff")
		c.Set("Cache-Control", "no-store")
		c.Set("Referrer-Policy", "no-referrer")
		h.ServeHTTP(w, r)
	})
}

// apelidos mantém os endereços de antes de /api/v1. Apagar quando o log "rota antiga em uso" parar.
func (s *Servidor) apelidos(m *http.ServeMux) {
	m.Handle("POST /v1/feedback", s.exigir(acesso.Produto, antiga(s.avaliar)))
	m.Handle("POST /v1/jobs", s.exigir(acesso.Produto, antiga(s.criarJob)))
	m.Handle("GET /v1/jobs/{id}", s.exigir(acesso.Produto, antiga(s.verJob)))
	m.Handle("GET /v1/operacao/uso", s.painel(antiga(s.uso)))
	m.Handle("GET /v1/operacao/saude", s.painel(antiga(s.saude)))
	m.Handle("GET /v1/operacao/perfis", s.painel(antiga(s.perfis)))
	m.Handle("OPTIONS /v1/operacao/", s.painel(nil))
}

// antiga responde igual e avisa o endereço novo (RFC 9745 e RFC 8288).
func antiga(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Deprecation", "@1798329600") // 27/12/2026
		w.Header().Set("Link", "</api"+r.URL.EscapedPath()+`>; rel="successor-version"`)
		slog.Info("rota antiga em uso", "rota", r.Pattern, "cliente", cliente(r).Nome)
		h(w, r)
	}
}
