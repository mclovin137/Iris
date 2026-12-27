package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/mclovin137/Iris/internal/job"
	"github.com/mclovin137/Iris/internal/proxy"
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
	b, _ := json.Marshal(ErroDTO{ErroCorpoDTO{Message: "a resposta foi interrompida pelo modelo", Type: "server_error", Code: "resposta_interrompida"}})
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
		s.enfileirar(w, r, job.Solicitacao{Pedido: b, MaxTentativas: 20}, res.ID)
	}
}

func (s *Servidor) modelos(w http.ResponseWriter, r *http.Request) {
	cfg, c := s.Servico.Vigia.Atual(), cliente(r)
	lista := []ModeloDTO{}
	for _, n := range cfg.Nomes() {
		if !c.PodeUsar(n) {
			continue
		}
		for _, id := range append([]string{n}, cfg.Perfis[n].Apelidos...) {
			lista = append(lista, ModeloDTO{ID: id, Object: "model", OwnedBy: "iris"})
		}
	}
	responder(w, 200, ListaModelosDTO{Object: "list", Data: lista})
}
