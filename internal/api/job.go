package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/mclovin137/Iris/internal/job"
	"github.com/mclovin137/Iris/internal/proxy"
	"github.com/mclovin137/Iris/internal/registro"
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
	p, err := proxy.LerPedido(x.Pedido)
	if err != nil {
		traduzir(w, "", err)
		return
	}
	if x.MaxTentativas == 0 {
		x.MaxTentativas = 5
	}
	if x.MaxTentativas < 1 || x.MaxTentativas > 20 {
		falhar(w, 400, "max_tentativas_invalido", "max_tentativas deve ficar entre 1 e 20")
		return
	}
	if string(x.Esquema) == "null" {
		x.Esquema = nil
	}
	if len(x.Esquema) > 0 {
		if _, err := job.Validador(x.Esquema); err != nil {
			falhar(w, 400, "esquema_invalido", err.Error())
			return
		}
	}
	s.enfileirar(w, r, p.Perfil, x.Pedido, x.Esquema, r.Header.Get("Idempotency-Key"), x.MaxTentativas, "")
}

func (s *Servidor) enfileirar(w http.ResponseWriter, r *http.Request, nome string, pedido, esquema []byte, idem string, tentativas int, chamada string) {
	if s.Jobs == nil {
		falhar(w, 503, "jobs_exigem_banco", "jobs precisam do PostgreSQL configurado")
		return
	}
	if len(pedido) > maxCorpoJob {
		falhar(w, 413, "corpo_grande", "o pedido é grande demais para virar job")
		return
	}
	if len(idem) > 128 {
		falhar(w, 400, "idempotencia_invalida", "Idempotency-Key aceita até 128 caracteres")
		return
	}
	c := cliente(r)
	canonico, _, ok := s.Servico.Vigia.Atual().Perfil(nome)
	if !ok || !c.PodeUsar(canonico) {
		traduzir(w, "", proxy.ErrPerfil)
		return
	}
	id, repetido, err := s.Jobs.Fila.Criar(r.Context(), job.Novo{Cliente: c.Nome, Perfil: canonico, Idempotencia: idem,
		Entrada: pedido, Esquema: esquema, MaxTentativas: tentativas, TemWebhook: c.Webhook != ""})
	if errors.Is(err, job.ErrConflito) {
		falhar(w, 409, "idempotencia_em_conflito", err.Error())
		return
	}
	if errors.Is(err, job.ErrEntrada) {
		falhar(w, 400, "caractere_invalido", err.Error())
		return
	}
	if errors.Is(err, job.ErrLotado) {
		w.Header().Set("Retry-After", "60")
		falhar(w, 429, "jobs_demais", err.Error())
		return
	}
	if err != nil {
		traduzir(w, "", err)
		return
	}
	if chamada != "" {
		w.Header().Set("X-Iris-Id", chamada)
	}
	w.Header().Set("Location", fmt.Sprintf("/api/v1/jobs/%s", id))
	responder(w, 202, JobCriadoDTO{Object: "iris.job", ID: id, Situacao: job.NaFila, Repetido: repetido})
}

func (s *Servidor) verJob(w http.ResponseWriter, r *http.Request) {
	if s.Jobs == nil {
		falhar(w, 503, "jobs_exigem_banco", "jobs precisam do PostgreSQL configurado")
		return
	}
	id := r.PathValue("id")
	if !registro.IDValido(id) {
		falhar(w, 404, "job_nao_encontrado", job.ErrAusente.Error())
		return
	}
	x, err := s.Jobs.Ver(r.Context(), cliente(r).Nome, id)
	if errors.Is(err, job.ErrAusente) {
		falhar(w, 404, "job_nao_encontrado", err.Error())
		return
	}
	if err != nil {
		traduzir(w, "", err)
		return
	}
	responder(w, 200, jobDTO(x))
}
