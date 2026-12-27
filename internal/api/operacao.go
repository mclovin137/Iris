package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

func (s *Servidor) pronto(w http.ResponseWriter, r *http.Request) {
	ctx, cancelar := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancelar()
	if err := s.Banco.Pronto(ctx); err != nil {
		falhar(w, 503, "banco_fora", "banco indisponível")
		return
	}
	responder(w, 200, SituacaoDTO{Status: "pronto", Versao: s.Servico.Vigia.Atual().Hash})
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
