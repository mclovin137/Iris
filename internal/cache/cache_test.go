package cache

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestLimites(t *testing.T) {
	agora := time.Unix(0, 0)
	c := Novo(100, 10_000)
	c.Agora = func() time.Time { return agora }
	for i := range 50 {
		c.Guardar(fmt.Sprint(i), "", nil, strings.Repeat("x", 1000), time.Minute)
	}
	if c.bytes > c.MaxBytes || c.ordem.Len() != len(c.m) || c.ordem.Len() > 10 {
		t.Fatal(c.bytes, c.ordem.Len())
	}
	if _, ok := c.Ler("49"); !ok {
		t.Fatal("o mais novo deveria ficar")
	}
	agora = agora.Add(time.Minute)
	if _, ok := c.Ler("49"); ok {
		t.Fatal("venceu e continuou valendo")
	}
	c.Guardar("grande", "", nil, strings.Repeat("x", 20_000), time.Minute)
	if c.bytes != 0 || len(c.m) != 0 {
		t.Fatal("item maior que o limite não pode ficar", c.bytes)
	}
}
