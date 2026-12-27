// Comando iris: o gateway e suas ferramentas de linha de comando.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mclovin137/Iris/internal/perfil"
	"github.com/mclovin137/Iris/internal/provedor/falso"
)

const versao = "0.1.0"

const ajuda = `iris — gateway de IA

  iris servir                       atende os pedidos
  iris validar <arquivo.yaml>       confere uma configuração
  iris chave criar -cliente c -tipo produto -perfis suporte [-webhook url] [-dias 90]
  iris chave revogar -cliente c [-antigas]
  iris chave listar
  iris falso [-endereco 127.0.0.1:9999]   provedor de mentira, para testes
  iris sonda                        confere /pronto (usado pelo contêiner)

As variáveis de ambiente estão em .env.example.
`

func main() {
	ctx, parar := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer parar()
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if err := rodar(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
}

func rodar(ctx context.Context, args []string) error {
	if len(args) == 0 {
		fmt.Print(ajuda)
		return nil
	}
	switch args[0] {
	case "servir":
		return servir(ctx, lerAmbiente())
	case "validar":
		if len(args) != 2 {
			return errors.New("uso: iris validar <arquivo.yaml>")
		}
		c, err := perfil.LerArquivo(args[1])
		if err != nil {
			return err
		}
		fmt.Printf("válido: versão %s, perfis %s\n", c.Hash, strings.Join(c.Nomes(), ", "))
		return nil
	case "chave":
		return chave(ctx, lerAmbiente(), args[1:])
	case "falso":
		f := flag.NewFlagSet("falso", flag.ContinueOnError)
		end := f.String("endereco", "127.0.0.1:9999", "onde escutar")
		demora := f.Duration("demora", 300*time.Millisecond, "atraso do modelo lento")
		intervalo := f.Duration("intervalo", 0, "tempo entre pedaços")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		s := falso.Novo()
		s.Demora, s.Intervalo = *demora, *intervalo
		return escutar(ctx, &http.Server{Addr: *end, Handler: s, ReadHeaderTimeout: 5 * time.Second})
	case "sonda":
		c := &http.Client{Timeout: 3 * time.Second}
		_, porta, _ := strings.Cut(lerAmbiente().Endereco, ":")
		r, err := c.Get("http://127.0.0.1:" + porta + "/pronto")
		if err != nil {
			return err
		}
		defer r.Body.Close()
		if r.StatusCode != 200 {
			return fmt.Errorf("status %d", r.StatusCode)
		}
		return nil
	case "-h", "--help", "ajuda":
		fmt.Print(ajuda)
		return nil
	}
	return fmt.Errorf("comando desconhecido: %s", args[0])
}
