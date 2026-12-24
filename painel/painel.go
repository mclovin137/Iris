// Package painel serve a tela de operação, só leitura.
package painel

import (
	"embed"
	"net/http"

	"github.com/mclovin137/Iris/design"
)

//go:embed index.html painel.js painel.css
var arquivos embed.FS

// Handler serve a página e o padrão visual. A política de conteúdo não aceita script de fora.
func Handler() http.Handler {
	m := http.NewServeMux()
	m.Handle("GET /design/", http.StripPrefix("/design/", http.FileServerFS(design.Arquivos)))
	m.Handle("GET /", http.FileServerFS(arquivos))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; form-action 'none'; frame-ancestors 'none'; base-uri 'none'")
		if r.URL.Path == "" {
			r.URL.Path = "/"
		} else if r.URL.Path[0] != '/' {
			r.URL.Path = "/" + r.URL.Path
		}
		m.ServeHTTP(w, r)
	})
}
