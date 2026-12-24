// Comando carga mede quanto a Íris acrescenta: o mesmo pedido, alternado, direto no provedor falso e
// pela Íris. A diferença do tempo até o primeiro conteúdo é a sobrecarga.
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"
)

func main() {
	direto := flag.String("direto", "http://127.0.0.1:9999/v1", "provedor falso")
	iris := flag.String("iris", "http://127.0.0.1:8088/v1", "Íris")
	perfil := flag.String("perfil", "suporte", "perfil")
	n := flag.Int("n", 5000, "pedidos por caminho")
	c := flag.Int("c", 10, "clientes simultâneos")
	pausa := flag.Duration("pausa", 5*time.Millisecond, "pausa de cada cliente entre pedidos")
	limite := flag.Duration("limite", 5*time.Millisecond, "sobrecarga máxima no p99")
	flag.Parse()
	chave := os.Getenv("IRIS_CHAVE")

	h := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: *c * 2}, Timeout: 30 * time.Second}
	pedir := func(url, modelo string) (time.Duration, error) {
		corpo := fmt.Sprintf(`{"model":%q,"stream":true,"messages":[{"role":"user","content":"Onde está a entrega do pedido 4512?"}]}`, modelo)
		r, _ := http.NewRequest("POST", url+"/chat/completions", bytes.NewBufferString(corpo))
		r.Header.Set("Authorization", "Bearer "+chave)
		t := time.Now()
		resp, err := h.Do(r)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return 0, fmt.Errorf("status %d", resp.StatusCode)
		}
		var primeiro time.Duration
		s := bufio.NewScanner(resp.Body)
		for s.Scan() {
			if primeiro == 0 && bytes.Contains(s.Bytes(), []byte("Resp")) {
				primeiro = time.Since(t)
			}
		}
		if primeiro == 0 {
			return 0, fmt.Errorf("resposta sem conteúdo do modelo")
		}
		return primeiro, s.Err()
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	tempos := map[string][]time.Duration{}
	erros := 0
	for w := range *c {
		wg.Go(func() {
			for i := range *n / *c * 2 {
				nome, url, modelo := "direto", *direto, "falso-bom"
				if (i+w)%2 == 0 {
					nome, url, modelo = "iris", *iris, *perfil
				}
				d, err := pedir(url, modelo)
				mu.Lock()
				if err != nil {
					erros++
					if erros == 1 {
						fmt.Fprintln(os.Stderr, nome, err)
					}
				} else {
					tempos[nome] = append(tempos[nome], d)
				}
				mu.Unlock()
				time.Sleep(*pausa)
			}
		})
	}
	wg.Wait()
	p := func(nome string, q float64) time.Duration {
		v := tempos[nome]
		if len(v) == 0 {
			return 0
		}
		slices.Sort(v)
		return v[int(q*float64(len(v)-1))]
	}
	for _, nome := range []string{"direto", "iris"} {
		fmt.Printf("%-7s n=%d p50=%s p95=%s p99=%s\n", nome, len(tempos[nome]), p(nome, .5), p(nome, .95), p(nome, .99))
	}
	extra := p("iris", .99) - p("direto", .99)
	fmt.Printf("sobrecarga: p50=%s p99=%s (limite %s), erros=%d\n", p("iris", .5)-p("direto", .5), extra, *limite, erros)
	if erros > 0 || extra > *limite || len(tempos["iris"]) == 0 {
		os.Exit(1)
	}
}
