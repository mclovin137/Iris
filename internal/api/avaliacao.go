package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mclovin137/Iris/internal/banco"
	"github.com/mclovin137/Iris/internal/registro"
)

func (s *Servidor) avaliar(w http.ResponseWriter, r *http.Request) {
	b, ok := corpo(w, r, maxPequeno)
	if !ok {
		return
	}
	var x AvaliacaoDTO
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
