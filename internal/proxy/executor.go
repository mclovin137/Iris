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

// Executor tenta os modelos na ordem da cadeia.
type Executor struct {
	Provedores  *provedor.Clientes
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
	cands := make([]rota.Candidato, len(p.cadeia))
	for i, m := range p.cadeia {
		cands[i] = rota.Candidato{Modelo: m, Provedor: p.cfg.Modelos[m].Provedor}
	}
	var (
		est       rota.Estado
		feitas    = []registro.Tentativa{}
		emVoo     int
		recusados int
		segunda   <-chan time.Time
		chegada   = make(chan retorno, len(cands))
		cancelar  = map[string]context.CancelFunc{}
	)
	iniciar := func() bool {
		c, ok := rota.Proximo(cands, est, time.Now(), rota.PoliticaPadrao)
		sobra := time.Until(p.limite)
		if !ok || sobra <= 0 {
			return false
		}
		faltam := min(len(cands), rota.PoliticaPadrao.MaxTentativas) - len(est.Tentativas)
		est.Tentativas = append(est.Tentativas, c)
		emVoo++
		prazo := sobra / time.Duration(max(1, faltam))
		if p.perfil.SegundaTentativa > 0 {
			prazo = sobra // o próximo já começa em paralelo; não é preciso derrubar este
		}
		propria, parar := context.WithCancel(ctx)
		cancelar[c.Modelo] = parar
		go func() {
			t := time.Now()
			a, err := x.tentar(propria, p, c, prazo)
			chegada <- retorno{a, c, err, time.Since(t).Milliseconds()}
		}()
		if d := p.perfil.SegundaTentativa.D(); d > 0 {
			segunda = time.After(d)
		}
		return true
	}
	// sair cancela quem perdeu e recolhe quem ainda chegar, para não vazar conexão.
	sair := func(venceu string) {
		for m, parar := range cancelar {
			if m != venceu {
				parar()
			}
		}
		if n := emVoo; n > 0 {
			go func() {
				for range n {
					if r := <-chegada; r.a != nil {
						r.a.encerra(context.Canceled)
					}
				}
			}()
		}
	}
	iniciar()
	for emVoo > 0 {
		select {
		case <-ctx.Done():
			sair("")
			return nil, feitas, ctx.Err()
		case <-segunda:
			segunda = nil
			iniciar()
		case r := <-chegada:
			emVoo--
			if r.err == nil {
				feitas = append(feitas, registro.Tentativa{Modelo: r.c.Modelo, Resultado: registro.OK, DuracaoMS: r.ms})
				sair(r.c.Modelo)
				soltar, parar := r.a.encerra, cancelar[r.c.Modelo]
				r.a.encerra = func(e error) { soltar(e); parar() }
				return r.a, feitas, nil
			}
			tipo := tipoDe(r.err)
			if tipo == provedor.Recusado {
				recusados++
			}
			feitas = append(feitas, registro.Tentativa{Modelo: r.c.Modelo, Resultado: tipo, DuracaoMS: r.ms})
			if emVoo == 0 {
				iniciar()
			}
		}
	}
	sair("")
	if len(feitas) > 0 && recusados == len(feitas) {
		return nil, feitas, ErrRecusado
	}
	return nil, feitas, ErrSemModelo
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
		if err == nil && p.validar != nil && p.validar(a.inteira.Texto) != nil {
			err = &provedor.Erro{Tipo: Invalido, Status: 200}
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
	case errors.As(err, &e) && (e.Tipo == provedor.Recusado || e.Tipo == Invalido):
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
			return nil, &provedor.Erro{Tipo: provedor.Vazio, Status: 200}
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
