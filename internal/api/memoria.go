package api

import (
	"net/http"
	"sync"
)

// Tetos da soma dos corpos em atendimento. Cada byte lido custa cerca de cinco no processo, e o
// contêiner tem 256 MB. Corpo pequeno tem faixa própria, para os grandes não barrarem uma conversa
// comum, e um cliente só ocupa metade de cada faixa.
const (
	corpoPequeno   = 64 << 10
	tetoPequenos   = 8 << 20
	tetoGrandes    = 16 << 20
	partePorPessoa = 2
)

type faixa struct {
	total      int64
	porCliente map[string]int64
}

type memoria struct {
	mu               sync.Mutex
	pequenos, demais faixa
}

// reservar separa o tamanho declarado, ou o máximo se ele não vier, antes de ler o corpo.
func (m *memoria) reservar(w http.ResponseWriter, r *http.Request, limite int64) (func(), bool) {
	n := r.ContentLength
	if n > limite {
		falhar(w, 413, "corpo_grande", "o pedido passa do tamanho permitido")
		return nil, false
	}
	if n < 0 {
		n = limite
	}
	f, teto, nome := &m.demais, int64(tetoGrandes), cliente(r).Nome
	if n <= corpoPequeno {
		f, teto = &m.pequenos, tetoPequenos
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if f.porCliente == nil {
		f.porCliente = map[string]int64{}
	}
	if f.total+n > teto || f.porCliente[nome]+n > teto/partePorPessoa {
		w.Header().Set("Retry-After", "1")
		falhar(w, 503, "ocupado", "há pedidos grandes demais em andamento; tente de novo")
		return nil, false
	}
	f.total += n
	f.porCliente[nome] += n
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		f.total -= n
		if f.porCliente[nome] -= n; f.porCliente[nome] == 0 {
			delete(f.porCliente, nome)
		}
	}, true
}
