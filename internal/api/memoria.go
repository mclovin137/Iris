package api

import (
	"net/http"
	"sync"
)

// maxEmMemoria limita a soma dos corpos em atendimento. Cada byte lido custa cerca de cinco no
// processo, e o contêiner tem 256 MB.
const maxEmMemoria = 16 << 20

type memoria struct {
	mu  sync.Mutex
	uso int64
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
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.uso+n > maxEmMemoria {
		w.Header().Set("Retry-After", "1")
		falhar(w, 503, "ocupado", "há pedidos grandes demais em andamento; tente de novo")
		return nil, false
	}
	m.uso += n
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.uso -= n
	}, true
}
