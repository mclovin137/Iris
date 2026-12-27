package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/job"
	"github.com/mclovin137/Iris/internal/proxy"
	"github.com/mclovin137/Iris/internal/registro"
)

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
	responder(w, status, ErroDTO{ErroCorpoDTO{Message: mensagem, Type: tipo, Code: codigo}})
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
		falhar(w, 400, "somente_job", "este perfil só aceita POST /api/v1/jobs")
	case errors.Is(err, proxy.ErrRecusado):
		falhar(w, 400, "pedido_recusado", "os modelos recusaram este pedido; confira ferramentas e formato")
	case errors.Is(err, acesso.ErrPedidos):
		w.Header().Set("Retry-After", "60")
		falhar(w, 429, "limite_de_pedidos", err.Error())
	case errors.Is(err, acesso.ErrTokens):
		falhar(w, 429, "limite_de_tokens", err.Error())
	case errors.Is(err, registro.ErrID):
		falhar(w, 400, "avaliacao_invalida", avaliacaoInvalida)
	case errors.Is(err, registro.ErrChamada):
		falhar(w, 404, "chamada_nao_encontrada", "não há resposta de modelo com este id para este cliente")
	case errors.Is(err, job.ErrTentativas):
		falhar(w, 400, "max_tentativas_invalido", err.Error())
	case errors.Is(err, job.ErrEsquema):
		falhar(w, 400, "esquema_invalido", err.Error())
	case errors.Is(err, job.ErrIdempotencia):
		falhar(w, 400, "idempotencia_invalida", err.Error())
	case errors.Is(err, job.ErrEntrada):
		falhar(w, 400, "caractere_invalido", err.Error())
	case errors.Is(err, job.ErrAusente):
		falhar(w, 404, "job_nao_encontrado", err.Error())
	case errors.Is(err, job.ErrConflito):
		falhar(w, 409, "idempotencia_em_conflito", err.Error())
	case errors.Is(err, job.ErrGrande):
		falhar(w, 413, "corpo_grande", err.Error())
	case errors.Is(err, job.ErrLotado):
		w.Header().Set("Retry-After", "60")
		falhar(w, 429, "jobs_demais", err.Error())
	case errors.Is(err, proxy.ErrSemModelo):
		falhar(w, 503, "sem_modelo", "nenhum modelo respondeu no prazo")
	case errors.Is(err, proxy.ErrCliente):
		// Não há mais quem receba.
	default:
		slog.Error("falha interna", "erro", err)
		falhar(w, 503, "indisponivel", "a Íris não conseguiu atender agora")
	}
}
