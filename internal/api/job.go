package api

import (
	"encoding/json"
	"net/http"

	"github.com/mclovin137/Iris/internal/job"
)

func (s *Servidor) criarJob(w http.ResponseWriter, r *http.Request) {
	soltar, ok := s.memoria.reservar(w, r, maxCorpoJob)
	if !ok {
		return
	}
	defer soltar()
	b, ok := corpo(w, r, maxCorpoJob)
	if !ok {
		return
	}
	var x CriarJobDTO
	if json.Unmarshal(b, &x) != nil || len(x.Pedido) == 0 {
		falhar(w, 400, "job_invalido", "envie pedido, com o mesmo formato de /v1/chat/completions")
		return
	}
	s.enfileirar(w, r, job.Solicitacao{Pedido: x.Pedido, Esquema: x.Esquema, MaxTentativas: x.MaxTentativas}, "")
}

// enfileirar serve à rota de jobs e à conversa cujo perfil tem reserva job; chamada liga as duas.
func (s *Servidor) enfileirar(w http.ResponseWriter, r *http.Request, pedido job.Solicitacao, chamada string) {
	if s.CriarJob == nil {
		falhar(w, 503, "jobs_exigem_banco", "jobs precisam do PostgreSQL configurado")
		return
	}
	pedido.Idempotencia = r.Header.Get("Idempotency-Key")
	id, repetido, err := s.CriarJob.Executar(r.Context(), cliente(r), pedido)
	if err != nil {
		traduzir(w, "", err)
		return
	}
	if chamada != "" {
		w.Header().Set("X-Iris-Id", chamada)
	}
	w.Header().Set("Location", "/api/v1/jobs/"+id)
	responder(w, 202, JobCriadoDTO{Object: "iris.job", ID: id, Situacao: job.NaFila, Repetido: repetido})
}

func (s *Servidor) verJob(w http.ResponseWriter, r *http.Request) {
	if s.VerJob == nil {
		falhar(w, 503, "jobs_exigem_banco", "jobs precisam do PostgreSQL configurado")
		return
	}
	x, err := s.VerJob.Executar(r.Context(), cliente(r).Nome, r.PathValue("id"))
	if err != nil {
		traduzir(w, "", err)
		return
	}
	responder(w, 200, jobDTO(x))
}
