package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/api"
	"github.com/mclovin137/Iris/internal/banco"
	"github.com/mclovin137/Iris/internal/cache"
	"github.com/mclovin137/Iris/internal/consulta"
	"github.com/mclovin137/Iris/internal/custo"
	"github.com/mclovin137/Iris/internal/job"
	"github.com/mclovin137/Iris/internal/perfil"
	"github.com/mclovin137/Iris/internal/ponte"
	"github.com/mclovin137/Iris/internal/provedor"
	"github.com/mclovin137/Iris/internal/proxy"
	"github.com/mclovin137/Iris/internal/registro"
	"github.com/mclovin137/Iris/internal/resiliencia"
	"github.com/mclovin137/Iris/internal/telemetria"
	"github.com/mclovin137/Iris/painel"
)

type ambiente struct {
	Endereco, Config, Precos, BancoURL, Clientes, SegredoWebhook, OrigemPainel string
	OTLPURL, LangfusePublica, LangfuseSecreta                                  string
	WebhookInterno                                                             bool
	Trabalhadores                                                              int
}

func lerAmbiente() ambiente {
	ou := func(k, p string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return p
	}
	n, err := strconv.Atoi(ou("IRIS_TRABALHADORES", "4"))
	if err != nil || n < 1 {
		n = 4
	}
	return ambiente{
		Endereco: ou("IRIS_ENDERECO", "127.0.0.1:8088"), Config: ou("IRIS_CONFIG", "config/iris.yaml"),
		Precos: ou("IRIS_PRECOS", "config/precos.yaml"), BancoURL: os.Getenv("IRIS_BANCO_URL"), Clientes: os.Getenv("IRIS_CLIENTES"),
		SegredoWebhook: os.Getenv("IRIS_SEGREDO_WEBHOOK"), OrigemPainel: os.Getenv("IRIS_ORIGEM_PAINEL"),
		OTLPURL: os.Getenv("IRIS_OTLP_URL"), LangfusePublica: os.Getenv("LANGFUSE_PUBLIC_KEY"), LangfuseSecreta: os.Getenv("LANGFUSE_SECRET_KEY"),
		WebhookInterno: os.Getenv("IRIS_WEBHOOK_REDE_INTERNA") == "true", Trabalhadores: n,
	}
}

func servir(ctx context.Context, amb ambiente) error {
	vigia, err := perfil.NovoVigia(amb.Config)
	if err != nil {
		return err
	}
	precos, err := custo.LerArquivo(amb.Precos)
	if err != nil {
		return err
	}
	repo, pg, err := abrirRepositorio(ctx, amb)
	if err != nil {
		return err
	}
	defer repo.Fechar()

	ctx, pararJobs := context.WithCancel(ctx)
	defer pararJobs()
	fundo, pararFundo := context.WithCancel(context.WithoutCancel(ctx))
	var tarefas sync.WaitGroup
	destinos := []registro.Gravador{repo}
	if amb.OTLPURL != "" {
		cab := map[string]string{}
		if amb.LangfusePublica != "" {
			cab["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(amb.LangfusePublica+":"+amb.LangfuseSecreta))
		}
		otlp := telemetria.NovoOTLP(amb.OTLPURL, cab)
		destinos = append(destinos, otlp)
		tarefas.Go(func() { otlp.Rodar(fundo) })
	}
	metricas := telemetria.NovasMetricas(destinos...)
	provedores, disj, filas := provedor.NovosClientes(), resiliencia.NovosDisjuntores(5, 30*time.Second), resiliencia.NovasFilas(100)
	servico := &proxy.Servico{Vigia: vigia, Precos: precos, Gravador: metricas, Cache: cache.Novo(1000, 16<<20), Cotas: acesso.NovasCotas(repo),
		Executor: &proxy.Executor{Provedores: provedores, Disjuntores: disj, Filas: filas}}
	nomes := &consulta.Nomes{}
	consultas := &consulta.Consultas{Vigia: vigia, Disjuntores: disj, Filas: filas, Precos: precos, Usos: repo, Nomes: nomes}
	metricas.Medidores = func(w io.Writer) { medidores(w, vigia, disj, filas, repo) }

	s := &api.Servidor{Servico: servico, Porteiro: acesso.NovoPorteiro(repo), Banco: repo, Avaliar: &registro.AvaliarRespostaActor{DAO: repo},
		Consultas: consultas, Metricas: metricas, MCP: ponte.Handler(ponte.Servidor(consultas, versao)), Painel: painel.Handler(), OrigemPainel: amb.OrigemPainel}
	if pg != nil {
		if err := conferirSegredo(ctx, amb, repo); err != nil {
			pararFundo()
			return err
		}
		jobs := montarJobs(amb, s, pg)
		tarefas.Go(func() { jobs.Rodar(ctx) })
	}
	tarefas.Go(func() { vigia.Vigiar(fundo, 2*time.Second) })
	tarefas.Go(func() { diaria(fundo, vigia, nomes, provedores, repo) })

	slog.Info("Íris no ar", "endereco", amb.Endereco, "versao_config", vigia.Atual().Hash, "banco", pg != nil)
	err = escutar(ctx, &http.Server{Addr: amb.Endereco, Handler: s.Rotas(), ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10})
	pararJobs()
	pararFundo()
	tarefas.Wait()
	return err
}

// montarJobs liga as rotas e o painel aos jobs e devolve a rotina que os executa.
func montarJobs(amb ambiente, s *api.Servidor, pg *banco.Postgres) *job.Trabalhadores {
	vigia, resultados := s.Servico.Vigia, job.NovosResultados()
	s.CriarJob = &job.CriarJobActor{DAO: pg.Jobs, Vigia: vigia}
	s.VerJob = &job.VerJobActor{DAO: pg.Jobs, Resultados: resultados}
	s.Consultas.Jobs = pg.Jobs
	processar := &job.ProcessarJobActor{DAO: pg.Jobs, Servico: s.Servico, Clientes: pg, Resultados: resultados,
		Posse: time.Minute, Recuo: job.RecuoPadrao, EsperaCota: 15 * time.Second,
		Entregador: job.NovoEntregador([]byte(amb.SegredoWebhook), func() []string { return vigia.Atual().HostsWebhook }, amb.WebhookInterno)}
	return &job.Trabalhadores{ProcessarJobActor: processar, Fila: pg.Jobs, Vigia: vigia, N: amb.Trabalhadores, Intervalo: 500 * time.Millisecond}
}

// repositorio é o que o comando usa do PostgreSQL ou da memória. Cada pacote declara só a sua parte.
type repositorio interface {
	acesso.ClienteDAO
	acesso.CotaDAO
	registro.Gravador
	registro.AvaliacaoDAO
	consulta.UsoDAO
	ListarClientes(ctx context.Context) ([]acesso.Cliente, error)
	Pronto(ctx context.Context) error
	Perdidos() int64
	Limpar(ctx context.Context) error
	Fechar()
}

// conferirSegredo recusa a subida se uma entrega fosse sair com assinatura forjável.
func conferirSegredo(ctx context.Context, amb ambiente, repo repositorio) error {
	if len(amb.SegredoWebhook) >= job.MinSegredo {
		return nil
	}
	cs, err := repo.ListarClientes(ctx)
	if err != nil {
		return err
	}
	for _, c := range cs {
		if c.Webhook != "" && !c.Revogada {
			return fmt.Errorf("o cliente %s tem webhook: IRIS_SEGREDO_WEBHOOK precisa de pelo menos %d caracteres", c.Nome, job.MinSegredo)
		}
	}
	return nil
}

func abrirRepositorio(ctx context.Context, amb ambiente) (repositorio, *banco.Postgres, error) {
	if amb.BancoURL != "" {
		pg, err := banco.AbrirPostgres(ctx, amb.BancoURL)
		return pg, pg, err
	}
	if amb.Clientes == "" {
		return nil, nil, errors.New("defina IRIS_BANCO_URL ou, no uso local, IRIS_CLIENTES")
	}
	m := banco.NovaMemoria()
	return m, nil, m.LerClientes(amb.Clientes)
}

// escutar para de aceitar, espera os pedidos em andamento e só então volta.
func escutar(ctx context.Context, s *http.Server) error {
	erros := make(chan error, 1)
	go func() { erros <- s.ListenAndServe() }()
	select {
	case err := <-erros:
		return err
	case <-ctx.Done():
	}
	prazo, cancelar := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancelar()
	return s.Shutdown(prazo)
}

// diaria confere os nomes dos modelos e aplica os prazos de guarda, ao subir e a cada 24 horas.
func diaria(ctx context.Context, v *perfil.Vigia, n *consulta.Nomes, c *provedor.Clientes, r repositorio) {
	for {
		sumidos, falhas := n.Verificar(ctx, v.Atual(), c)
		for _, id := range sumidos {
			slog.Error("o provedor não oferece mais este modelo", "modelo", id)
		}
		for p := range falhas {
			slog.Warn("não foi possível conferir os modelos", "provedor", p)
		}
		if err := r.Limpar(ctx); err != nil && ctx.Err() == nil {
			slog.Error("limpeza não concluída", "erro", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}

func medidores(w io.Writer, v *perfil.Vigia, d *resiliencia.Disjuntores, f *resiliencia.Filas, r repositorio) {
	fmt.Fprintln(w, "# TYPE iris_modelo_bloqueado gauge")
	bloqueados := d.Bloqueados()
	for id := range v.Atual().Modelos {
		n := 0
		if bloqueados[id] {
			n = 1
		}
		fmt.Fprintf(w, "iris_modelo_bloqueado{modelo=%q} %d\n", id, n)
	}
	fmt.Fprintln(w, "# TYPE iris_fila gauge")
	for nome, o := range f.Estado() {
		fmt.Fprintf(w, "iris_fila{fila=%q,estado=\"em_uso\"} %d\niris_fila{fila=%q,estado=\"esperando\"} %d\n", nome, o.EmUso, nome, o.Esperando)
	}
	fmt.Fprintf(w, "# TYPE iris_medidas_perdidas_total counter\niris_medidas_perdidas_total %d\n", r.Perdidos())
}
