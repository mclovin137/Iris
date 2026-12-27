package job

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"

	"github.com/mclovin137/Iris/internal/acesso"
)

const entregasPorCliente = 4

// AvisoDTO é o corpo do webhook, documentado em docs/api.md.
type AvisoDTO struct {
	ID        string          `json:"id"`
	Perfil    string          `json:"perfil"`
	Situacao  string          `json:"situacao"`
	Degradado bool            `json:"degradado"`
	Modelo    string          `json:"modelo,omitempty"`
	ChamadaID string          `json:"chamada_id,omitempty"`
	Motivo    string          `json:"motivo,omitempty"`
	Resultado string          `json:"resultado,omitempty"`
	JSON      json.RawMessage `json:"resultado_json,omitempty"`
}

func (a *ProcessarJobActor) entregar(ctx context.Context, cli acesso.Cliente, j *Job, f fim) string {
	falhou := f.falhou()
	aviso := AvisoDTO{ID: j.ID, Perfil: j.Perfil, Situacao: Falhou, Motivo: f.motivo}
	if !falhou {
		aviso = AvisoDTO{ID: j.ID, Perfil: j.Perfil, Situacao: Concluido, Degradado: f.resumo.Degradado, Modelo: f.resumo.Modelo,
			ChamadaID: f.resumo.ID, Resultado: f.resumo.Texto}
		if len(j.Esquema) > 0 {
			aviso.JSON = json.RawMessage(limpar(f.resumo.Texto))
		}
	}
	corpo, err := json.Marshal(aviso)
	if err != nil {
		return WebhookFalhou
	}
	// Só entrega quem ainda é o dono: um trabalhador atrasado não manda resultado velho.
	if err := a.DAO.Renovar(ctx, j, a.Posse); err != nil {
		return WebhookFalhou
	}
	// Cada cliente tem poucas entregas ao mesmo tempo; o destino lento de um não atrasa os outros.
	sair, err := a.filas.Entrar(ctx, j.Cliente, entregasPorCliente, 0)
	if err != nil {
		return WebhookFalhou
	}
	defer sair()
	if err := a.Entregador.Entregar(ctx, j.Cliente, cli.Webhook, corpo); err != nil {
		slog.Warn("webhook não entregue", "job", j.ID, "cliente", j.Cliente)
		return WebhookFalhou
	}
	return WebhookEntregue
}

// limpar tira a cerca de Markdown que alguns modelos põem em volta do JSON.
func limpar(texto string) []byte {
	b := bytes.TrimSpace([]byte(texto))
	if resto, ok := bytes.CutPrefix(b, []byte("```")); ok {
		resto = bytes.TrimPrefix(resto, []byte("json"))
		b = bytes.TrimSpace(bytes.TrimSuffix(resto, []byte("```")))
	}
	return b
}
