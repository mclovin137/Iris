package mascara

import (
	"strings"
	"testing"
	"time"
)

// Texto feito para atrasar a máscara não pode custar o quadrado do tamanho. Compara o tempo de um texto
// com o de outro quatro vezes maior: perto de 4 é linear, perto de 16 é quadrático. Não usa tempo
// absoluto, que varia com a máquina.
func TestTempoComTextoHostil(t *testing.T) {
	const n = 10_000
	menor := func(s string) time.Duration {
		m := time.Hour
		for range 3 {
			t0 := time.Now()
			Texto(s)
			m = min(m, time.Since(t0))
		}
		return m
	}
	for nome, pedaco := range map[string]string{
		"dígitos": "1", "dígitos com espaço": "1 ", "letras": "a", "pontos": "a.", "arroba": "a@", "hífens": "token-",
		"esquema": "a:", "chaves": "-----BEGIN PRIVATE KEY-----", "barra": "a://b:", "palavra e aspas": "token=\"",
	} {
		k := n / len(pedaco)
		if r := float64(menor(strings.Repeat(pedaco, 4*k))) / float64(menor(strings.Repeat(pedaco, k))); r > 10 {
			t.Errorf("%s: texto 4 vezes maior custou %.1f vezes mais", nome, r)
		}
	}
}
