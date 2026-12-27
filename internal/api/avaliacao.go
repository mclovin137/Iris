package api

import (
	"encoding/json"
	"net/http"

	"github.com/mclovin137/Iris/internal/registro"
)

const avaliacaoInvalida = "envie id (o X-Iris-Id da resposta) e util (true ou false)"

func (s *Servidor) avaliar(w http.ResponseWriter, r *http.Request) {
	b, ok := corpo(w, r, maxPequeno)
	if !ok {
		return
	}
	var x AvaliacaoDTO
	if json.Unmarshal(b, &x) != nil || x.Util == nil {
		falhar(w, 400, "avaliacao_invalida", avaliacaoInvalida)
		return
	}
	err := s.Avaliar.Executar(r.Context(), cliente(r).Nome, registro.Avaliacao{ChamadaID: x.ID, Util: *x.Util})
	if err != nil {
		traduzir(w, "", err)
		return
	}
	w.WriteHeader(204)
}
