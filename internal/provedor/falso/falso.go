// Package falso é um provedor de mentira, no formato da OpenAI, para testes, demonstração e carga.
// O nome do modelo escolhe o defeito.
package falso

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Nomes de modelo e o que cada um faz.
const (
	Bom      = "falso-bom"
	Lento    = "falso-lento"    // demora Demora antes do primeiro texto
	Vazio    = "falso-vazio"    // termina sem conteúdo
	Travado  = "falso-travado"  // aceita e nunca responde
	Cota     = "falso-429"      // erro 429 com Retry-After
	Fora     = "falso-500"      // erro 500
	Queda    = "falso-queda"    // cai depois de dois pedaços
	Recusado = "falso-400"      // recusa o pedido
	Eco      = "falso-eco"      // devolve a última mensagem, para conferir o mascaramento
	JSON     = "falso-json"     // devolve {"total": 3}
	Chamada  = "falso-chamada"  // devolve uma chamada de ferramenta
	Pensando = "falso-pensando" // só raciocínio, sem resposta
)

// Servidor registra o que recebeu, para os testes conferirem o que saiu da Íris.
type Servidor struct {
	Demora    time.Duration
	Intervalo time.Duration
	Pedacos   int
	mu        sync.Mutex
	recebidos []Recebido
	Cancelou  chan time.Time
}

type Recebido struct {
	Modelo string
	Corpo  string
	Chave  string
}

func Novo() *Servidor {
	return &Servidor{Demora: 300 * time.Millisecond, Pedacos: 5, Cancelou: make(chan time.Time, 1024)}
}

// Recebidos copia o histórico.
func (s *Servidor) Recebidos() []Recebido {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Recebido(nil), s.recebidos...)
}

func (s *Servidor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/models"):
		lista := []any{}
		for _, id := range []string{Bom, "models/" + Lento, Vazio, Travado, Cota, Fora, Queda, Recusado, Eco, JSON, Chamada, Pensando} {
			lista = append(lista, map[string]string{"id": id})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": lista})
	case strings.HasSuffix(r.URL.Path, "/embeddings"):
		s.vetor(w, r)
	case strings.HasSuffix(r.URL.Path, "/chat/completions"):
		s.conversa(w, r)
	default:
		http.NotFound(w, r)
	}
}

// vetor conta letras: textos parecidos ficam próximos, o que basta para testar.
func (s *Servidor) vetor(w http.ResponseWriter, r *http.Request) {
	var p struct{ Input string }
	_ = json.NewDecoder(r.Body).Decode(&p)
	v := make([]float32, 26)
	for _, c := range strings.ToLower(p.Input) {
		if c >= 'a' && c <= 'z' {
			v[c-'a']++
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"embedding": v}}})
}

func (s *Servidor) conversa(w http.ResponseWriter, r *http.Request) {
	var bruto json.RawMessage
	if json.NewDecoder(r.Body).Decode(&bruto) != nil {
		http.Error(w, "json", http.StatusBadRequest)
		return
	}
	var p struct {
		Model    string
		Stream   bool
		Messages []struct{ Content json.RawMessage }
	}
	_ = json.Unmarshal(bruto, &p)
	s.mu.Lock()
	if len(s.recebidos) < 10_000 {
		s.recebidos = append(s.recebidos, Recebido{p.Model, string(bruto), r.Header.Get("Authorization")})
	}
	s.mu.Unlock()

	texto, delta := "Resposta de teste da Íris.", "content"
	switch p.Model {
	case Cota:
		w.Header().Set("Retry-After", "7")
		http.Error(w, `{"error":"cota"}`, http.StatusTooManyRequests)
		return
	case Fora:
		http.Error(w, `{"error":"fora"}`, http.StatusInternalServerError)
		return
	case Recusado:
		http.Error(w, `{"error":"pedido"}`, http.StatusBadRequest)
		return
	case Travado:
		s.esperar(r, time.Hour)
		return
	case Lento:
		if !s.esperar(r, s.Demora) {
			return
		}
	case Vazio:
		texto = ""
	case Pensando:
		delta = "reasoning_content"
	case Eco:
		if n := len(p.Messages); n > 0 {
			_ = json.Unmarshal(p.Messages[n-1].Content, &texto)
		}
	case JSON:
		texto = `{"total": 3}`
	}
	if !p.Stream {
		m := map[string]any{"role": "assistant", delta: texto}
		if p.Model == Chamada {
			m = map[string]any{"role": "assistant", "content": nil, "tool_calls": ferramenta()}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "falso", "object": "chat.completion", "model": p.Model,
			"choices": []any{map[string]any{"index": 0, "message": m, "finish_reason": "stop"}}, "usage": uso()})
		return
	}
	s.fluxo(w, r, p.Model, delta, texto)
}

func (s *Servidor) fluxo(w http.ResponseWriter, r *http.Request, modelo, campo, texto string) {
	w.Header().Set("Content-Type", "text/event-stream")
	c := http.NewResponseController(w)
	mandar := func(delta map[string]any, fim any) {
		b, _ := json.Marshal(map[string]any{"id": "falso", "object": "chat.completion.chunk", "model": modelo,
			"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": fim}}})
		fmt.Fprintf(w, "data: %s\n\n", b)
		_ = c.Flush()
	}
	mandar(map[string]any{"role": "assistant", "content": ""}, nil)
	if modelo == Chamada {
		mandar(map[string]any{"tool_calls": ferramenta()}, nil)
	} else if texto != "" {
		letras, n := []rune(texto), max(1, s.Pedacos)
		for i := range n {
			if i > 0 && !s.esperar(r, s.Intervalo) {
				return
			}
			if modelo == Queda && i == 2 {
				panic(http.ErrAbortHandler)
			}
			mandar(map[string]any{campo: string(letras[i*len(letras)/n : (i+1)*len(letras)/n])}, nil)
		}
	}
	mandar(map[string]any{}, "stop")
	b, _ := json.Marshal(map[string]any{"object": "chat.completion.chunk", "choices": []any{}, "usage": uso()})
	fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", b)
}

func (s *Servidor) esperar(r *http.Request, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-r.Context().Done():
		select {
		case s.Cancelou <- time.Now():
		default:
		}
		return false
	}
}

func uso() map[string]any {
	return map[string]any{"prompt_tokens": 12, "completion_tokens": 8, "total_tokens": 20}
}

func ferramenta() []any {
	return []any{map[string]any{"index": 0, "id": "c1", "type": "function",
		"function": map[string]any{"name": "consultar", "arguments": `{"id":1}`}}}
}
