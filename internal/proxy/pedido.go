// Package proxy conduz um pedido: tentativas, prazos, troca, streaming e reserva. Quem escolhe a
// cadeia é o pacote rota.
package proxy

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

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

	umaVez     sync.Once
	mascarados map[string]json.RawMessage
	erroMasc   error
}

// comMascara mascara uma vez por pedido; as tentativas, que podem ser simultâneas, reaproveitam.
func (p *Pedido) comMascara() (map[string]json.RawMessage, error) {
	p.umaVez.Do(func() {
		p.mascarados = make(map[string]json.RawMessage, len(p.campos))
		for k, v := range p.campos {
			if !repassados[k] {
				continue
			}
			switch {
			case numericos[k]:
			case k == "tools" || k == "response_format":
				v, p.erroMasc = mascara.Esquema(v)
			default:
				v, p.erroMasc = mascara.JSON(v)
			}
			if p.erroMasc != nil {
				return
			}
			p.mascarados[k] = v
		}
	})
	return p.mascarados, p.erroMasc
}

// repassados são os campos que seguem para o provedor. O resto (user, metadata, store…) fica na
// Íris, porque pode identificar uma pessoa.
var repassados = map[string]bool{
	"messages": true, "temperature": true, "top_p": true, "stop": true, "seed": true, "tools": true,
	"tool_choice": true, "parallel_tool_calls": true, "response_format": true, "presence_penalty": true,
	"frequency_penalty": true, "logit_bias": true, "reasoning_effort": true,
}

// numericos não carregam texto; todo outro campo repassado passa pela máscara. Um valor que não seja
// número nem nulo é recusado em Corpo.
var numericos = map[string]bool{"temperature": true, "top_p": true, "seed": true, "presence_penalty": true, "frequency_penalty": true}

var reNumero = regexp.MustCompile(`^(null|-?[0-9.eE+-]{1,32})$`)

// ErroPedido é culpa de quem chamou e pode ser mostrado.
type ErroPedido struct{ Codigo, Mensagem string }

func (e *ErroPedido) Error() string { return e.Mensagem }

func ruim(cod, f string, a ...any) error { return &ErroPedido{cod, fmt.Sprintf(f, a...)} }

// doPedido são os campos de topo que a Íris entende. Variação de maiúsculas é recusada: um leitor
// tolerante do outro lado poderia ver um campo que aqui passou sem conferência.
var doPedido = map[string]bool{"model": true, "stream": true, "n": true, "max_tokens": true, "max_completion_tokens": true, "stream_options": true}

// daMensagem são os campos que seguem em cada mensagem; os outros são descartados.
var daMensagem = []string{"role", "content", "name", "tool_calls", "tool_call_id", "refusal"}

// LerPedido confere o corpo e remonta as mensagens só com o que foi conferido.
func LerPedido(corpo []byte) (*Pedido, error) {
	p := &Pedido{SoTexto: true}
	if err := json.Unmarshal(corpo, &p.campos); err != nil || p.campos == nil {
		return nil, ruim("json_invalido", "o corpo não é um objeto JSON válido")
	}
	for k := range p.campos {
		if m := strings.ToLower(k); m != k && (doPedido[m] || repassados[m]) {
			return nil, ruim("campo_invalido", "escreva %s em minúsculas", m)
		}
	}
	mensagens, err := p.lerCampos()
	if err != nil {
		return nil, err
	}
	if err := p.lerMensagens(mensagens); err != nil {
		return nil, err
	}
	letras := utf8.RuneCount(p.campos["messages"]) + len(p.campos["tools"]) + len(p.campos["response_format"])
	p.Tokens = letras/3 + 8*len(mensagens) + 1
	return p, nil
}

type mensagem = map[string]json.RawMessage

// lerCampos lê o que a Íris usa para decidir e devolve as mensagens ainda sem conferir.
func (p *Pedido) lerCampos() ([]mensagem, error) {
	var n, maximo, maximoNovo *int
	var opcoes struct {
		Uso bool `json:"include_usage"`
	}
	var mensagens []mensagem
	for nome, destino := range map[string]any{"model": &p.Perfil, "stream": &p.Fluxo, "n": &n, "max_tokens": &maximo,
		"max_completion_tokens": &maximoNovo, "stream_options": &opcoes, "messages": &mensagens} {
		if v, ok := p.campos[nome]; ok && json.Unmarshal(v, destino) != nil {
			return nil, ruim("campo_invalido", "%s tem tipo errado", nome)
		}
	}
	p.QuerUso = opcoes.Uso
	if p.Perfil == "" {
		return nil, ruim("perfil_ausente", "informe o perfil no campo model")
	}
	if len(mensagens) == 0 {
		return nil, ruim("mensagens_ausentes", "messages não pode ser vazio")
	}
	if n != nil && *n != 1 {
		return nil, ruim("n_invalido", "a Íris só aceita n igual a 1")
	}
	return mensagens, p.limitarSaida(maximoNovo, maximo)
}

// limitarSaida fica com o primeiro limite informado e confere todos.
func (p *Pedido) limitarSaida(limites ...*int) error {
	for _, m := range limites {
		if m == nil {
			continue
		}
		if *m < 1 {
			return ruim("max_tokens_invalido", "max_tokens deve ser positivo")
		}
		if p.MaxSaida == 0 {
			p.MaxSaida = *m
		}
	}
	return nil
}

func (p *Pedido) lerMensagens(mensagens []mensagem) error {
	usuarios, papel := 0, ""
	limpas := make([]mensagem, len(mensagens))
	for i, m := range mensagens {
		texto, conteudo, soTexto, err := lerConteudo(m["content"])
		if err != nil {
			return err
		}
		limpas[i] = limpar(m, conteudo)
		papel = ""
		if json.Unmarshal(m["role"], &papel) != nil || papel == "" {
			return ruim("mensagem_invalida", "toda mensagem precisa de role")
		}
		p.SoTexto = p.SoTexto && soTexto
		if papel == "user" {
			p.Ultima = texto
			usuarios++
		}
	}
	var err error
	if p.campos["messages"], err = json.Marshal(limpas); err != nil {
		return ruim("mensagem_invalida", "não foi possível ler as mensagens")
	}
	p.Unica = usuarios == 1 && papel == "user" && p.campos["tools"] == nil
	return nil
}

// limpar copia só os campos conhecidos da mensagem, com o conteúdo já conferido.
func limpar(m mensagem, conteudo json.RawMessage) mensagem {
	r := mensagem{}
	for _, k := range daMensagem {
		if v, ok := m[k]; ok {
			r[k] = v
		}
	}
	if conteudo != nil {
		r["content"] = conteudo
	}
	return r
}

// lerConteudo aceita texto, nulo ou partes. Parte de texto é remontada só com o texto; qualquer outra
// marca o pedido como não mascarável.
func lerConteudo(c json.RawMessage) (texto string, limpo json.RawMessage, soTexto bool, err error) {
	if len(c) == 0 || string(c) == "null" {
		return "", nil, true, nil
	}
	if json.Unmarshal(c, &texto) == nil {
		return texto, c, true, nil
	}
	var partes []map[string]json.RawMessage
	if json.Unmarshal(c, &partes) != nil {
		return "", nil, false, ruim("mensagem_invalida", "content deve ser texto ou uma lista de partes")
	}
	soTexto = true
	var b strings.Builder
	for i, x := range partes {
		var tipo, t string
		if json.Unmarshal(x["type"], &tipo) != nil {
			return "", nil, false, ruim("mensagem_invalida", "toda parte de content precisa de type")
		}
		if tipo != "text" {
			soTexto = false
			continue
		}
		if json.Unmarshal(x["text"], &t) != nil {
			return "", nil, false, ruim("mensagem_invalida", "parte de texto sem text")
		}
		b.WriteString(t)
		partes[i] = map[string]json.RawMessage{"type": x["type"], "text": x["text"]}
	}
	limpo, err = json.Marshal(partes)
	return b.String(), limpo, soTexto, err
}

// Corpo monta o que vai para o provedor. Com mascarar, um texto que não dá para ler vira erro.
func (p *Pedido) Corpo(modelo string, maxSaida int, fluxo, pedirUso, mascarar bool) ([]byte, error) {
	campos := p.campos
	if mascarar {
		var err error
		if campos, err = p.comMascara(); err != nil {
			return nil, err
		}
	}
	r := make(map[string]any, len(campos)+3)
	for k, v := range campos {
		if !repassados[k] {
			continue
		}
		if numericos[k] && !reNumero.Match(v) {
			return nil, fmt.Errorf("%s deveria ser número", k)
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
