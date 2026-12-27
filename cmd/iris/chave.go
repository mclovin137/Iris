package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/banco"
	"github.com/mclovin137/Iris/internal/job"
	"github.com/mclovin137/Iris/internal/perfil"
)

type opcoesChave struct {
	nome, tipo, perfis, webhook string
	antigas                     bool
	dias                        int
}

func lerOpcoesChave(args []string) (o opcoesChave, err error) {
	f := flag.NewFlagSet("chave", flag.ContinueOnError)
	f.StringVar(&o.nome, "cliente", "", "nome do sistema")
	f.StringVar(&o.tipo, "tipo", acesso.Produto, "produto, leitura ou operacao")
	f.StringVar(&o.perfis, "perfis", "", "perfis permitidos, separados por vírgula")
	f.StringVar(&o.webhook, "webhook", "", "endereço que recebe o resultado dos jobs")
	f.BoolVar(&o.antigas, "antigas", false, "ao revogar, mantém a chave mais nova")
	f.IntVar(&o.dias, "dias", 0, "validade em dias; 0 não expira")
	return o, f.Parse(args)
}

func chave(ctx context.Context, amb ambiente, args []string) error {
	if len(args) == 0 {
		return errors.New("uso: iris chave criar|revogar|listar")
	}
	o, err := lerOpcoesChave(args[1:])
	if err != nil {
		return err
	}
	cfg, err := perfil.LerArquivo(amb.Config)
	if err != nil {
		return err
	}
	var pg *banco.Postgres
	if amb.BancoURL != "" {
		if pg, err = banco.AbrirPostgres(ctx, amb.BancoURL); err != nil {
			return err
		}
		defer pg.Fechar()
	}
	switch args[0] {
	case "criar":
		return criarChave(ctx, amb, cfg, pg, o)
	case "revogar":
		return revogarChave(ctx, pg, o)
	case "listar":
		return listarChaves(ctx, pg)
	}
	return fmt.Errorf("subcomando desconhecido: %s", args[0])
}

// arquivoLocal faz o papel do DAO sem banco: mostra o bloco para o dono colar em IRIS_CLIENTES.
type arquivoLocal struct{ saida io.Writer }

func (a arquivoLocal) CriarCliente(_ context.Context, c acesso.Cliente, hash string) error {
	_, err := fmt.Fprintf(a.saida, "Sem banco: acrescente em IRIS_CLIENTES\n\n  - chave_hash: %s\n    nome: %s\n    tipo: %s\n    perfis: [%s]\n\n",
		hash, c.Nome, c.Tipo, strings.Join(c.Perfis, ", "))
	return err
}

func criarChave(ctx context.Context, amb ambiente, cfg *perfil.Config, pg *banco.Postgres, o opcoesChave) error {
	var dao acesso.ChaveDAO = arquivoLocal{os.Stderr}
	if pg != nil {
		dao = pg
	}
	n := acesso.NovoAcesso{Nome: o.nome, Tipo: o.tipo, Webhook: o.webhook, Validade: time.Duration(o.dias) * 24 * time.Hour}
	if o.perfis != "" {
		n.Perfis = strings.Split(o.perfis, ",")
	}
	criar := acesso.CriarChaveActor{DAO: dao, Config: cfg,
		Webhook: job.NovoEntregador([]byte(amb.SegredoWebhook), func() []string { return cfg.HostsWebhook }, amb.WebhookInterno)}
	c, err := criar.Executar(ctx, n)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Guarde agora; a chave não aparece de novo.")
	fmt.Println(c.Valor)
	if c.SegredoWebhook != "" {
		fmt.Fprintln(os.Stderr, "Segredo para conferir a assinatura do webhook:")
		fmt.Println(c.SegredoWebhook)
	}
	return nil
}

func revogarChave(ctx context.Context, pg *banco.Postgres, o opcoesChave) error {
	if pg == nil {
		return errors.New("sem banco, apague o cliente do arquivo IRIS_CLIENTES e reinicie")
	}
	revogar := acesso.RevogarChaveActor{DAO: pg}
	n, err := revogar.Executar(ctx, o.nome, o.antigas)
	if err != nil {
		return err
	}
	fmt.Printf("%d chave(s) revogada(s); deixam de valer em até 5 segundos\n", n)
	return nil
}

func listarChaves(ctx context.Context, pg *banco.Postgres) error {
	if pg == nil {
		return errors.New("sem banco, os clientes estão no arquivo IRIS_CLIENTES")
	}
	cs, err := pg.ListarClientes(ctx)
	if err != nil {
		return err
	}
	t := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(t, "CLIENTE\tTIPO\tPERFIS\tSITUAÇÃO")
	for _, c := range cs {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\n", c.Nome, c.Tipo, strings.Join(c.Perfis, ","), c.Situacao(time.Now()))
	}
	return t.Flush()
}
