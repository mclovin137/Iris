package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/mclovin137/Iris/internal/job"
	"github.com/mclovin137/Iris/internal/proxy"
	"github.com/mclovin137/Iris/internal/registro"
)

// tempoEscrita solta quem parou de ler sem fechar a conexão.
const tempoEscrita = 10 * time.Second

// saidaHTTP escreve a resposta no formato da OpenAI.
type saidaHTTP struct {
	w     http.ResponseWriter
	c     *http.ResponseController
	fluxo bool
}

func (s *saidaHTTP) Cabecalho(r proxy.Resumo) {
	h := s.w.Header()
	h.Set("X-Iris-Id", r.ID)
	h.Set("X-Iris-Versao", r.Versao)
	if r.Modelo != "" {
		h.Set("X-Iris-Modelo", r.Modelo)
	}
	if r.Degradado {
		h.Set("X-Iris-Degradado", "true")
	}
	h.Set("Content-Type", "application/json; charset=utf-8")
	if r.Fluxo {
		s.fluxo = true
		h.Set("Content-Type", "text/event-stream; charset=utf-8")
		h.Set("X-Accel-Buffering", "no")
	}
	s.w.WriteHeader(200)
}

func (s *saidaHTTP) escrever(partes ...[]byte) error {
	_ = s.c.SetWriteDeadline(time.Now().Add(tempoEscrita))
	for _, p := range partes {
		if _, err := s.w.Write(p); err != nil {
			return err
		}
	}
	if s.fluxo {
		return s.c.Flush()
	}
	return nil
}

func (s *saidaHTTP) Inteira(b []byte) error { return s.escrever(b) }

func (s *saidaHTTP) Evento(b []byte) error { return s.escrever([]byte("data: "), b, []byte("\n\n")) }

// Fim com erro não manda [DONE]: o cliente sabe que a resposta ficou pela metade.
func (s *saidaHTTP) Fim(erro error) error {
	if erro == nil {
		return s.escrever([]byte("data: [DONE]\n\n"))
	}
	b, _ := json.Marshal(map[string]any{"error": map[string]any{"message": "a resposta foi interrompida pelo modelo",
		"type": "server_error", "code": "resposta_interrompida"}})
	return s.Evento(b)
}

func (s *Servidor) conversa(w http.ResponseWriter, r *http.Request) {
	soltar, ok := s.memoria.reservar(w, r, maxCorpo)
	if !ok {
		return
	}
	defer soltar()
	b, ok := corpo(w, r, maxCorpo)
	if !ok {
		return
	}
	p, err := proxy.LerPedido(b)
	if err != nil {
		traduzir(w, "", err)
		return
	}
	conversa := r.Header.Get("X-Iris-Conversa")
	if len(conversa) > 128 {
		falhar(w, 400, "conversa_invalida", "X-Iris-Conversa aceita até 128 caracteres")
		return
	}
	saida := &saidaHTTP{w: w, c: http.NewResponseController(w)}
	res, err := s.Servico.Atender(r.Context(), cliente(r), p,
		proxy.Opcoes{Conversa: conversa, Geral: r.Header.Get("X-Iris-Cache") == "geral", Origem: "chat"}, saida)
	if err != nil {
		traduzir(w, res.ID, err)
		return
	}
	if res.Job {
		s.enfileirar(w, r, p.Perfil, b, nil, r.Header.Get("Idempotency-Key"), 20, res.ID)
	}
}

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
	var x struct {
		Pedido        json.RawMessage `json:"pedido"`
		Esquema       json.RawMessage `json:"esquema"`
		MaxTentativas int             `json:"max_tentativas"`
	}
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
	// O PostgreSQL não guarda o caractere nulo em jsonb.
	if bytes.Contains(pedido, []byte(`\u0000`)) || bytes.Contains(esquema, []byte(`\u0000`)) {
		falhar(w, 400, "caractere_nulo", "o pedido de um job não pode ter o caractere nulo")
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
	w.Header().Set("Location", fmt.Sprintf("/v1/jobs/%s", id))
	responder(w, 202, map[string]any{"object": "iris.job", "id": id, "situacao": job.NaFila, "repetido": repetido})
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
	responder(w, 200, x)
}
