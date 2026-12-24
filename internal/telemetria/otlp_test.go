package telemetria

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mclovin137/Iris/internal/registro"
)

func chamada() registro.Chamada {
	return registro.Chamada{ID: registro.NovoID(), Perfil: "suporte", Modelo: "a", Inicio: time.Unix(1, 0), TotalMS: 5,
		Tentativas: []registro.Tentativa{{Modelo: "x", Resultado: "tempo"}, {Modelo: "a", Resultado: "ok"}}}
}

func TestReenvioUsaOsMesmosIDs(t *testing.T) {
	c := []registro.Chamada{chamada()}
	if !reflect.DeepEqual(Carga(c), Carga(c)) {
		t.Fatal("o mesmo pedido gerou IDs diferentes")
	}
	b, _ := json.Marshal(Carga(c))
	var x struct {
		ResourceSpans []struct {
			ScopeSpans []struct {
				Spans []struct{ TraceID, SpanID, ParentSpanID string }
			}
		}
	}
	if err := json.Unmarshal(b, &x); err != nil {
		t.Fatal(err)
	}
	s := x.ResourceSpans[0].ScopeSpans[0].Spans
	if len(s) != 3 || s[0].TraceID != c[0].ID || len(s[0].SpanID) != 16 || s[1].ParentSpanID != s[0].SpanID || s[1].SpanID == s[2].SpanID {
		t.Fatalf("%+v", s)
	}
}

func TestEnvioTentaDeNovoEDescarregaNoFim(t *testing.T) {
	var pedidos, spans atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if pedidos.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if json.Valid(b) && r.Header.Get("Authorization") == "Basic x" {
			spans.Add(1)
		}
	}))
	defer s.Close()
	o := NovoOTLP(s.URL, map[string]string{"Authorization": "Basic x"})
	o.Recuo = 5 * time.Millisecond
	ctx, cancelar := context.WithCancel(t.Context())
	fim := make(chan struct{})
	go func() { o.Rodar(ctx); close(fim) }()
	o.Gravar(chamada())
	for spans.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	cancelar()
	<-fim
	o.Gravar(chamada())
	o.Rodar(ctx)
	if spans.Load() != 2 || o.Perdidos() != 0 {
		t.Fatal(spans.Load(), o.Perdidos())
	}
}
