// Package provedor fala com os modelos pelo formato da OpenAI, que Ollama, Workers AI, Groq e Gemini
// aceitam. Não decide nova tentativa: devolve um erro classificado.
package provedor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mclovin137/Iris/internal/custo"
	"github.com/mclovin137/Iris/internal/perfil"
)

// Tipos de erro de um provedor.
const (
	Tempo        = "tempo"
	Vazio        = "vazio"
	Cota         = "cota"
	Indisponivel = "indisponivel"
	Recusado     = "recusado"   // o provedor não aceitou o pedido (400, 413, 422)
	Credencial   = "credencial" // chave ou nome de modelo errado (401, 403, 404)
	Interrompido = "interrompido"
)

// Erro nunca carrega o corpo da resposta: provedores costumam repetir o texto do pedido nele.
type Erro struct {
	Tipo    string
	Status  int
	Esperar time.Duration
	Uso     custo.Uso
	causa   error
}

func (e *Erro) Error() string { return fmt.Sprintf("provedor: %s (status %d)", e.Tipo, e.Status) }
func (e *Erro) Unwrap() error { return e.causa }

const (
	maxResposta = 2 << 20
	maxLinha    = 1 << 20
)

// Clientes reaproveita conexões por provedor.
type Clientes struct {
	mu sync.Mutex
	m  map[string]*http.Client
}

func NovosClientes() *Clientes { return &Clientes{m: map[string]*http.Client{}} }

func (c *Clientes) de(p perfil.Provedor) *http.Client {
	tipo := "externo"
	if perfil.Loopback(p.URL) {
		tipo = "loopback"
	} else if p.Interno {
		tipo = "interno"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.m[tipo]
	if h == nil {
		d := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
		t := &http.Transport{MaxIdleConnsPerHost: 64, IdleConnTimeout: 90 * time.Second,
			ForceAttemptHTTP2: true, TLSHandshakeTimeout: 5 * time.Second, DisableCompression: true}
		if tipo == "externo" {
			t.Proxy = http.ProxyFromEnvironment
		} else {
			// Barreira na conexão: mesmo que o DNS mude, um provedor local não alcança endereço público.
			d.Control = SoEnderecoPrivado
		}
		t.DialContext = d.DialContext
		h = &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}
		c.m[tipo] = h
	}
	return h
}

// SoEnderecoPrivado é um Control de net.Dialer que recusa endereço público.
func SoEnderecoPrivado(_, endereco string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(endereco)
	if err != nil {
		return err
	}
	if ip := ap.Addr().Unmap(); !ip.IsLoopback() && !ip.IsPrivate() {
		return errors.New("provedor local resolveu para endereço público")
	}
	return nil
}

// Chave lê a credencial do ambiente; ok falso quando o provedor exige chave e ela não existe.
func Chave(p perfil.Provedor) (string, bool) {
	if p.Incompleto {
		return "", false
	}
	if p.ChaveEnv == "" {
		return "", true
	}
	v := os.Getenv(p.ChaveEnv)
	return v, v != ""
}

func (c *Clientes) pedir(ctx context.Context, p perfil.Provedor, metodo, caminho string, corpo []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, metodo, strings.TrimRight(p.URL, "/")+caminho, bytes.NewReader(corpo))
	if err != nil {
		return nil, &Erro{Tipo: Indisponivel, causa: err}
	}
	req.Header.Set("Content-Type", "application/json")
	if k, _ := Chave(p); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	r, err := c.de(p).Do(req)
	if err != nil {
		return nil, &Erro{Tipo: Indisponivel, causa: err}
	}
	if r.StatusCode == http.StatusOK {
		return r, nil
	}
	defer r.Body.Close()
	_, _ = io.CopyN(io.Discard, r.Body, 64<<10)
	e := &Erro{Status: r.StatusCode, Tipo: Indisponivel}
	switch r.StatusCode {
	case 429:
		e.Tipo, e.Esperar = Cota, esperar(r.Header.Get("Retry-After"))
	case 400, 413, 422:
		e.Tipo = Recusado
	case 401, 403, 404:
		e.Tipo = Credencial
	}
	return nil, e
}

func esperar(v string) time.Duration {
	d := time.Minute
	if s, err := strconv.ParseFloat(v, 64); err == nil {
		d = time.Duration(s * float64(time.Second))
	} else if t, err := http.ParseTime(v); err == nil {
		d = time.Until(t)
	}
	return min(max(d, time.Second), time.Hour)
}

type usoCru struct {
	Entrada  *int `json:"prompt_tokens"`
	Saida    *int `json:"completion_tokens"`
	Detalhes *struct {
		Cache *int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

func (u *usoCru) uso() custo.Uso {
	if u == nil {
		return custo.Uso{}
	}
	zero := 0
	r := custo.Uso{Entrada: u.Entrada, Saida: u.Saida, CacheLeitura: &zero, CacheEscrita: &zero}
	// A OpenAI conta o cache dentro da entrada; a tabela de preços cobra os dois à parte.
	if u.Detalhes != nil && u.Detalhes.Cache != nil && u.Entrada != nil && *u.Detalhes.Cache <= *u.Entrada {
		n := *u.Entrada - *u.Detalhes.Cache
		r.Entrada, r.CacheLeitura = &n, u.Detalhes.Cache
	}
	return r
}

type mensagem struct {
	Content   json.RawMessage   `json:"content"`
	Refusal   string            `json:"refusal"`
	ToolCalls []json.RawMessage `json:"tool_calls"`
}

func (m mensagem) texto() string {
	var s string
	if json.Unmarshal(m.Content, &s) != nil {
		return string(m.Content)
	}
	return s
}

func (m mensagem) temConteudo() bool {
	c := bytes.TrimSpace(m.Content)
	cheio := len(c) > 0 && !bytes.Equal(c, []byte("null")) && !bytes.Equal(c, []byte("[]")) && m.texto() != ""
	return cheio || m.Refusal != "" || len(m.ToolCalls) > 0
}

type escolha struct {
	Delta   mensagem `json:"delta"`
	Message mensagem `json:"message"`
	Fim     *string  `json:"finish_reason"`
}

type corpoCru struct {
	Choices []escolha       `json:"choices"`
	Usage   *usoCru         `json:"usage"`
	Error   json.RawMessage `json:"error"`
}

// Resposta é a resposta inteira, sem streaming.
type Resposta struct {
	Corpo       []byte
	Texto       string
	Ferramentas bool
	Uso         custo.Uso
}

// Inteira pede a resposta completa. Resposta sem conteúdo é erro, não sucesso.
func (c *Clientes) Inteira(ctx context.Context, p perfil.Provedor, corpo []byte) (*Resposta, error) {
	r, err := c.pedir(ctx, p, http.MethodPost, "/chat/completions", corpo)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, maxResposta+1))
	if err != nil || len(b) > maxResposta {
		return nil, &Erro{Tipo: Indisponivel, Status: 200, causa: err}
	}
	var x corpoCru
	if json.Unmarshal(b, &x) != nil || temErro(x.Error) {
		return nil, &Erro{Tipo: Indisponivel, Status: 200}
	}
	if len(x.Choices) == 0 || !x.Choices[0].Message.temConteudo() {
		return nil, &Erro{Tipo: Vazio, Status: 200, Uso: x.Usage.uso()}
	}
	m := x.Choices[0].Message
	return &Resposta{Corpo: b, Texto: m.texto(), Ferramentas: len(m.ToolCalls) > 0, Uso: x.Usage.uso()}, nil
}

func temErro(e json.RawMessage) bool { return len(e) > 0 && !bytes.Equal(e, []byte("null")) }

// Evento é um pedaço do streaming.
type Evento struct {
	Dados       []byte
	TemConteudo bool
	SoUso       bool
	Letras      int
}

// Fluxo lê o streaming do provedor.
type Fluxo struct {
	corpo io.ReadCloser
	r     *bufio.Reader
	fim   bool
	// Uso é preenchido quando o provedor informa.
	Uso custo.Uso
}

// Abrir começa o streaming. O primeiro conteúdo ainda não chegou.
func (c *Clientes) Abrir(ctx context.Context, p perfil.Provedor, corpo []byte) (*Fluxo, error) {
	r, err := c.pedir(ctx, p, http.MethodPost, "/chat/completions", corpo)
	if err != nil {
		return nil, err
	}
	return &Fluxo{corpo: r.Body, r: bufio.NewReaderSize(r.Body, 8<<10)}, nil
}

func (f *Fluxo) Fechar() { _ = f.corpo.Close() }

// Proximo devolve io.EOF só quando o provedor terminou de verdade; queda no meio é erro.
func (f *Fluxo) Proximo() (Evento, error) {
	for {
		linha, err := lerLinha(f.r)
		dados, ehDados := bytes.CutPrefix(linha, []byte("data:"))
		if ehDados {
			dados = bytes.TrimSpace(dados)
			if bytes.Equal(dados, []byte("[DONE]")) {
				return Evento{}, io.EOF
			}
			if len(dados) > 0 {
				return f.evento(dados)
			}
		}
		if err == io.EOF && f.fim {
			return Evento{}, io.EOF
		}
		if err != nil {
			return Evento{}, &Erro{Tipo: Interrompido, Status: 200, causa: err}
		}
	}
}

func (f *Fluxo) evento(dados []byte) (Evento, error) {
	var x corpoCru
	if json.Unmarshal(dados, &x) != nil || temErro(x.Error) {
		return Evento{}, &Erro{Tipo: Interrompido, Status: 200}
	}
	if x.Usage != nil {
		f.Uso = x.Usage.uso()
	}
	e := Evento{Dados: dados, SoUso: len(x.Choices) == 0 && x.Usage != nil}
	for _, c := range x.Choices {
		e.TemConteudo = e.TemConteudo || c.Delta.temConteudo()
		e.Letras += len(c.Delta.Content)
		for _, t := range c.Delta.ToolCalls {
			e.Letras += len(t)
		}
		f.fim = f.fim || c.Fim != nil
	}
	return e, nil
}

func lerLinha(r *bufio.Reader) ([]byte, error) {
	var tudo []byte
	for {
		parte, err := r.ReadSlice('\n')
		tudo = append(tudo, parte...)
		if len(tudo) > maxLinha {
			return nil, errors.New("linha longa demais no streaming")
		}
		if err != bufio.ErrBufferFull {
			return tudo, err
		}
	}
}

// Modelos lista os nomes que o provedor oferece, para a verificação diária.
func (c *Clientes) Modelos(ctx context.Context, p perfil.Provedor) (map[string]bool, error) {
	r, err := c.pedir(ctx, p, http.MethodGet, "/models", nil)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	var x struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxResposta)).Decode(&x); err != nil {
		return nil, &Erro{Tipo: Indisponivel, Status: 200, causa: err}
	}
	nomes := map[string]bool{}
	for _, m := range x.Data {
		nomes[strings.TrimPrefix(m.ID, "models/")] = true // o Gemini usa esse prefixo
	}
	return nomes, nil
}

// Vetor pede o vetor de um texto, para o cache por semelhança.
func (c *Clientes) Vetor(ctx context.Context, p perfil.Provedor, modelo, texto string) ([]float32, error) {
	corpo, err := json.Marshal(map[string]any{"model": modelo, "input": texto})
	if err != nil {
		return nil, err
	}
	r, err := c.pedir(ctx, p, http.MethodPost, "/embeddings", corpo)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	var x struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, maxResposta)).Decode(&x) != nil || len(x.Data) == 0 || len(x.Data[0].Embedding) == 0 {
		return nil, &Erro{Tipo: Vazio, Status: 200}
	}
	return x.Data[0].Embedding, nil
}
