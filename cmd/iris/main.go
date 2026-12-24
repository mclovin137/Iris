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
	"text/tabwriter"
	"time"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/banco"
	"github.com/mclovin137/Iris/internal/job"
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

func chave(ctx context.Context, amb ambiente, args []string) error {
	if len(args) == 0 {
		return errors.New("uso: iris chave criar|revogar|listar")
	}
	f := flag.NewFlagSet("chave", flag.ContinueOnError)
	nome := f.String("cliente", "", "nome do sistema")
	tipo := f.String("tipo", acesso.Produto, "produto, leitura ou operacao")
	perfis := f.String("perfis", "", "perfis permitidos, separados por vírgula")
	webhook := f.String("webhook", "", "endereço que recebe o resultado dos jobs")
	antigas := f.Bool("antigas", false, "ao revogar, mantém a chave mais nova")
	dias := f.Int("dias", 0, "validade em dias; 0 não expira")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	cfg, err := perfil.LerArquivo(amb.Config)
	if err != nil {
		return err
	}
	var repo *banco.Postgres
	if amb.BancoURL != "" {
		if repo, err = banco.AbrirPostgres(ctx, amb.BancoURL); err != nil {
			return err
		}
		defer repo.Fechar()
	}
	if args[0] != "listar" && !acesso.ReCliente.MatchString(*nome) {
		return errors.New("informe -cliente com letras minúsculas, números e hífen")
	}
	switch args[0] {
	case "criar":
		c := acesso.Cliente{Nome: *nome, Tipo: *tipo, Webhook: *webhook}
		if *dias > 0 {
			t := time.Now().AddDate(0, 0, *dias)
			c.ExpiraEm = &t
		}
		return criarChave(ctx, amb, cfg, repo, c, *perfis)
	case "revogar":
		if repo == nil {
			return errors.New("sem banco, apague o cliente do arquivo IRIS_CLIENTES e reinicie")
		}
		n, err := repo.RevogarCliente(ctx, *nome, *antigas)
		if err == nil && n == 0 {
			err = acesso.ErrAusente
		}
		if err == nil {
			fmt.Printf("%d chave(s) revogada(s); deixam de valer em até 5 segundos\n", n)
		}
		return err
	case "listar":
		if repo == nil {
			return errors.New("sem banco, os clientes estão no arquivo IRIS_CLIENTES")
		}
		cs, err := repo.ListarClientes(ctx)
		if err != nil {
			return err
		}
		t := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(t, "CLIENTE\tTIPO\tPERFIS\tSITUAÇÃO")
		for _, c := range cs {
			s := "ativa"
			if c.Revogada {
				s = "revogada"
			} else if c.ExpiraEm != nil && time.Now().After(*c.ExpiraEm) {
				s = "expirada"
			}
			fmt.Fprintf(t, "%s\t%s\t%s\t%s\n", c.Nome, c.Tipo, strings.Join(c.Perfis, ","), s)
		}
		return t.Flush()
	}
	return fmt.Errorf("subcomando desconhecido: %s", args[0])
}

func criarChave(ctx context.Context, amb ambiente, cfg *perfil.Config, repo *banco.Postgres, c acesso.Cliente, perfis string) error {
	switch c.Tipo {
	case acesso.Produto:
		for _, p := range strings.Split(perfis, ",") {
			nome, _, ok := cfg.Perfil(strings.TrimSpace(p))
			if !ok {
				return fmt.Errorf("perfil %q não existe na configuração", p)
			}
			c.Perfis = append(c.Perfis, nome)
		}
	case acesso.Leitura, acesso.Operacao:
		if perfis != "" || c.Webhook != "" {
			return errors.New("só chave de produto tem perfis e webhook")
		}
	default:
		return errors.New("tipo deve ser produto, leitura ou operacao")
	}
	ent := job.NovoEntregador([]byte(amb.SegredoWebhook), func() []string { return cfg.HostsWebhook }, amb.WebhookInterno)
	if c.Webhook != "" {
		if len(amb.SegredoWebhook) < job.MinSegredo {
			return errors.New("defina IRIS_SEGREDO_WEBHOOK com pelo menos 32 caracteres")
		}
		if err := ent.Conferir(c.Webhook); err != nil {
			return fmt.Errorf("%w: use https e inclua o host em hosts_webhook", err)
		}
	}
	valor, hash := acesso.NovaChave()
	if repo != nil {
		if err := repo.CriarCliente(ctx, c, hash); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(os.Stderr, "Sem banco: acrescente em IRIS_CLIENTES\n\n  - chave_hash: %s\n    nome: %s\n    tipo: %s\n    perfis: [%s]\n\n",
			hash, c.Nome, c.Tipo, strings.Join(c.Perfis, ", "))
	}
	fmt.Fprintln(os.Stderr, "Guarde agora; a chave não aparece de novo.")
	fmt.Println(valor)
	if c.Webhook != "" {
		fmt.Fprintln(os.Stderr, "Segredo para conferir a assinatura do webhook:")
		fmt.Println(ent.SegredoDe(c.Nome))
	}
	return nil
}
