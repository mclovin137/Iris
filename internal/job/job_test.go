package job_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/banco"
	"github.com/mclovin137/Iris/internal/banco/bancoteste"
	"github.com/mclovin137/Iris/internal/custo"
	"github.com/mclovin137/Iris/internal/job"
	"github.com/mclovin137/Iris/internal/perfil"
	"github.com/mclovin137/Iris/internal/provedor"
	"github.com/mclovin137/Iris/internal/provedor/falso"
	"github.com/mclovin137/Iris/internal/proxy"
	"github.com/mclovin137/Iris/internal/resiliencia"
)

const texto = "frase-secreta-do-pedido"

func novo(idem string) job.Novo {
	b, _ := json.Marshal(map[string]any{"model": "relatorio", "messages": []any{map[string]string{"role": "user", "content": texto}}})
	return job.Novo{Cliente: "ariel", Perfil: "relatorio", Idempotencia: idem, Entrada: b, MaxTentativas: 3}
}

// fila junta a criação, que é caso de uso, com as transições do DAO.
type fila struct {
	*banco.JobDAO
	*job.CriarJobActor
}

func novaFila(b *banco.Postgres) fila { return fila{b.Jobs, &job.CriarJobActor{DAO: b.Jobs}} }

func vencer(t *testing.T, b *banco.Postgres) {
	t.Helper()
	if _, err := b.DB.Exec(t.Context(), `UPDATE job SET vence_em = now() - interval '1 second' WHERE situacao = 'executando'`); err != nil {
		t.Fatal(err)
	}
}

// O defeito do caderno: worker que morre na última tentativa deixava o job "executando" para sempre.
func TestMorteNaUltimaTentativaEncerra(t *testing.T) {
	b := bancoteste.Novo(t)
	f := novaFila(b)
	id, _, err := f.Criar(t.Context(), novo(""))
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		j, err := f.Assumir(t.Context(), time.Minute, nil)
		if err != nil || j == nil || j.Tentativas != i || j.Posse != int64(i) {
			t.Fatal(i, j, err)
		}
		if outro, _ := f.Assumir(t.Context(), time.Minute, nil); outro != nil {
			t.Fatal("dois trabalhadores com o mesmo job")
		}
		if n, _ := f.EncerrarVencidos(t.Context()); n != 0 {
			t.Fatal("encerrou com a posse válida")
		}
		vencer(t, b)
	}
	if j, _ := f.Assumir(t.Context(), time.Minute, nil); j != nil {
		t.Fatal("passou do máximo de tentativas")
	}
	if n, err := f.EncerrarVencidos(t.Context()); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	s, _ := f.Ver(t.Context(), "ariel", id)
	if s.Situacao != job.Falhou || s.Motivo != "posse_vencida" {
		t.Fatalf("%+v", s)
	}
	semTexto(t, b)
}

// O outro defeito: worker atrasado gravava por cima de quem assumiu depois.
func TestAtrasadoNaoGrava(t *testing.T) {
	b := bancoteste.Novo(t)
	f := novaFila(b)
	id, _, _ := f.Criar(t.Context(), novo(""))
	velho, _ := f.Assumir(t.Context(), time.Minute, nil)
	vencer(t, b)
	atual, _ := f.Assumir(t.Context(), time.Minute, nil)
	for nome, err := range map[string]error{
		"concluir": f.Concluir(t.Context(), velho, "c", "velho", false, "sem_webhook"), "falhar": f.Falhar(t.Context(), velho, "x", "sem_webhook"),
		"adiar": f.Adiar(t.Context(), velho, 0, "x"), "renovar": f.Renovar(t.Context(), velho, time.Minute), "devolver": f.Devolver(t.Context(), velho, 0),
	} {
		if !errors.Is(err, job.ErrPerdeuPosse) {
			t.Errorf("%s: %v", nome, err)
		}
	}
	if err := f.Concluir(t.Context(), atual, "c", "atual", false, "sem_webhook"); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.Ver(t.Context(), "ariel", id); s.Modelo != "atual" {
		t.Fatalf("%+v", s)
	}
	if _, err := f.Ver(t.Context(), "outro", id); !errors.Is(err, job.ErrAusente) {
		t.Fatal("outro cliente viu o job", err)
	}
	semTexto(t, b)
	if _, err := b.DB.Exec(t.Context(), `UPDATE job SET entrada = '{}'`); err == nil {
		t.Fatal("o banco deveria impedir texto em job terminado")
	}
}

func TestIdempotencia(t *testing.T) {
	b := bancoteste.Novo(t)
	f := novaFila(b)
	var mu sync.Mutex
	ids := map[string]bool{}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			id, _, err := f.Criar(context.Background(), novo("k"))
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			ids[id] = true
			mu.Unlock()
		})
	}
	wg.Wait()
	if len(ids) != 1 {
		t.Fatal(ids)
	}
	outro := novo("k")
	outro.Perfil = "revisao"
	if _, _, err := f.Criar(t.Context(), outro); !errors.Is(err, job.ErrConflito) {
		t.Fatal(err)
	}
	n := novo("k")
	n.Cliente = "juno"
	if _, repetido, err := f.Criar(t.Context(), n); repetido || err != nil {
		t.Fatal("a chave é por cliente", err)
	}
}

func semTexto(t *testing.T, b *banco.Postgres) {
	t.Helper()
	var n int
	if err := b.DB.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM job x WHERE x::text LIKE '%' || $1 || '%')
		+ (SELECT count(*) FROM chamada x WHERE x::text LIKE '%' || $1 || '%')`, texto).Scan(&n); err != nil || n != 0 {
		t.Fatal("o texto ficou no banco", n, err)
	}
}

type amb struct {
	b     *banco.Postgres
	f     fila
	e     *job.Entregador
	ver   *job.VerJobActor
	t     *job.Trabalhadores
	falso *falso.Servidor
	sv    *proxy.Servico
	parar func()
}

func montar(t *testing.T, perfis string, webhook string) *amb {
	t.Helper()
	a := &amb{b: bancoteste.Novo(t), falso: falso.Novo()}
	fs := httptest.NewServer(a.falso)
	t.Cleanup(func() { fs.CloseClientConnections(); fs.Close() })
	cfg, err := perfil.Ler([]byte(fmt.Sprintf(`
versao: 1
hosts_webhook: ["127.0.0.1"]
provedores: {falso: {url: "%s/v1", simultaneos: 2}}
modelos:
  bom: {provedor: falso, nome: falso-bom, janela: 100000}
  json: {provedor: falso, nome: falso-json, janela: 100000}
  fora: {provedor: falso, nome: falso-500, janela: 100000}
  travado: {provedor: falso, nome: falso-travado, janela: 100000}
  lento: {provedor: falso, nome: falso-lento, janela: 100000}
perfis:
%s`, fs.URL, perfis)))
	if err != nil {
		t.Fatal(err)
	}
	v := perfil.Fixo(cfg)
	a.f = novaFila(a.b)
	a.sv = &proxy.Servico{Vigia: v, Precos: &custo.Tabela{}, Gravador: a.b, Cotas: acesso.NovasCotas(a.b),
		Executor: &proxy.Executor{Provedores: provedor.NovosClientes(), Disjuntores: resiliencia.NovosDisjuntores(1000, time.Second), Filas: resiliencia.NovasFilas(500)}}
	_, h := acesso.NovaChave()
	if err := a.b.CriarCliente(t.Context(), acesso.Cliente{Nome: "ariel", Tipo: acesso.Produto, Perfis: cfg.Nomes(), Webhook: webhook}, h); err != nil {
		t.Fatal(err)
	}
	a.e = job.NovoEntregador([]byte(strings.Repeat("s", 32)), func() []string { return cfg.HostsWebhook }, true)
	a.e.Esperas = []time.Duration{time.Millisecond, time.Millisecond}
	resultados := job.NovosResultados()
	a.ver = &job.VerJobActor{DAO: a.b.Jobs, Resultados: resultados}
	a.t = &job.Trabalhadores{Fila: a.b.Jobs, Vigia: v, N: 4, Intervalo: 5 * time.Millisecond,
		ProcessarJobActor: &job.ProcessarJobActor{DAO: a.b.Jobs, Servico: a.sv, Clientes: a.b, Entregador: a.e, Resultados: resultados,
			Posse: time.Second, Recuo: func(int) time.Duration { return time.Millisecond }}}
	return a
}

func (a *amb) iniciar(t *testing.T) {
	ctx, cancelar := context.WithCancel(context.Background())
	fim := make(chan struct{})
	go func() { a.t.Rodar(ctx); close(fim) }()
	a.parar = func() { cancelar(); <-fim }
	t.Cleanup(a.parar)
}

func (a *amb) esperar(t *testing.T, id string) job.Situacao {
	t.Helper()
	for range 2000 {
		if s, err := a.ver.Executar(t.Context(), "ariel", id); err == nil && s.TerminadoEm != nil {
			return s
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("o job não terminou")
	return job.Situacao{}
}

func rel(cadeia, reserva string) string {
	return fmt.Sprintf(`  relatorio: {prazo_total: 5s, somente_job: true, saida_de_dados: proibida, cadeia: [%s], max_saida: 100, simultaneos: 1, reserva: %s}
`, cadeia, reserva)
}

func TestJobComEsquemaEWebhookAssinado(t *testing.T) {
	var mu sync.Mutex
	var corpos []string
	var assinatura string
	quedas := 1
	rec := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if quedas > 0 {
			quedas--
			w.WriteHeader(500)
			return
		}
		corpos, assinatura = append(corpos, string(b)), r.Header.Get("X-Iris-Assinatura")
	}))
	defer rec.Close()
	a := montar(t, rel("bom, json", "{tipo: erro}"), rec.URL)
	a.iniciar(t)
	n := novo("")
	n.Esquema, n.TemWebhook = json.RawMessage(`{"type":"object","required":["total"],"properties":{"total":{"type":"integer"}}}`), true
	id, _, _ := a.f.Criar(t.Context(), n)
	s := a.esperar(t, id)
	if s.Situacao != job.Concluido || s.Modelo != "json" || s.Resultado == nil || *s.Resultado != `{"total": 3}` || s.Webhook != "entregue" {
		t.Fatalf("%+v", s)
	}
	mu.Lock()
	defer mu.Unlock()
	var hora int64
	_, _ = fmt.Sscanf(assinatura, "t=%d,", &hora)
	if len(corpos) != 1 || job.Assinar(a.e.SegredoDe("ariel"), hora, []byte(corpos[0])) != assinatura || !strings.Contains(corpos[0], `"resultado_json":{"total":3}`) {
		t.Fatal(corpos, assinatura)
	}
	a.b.Esvaziar(t.Context())
	semTexto(t, a.b)
}

func TestJobSemModelo(t *testing.T) {
	a := montar(t, rel("fora", "{tipo: mensagem, texto: Resumo indisponível.}")+
		`  revisao: {prazo_total: 5s, saida_de_dados: proibida, cadeia: [fora], max_saida: 10, reserva: {tipo: job}}
`, "")
	a.iniciar(t)
	id, _, _ := a.f.Criar(t.Context(), novo(""))
	if s := a.esperar(t, id); s.Situacao != job.Concluido || !s.Degradado || *s.Resultado != "Resumo indisponível." || s.Tentativas != 3 {
		t.Fatalf("reserva só na última tentativa: %+v", s)
	}
	comEsquema := novo("")
	comEsquema.Esquema = json.RawMessage(`{"type":"object"}`)
	id, _, _ = a.f.Criar(t.Context(), comEsquema)
	if s := a.esperar(t, id); s.Situacao != job.Falhou || s.Motivo != "sem_modelo" {
		t.Fatalf("texto fora do formato não é resultado: %+v", s)
	}
	n := novo("")
	n.Perfil = "revisao"
	id, _, _ = a.f.Criar(t.Context(), n)
	if s := a.esperar(t, id); s.Situacao != job.Falhou || s.Motivo != "sem_modelo" {
		t.Fatalf("%+v", s)
	}
	semTexto(t, a.b)
}

func TestDesligarDevolveSemGastarTentativa(t *testing.T) {
	a := montar(t, rel("travado", "{tipo: erro}"), "")
	a.iniciar(t)
	id, _, _ := a.f.Criar(t.Context(), novo(""))
	for len(a.falso.Recebidos()) == 0 {
		time.Sleep(time.Millisecond)
	}
	a.parar()
	if s, _ := a.f.Ver(t.Context(), "ariel", id); s.Situacao != job.NaFila || s.Tentativas != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestPosseRenovadaEmTrabalhoLongo(t *testing.T) {
	a := montar(t, rel("lento", "{tipo: erro}"), "")
	a.t.Posse = 300 * time.Millisecond
	a.falso.Demora = 900 * time.Millisecond
	a.iniciar(t)
	id, _, _ := a.f.Criar(t.Context(), novo(""))
	if s := a.esperar(t, id); s.Situacao != job.Concluido || s.Tentativas != 1 || len(a.falso.Recebidos()) != 1 {
		t.Fatalf("%+v", s)
	}
}

func TestLimitePorMinutoNaoGastaTentativa(t *testing.T) {
	a := montar(t, strings.Replace(rel("bom", "{tipo: erro}"), "simultaneos: 1", "simultaneos: 1, cotas: {padrao: {pedidos_minuto: 2}}", 1), "")
	a.t.EsperaCota = 20 * time.Millisecond
	var mu sync.Mutex
	agora := time.Unix(1_800_000_000, 0)
	a.sv.Cotas.Agora = func() time.Time { mu.Lock(); defer mu.Unlock(); return agora }
	a.iniciar(t)
	var ids []string
	for range 3 {
		id, _, _ := a.f.Criar(t.Context(), novo(""))
		ids = append(ids, id)
	}
	time.Sleep(500 * time.Millisecond)
	if s, _ := a.f.Ver(t.Context(), "ariel", ids[2]); s.Situacao == job.Falhou || s.TerminadoEm != nil {
		t.Fatalf("%+v", s)
	}
	mu.Lock()
	agora = agora.Add(time.Minute)
	mu.Unlock()
	if s := a.esperar(t, ids[2]); s.Situacao != job.Concluido || s.Tentativas != 1 {
		t.Fatalf("%+v", s)
	}
}

type nada struct{}

func (nada) Cabecalho(proxy.Resumo) {}
func (nada) Inteira([]byte) error   { return nil }
func (nada) Evento([]byte) error    { return nil }
func (nada) Fim(error) error        { return nil }

// Aceite da etapa 5: 100 relatórios na fila não empurram o suporte para além do 1,5 s.
func TestLoteNaoAtrasaSuporte(t *testing.T) {
	a := montar(t, rel("lento", "{tipo: erro}")+
		`  suporte: {prazo_total: 5s, prazo_primeiro_token: 1500ms, saida_de_dados: proibida, cadeia: [bom], max_saida: 10, prioridade: 10, reserva: {tipo: erro}}
`, "")
	a.falso.Demora = 50 * time.Millisecond
	a.iniciar(t)
	ids := make([]string, 100)
	for i := range ids {
		ids[i], _, _ = a.f.Criar(t.Context(), novo(""))
	}
	cli := acesso.Cliente{Nome: "horatio", Tipo: acesso.Produto, Perfis: []string{"suporte"}}
	var pior time.Duration
	for range 60 {
		p, err := proxy.LerPedido([]byte(`{"model":"suporte","stream":true,"messages":[{"role":"user","content":"oi"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		t0 := time.Now()
		if r, err := a.sv.Atender(t.Context(), cli, p, proxy.Opcoes{Origem: "chat"}, nada{}); err != nil || r.Degradado {
			t.Fatal(r, err)
		}
		pior = max(pior, time.Since(t0))
		time.Sleep(20 * time.Millisecond)
	}
	t.Logf("pior espera do suporte com o lote rodando: %s", pior)
	if pior > 300*time.Millisecond {
		t.Fatal("o lote atrasou o suporte:", pior)
	}
	c, _ := a.f.Contagem(t.Context())
	if c[job.Executando] > 1 {
		t.Fatal("o perfil relatorio passou do limite", c)
	}
	for _, id := range ids {
		if s := a.esperar(t, id); s.Situacao != job.Concluido {
			t.Fatalf("%+v", s)
		}
	}
}

func TestWebhookRecusaRedeInterna(t *testing.T) {
	bateu := false
	rec := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { bateu = true }))
	defer rec.Close()
	hosts := func() []string { return []string{"127.0.0.1", "localhost", "ok.exemplo", "169.254.169.254"} }
	e := job.NovoEntregador([]byte(strings.Repeat("s", 32)), hosts, false)
	e.Esperas = nil
	for _, u := range []string{rec.URL, "https://nao-cadastrado.exemplo/x", "https://user:senha@ok.exemplo/", "ftp://ok.exemplo", "https://ok.exemplo.mau.com/"} {
		if e.Conferir(u) == nil {
			t.Error("aceitou", u)
		}
	}
	if e.Conferir("https://ok.exemplo/webhook") != nil {
		t.Error("recusou endereço bom")
	}
	// Passa pela lista, mas o IP é interno: a conexão é recusada.
	for _, u := range []string{strings.Replace(rec.URL, "http:", "https:", 1), "https://169.254.169.254/latest"} {
		if err := e.Entregar(t.Context(), "a", u, nil); err == nil || !strings.Contains(err.Error(), "não permitido") {
			t.Error(u, err)
		}
	}
	if bateu {
		t.Fatal("alcançou a rede interna")
	}
	if e.SegredoDe("a") == e.SegredoDe("b") {
		t.Fatal("cada cliente tem o próprio segredo")
	}
}

func TestValidador(t *testing.T) {
	v, err := job.Validador(json.RawMessage(`{"type":"object","required":["a"]}`))
	if err != nil {
		t.Fatal(err)
	}
	for s, ok := range map[string]bool{`{"a":1}`: true, "```json\n{\"a\":1}\n```": true, `{}`: false, `oi`: false} {
		if (v(s) == nil) != ok {
			t.Error(s)
		}
	}
	if _, err := job.Validador(json.RawMessage(`{"$ref":"http://127.0.0.1/x"}`)); err == nil {
		t.Error("referência externa deveria ser recusada")
	}
}
