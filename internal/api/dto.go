package api

import (
	"encoding/json"
	"time"

	"github.com/mclovin137/Iris/internal/job"
)

// Os DTOs são a lista fechada do que entra e sai. O domínio pode mudar sem mudar o contrato.

// ErroDTO é o envelope de erro da OpenAI, que os clientes já sabem ler.
type ErroDTO struct {
	Error ErroCorpoDTO `json:"error"`
}

type ErroCorpoDTO struct {
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Code    string  `json:"code" jsonschema:"código estável; decida por ele, não pela mensagem"`
	Param   *string `json:"param"`
}

type SituacaoDTO struct {
	Status string `json:"status"`
	Versao string `json:"versao,omitempty"`
}

// ListaModelosDTO segue GET /v1/models da OpenAI.
type ListaModelosDTO struct {
	Object string      `json:"object"`
	Data   []ModeloDTO `json:"data"`
}

type ModeloDTO struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	OwnedBy string `json:"owned_by"`
}

type AvaliacaoDTO struct {
	ID   string `json:"id" jsonschema:"o X-Iris-Id da resposta avaliada"`
	Util *bool  `json:"util"`
}

type CriarJobDTO struct {
	Pedido        json.RawMessage `json:"pedido" jsonschema:"mesmo formato de POST /v1/chat/completions"`
	Esquema       json.RawMessage `json:"esquema,omitempty" jsonschema:"JSON Schema que o resultado precisa seguir"`
	MaxTentativas int             `json:"max_tentativas,omitempty" jsonschema:"de 1 a 20; sem valor, 5"`
}

type JobCriadoDTO struct {
	Object   string `json:"object"`
	ID       string `json:"id"`
	Situacao string `json:"situacao"`
	Repetido bool   `json:"repetido" jsonschema:"verdadeiro quando a Idempotency-Key já tinha criado este job"`
}

type JobDTO struct {
	ID                string     `json:"id"`
	Perfil            string     `json:"perfil"`
	Situacao          string     `json:"situacao"`
	Tentativas        int        `json:"tentativas"`
	Modelo            string     `json:"modelo,omitempty"`
	ChamadaID         string     `json:"chamada_id,omitempty"`
	Degradado         bool       `json:"degradado"`
	Motivo            string     `json:"motivo,omitempty"`
	Webhook           string     `json:"webhook"`
	CriadoEm          time.Time  `json:"criado_em"`
	TerminadoEm       *time.Time `json:"terminado_em,omitempty"`
	Resultado         *string    `json:"resultado"`
	ResultadoExpirado bool       `json:"resultado_expirado,omitempty" jsonschema:"o texto já saiu da memória"`
}

func jobDTO(s job.Situacao) JobDTO {
	return JobDTO{ID: s.ID, Perfil: s.Perfil, Situacao: s.Situacao, Tentativas: s.Tentativas, Modelo: s.Modelo,
		ChamadaID: s.ChamadaID, Degradado: s.Degradado, Motivo: s.Motivo, Webhook: s.Webhook, CriadoEm: s.CriadoEm,
		TerminadoEm: s.TerminadoEm, Resultado: s.Resultado, ResultadoExpirado: s.ResultadoExpirado}
}
