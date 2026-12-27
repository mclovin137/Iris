package proxy

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/mclovin137/Iris/internal/perfil"
	"github.com/mclovin137/Iris/internal/provedor"
	"github.com/mclovin137/Iris/internal/registro"
	"github.com/mclovin137/Iris/internal/resiliencia"
	"github.com/mclovin137/Iris/internal/rota"
)

// ErrSemModelo indica que a cadeia acabou; quem chama usa a reserva.
var ErrSemModelo = errors.New("nenhum modelo respondeu")

// ErrRecusado indica que todos os modelos tentados recusaram o próprio pedido.
var ErrRecusado = errors.New("os modelos recusaram o pedido")

var errPrazo = errors.New("prazo da tentativa")

// Invalido é a resposta que chegou, mas não segue o formato pedido.
const Invalido = "formato_invalido"

// IntegracaoProvedor fala com os modelos; provedor.Clientes a atende.
type IntegracaoProvedor interface {
	Abrir(ctx context.Context, p perfil.Provedor, corpo []byte) (*provedor.Fluxo, error)
	Inteira(ctx context.Context, p perfil.Provedor, corpo []byte) (*provedor.Resposta, error)
	Vetor(ctx context.Context, p perfil.Provedor, modelo, texto string) ([]float32, error)
}

// Executor tenta os modelos na ordem da cadeia.
type Executor struct {
	Provedores  IntegracaoProvedor
	Disjuntores *resiliencia.Disjuntores
	Filas       *resiliencia.Filas
}

type plano struct {
	cfg     *perfil.Config
	perfil  perfil.Perfil
	cadeia  []string
	fluxo   bool
	corpo   func(modelo string) ([]byte, error)
	validar func(string) error
	// tokens é a estimativa de entrada, cobrada de quem foi chamado e não respondeu.
	tokens int
	// limite é o instante em que o cliente precisa do primeiro conteúdo.
	limite time.Time
}

// aberta é uma resposta que já tem conteúdo. Precisa de fechar.
type aberta struct {
	modelo  string
	inteira *provedor.Resposta
	fluxo   *provedor.Fluxo
	inicio  []provedor.Evento
	encerra func(erro error)
}

type retorno struct {
	a   *aberta
	c   rota.Candidato
	err error
	ms  int64
}

// abrir devolve o primeiro modelo com conteúdo. O prazo é um só para o pedido: cada tentativa recebe
// a parte que sobra dividida pelos modelos que faltam.
func (x *Executor) abrir(ctx context.Context, p plano) (*aberta, []registro.Tentativa, error) {
	c := x.novaCorrida(p)
	c.iniciar(ctx)
	for c.emVoo > 0 {
		select {
		case <-ctx.Done():
			c.sair("")
			return nil, c.feitas, ctx.Err()
		case <-c.segunda:
			c.segunda = nil
			c.iniciar(ctx)
		case r := <-c.chegada:
			if c.receber(r) {
				return r.a, c.feitas, nil
			}
			if c.emVoo == 0 {
				c.iniciar(ctx)
			}
		}
	}
	c.sair("")
	if len(c.feitas) > 0 && c.recusados == len(c.feitas) {
		return nil, c.feitas, ErrRecusado
	}
	return nil, c.feitas, ErrSemModelo
}

// corrida acompanha as tentativas de um pedido. Só a goroutine de abrir mexe nela; as tentativas
// respondem por chegada.
type corrida struct {
	x         *Executor
	p         plano
	cands     []rota.Candidato
	est       rota.Estado
	feitas    []registro.Tentativa
	emVoo     int
	recusados int
	segunda   <-chan time.Time
	chegada   chan retorno
	cancelar  map[string]context.CancelFunc
	abertas   map[string]time.Time
}

func (x *Executor) novaCorrida(p plano) *corrida {
	cands := make([]rota.Candidato, len(p.cadeia))
	for i, m := range p.cadeia {
		cands[i] = rota.Candidato{Modelo: m, Provedor: p.cfg.Modelos[m].Provedor}
	}
	return &corrida{x: x, p: p, cands: cands, feitas: []registro.Tentativa{}, chegada: make(chan retorno, len(cands)),
		cancelar: map[string]context.CancelFunc{}, abertas: map[string]time.Time{}}
}

// iniciar chama o próximo modelo, se houver um e ainda sobrar prazo.
func (c *corrida) iniciar(ctx context.Context) {
	cand, ok := rota.Proximo(c.cands, c.est, time.Now(), rota.PoliticaPadrao)
	sobra := time.Until(c.p.limite)
	if !ok || sobra <= 0 {
		return
	}
	faltam := min(len(c.cands), rota.PoliticaPadrao.MaxTentativas) - len(c.est.Tentativas)
	c.est.Tentativas = append(c.est.Tentativas, cand)
	c.emVoo++
	prazo := sobra / time.Duration(max(1, faltam))
	if c.p.perfil.SegundaTentativa > 0 {
		prazo = sobra // o próximo já começa em paralelo; não é preciso derrubar este
	}
	propria, parar := context.WithCancel(ctx)
	c.cancelar[cand.Modelo], c.abertas[cand.Modelo] = parar, time.Now()
	go func() {
		t := time.Now()
		a, err := c.x.tentar(propria, c.p, cand, prazo)
		c.chegada <- retorno{a, cand, err, time.Since(t).Milliseconds()}
	}()
	if d := c.p.perfil.SegundaTentativa.D(); d > 0 {
		c.segunda = time.After(d)
	}
}

// receber registra o fim de uma tentativa e diz se ela venceu.
func (c *corrida) receber(r retorno) bool {
	c.emVoo--
	delete(c.abertas, r.c.Modelo)
	if r.err == nil {
		c.feitas = append(c.feitas, registro.Tentativa{Modelo: r.c.Modelo, Resultado: registro.OK, DuracaoMS: r.ms})
		c.sair(r.c.Modelo)
		soltar, parar := r.a.encerra, c.cancelar[r.c.Modelo]
		r.a.encerra = func(e error) { soltar(e); parar() }
		return true
	}
	tipo := tipoDe(r.err)
	if tipo == provedor.Recusado {
		c.recusados++
	}
	c.feitas = append(c.feitas, registro.Tentativa{Modelo: r.c.Modelo, Resultado: tipo, DuracaoMS: r.ms, Tokens: gasto(r.err, c.p.tokens)})
	return false
}

// sair cancela quem perdeu e recolhe quem ainda chegar, para não vazar conexão.
func (c *corrida) sair(venceu string) {
	for m, parar := range c.cancelar {
		if m != venceu {
			parar()
		}
	}
	// Quem foi cancelado no meio pode ter gasto a entrada: conta na cota.
	for m, desde := range c.abertas {
		c.feitas = append(c.feitas, registro.Tentativa{Modelo: m, Resultado: registro.Cancelado,
			DuracaoMS: time.Since(desde).Milliseconds(), Tokens: c.p.tokens})
	}
	n, chegada := c.emVoo, c.chegada
	if n == 0 {
		return
	}
	go func() {
		for range n {
			if r := <-chegada; r.a != nil {
				r.a.encerra(context.Canceled)
			}
		}
	}()
}

// gasto estima os tokens de uma tentativa perdida. Recusa antes de gerar (429, 5xx, 400) não gasta.
func gasto(err error, entrada int) int {
	var e *provedor.Erro
	switch tipo := tipoDe(err); tipo {
	case provedor.Vazio, Invalido:
		if errors.As(err, &e) {
			if n := e.Uso.Total(); n > 0 {
				return n
			}
		}
		return entrada
	case provedor.Tempo, provedor.Interrompido:
		return entrada
	}
	return 0
}

func tipoDe(err error) string {
	var e *provedor.Erro
	switch {
	case errors.Is(err, errPrazo):
		return provedor.Tempo
	case errors.As(err, &e):
		return e.Tipo
	case errors.Is(err, resiliencia.ErrCheia), errors.Is(err, errFila):
		return "fila"
	}
	return "bloqueado"
}

var (
	errFila      = errors.New("tempo esgotado na fila do provedor")
	errBloqueado = errors.New("disjuntor aberto")
)

func (x *Executor) tentar(pai context.Context, p plano, c rota.Candidato, prazo time.Duration) (*aberta, error) {
	ctx, cancelar := context.WithCancelCause(pai)
	relogio := time.AfterFunc(prazo, func() { cancelar(errPrazo) })
	desistir := func() { relogio.Stop(); cancelar(nil) }

	prov := p.cfg.Provedores[c.Provedor]
	liberar, err := x.Filas.Entrar(ctx, "provedor:"+c.Provedor, prov.Simultaneos, p.perfil.Prioridade)
	if err != nil {
		desistir()
		if errors.Is(err, resiliencia.ErrCheia) {
			return nil, err
		}
		return nil, errFila // esperar na fila não é defeito do modelo
	}
	if !x.Disjuntores.Permitir(c.Modelo) {
		liberar()
		desistir()
		return nil, errBloqueado
	}
	falhar := func(err error) (*aberta, error) {
		if errors.Is(context.Cause(ctx), errPrazo) {
			err = errPrazo
		}
		x.julgar(c.Modelo, err, errors.Is(context.Cause(pai), context.Canceled))
		liberar()
		desistir()
		return nil, err
	}
	corpo, err := p.corpo(c.Modelo)
	if err != nil {
		return falhar(&provedor.Erro{Tipo: provedor.Recusado})
	}
	a := &aberta{modelo: c.Modelo}
	if p.fluxo {
		a.fluxo, err = x.Provedores.Abrir(ctx, prov, corpo)
		if err == nil {
			a.inicio, err = ateConteudo(a.fluxo)
			if err != nil {
				a.fluxo.Fechar()
			}
		}
	} else {
		a.inteira, err = x.Provedores.Inteira(ctx, prov, corpo)
		if err == nil && p.validar != nil {
			liberar() // a conferência usa só a CPU daqui; a vaga do provedor já pode servir a outro
			if p.validar(a.inteira.Texto) != nil {
				err = &provedor.Erro{Tipo: Invalido, Status: 200, Uso: a.inteira.Uso}
			}
		}
	}
	if err != nil {
		return falhar(err)
	}
	if !relogio.Stop() {
		if a.fluxo != nil {
			a.fluxo.Fechar()
		}
		return falhar(errPrazo)
	}
	a.encerra = func(erro error) {
		if a.fluxo != nil {
			a.fluxo.Fechar()
		}
		x.julgar(c.Modelo, erro, erro != nil && errors.Is(erro, context.Canceled))
		liberar()
		cancelar(nil)
	}
	return a, nil
}

// julgar traduz o fim de uma tentativa para o disjuntor.
func (x *Executor) julgar(modelo string, err error, clienteSaiu bool) {
	var e *provedor.Erro
	switch {
	case err == nil:
		x.Disjuntores.Sucesso(modelo)
	case clienteSaiu:
		x.Disjuntores.Neutro(modelo)
	case errors.As(err, &e) && e.Tipo == provedor.Cota:
		x.Disjuntores.Pausar(modelo, e.Esperar)
	case errors.As(err, &e) && (e.Tipo == provedor.Recusado || e.Tipo == provedor.Vazio || e.Tipo == Invalido):
		// Dependem do pedido: um cliente não pode tirar o modelo da rota dos outros.
		x.Disjuntores.Neutro(modelo)
	default:
		x.Disjuntores.Falha(modelo)
	}
}

// maxAntes limita os pedaços guardados antes do primeiro conteúdo.
const maxAntes = 20_000

// ateConteudo guarda os pedaços até o primeiro com conteúdo. Antes dele ainda dá para trocar de modelo.
func ateConteudo(f *provedor.Fluxo) ([]provedor.Evento, error) {
	var es []provedor.Evento
	for len(es) < maxAntes {
		e, err := f.Proximo()
		if errors.Is(err, io.EOF) {
			return nil, &provedor.Erro{Tipo: provedor.Vazio, Status: 200, Uso: f.Uso}
		}
		if err != nil {
			return nil, err
		}
		es = append(es, e)
		if e.TemConteudo {
			return es, nil
		}
	}
	return nil, &provedor.Erro{Tipo: provedor.Vazio, Status: 200}
}
