// Package cache guarda respostas em memória, só de perguntas que quem chama marcou como gerais.
// Nada vai para disco.
package cache

import (
	"container/list"
	"crypto/sha256"
	"math"
	"sync"
	"time"
)

type item struct {
	chave string
	grupo string
	vetor []float32
	texto string
	ate   time.Time
}

// Cache tem limite de itens e descarta o usado há mais tempo.
type Cache struct {
	Max int
	// MaxBytes limita a soma dos textos e vetores.
	MaxBytes int
	Agora    func() time.Time

	mu    sync.Mutex
	ordem *list.List
	m     map[string]*list.Element
	bytes int
}

func (i *item) tamanho() int { return len(i.chave) + len(i.grupo) + 4*len(i.vetor) + len(i.texto) }

func Novo(limite, maxBytes int) *Cache {
	return &Cache{Max: limite, MaxBytes: maxBytes, Agora: time.Now, ordem: list.New(), m: map[string]*list.Element{}}
}

// Chave separa por cliente, perfil e versão: um sistema nunca lê a resposta de outro.
func Chave(cliente, perfil, versao string, corpo []byte) string {
	h := sha256.New()
	for _, s := range []string{cliente, perfil, versao} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	h.Write(corpo)
	return string(h.Sum(nil))
}

func (c *Cache) Ler(chave string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[chave]
	if !ok {
		return "", false
	}
	i := e.Value.(*item)
	if !c.Agora().Before(i.ate) {
		c.tirar(e)
		return "", false
	}
	c.ordem.MoveToFront(e)
	return i.texto, true
}

// Parecido procura no mesmo grupo a resposta com maior semelhança acima do mínimo.
func (c *Cache) Parecido(grupo string, vetor []float32, minimo float64) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	agora, texto, achou := c.Agora(), "", false
	for e := c.ordem.Front(); e != nil; e = e.Next() {
		i := e.Value.(*item)
		if i.grupo != grupo || i.vetor == nil || !agora.Before(i.ate) {
			continue
		}
		if s := semelhanca(i.vetor, vetor); s >= minimo {
			minimo, texto, achou = s, i.texto, true
		}
	}
	return texto, achou
}

func (c *Cache) Guardar(chave, grupo string, vetor []float32, texto string, por time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[chave]; ok {
		c.tirar(e)
	}
	novo := &item{chave, grupo, vetor, texto, c.Agora().Add(por)}
	c.m[chave] = c.ordem.PushFront(novo)
	c.bytes += novo.tamanho()
	for c.ordem.Len() > c.Max || c.bytes > c.MaxBytes {
		c.tirar(c.ordem.Back())
	}
}

func (c *Cache) tirar(e *list.Element) {
	c.ordem.Remove(e)
	c.bytes -= e.Value.(*item).tamanho()
	delete(c.m, e.Value.(*item).chave)
}

func semelhanca(a, b []float32) float64 {
	if len(a) != len(b) {
		return 0
	}
	var ab, aa, bb float64
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		ab, aa, bb = ab+x*y, aa+x*x, bb+y*y
	}
	if aa == 0 || bb == 0 {
		return 0
	}
	return ab / math.Sqrt(aa*bb)
}
