// Package telemetria publica medidas: texto do Prometheus e, se ligado, OTLP. Nunca leva texto de pedido.
package telemetria

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/mclovin137/Iris/internal/registro"
)

var limites = []float64{.05, .1, .25, .5, 1, 1.5, 2.5, 5, 10, 20, 60, 180}

type serie struct {
	total  int64
	soma   float64
	faixas []int64
}

func (s *serie) somar(v float64) {
	if s.faixas == nil {
		s.faixas = make([]int64, len(limites))
	}
	s.total++
	s.soma += v
	for i, l := range limites {
		if v <= l {
			s.faixas[i]++
		}
	}
}

// Metricas conta em memória. Os rótulos vêm da configuração, então a quantidade é limitada.
type Metricas struct {
	mu        sync.Mutex
	chamadas  map[string]int64
	trocas    map[string]int64
	tokens    map[string]int64
	duracao   map[string]*serie
	primeiro  map[string]*serie
	Destinos  []registro.Gravador
	Medidores func(io.Writer)
}

func NovasMetricas(destinos ...registro.Gravador) *Metricas {
	return &Metricas{chamadas: map[string]int64{}, trocas: map[string]int64{}, tokens: map[string]int64{},
		duracao: map[string]*serie{}, primeiro: map[string]*serie{}, Destinos: destinos}
}

// Gravar conta e repassa aos outros destinos.
func (m *Metricas) Gravar(c registro.Chamada) {
	m.mu.Lock()
	perfil := fmt.Sprintf("perfil=%q", c.Perfil)
	m.chamadas[fmt.Sprintf("%s,modelo=%q,resultado=%q,origem=%q", perfil, c.Modelo, c.Resultado, c.Origem)]++
	for _, t := range c.Tentativas {
		if t.Resultado != registro.OK && !strings.HasPrefix(t.Resultado, "removido:") {
			m.trocas[fmt.Sprintf("modelo=%q,motivo=%q", t.Modelo, t.Resultado)]++
		}
	}
	if c.Uso.Entrada != nil {
		m.tokens[perfil+`,tipo="entrada"`] += int64(*c.Uso.Entrada)
	}
	if c.Uso.Saida != nil {
		m.tokens[perfil+`,tipo="saida"`] += int64(*c.Uso.Saida)
	}
	de(m.duracao, perfil).somar(float64(c.TotalMS) / 1000)
	if c.PrimeiroTokenMS != nil {
		de(m.primeiro, perfil).somar(float64(*c.PrimeiroTokenMS) / 1000)
	}
	m.mu.Unlock()
	for _, d := range m.Destinos {
		d.Gravar(c)
	}
}

func de(m map[string]*serie, k string) *serie {
	if m[k] == nil {
		m[k] = &serie{}
	}
	return m[k]
}

// Escrever usa o formato de texto do Prometheus.
func (m *Metricas) Escrever(w io.Writer) {
	m.mu.Lock()
	contador(w, "iris_chamadas_total", "Pedidos por resultado", m.chamadas)
	contador(w, "iris_tentativas_falhas_total", "Tentativas que não serviram, por motivo", m.trocas)
	contador(w, "iris_tokens_total", "Tokens por perfil", m.tokens)
	histograma(w, "iris_duracao_segundos", "Tempo total do pedido", m.duracao)
	histograma(w, "iris_primeiro_token_segundos", "Tempo até o primeiro conteúdo", m.primeiro)
	m.mu.Unlock()
	if m.Medidores != nil {
		m.Medidores(w)
	}
}

func chaves[V any](m map[string]V) []string {
	r := make([]string, 0, len(m))
	for k := range m {
		r = append(r, k)
	}
	slices.Sort(r)
	return r
}

func contador(w io.Writer, nome, ajuda string, m map[string]int64) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n", nome, ajuda, nome)
	for _, k := range chaves(m) {
		fmt.Fprintf(w, "%s{%s} %d\n", nome, k, m[k])
	}
}

func histograma(w io.Writer, nome, ajuda string, m map[string]*serie) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s histogram\n", nome, ajuda, nome)
	for _, k := range chaves(m) {
		s := m[k]
		for i, l := range limites {
			fmt.Fprintf(w, "%s_bucket{%s,le=\"%g\"} %d\n", nome, k, l, s.faixas[i])
		}
		fmt.Fprintf(w, "%s_bucket{%s,le=\"+Inf\"} %d\n%s_sum{%s} %g\n%s_count{%s} %d\n", nome, k, s.total, nome, k, s.soma, nome, k, s.total)
	}
}
