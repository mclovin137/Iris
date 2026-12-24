// Package proxy conduz um pedido: tentativas, prazos, troca, streaming e reserva. Quem escolhe a
// cadeia é o pacote rota.
package proxy

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mclovin137/Iris/internal/mascara"
)

// Pedido é o corpo da OpenAI já conferido.
type Pedido struct {
	Perfil   string
	Fluxo    bool
	QuerUso  bool
	MaxSaida int
	SoTexto  bool
	// Tokens é estimativa com folga: cada modelo conta de um jeito (ADR 0005).
	Tokens int
	// Ultima é a última mensagem do usuário, só em memória, para a reserva por palavra-chave.
	Ultima string
	// Unica indica uma única mensagem de usuário, requisito do cache por semelhança.
	Unica bool

	campos map[string]json.RawMessage
}

// repassados são os campos que seguem para o provedor. O resto (user, metadata, store…) fica na
// Íris, porque pode identificar uma pessoa.
var repassados = map[string]bool{
	"messages": true, "temperature": true, "top_p": true, "stop": true, "seed": true, "tools": true,
	"tool_choice": true, "parallel_tool_calls": true, "response_format": true, "presence_penalty": true,
	"frequency_penalty": true, "logit_bias": true, "reasoning_effort": true,
}

// ErroPedido é culpa de quem chamou e pode ser mostrado.
type ErroPedido struct{ Codigo, Mensagem string }

func (e *ErroPedido) Error() string { return e.Mensagem }

func ruim(cod, f string, a ...any) error { return &ErroPedido{cod, fmt.Sprintf(f, a...)} }

type msg struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// LerPedido confere o corpo.
func LerPedido(corpo []byte) (*Pedido, error) {
	p := &Pedido{SoTexto: true}
	if err := json.Unmarshal(corpo, &p.campos); err != nil || p.campos == nil {
		return nil, ruim("json_invalido", "o corpo não é um objeto JSON válido")
	}
	var x struct {
		Model     string `json:"model"`
		Stream    bool   `json:"stream"`
		N         *int   `json:"n"`
		Max       *int   `json:"max_tokens"`
		MaxNovo   *int   `json:"max_completion_tokens"`
		OpcoesFlx struct {
			Uso bool `json:"include_usage"`
		} `json:"stream_options"`
		Messages []msg `json:"messages"`
	}
	if err := json.Unmarshal(corpo, &x); err != nil {
		return nil, ruim("campo_invalido", "um campo do pedido tem tipo errado")
	}
	if x.Model == "" {
		return nil, ruim("perfil_ausente", "informe o perfil no campo model")
	}
	if len(x.Messages) == 0 {
		return nil, ruim("mensagens_ausentes", "messages não pode ser vazio")
	}
	if x.N != nil && *x.N != 1 {
		return nil, ruim("n_invalido", "a Íris só aceita n igual a 1")
	}
	for _, m := range []*int{x.MaxNovo, x.Max} {
		if m == nil {
			continue
		}
		if *m < 1 {
			return nil, ruim("max_tokens_invalido", "max_tokens deve ser positivo")
		}
		if p.MaxSaida == 0 {
			p.MaxSaida = *m
		}
	}
	p.Perfil, p.Fluxo, p.QuerUso = x.Model, x.Stream, x.OpcoesFlx.Uso
	usuarios := 0
	for _, m := range x.Messages {
		texto, soTexto := textoDe(m.Content)
		p.SoTexto = p.SoTexto && soTexto
		if m.Role == "user" {
			p.Ultima = texto
			usuarios++
		}
	}
	p.Unica = usuarios == 1 && x.Messages[len(x.Messages)-1].Role == "user" && p.campos["tools"] == nil
	letras := len([]rune(string(p.campos["messages"]))) + len(p.campos["tools"]) + len(p.campos["response_format"])
	p.Tokens = letras/3 + 8*len(x.Messages) + 1
	return p, nil
}

func textoDe(c json.RawMessage) (string, bool) {
	var s string
	if len(c) == 0 || json.Unmarshal(c, &s) == nil {
		return s, true
	}
	var partes []struct{ Type, Text string }
	if json.Unmarshal(c, &partes) != nil {
		return "", false
	}
	so := true
	var b strings.Builder
	for _, x := range partes {
		so = so && x.Type == "text"
		b.WriteString(x.Text)
	}
	return b.String(), so
}

// Corpo monta o que vai para o provedor. Com mascarar, um texto que não dá para ler vira erro.
func (p *Pedido) Corpo(modelo string, maxSaida int, fluxo, pedirUso, mascarar bool) ([]byte, error) {
	r := make(map[string]any, len(p.campos)+3)
	for k, v := range p.campos {
		if !repassados[k] {
			continue
		}
		if mascarar && (k == "messages" || k == "tools") {
			m, err := mascara.Mensagens(v)
			if err != nil {
				return nil, err
			}
			v = m
		}
		r[k] = v
	}
	r["model"], r["max_tokens"], r["stream"] = modelo, maxSaida, fluxo
	if fluxo && pedirUso {
		r["stream_options"] = map[string]bool{"include_usage": true}
	}
	return json.Marshal(r)
}

// Assinatura identifica o pedido para o cache; semUltima troca a pergunta por um marcador.
func (p *Pedido) Assinatura(maxSaida int, semUltima bool) ([]byte, error) {
	r := map[string]any{"max": maxSaida}
	for k, v := range p.campos {
		if repassados[k] {
			r[k] = v
		}
	}
	if semUltima {
		var ms []json.RawMessage
		if err := json.Unmarshal(p.campos["messages"], &ms); err != nil {
			return nil, err
		}
		r["messages"] = ms[:len(ms)-1]
	}
	return json.Marshal(r)
}
