package telemetria

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/mclovin137/Iris/internal/registro"
)

// OTLP envia um trace por chamada em OTLP/HTTP JSON, o formato que o Langfuse e os coletores do
// OpenTelemetry aceitam. Os IDs saem do ID da chamada: reenviar atualiza o mesmo trace, sem duplicar.
type OTLP struct {
	URL        string
	Cabecalhos map[string]string
	http       *http.Client
	fila       chan registro.Chamada
	perdidos   atomic.Int64
	Recuo      time.Duration
}

func NovoOTLP(url string, cabecalhos map[string]string) *OTLP {
	return &OTLP{URL: url, Cabecalhos: cabecalhos, fila: make(chan registro.Chamada, 2048), Recuo: time.Second,
		http: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (o *OTLP) Gravar(c registro.Chamada) {
	select {
	case o.fila <- c:
	default:
		o.perdidos.Add(1)
	}
}

func (o *OTLP) Perdidos() int64 { return o.perdidos.Load() }

// Rodar envia em lotes até o contexto acabar, e então tenta mandar o que sobrou uma vez.
func (o *OTLP) Rodar(ctx context.Context) {
	for {
		var lote []registro.Chamada
		select {
		case c := <-o.fila:
			lote = append(lote, c)
		case <-ctx.Done():
		}
		espera := time.After(o.Recuo)
	juntar:
		for len(lote) < 100 {
			select {
			case c := <-o.fila:
				lote = append(lote, c)
			case <-espera:
				break juntar
			case <-ctx.Done():
				if len(o.fila) == 0 {
					break juntar
				}
			}
		}
		if len(lote) > 0 {
			o.mandar(ctx, lote)
		}
		if ctx.Err() != nil {
			return
		}
	}
}

func (o *OTLP) mandar(ctx context.Context, lote []registro.Chamada) {
	corpo, _ := json.Marshal(Carga(lote))
	var err error
	for i := range 3 {
		if err = o.enviar(context.WithoutCancel(ctx), corpo); err == nil {
			return
		}
		if ctx.Err() != nil {
			break
		}
		time.Sleep(o.Recuo << i)
	}
	o.perdidos.Add(int64(len(lote)))
	slog.Warn("telemetria não enviada", "quantidade", len(lote), "erro", err)
}

func (o *OTLP) enviar(ctx context.Context, corpo []byte) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, o.URL, bytes.NewReader(corpo))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	for k, v := range o.Cabecalhos {
		r.Header.Set(k, v)
	}
	resp, err := o.http.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.CopyN(io.Discard, resp.Body, 4<<10)
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

type attr struct {
	Key   string         `json:"key"`
	Value map[string]any `json:"value"`
}

func texto(k, v string) attr { return attr{k, map[string]any{"stringValue": v}} }

type span struct {
	TraceID string         `json:"traceId"`
	SpanID  string         `json:"spanId"`
	Pai     string         `json:"parentSpanId,omitempty"`
	Nome    string         `json:"name"`
	Tipo    int            `json:"kind"`
	Inicio  string         `json:"startTimeUnixNano"`
	Fim     string         `json:"endTimeUnixNano"`
	Attrs   []attr         `json:"attributes"`
	Status  map[string]int `json:"status"`
}

func spanID(partes ...string) string {
	h := sha256.New()
	for _, p := range partes {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// Carga converte as chamadas em spans: um da chamada e um por tentativa.
func Carga(cs []registro.Chamada) map[string]any {
	spans := []span{}
	for _, c := range cs {
		raiz := spanID(c.ID, "chamada")
		fim := c.Inicio.Add(time.Duration(c.TotalMS) * time.Millisecond)
		a := []attr{texto("langfuse.trace.name", c.Perfil), texto("langfuse.observation.metadata.cliente", c.Cliente),
			texto("langfuse.observation.metadata.versao", c.Versao), texto("langfuse.observation.metadata.resultado", c.Resultado),
			texto("langfuse.observation.metadata.origem", c.Origem)}
		if c.Modelo != "" {
			a = append(a, texto("langfuse.observation.type", "generation"), texto("gen_ai.request.model", c.Modelo))
			uso := map[string]int{}
			for k, n := range map[string]*int{"input": c.Uso.Entrada, "output": c.Uso.Saida, "cache_read_input_tokens": c.Uso.CacheLeitura} {
				if n != nil {
					uso[k] = *n
				}
			}
			b, _ := json.Marshal(uso)
			a = append(a, texto("langfuse.observation.usage_details", string(b)),
				texto("langfuse.observation.metadata.tokens_estimados", strconv.FormatBool(c.TokensEstimados)))
		}
		if c.CustoUSD != nil {
			a = append(a, texto("langfuse.observation.cost_details", fmt.Sprintf(`{"total":%g}`, *c.CustoUSD)))
		}
		if c.PrimeiroTokenMS != nil {
			t := c.Inicio.Add(time.Duration(*c.PrimeiroTokenMS) * time.Millisecond)
			a = append(a, texto("langfuse.observation.completion_start_time", t.UTC().Format(time.RFC3339Nano)))
		}
		estado := 1
		if c.Resultado == registro.Falhou || c.Resultado == registro.Interrompido {
			estado = 2
		}
		spans = append(spans, span{c.ID, raiz, "", "chamada", 2, nanos(c.Inicio), nanos(fim), a, map[string]int{"code": estado}})
		for i, t := range c.Tentativas {
			spans = append(spans, span{c.ID, spanID(c.ID, "tentativa", strconv.Itoa(i)), raiz, "tentativa-" + strconv.Itoa(i+1), 3,
				nanos(c.Inicio), nanos(c.Inicio.Add(time.Duration(t.DuracaoMS) * time.Millisecond)),
				[]attr{texto("gen_ai.request.model", t.Modelo), texto("iris.resultado", t.Resultado)}, map[string]int{"code": 1}})
		}
	}
	return map[string]any{"resourceSpans": []any{map[string]any{
		"resource":   map[string]any{"attributes": []attr{texto("service.name", "iris")}},
		"scopeSpans": []any{map[string]any{"scope": map[string]string{"name": "iris"}, "spans": spans}}}}}
}

func nanos(t time.Time) string { return strconv.FormatInt(t.UnixNano(), 10) }
