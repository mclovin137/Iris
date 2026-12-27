package api_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/api"
	"github.com/mclovin137/Iris/internal/banco"
	"github.com/mclovin137/Iris/internal/cache"
	"github.com/mclovin137/Iris/internal/consulta"
	"github.com/mclovin137/Iris/internal/custo"
	"github.com/mclovin137/Iris/internal/perfil"
	"github.com/mclovin137/Iris/internal/ponte"
	"github.com/mclovin137/Iris/internal/provedor"
	"github.com/mclovin137/Iris/internal/provedor/falso"
	"github.com/mclovin137/Iris/internal/proxy"
	"github.com/mclovin137/Iris/internal/registro"
	"github.com/mclovin137/Iris/internal/resiliencia"
	"github.com/mclovin137/Iris/internal/telemetria"
	"github.com/mclovin137/Iris/painel"
)

// amb é a Íris inteira em memória, com o provedor falso do outro lado.
type amb struct {
	t        *testing.T
	url      string
	falso    *falso.Servidor
	mem      *banco.Memoria
	disj     *resiliencia.Disjuntores
	log      *bytes.Buffer
	chaves   map[string]string
	servidor *api.Servidor
}

const cabeca = `
versao: 1
provedores:
  falso: {url: "%s/v1"}
  externo: {url: "https://externo.invalido/v1"}
modelos:
  bom: {provedor: falso, nome: falso-bom, janela: 100000}
  lento: {provedor: falso, nome: falso-lento, janela: 100000}
  vazio: {provedor: falso, nome: falso-vazio, janela: 100000}
  travado: {provedor: falso, nome: falso-travado, janela: 100000}
  cota: {provedor: falso, nome: falso-429, janela: 100000}
  fora: {provedor: falso, nome: falso-500, janela: 100000}
  queda: {provedor: falso, nome: falso-queda, janela: 100000}
  recusa: {provedor: falso, nome: falso-400, janela: 100000}
  eco: {provedor: falso, nome: falso-eco, janela: 100000}
  chamada: {provedor: falso, nome: falso-chamada, janela: 100000}
  pensando: {provedor: falso, nome: falso-pensando, janela: 100000}
  nuvem: {provedor: externo, nome: x, janela: 100000}
perfis:
`

// p escreve um perfil com reserva de mensagem.
func p(nome, cadeia, extra string) string {
	r := fmt.Sprintf("  %s:\n    prazo_total: 2s\n    prazo_primeiro_token: 600ms\n    saida_de_dados: proibida\n    cadeia: [%s]\n    max_saida: 50\n", nome, cadeia)
	if !strings.Contains(extra, "reserva:") {
		r += "    reserva: {tipo: mensagem, texto: Vou chamar um atendente.}\n"
	}
	for _, l := range strings.Split(strings.TrimSpace(extra), "\n") {
		if l != "" {
			r += "    " + l + "\n"
		}
	}
	return r
}

func montar(t *testing.T, perfis ...string) *amb {
	t.Helper()
	a := &amb{t: t, falso: falso.Novo(), mem: banco.NovaMemoria(), log: &bytes.Buffer{}, chaves: map[string]string{}}
	antigo := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(a.log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(antigo) })
	fs := httptest.NewServer(a.falso)
	t.Cleanup(func() { fs.CloseClientConnections(); fs.Close() })
	cfg, err := perfil.Ler([]byte(fmt.Sprintf(cabeca, fs.URL) + strings.Join(perfis, "")))
	if err != nil {
		t.Fatal(err)
	}
	vigia := perfil.Fixo(cfg)
	a.disj = resiliencia.NovosDisjuntores(5, time.Minute)
	filas := resiliencia.NovasFilas(10)
	metricas := telemetria.NovasMetricas(a.mem)
	sv := &proxy.Servico{Vigia: vigia, Precos: &custo.Tabela{}, Gravador: metricas, Cache: cache.Novo(100, 1<<20), Cotas: acesso.NovasCotas(a.mem),
		Executor: &proxy.Executor{Provedores: provedor.NovosClientes(), Disjuntores: a.disj, Filas: filas}}
	cs := &consulta.Consultas{Vigia: vigia, Disjuntores: a.disj, Filas: filas, Precos: &custo.Tabela{}, Usos: a.mem}
	a.servidor = &api.Servidor{Servico: sv, Porteiro: acesso.NovoPorteiro(a.mem), Banco: a.mem, Avaliar: &registro.AvaliarRespostaActor{DAO: a.mem}, Consultas: cs, Metricas: metricas,
		MCP: ponte.Handler(ponte.Servidor(cs, "teste")), Painel: painel.Handler(), OrigemPainel: "https://painel.exemplo"}
	h := httptest.NewServer(a.servidor.Rotas())
	t.Cleanup(h.Close)
	a.url = h.URL
	for nome, c := range map[string]acesso.Cliente{
		"horatio": {Nome: "horatio", Tipo: acesso.Produto, Perfis: cfg.Nomes()}, "outro": {Nome: "outro", Tipo: acesso.Produto, Perfis: cfg.Nomes()},
		"sem": {Nome: "sem", Tipo: acesso.Produto}, "leitura": {Nome: "leitura", Tipo: acesso.Leitura}, "operacao": {Nome: "operacao", Tipo: acesso.Operacao},
	} {
		chave, hash := acesso.NovaChave()
		a.chaves[nome] = chave
		_ = a.mem.CriarCliente(t.Context(), c, hash)
	}
	return a
}

func (a *amb) pedir(ctx context.Context, cliente, metodo, caminho, corpo string, cab ...string) *http.Response {
	a.t.Helper()
	r, _ := http.NewRequestWithContext(ctx, metodo, a.url+caminho, strings.NewReader(corpo))
	if cliente != "" {
		r.Header.Set("Authorization", "Bearer "+a.chaves[cliente])
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	for i := 0; i < len(cab); i += 2 {
		r.Header.Set(cab[i], cab[i+1])
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		a.t.Fatal(err)
	}
	a.t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func ler(r *http.Response) string { b, _ := io.ReadAll(r.Body); return string(b) }

func msg(perfil, texto string, fluxo bool) string {
	b, _ := json.Marshal(map[string]any{"model": perfil, "stream": fluxo, "messages": []any{map[string]string{"role": "user", "content": texto}}})
	return string(b)
}

func (a *amb) conversar(perfil, texto string, fluxo bool, cab ...string) (*http.Response, string) {
	a.t.Helper()
	r := a.pedir(a.t.Context(), "horatio", "POST", "/v1/chat/completions", msg(perfil, texto, fluxo), cab...)
	return r, ler(r)
}

// ultima espera o registro da chamada, que é gravado depois da resposta.
func (a *amb) ultima(n int) registro.Chamada {
	a.t.Helper()
	for range 500 {
		if cs := a.mem.Chamadas(); len(cs) >= n {
			return cs[n-1]
		}
		time.Sleep(2 * time.Millisecond)
	}
	a.t.Fatalf("a chamada %d não foi registrada", n)
	return registro.Chamada{}
}

const respostaBoa = "Resposta de teste da Íris."

// juntar remonta o texto de um streaming.
func juntar(corpo string) (texto string, fim bool) {
	s := bufio.NewScanner(strings.NewReader(corpo))
	for s.Scan() {
		d, ok := strings.CutPrefix(s.Text(), "data: ")
		if !ok {
			continue
		}
		if d == "[DONE]" {
			return texto, true
		}
		var x struct {
			Choices []struct{ Delta struct{ Content string } }
		}
		_ = json.Unmarshal([]byte(d), &x)
		for _, c := range x.Choices {
			texto += c.Delta.Content
		}
	}
	return texto, false
}

func TestRespostaInteiraEStreaming(t *testing.T) {
	a := montar(t, p("suporte", "bom", ""))
	r, corpo := a.conversar("suporte", "oi", false)
	if r.StatusCode != 200 || !strings.Contains(corpo, respostaBoa) || r.Header.Get("X-Iris-Modelo") != "bom" || !registro.IDValido(r.Header.Get("X-Iris-Id")) {
		t.Fatal(r.StatusCode, corpo, r.Header)
	}
	c := a.ultima(1)
	if c.ID != r.Header.Get("X-Iris-Id") || *c.Uso.Entrada != 12 || *c.Uso.Saida != 8 || c.Resultado != registro.OK || c.CustoUSD != nil {
		t.Fatalf("%+v", c)
	}
	r, corpo = a.conversar("suporte", "oi", true)
	texto, fim := juntar(corpo)
	if r.Header.Get("Content-Type") != "text/event-stream; charset=utf-8" || texto != respostaBoa || !fim {
		t.Fatal(texto, fim)
	}
	if strings.Contains(corpo, `"usage"`) {
		t.Fatal("o cliente não pediu a contagem e recebeu")
	}
	if c := a.ultima(2); c.Uso.Entrada == nil || *c.Uso.Entrada != 12 || c.PrimeiroTokenMS == nil || c.TokensEstimados {
		t.Fatalf("a Íris precisa da contagem mesmo assim: %+v", c)
	}
}

func TestTrocaDeModelo(t *testing.T) {
	for _, x := range []struct{ defeito, motivo string }{
		{"vazio", "vazio"}, {"travado", "tempo"}, {"lento", "tempo"}, {"cota", "cota"}, {"fora", "indisponivel"}, {"pensando", "vazio"}, {"recusa", "recusado"},
	} {
		for _, fluxo := range []bool{true, false} {
			t.Run(fmt.Sprint(x.defeito, fluxo), func(t *testing.T) {
				a := montar(t, strings.Replace(p("suporte", x.defeito+", bom", ""), "prazo_total: 2s", "prazo_total: 600ms", 1))
				a.falso.Demora = 5 * time.Second
				t0 := time.Now()
				r, corpo := a.conversar("suporte", "oi", fluxo)
				if d := time.Since(t0); d > 600*time.Millisecond {
					t.Fatal("passou do prazo do pedido:", d)
				}
				if r.Header.Get("X-Iris-Modelo") != "bom" || r.Header.Get("X-Iris-Degradado") != "" || corpo == "" {
					t.Fatal(r.Header, corpo)
				}
				c := a.ultima(1)
				if len(c.Tentativas) != 2 || c.Tentativas[0].Resultado != x.motivo || c.Tentativas[1].Resultado != "ok" {
					t.Fatalf("%+v", c.Tentativas)
				}
			})
		}
	}
}

// O defeito do caderno: com 100 ms de limite e três modelos travados, o cliente esperava 300 ms.
func TestPrazoTotalEUmSo(t *testing.T) {
	a := montar(t, strings.Replace(p("suporte", "travado, lento, pensando", ""), "600ms", "150ms", 1))
	a.falso.Demora = 5 * time.Second
	t0 := time.Now()
	r, corpo := a.conversar("suporte", "oi", true)
	d := time.Since(t0)
	texto, fim := juntar(corpo)
	if d > 250*time.Millisecond || texto != "Vou chamar um atendente." || !fim || r.Header.Get("X-Iris-Degradado") != "true" {
		t.Fatal(d, corpo)
	}
	if c := a.ultima(1); c.Resultado != registro.Degradado || c.Modelo != "" || c.Uso.Entrada != nil {
		t.Fatalf("%+v", c)
	}
}

func TestQuedaDepoisDoPrimeiroByteNaoTroca(t *testing.T) {
	a := montar(t, p("suporte", "queda, bom", ""))
	r, corpo := a.conversar("suporte", "oi", true)
	texto, fim := juntar(corpo)
	if fim || texto == "" || strings.Contains(texto, respostaBoa) || !strings.Contains(corpo, "resposta_interrompida") || r.Header.Get("X-Iris-Modelo") != "queda" {
		t.Fatal(fim, corpo)
	}
	if n := len(a.falso.Recebidos()); n != 1 {
		t.Fatal("tentou outro modelo depois do primeiro byte", n)
	}
	if c := a.ultima(1); c.Resultado != registro.Interrompido || a.disj.Saude("queda").Falhas != 1 {
		t.Fatalf("%+v", c)
	}
}

func TestDesconectarCancela(t *testing.T) {
	for _, modelo := range []string{"travado", "bom"} {
		t.Run(modelo, func(t *testing.T) {
			a := montar(t, strings.Replace(p("suporte", modelo, ""), "600ms", "2s", 1))
			a.falso.Intervalo = 500 * time.Millisecond
			ctx, sair := context.WithCancel(t.Context())
			go func() {
				r, _ := http.NewRequestWithContext(ctx, "POST", a.url+"/v1/chat/completions", strings.NewReader(msg("suporte", "oi", true)))
				r.Header.Set("Authorization", "Bearer "+a.chaves["horatio"])
				if resp, err := http.DefaultClient.Do(r); err == nil {
					_, _ = io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
				}
			}()
			for len(a.falso.Recebidos()) == 0 {
				time.Sleep(time.Millisecond)
			}
			time.Sleep(50 * time.Millisecond)
			t0 := time.Now()
			sair()
			select {
			case q := <-a.falso.Cancelou:
				if d := q.Sub(t0); d > 100*time.Millisecond {
					t.Fatal("cancelou tarde:", d)
				}
			case <-time.After(time.Second):
				t.Fatal("a geração continuou depois de o cliente sair")
			}
			if c := a.ultima(1); c.Resultado != registro.Cancelado {
				t.Fatalf("%+v", c)
			}
			if a.disj.Saude(modelo).Falhas != 0 {
				t.Fatal("a saída do cliente não é defeito do modelo")
			}
		})
	}
}

func TestDisjuntorEPausaDeCota(t *testing.T) {
	a := montar(t, p("suporte", "fora, bom", ""), p("limite", "cota, bom", ""))
	for range 7 {
		a.conversar("suporte", "oi", false)
		a.conversar("limite", "oi", false)
	}
	n := map[string]int{}
	for _, r := range a.falso.Recebidos() {
		n[r.Modelo]++
	}
	if n["falso-500"] != 5 || n["falso-429"] != 1 {
		t.Fatal(n)
	}
}

func TestSegundaTentativaEmParalelo(t *testing.T) {
	a := montar(t, p("suporte", "lento, bom", "segunda_tentativa: 50ms"))
	a.falso.Demora = 400 * time.Millisecond
	t0 := time.Now()
	r, _ := a.conversar("suporte", "oi", true)
	if d := time.Since(t0); r.Header.Get("X-Iris-Modelo") != "bom" || d > 250*time.Millisecond {
		t.Fatal(r.Header.Get("X-Iris-Modelo"), d)
	}
	select {
	case <-a.falso.Cancelou:
	case <-time.After(time.Second):
		t.Fatal("quem perdeu precisa ser cancelado")
	}
	// O mais lento ainda serve se o segundo falhar.
	a = montar(t, p("suporte", "lento, fora", "segunda_tentativa: 50ms"))
	a.falso.Demora = 400 * time.Millisecond
	if r, _ := a.conversar("suporte", "oi", true); r.Header.Get("X-Iris-Modelo") != "lento" {
		t.Fatal(r.Header)
	}
}

func TestReservas(t *testing.T) {
	a := montar(t, p("classificacao", "fora", "reserva:\n  tipo: palavras_chave\n  texto: outros\n  regras:\n    - {contem: [cobrança], resposta: financeiro}"),
		p("erro", "fora", "reserva: {tipo: erro}"), p("revisao", "fora", "reserva: {tipo: job}"))
	if _, c := a.conversar("classificacao", "Dúvida na COBRANCA", false); !strings.Contains(c, `"content":"financeiro"`) {
		t.Fatal(c)
	}
	if _, c := a.conversar("classificacao", "bom dia", false); !strings.Contains(c, `"content":"outros"`) {
		t.Fatal(c)
	}
	if r, c := a.conversar("erro", "oi", false); r.StatusCode != 503 || !strings.Contains(c, "sem_modelo") {
		t.Fatal(r.StatusCode, c)
	}
	if r, c := a.conversar("revisao", "oi", false); r.StatusCode != 503 || !strings.Contains(c, "jobs_exigem_banco") {
		t.Fatal(r.StatusCode, c)
	}
}

func TestTudoRecusadoEErroDoPedido(t *testing.T) {
	a := montar(t, p("suporte", "recusa", ""))
	if r, c := a.conversar("suporte", "oi", false); r.StatusCode != 400 || !strings.Contains(c, "pedido_recusado") {
		t.Fatal(r.StatusCode, c)
	}
	if a.disj.Saude("recusa").Falhas != 0 {
		t.Fatal("pedido ruim não abre disjuntor")
	}
}

func TestAcesso(t *testing.T) {
	a := montar(t, p("suporte", "bom", "apelidos: [puck/local]\ncotas:\n  outro: {pedidos_minuto: 1}"))
	boa := msg("suporte", "oi", false)
	for _, x := range []struct {
		cliente, metodo, caminho, corpo string
		status                          int
		contem                          string
	}{
		{"", "POST", "/v1/chat/completions", boa, 401, "chave_ausente"},
		{"sem", "POST", "/v1/chat/completions", boa, 403, "perfil_nao_permitido"},
		{"leitura", "POST", "/v1/chat/completions", boa, 403, "tipo_de_chave"},
		{"operacao", "POST", "/v1/chat/completions", boa, 403, "tipo_de_chave"},
		{"horatio", "GET", "/api/v1/operacao/uso", "", 403, "tipo_de_chave"},
		{"horatio", "GET", "/metricas", "", 403, "tipo_de_chave"},
		{"horatio", "POST", "/mcp", "{}", 403, "tipo_de_chave"},
		{"operacao", "POST", "/mcp", "{}", 403, "tipo_de_chave"},
		{"", "GET", "/metricas", "", 401, "chave_ausente"},
		{"horatio", "POST", "/v1/chat/completions", msg("inexistente", "oi", false), 403, "perfil_nao_permitido"},
		{"horatio", "POST", "/v1/chat/completions", msg("puck/local", "oi", false), 200, respostaBoa},
		{"horatio", "GET", "/v1/models", "", 200, "puck/local"},
		{"sem", "GET", "/v1/models", "", 200, `"data":[]`},
		{"", "GET", "/saude", "", 200, "ok"},
		{"", "GET", "/pronto", "", 200, "pronto"},
		{"outro", "POST", "/v1/chat/completions", boa, 200, respostaBoa},
		{"outro", "POST", "/v1/chat/completions", boa, 429, "limite_de_pedidos"},
		{"horatio", "POST", "/v1/chat/completions", `{"model":`, 400, "json_invalido"},
		{"horatio", "POST", "/v1/chat/completions", `null`, 400, "json_invalido"},
		{"horatio", "POST", "/v1/chat/completions", `{"model":"suporte","messages":[]}`, 400, "mensagens_ausentes"},
		{"horatio", "POST", "/v1/chat/completions", `{"model":"suporte","n":2,"messages":[{}]}`, 400, "n_invalido"},
		{"horatio", "POST", "/v1/chat/completions", `{"model":"suporte","max_tokens":-1,"messages":[{}]}`, 400, "max_tokens_invalido"},
		{"horatio", "POST", "/api/v1/feedback", strings.Repeat(" ", 5000), 413, "corpo_grande"},
	} {
		r := a.pedir(t.Context(), x.cliente, x.metodo, x.caminho, x.corpo)
		if c := ler(r); r.StatusCode != x.status || !strings.Contains(c, x.contem) {
			t.Errorf("%s %s %s: %d %s", x.cliente, x.metodo, x.caminho, r.StatusCode, c)
		}
	}
}

func TestTextoNuncaApareceNoLogNemNoRegistro(t *testing.T) {
	a := montar(t, p("suporte", "vazio, fora, eco", ""), p("quebra", "recusa", ""), p("cai", "queda", ""))
	const segredo = "frase-que-nao-pode-vazar"
	for _, perfil := range []string{"suporte", "quebra", "cai"} {
		a.conversar(perfil, segredo, true)
		a.conversar(perfil, segredo, false)
	}
	a.ultima(6)
	b, _ := json.Marshal(a.mem.Chamadas())
	m := ler(a.pedir(t.Context(), "operacao", "GET", "/metricas", ""))
	otlp, _ := json.Marshal(telemetria.Carga(a.mem.Chamadas()))
	for onde, s := range map[string]string{"log": a.log.String(), "registro": string(b), "métricas": m, "otlp": string(otlp)} {
		if strings.Contains(s, segredo) || strings.Contains(s, a.chaves["horatio"]) {
			t.Errorf("vazou em %s", onde)
		}
	}
	if !strings.Contains(m, `iris_chamadas_total{perfil="suporte",modelo="eco",resultado="ok",origem="chat"} 2`) {
		t.Error(m)
	}
}

func TestSoCamposConhecidosSeguem(t *testing.T) {
	a := montar(t, p("suporte", "chamada", ""))
	r := a.pedir(t.Context(), "horatio", "POST", "/v1/chat/completions", `{"model":"suporte","user":"ana@x.com","metadata":{"a":1},"temperature":0.1,
		"max_completion_tokens":9999,"tools":[{"type":"function","function":{"name":"consultar"}}],"messages":[{"role":"user","content":"oi"}]}`)
	if c := ler(r); r.StatusCode != 200 || !strings.Contains(c, `"tool_calls"`) {
		t.Fatal(c)
	}
	c := a.falso.Recebidos()[0].Corpo
	if strings.Contains(c, "ana@") || strings.Contains(c, "metadata") || !strings.Contains(c, `"temperature":0.1`) || !strings.Contains(c, `"max_tokens":50`) ||
		!strings.Contains(c, "consultar") || strings.Contains(c, "max_completion_tokens") {
		t.Fatal(c)
	}
}

func TestAvaliacao(t *testing.T) {
	a := montar(t, p("suporte", "bom", ""), p("cai", "fora", ""))
	r, _ := a.conversar("suporte", "oi", false)
	id := r.Header.Get("X-Iris-Id")
	a.ultima(1)
	r, _ = a.conversar("cai", "oi", false)
	reserva := r.Header.Get("X-Iris-Id")
	a.ultima(2)
	for _, x := range []struct {
		cliente, corpo string
		status         int
	}{
		{"horatio", `{"id":"` + id + `","util":true}`, 204}, {"horatio", `{"id":"` + id + `","util":false}`, 204},
		{"outro", `{"id":"` + id + `","util":true}`, 404}, {"horatio", `{"id":"` + reserva + `","util":true}`, 404},
		{"horatio", `{"id":"` + id + `"}`, 400}, {"horatio", `{"id":"x","util":true}`, 400},
	} {
		if r := a.pedir(t.Context(), x.cliente, "POST", "/api/v1/feedback", x.corpo); r.StatusCode != x.status {
			t.Errorf("%+v: %d", x, r.StatusCode)
		}
	}
	u := ler(a.pedir(t.Context(), "operacao", "GET", "/api/v1/operacao/uso?dias=1", ""))
	if !strings.Contains(u, `"uteis":0,"avaliacoes":1`) || !strings.Contains(u, "amostra_insuficiente") || !strings.Contains(u, `"custo_usd":null`) {
		t.Fatal(u)
	}
}

func TestCacheSoComMarcaDeGeral(t *testing.T) {
	a := montar(t, p("suporte", "bom", "cache: {validade: 1m, semantico: true, modelo_vetor: bom, semelhanca: 0.97}"))
	n := func() int { return len(a.falso.Recebidos()) }
	a.conversar("suporte", "onde está minha entrega?", false)
	a.conversar("suporte", "onde está minha entrega?", false)
	if n() != 2 {
		t.Fatal("sem a marca, nada pode vir do cache")
	}
	a.conversar("suporte", "qual o horário de atendimento?", false, "X-Iris-Cache", "geral")
	r, c := a.conversar("suporte", "qual o horário de atendimento?", false, "X-Iris-Cache", "geral")
	if n() != 3 || !strings.Contains(c, respostaBoa) || !strings.Contains(c, "iris/cache") || r.Header.Get("X-Iris-Degradado") != "" {
		t.Fatal(n(), c)
	}
	a.conversar("suporte", "qual é o horário de atendimento", true, "X-Iris-Cache", "geral")
	if n() != 3 {
		t.Fatal("pergunta parecida deveria vir do cache")
	}
	a.conversar("suporte", "quanto custa o frete para goiânia?", false, "X-Iris-Cache", "geral")
	if n() != 4 {
		t.Fatal("pergunta diferente não pode vir do cache")
	}
	ler(a.pedir(t.Context(), "outro", "POST", "/v1/chat/completions", msg("suporte", "qual o horário de atendimento?", false), "X-Iris-Cache", "geral"))
	if n() != 5 {
		t.Fatal("um cliente leu o cache do outro")
	}
}

func TestMCP(t *testing.T) {
	a := montar(t, p("suporte", "bom", ""))
	chamar := func(metodo, params string) string {
		return ler(a.pedir(t.Context(), "leitura", "POST", "/mcp", fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, metodo, params),
			"MCP-Protocol-Version", "2025-06-18"))
	}
	lista := chamar("tools/list", "{}")
	if strings.Count(lista, `"readOnlyHint":true`) != 5 {
		t.Fatal(lista)
	}
	for _, x := range []struct{ nome, args, contem string }{
		{"iris_perfis", "{}", `"nome":"suporte"`},
		{"iris_validar_perfil", `{"yaml":"versao: 9"}`, `"valido":false`},
		{"iris_simular_rota", `{"perfil":"suporte","tokens_entrada":10}`, `"escolhido":"bom"`},
		{"iris_simular_rota", `{"perfil":"suporte","tokens_entrada":999999}`, `"motivo":"sem_janela"`},
		{"iris_simular_rota", `{"perfil":"nao","tokens_entrada":1}`, `"isError":true`},
		{"iris_saude", "{}", `"situacao":"fechado"`},
		{"iris_uso", "{}", `"dias":7`},
	} {
		if r := chamar("tools/call", fmt.Sprintf(`{"name":%q,"arguments":%s}`, x.nome, x.args)); !strings.Contains(r, x.contem) {
			t.Errorf("%s: %s", x.nome, r)
		}
	}
	if len(a.falso.Recebidos()) != 0 {
		t.Fatal("uma consulta chamou modelo")
	}
}

func TestVerificacaoDosNomes(t *testing.T) {
	a := montar(t, p("suporte", "bom", ""))
	n := &consulta.Nomes{}
	a.servidor.Consultas.Nomes = n
	cfg := *a.servidor.Servico.Vigia.Atual()
	cfg.Modelos = map[string]perfil.Modelo{"bom": cfg.Modelos["bom"], "lento": cfg.Modelos["lento"], "sumiu": {Provedor: "falso", Nome: "llama-desligado"}}
	delete(cfg.Provedores, "externo")
	sumidos, falhas := n.Verificar(t.Context(), &cfg, provedor.NovosClientes())
	if fmt.Sprint(sumidos) != "[sumiu]" || len(falhas) != 0 || !*n.Existe("lento") || n.Existe("outro") != nil {
		t.Fatal(sumidos, falhas)
	}
}

func TestPainelECORS(t *testing.T) {
	a := montar(t, p("suporte", "bom", ""))
	r := a.pedir(t.Context(), "", "GET", "/painel/", "")
	if r.StatusCode != 200 || !strings.Contains(r.Header.Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatal(r.StatusCode, r.Header)
	}
	for _, c := range []string{"/painel/painel.js", "/painel/painel.css", "/painel/design/tokens.css"} {
		if r := a.pedir(t.Context(), "", "GET", c, ""); r.StatusCode != 200 {
			t.Error(c, r.StatusCode)
		}
	}
	for origem, espera := range map[string]string{"https://painel.exemplo": "https://painel.exemplo", "https://mau.exemplo": ""} {
		r := a.pedir(t.Context(), "", "OPTIONS", "/api/v1/operacao/uso", "", "Origin", origem)
		if r.StatusCode != 204 || r.Header.Get("Access-Control-Allow-Origin") != espera {
			t.Error(origem, r.StatusCode, r.Header)
		}
	}
	if r := a.pedir(t.Context(), "operacao", "GET", "/api/v1/operacao/uso?dias=999", ""); r.StatusCode != 400 {
		t.Error(r.StatusCode)
	}
}
