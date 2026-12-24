package mascara

import (
	"strings"
	"testing"
	"time"
)

// Texto feito para atrasar a máscara não pode segurar o pedido.
func TestTempoComTextoHostil(t *testing.T) {
	const n = 50_000
	for nome, s := range map[string]string{
		"dígitos": strings.Repeat("1", n), "dígitos com espaço": strings.Repeat("1 ", n/2), "letras": strings.Repeat("a", n),
		"pontos": strings.Repeat("a.", n/2), "arroba": strings.Repeat("a@", n/2), "hífens": strings.Repeat("token-", n/6),
		"esquema": strings.Repeat("a:", n/2), "chaves": strings.Repeat("-----BEGIN PRIVATE KEY-----", n/27), "barra": strings.Repeat("a://b:", n/6),
		"palavra e aspas": strings.Repeat("token=\"", n/7),
	} {
		t0 := time.Now()
		Texto(s)
		if d := time.Since(t0); d > 2*time.Second {
			t.Errorf("%s: %s", nome, d)
		} else {
			t.Log(nome, d)
		}
	}
}
