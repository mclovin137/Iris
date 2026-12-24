// Package api traduz HTTP para o serviço da Íris.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/banco"
	"github.com/mclovin137/Iris/internal/consulta"
	"github.com/mclovin137/Iris/internal/job"
	"github.com/mclovin137/Iris/internal/proxy"
	"github.com/mclovin137/Iris/internal/registro"
	"github.com/mclovin137/Iris/internal/telemetria"
)

// Limites do corpo. O de job é menor porque fica no banco enquanto espera.
const (
	maxCorpo    = 4 << 20
	maxCorpoJob = 1 << 20
	maxPequeno  = 4 << 10
)

// Servidor reúne o que as rotas usam. Jobs é nil sem banco.
type Servidor struct {
	Servico   *proxy.Servico
	Porteiro  *acesso.Porteiro
	Repo      banco.Repositorio
	Jobs      *job.Trabalhadores
	Consultas *consulta.Consultas
	Metricas  *telemetria.Metricas
	MCP       http.Handler
	Painel    http.Handler
	// OrigemPainel libera a leitura do painel hospedado em outro endereço.
	OrigemPainel string

	memoria memoria
}

type chaveCtx struct{}

// Rotas monta o roteador. Só /saude, /pronto e os arquivos do painel dispensam chave.
func (s *Servidor) Rotas() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /saude", func(w http.ResponseWriter, _ *http.Request) { responder(w, 200, map[string]string{"status": "ok"}) })
	m.HandleFunc("GET /pronto", s.pronto)
	m.Handle("POST /v1/chat/completions", s.exigir(acesso.Produto, s.conversa))
	m.Handle("GET /v1/models", s.exigir(acesso.Produto, s.modelos))
	m.Handle("POST /v1/feedback", s.exigir(acesso.Produto, s.avaliar))
	m.Handle("POST /v1/jobs", s.exigir(acesso.Produto, s.criarJob))
	m.Handle("GET /v1/jobs/{id}", s.exigir(acesso.Produto, s.verJob))
	m.Handle("GET /v1/operacao/uso", s.painel(s.uso))
	m.Handle("GET /v1/operacao/saude", s.painel(s.saude))
	m.Handle("GET /v1/operacao/perfis", s.painel(s.perfis))
	m.Handle("OPTIONS /v1/operacao/", s.painel(nil))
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

func (s *Servidor) exigir(tipo string, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chave, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			w.Header().Set("WWW-Authenticate", "Bearer")
			falhar(w, 401, "chave_ausente", "envie a chave em Authorization: Bearer")
			return
		}
		c, err := s.Porteiro.Conferir(r.Context(), chave)
		switch {
		case errors.Is(err, acesso.ErrChave):
			w.Header().Set("WWW-Authenticate", "Bearer")
			falhar(w, 401, "chave_invalida", "chave inválida, expirada ou revogada")
		case err != nil:
			slog.Error("não foi possível conferir a chave", "erro", err)
			falhar(w, 503, "indisponivel", "não foi possível conferir a chave agora")
		case c.Tipo != tipo:
			falhar(w, 403, "tipo_de_chave", "esta chave não serve para este endereço")
		default:
			h(w, r.WithContext(context.WithValue(r.Context(), chaveCtx{}, c)))
		}
	})
}

func cliente(r *http.Request) acesso.Cliente {
	c, _ := r.Context().Value(chaveCtx{}).(acesso.Cliente)
	return c
}

// painel acrescenta CORS só para a origem configurada.
func (s *Servidor) painel(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Vary", "Origin")
		if o := r.Header.Get("Origin"); o != "" && o == s.OrigemPainel {
			w.Header().Set("Access-Control-Allow-Origin", o)
			w.Header().Set("Access-Control-Allow-Headers", "Authorization")
			w.Header().Set("Access-Control-Allow-Methods", "GET")
		}
		if h == nil {
			w.WriteHeader(204)
			return
		}
		s.exigir(acesso.Operacao, h).ServeHTTP(w, r)
	})
}

func responder(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// falhar usa o envelope de erro da OpenAI, que os clientes já sabem ler.
func falhar(w http.ResponseWriter, status int, codigo, mensagem string) {
	tipo := "invalid_request_error"
	if status >= 500 {
		tipo = "server_error"
	}
	responder(w, status, map[string]any{"error": map[string]any{"message": mensagem, "type": tipo, "code": codigo, "param": nil}})
}

// traduzir liga cada erro do serviço a um status.
func traduzir(w http.ResponseWriter, id string, err error) {
	if id != "" {
		w.Header().Set("X-Iris-Id", id)
	}
	var p *proxy.ErroPedido
	switch {
	case errors.As(err, &p):
		falhar(w, 400, p.Codigo, p.Mensagem)
	case errors.Is(err, proxy.ErrPerfil):
		falhar(w, 403, "perfil_nao_permitido", err.Error())
	case errors.Is(err, proxy.ErrSomenteJob):
		falhar(w, 400, "somente_job", "este perfil só aceita POST /v1/jobs")
	case errors.Is(err, proxy.ErrRecusado):
		falhar(w, 400, "pedido_recusado", "os modelos recusaram este pedido; confira ferramentas e formato")
	case errors.Is(err, acesso.ErrPedidos):
		w.Header().Set("Retry-After", "60")
		falhar(w, 429, "limite_de_pedidos", err.Error())
	case errors.Is(err, acesso.ErrTokens):
		falhar(w, 429, "limite_de_tokens", err.Error())
	case errors.Is(err, proxy.ErrSemModelo):
		falhar(w, 503, "sem_modelo", "nenhum modelo respondeu no prazo")
	case errors.Is(err, proxy.ErrCliente):
		// Não há mais quem receba.
	default:
		slog.Error("falha interna", "erro", err)
		falhar(w, 503, "indisponivel", "a Íris não conseguiu atender agora")
	}
}

func corpo(w http.ResponseWriter, r *http.Request, limite int64) ([]byte, bool) {
	// O prazo vale só para o corpo. Um ReadTimeout no servidor cancelaria respostas longas.
	c := http.NewResponseController(w)
	_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
	defer func() { _ = c.SetReadDeadline(time.Time{}) }()
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limite))
	if err == nil {
		return b, true
	}
	if grande := (*http.MaxBytesError)(nil); errors.As(err, &grande) {
		falhar(w, 413, "corpo_grande", "o pedido passa do tamanho permitido")
	} else {
		falhar(w, 400, "corpo_invalido", "não foi possível ler o pedido")
	}
	return nil, false
}

func (s *Servidor) pronto(w http.ResponseWriter, r *http.Request) {
	ctx, cancelar := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancelar()
	if err := s.Repo.Pronto(ctx); err != nil {
		falhar(w, 503, "banco_fora", "banco indisponível")
		return
	}
	responder(w, 200, map[string]string{"status": "pronto", "versao": s.Servico.Vigia.Atual().Hash})
}

func (s *Servidor) modelos(w http.ResponseWriter, r *http.Request) {
	cfg, c := s.Servico.Vigia.Atual(), cliente(r)
	lista := []map[string]any{}
	for _, n := range cfg.Nomes() {
		if !c.PodeUsar(n) {
			continue
		}
		for _, id := range append([]string{n}, cfg.Perfis[n].Apelidos...) {
			lista = append(lista, map[string]any{"id": id, "object": "model", "owned_by": "iris"})
		}
	}
	responder(w, 200, map[string]any{"object": "list", "data": lista})
}

func (s *Servidor) avaliar(w http.ResponseWriter, r *http.Request) {
	b, ok := corpo(w, r, maxPequeno)
	if !ok {
		return
	}
	var x struct {
		ID   string `json:"id"`
		Util *bool  `json:"util"`
	}
	if json.Unmarshal(b, &x) != nil || x.Util == nil || !registro.IDValido(x.ID) {
		falhar(w, 400, "avaliacao_invalida", "envie id (o X-Iris-Id da resposta) e util (true ou false)")
		return
	}
	err := s.Repo.Avaliar(r.Context(), cliente(r).Nome, registro.Avaliacao{ChamadaID: x.ID, Util: *x.Util})
	if errors.Is(err, banco.ErrChamada) {
		falhar(w, 404, "chamada_nao_encontrada", "não há resposta de modelo com este id para este cliente")
		return
	}
	if err != nil {
		traduzir(w, "", err)
		return
	}
	w.WriteHeader(204)
}

func (s *Servidor) uso(w http.ResponseWriter, r *http.Request) {
	var dias int
	if v := r.URL.Query().Get("dias"); v != "" {
		if err := json.Unmarshal([]byte(v), &dias); err != nil || dias < 1 || dias > 90 {
			falhar(w, 400, "dias_invalido", "dias deve ficar entre 1 e 90")
			return
		}
	}
	u, err := s.Consultas.Uso(r.Context(), dias)
	if err != nil {
		traduzir(w, "", err)
		return
	}
	responder(w, 200, u)
}

func (s *Servidor) saude(w http.ResponseWriter, r *http.Request) {
	responder(w, 200, s.Consultas.Saude(r.Context()))
}

func (s *Servidor) perfis(w http.ResponseWriter, _ *http.Request) {
	responder(w, 200, s.Consultas.Perfis())
}
