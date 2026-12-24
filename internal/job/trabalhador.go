package job

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/perfil"
	"github.com/mclovin137/Iris/internal/proxy"
)

// Clientes busca o cadastro atual: chave revogada para o job também.
type Clientes interface {
	ClientePorNome(ctx context.Context, nome string) (acesso.Cliente, error)
}

// Trabalhadores executam os jobs pelo mesmo Servico dos pedidos, com as mesmas filas e regras.
type Trabalhadores struct {
	Fila       *Fila
	Servico    *proxy.Servico
	Clientes   Clientes
	Entregador *Entregador
	Vigia      *perfil.Vigia
	N          int
	Posse      time.Duration
	Intervalo  time.Duration
	// Recuo antes da tentativa n+1.
	Recuo func(n int) time.Duration
	// EsperaCota é a pausa quando o limite de pedidos por minuto acaba.
	EsperaCota time.Duration

	mu         sync.Mutex
	porPerfil  map[string]int
	resultados map[string]guardado
}

type guardado struct {
	texto string
	ate   time.Time
}

const (
	guardaResultado = time.Hour
	maxResultados   = 1000
)

// RecuoPadrao vai de 10 s a 10 min.
func RecuoPadrao(n int) time.Duration { return min(10*time.Second<<min(n-1, 10), 10*time.Minute) }

// Rodar bloqueia até o contexto acabar e os jobs em andamento serem devolvidos.
func (t *Trabalhadores) Rodar(ctx context.Context) {
	var wg sync.WaitGroup
	for range t.N {
		wg.Go(func() { t.lacar(ctx) })
	}
	wg.Go(func() {
		relogio := time.NewTicker(t.Posse / 2)
		defer relogio.Stop()
		for {
			if n, err := t.Fila.EncerrarVencidos(ctx); err != nil && ctx.Err() == nil {
				slog.Error("não foi possível encerrar jobs vencidos", "erro", err)
			} else if n > 0 {
				slog.Warn("jobs encerrados por posse vencida", "quantidade", n)
			}
			t.esquecer()
			select {
			case <-ctx.Done():
				return
			case <-relogio.C:
			}
		}
	})
	wg.Wait()
}

func (t *Trabalhadores) lacar(ctx context.Context) {
	for ctx.Err() == nil {
		j, err := t.assumir(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("não foi possível assumir um job", "erro", err)
		}
		if j == nil {
			select {
			case <-ctx.Done():
			case <-time.After(t.Intervalo):
			}
			continue
		}
		t.processar(ctx, j)
		t.contar(j.Perfil, -1)
	}
}

func (t *Trabalhadores) contar(p string, n int) {
	t.mu.Lock()
	t.porPerfil[p] += n
	t.mu.Unlock()
}

// assumir segura a trava para dois trabalhadores não passarem juntos do limite do perfil.
func (t *Trabalhadores) assumir(ctx context.Context) (*Job, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.porPerfil == nil {
		t.porPerfil, t.resultados = map[string]int{}, map[string]guardado{}
	}
	var cheios []string
	for nome, p := range t.Vigia.Atual().Perfis {
		if p.Simultaneos > 0 && t.porPerfil[nome] >= p.Simultaneos {
			cheios = append(cheios, nome)
		}
	}
	j, err := t.Fila.Assumir(ctx, t.Posse, cheios)
	if j != nil {
		t.porPerfil[j.Perfil]++
	}
	return j, err
}

// fim é o que decidir com um job depois de tentar.
type fim struct {
	resumo proxy.Resumo
	motivo string
	// definitivo não adianta tentar de novo.
	definitivo bool
	// semVez não é falha: o pedido nem chegou a um modelo.
	semVez bool
}

func (t *Trabalhadores) processar(pai context.Context, j *Job) {
	ctx, cancelar := context.WithCancelCause(pai)
	defer cancelar(nil)
	go t.renovar(ctx, cancelar, j)

	cli, err := t.Clientes.ClientePorNome(ctx, j.Cliente)
	f := fim{motivo: "cliente_sem_acesso", definitivo: errors.Is(err, acesso.ErrAusente)}
	if err == nil {
		f = t.executar(ctx, cli, j)
	}
	// Gravações finais não podem morrer com o desligamento.
	grava, soltar := context.WithTimeout(context.WithoutCancel(pai), 5*time.Second)
	defer soltar()
	switch {
	case errors.Is(context.Cause(ctx), ErrPerdeuPosse):
		return
	case pai.Err() != nil:
		t.avisar(j, t.Fila.Devolver(grava, j, 0))
		return
	case f.semVez:
		t.avisar(j, t.Fila.Devolver(grava, j, t.EsperaCota))
		return
	case f.motivo != "" && !f.definitivo && j.Tentativas < j.Max:
		t.avisar(j, t.Fila.Adiar(grava, j, t.Recuo(j.Tentativas), f.motivo))
		return
	}
	// Última tentativa: a reserva do perfil ainda vale como resposta degradada.
	falhou := f.motivo != "" && !f.resumo.Degradado
	webhook := t.entregar(ctx, cli, j, f, falhou)
	if pai.Err() != nil && webhook != "entregue" && webhook != "sem_webhook" {
		t.avisar(j, t.Fila.Devolver(grava, j, 0))
		return
	}
	final, soltarFinal := context.WithTimeout(context.WithoutCancel(pai), 5*time.Second)
	defer soltarFinal()
	if falhou {
		t.avisar(j, t.Fila.Falhar(final, j, f.motivo, webhook))
		return
	}
	t.guardar(j.ID, f.resumo.Texto)
	t.avisar(j, t.Fila.Concluir(final, j, f.resumo.ID, f.resumo.Modelo, f.resumo.Degradado, webhook))
}

func (t *Trabalhadores) avisar(j *Job, err error) {
	if err != nil {
		slog.Warn("job sem gravação", "job", j.ID, "erro", err)
	}
}

func (t *Trabalhadores) renovar(ctx context.Context, cancelar context.CancelCauseFunc, j *Job) {
	relogio := time.NewTicker(t.Posse / 3)
	defer relogio.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-relogio.C:
			if err := t.Fila.Renovar(ctx, j, t.Posse); errors.Is(err, ErrPerdeuPosse) {
				cancelar(ErrPerdeuPosse)
				return
			}
		}
	}
}

func (t *Trabalhadores) executar(ctx context.Context, cli acesso.Cliente, j *Job) fim {
	p, err := proxy.LerPedido(j.Entrada)
	if err != nil {
		return fim{motivo: "pedido_invalido", definitivo: true}
	}
	p.Fluxo, p.Perfil = false, j.Perfil
	var validar func(string) error
	if len(j.Esquema) > 0 {
		if validar, err = Validador(j.Esquema); err != nil {
			return fim{motivo: "esquema_invalido", definitivo: true}
		}
	}
	r, err := t.Servico.Atender(ctx, cli, p, proxy.Opcoes{Origem: "job", Validar: validar}, muda{})
	switch {
	case errors.Is(err, proxy.ErrPerfil):
		return fim{motivo: "cliente_sem_acesso", definitivo: true}
	case errors.Is(err, proxy.ErrRecusado):
		return fim{motivo: "pedido_recusado", definitivo: true}
	case errors.Is(err, acesso.ErrPedidos):
		return fim{motivo: "limite_de_pedidos", semVez: true}
	case errors.Is(err, acesso.ErrTokens):
		return fim{motivo: "cota_do_mes", definitivo: true}
	case err != nil || r.Job:
		return fim{motivo: "sem_modelo"}
	case r.Degradado:
		// Texto de reserva fora do formato pedido não serve como resultado.
		if validar != nil && validar(r.Texto) != nil {
			r.Degradado = false
		}
		return fim{resumo: r, motivo: "sem_modelo"}
	}
	return fim{resumo: r}
}

type muda struct{}

func (muda) Cabecalho(proxy.Resumo) {}
func (muda) Inteira([]byte) error   { return nil }
func (muda) Evento([]byte) error    { return nil }
func (muda) Fim(error) error        { return nil }

type aviso struct {
	ID        string          `json:"id"`
	Perfil    string          `json:"perfil"`
	Situacao  string          `json:"situacao"`
	Degradado bool            `json:"degradado"`
	Modelo    string          `json:"modelo,omitempty"`
	ChamadaID string          `json:"chamada_id,omitempty"`
	Motivo    string          `json:"motivo,omitempty"`
	Resultado string          `json:"resultado,omitempty"`
	JSON      json.RawMessage `json:"resultado_json,omitempty"`
}

func (t *Trabalhadores) entregar(ctx context.Context, cli acesso.Cliente, j *Job, f fim, falhou bool) string {
	if cli.Webhook == "" {
		return "sem_webhook"
	}
	a := aviso{ID: j.ID, Perfil: j.Perfil, Situacao: Falhou, Motivo: f.motivo}
	if !falhou {
		a = aviso{ID: j.ID, Perfil: j.Perfil, Situacao: Concluido, Degradado: f.resumo.Degradado, Modelo: f.resumo.Modelo,
			ChamadaID: f.resumo.ID, Resultado: f.resumo.Texto}
		if len(j.Esquema) > 0 {
			a.JSON = json.RawMessage(limpar(f.resumo.Texto))
		}
	}
	corpo, err := json.Marshal(a)
	if err != nil {
		return "falhou"
	}
	// Só entrega quem ainda é o dono: um trabalhador atrasado não manda resultado velho.
	if err := t.Fila.Renovar(ctx, j, t.Posse); err != nil {
		return "falhou"
	}
	if err := t.Entregador.Entregar(ctx, j.Cliente, cli.Webhook, corpo); err != nil {
		slog.Warn("webhook não entregue", "job", j.ID, "cliente", j.Cliente)
		return "falhou"
	}
	return "entregue"
}

func (t *Trabalhadores) guardar(id, texto string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.resultados) >= maxResultados {
		for k := range t.resultados {
			delete(t.resultados, k)
			break
		}
	}
	t.resultados[id] = guardado{texto, time.Now().Add(guardaResultado)}
}

func (t *Trabalhadores) esquecer() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, v := range t.resultados {
		if time.Now().After(v.ate) {
			delete(t.resultados, k)
		}
	}
}

// Ver junta a linha do banco com o texto ainda em memória.
func (t *Trabalhadores) Ver(ctx context.Context, cliente, id string) (Situacao, error) {
	s, err := t.Fila.Ver(ctx, cliente, id)
	if err != nil || s.Situacao != Concluido {
		return s, err
	}
	t.mu.Lock()
	g, ok := t.resultados[id]
	t.mu.Unlock()
	if ok && time.Now().Before(g.ate) {
		s.Resultado = &g.texto
	} else {
		s.ResultadoExpirado = true
	}
	return s, nil
}

// Validador compila um JSON Schema. Referência externa não é buscada.
func Validador(esquema json.RawMessage) (func(string) error, error) {
	var s jsonschema.Schema
	if err := json.Unmarshal(esquema, &s); err != nil {
		return nil, err
	}
	r, err := s.Resolve(nil)
	if err != nil {
		return nil, err
	}
	return func(texto string) error {
		var v any
		if err := json.Unmarshal(limpar(texto), &v); err != nil {
			return err
		}
		return r.Validate(v)
	}, nil
}

// limpar tira a cerca de Markdown que alguns modelos põem em volta do JSON.
func limpar(texto string) []byte {
	b := bytes.TrimSpace([]byte(texto))
	if resto, ok := bytes.CutPrefix(b, []byte("```")); ok {
		resto = bytes.TrimPrefix(resto, []byte("json"))
		b = bytes.TrimSpace(bytes.TrimSuffix(resto, []byte("```")))
	}
	return b
}
