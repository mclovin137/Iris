package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/mclovin137/Iris/internal/acesso"
)

type chaveCtx struct{}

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
