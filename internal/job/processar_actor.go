package job

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/proxy"
	"github.com/mclovin137/Iris/internal/resiliencia"
)

// ProcessarJobActor executa um job pelo mesmo Servico dos pedidos, com as mesmas filas e regras.
type ProcessarJobActor struct {
	DAO        PosseDAO
	Servico    *proxy.Servico
	Clientes   ClienteDAO
	Entregador IntegracaoWebhook
	Resultados *Resultados
	Posse      time.Duration
	// Recuo antes da tentativa n+1.
	Recuo func(n int) time.Duration
	// EsperaCota é a pausa quando o limite de pedidos por minuto acaba.
	EsperaCota time.Duration

	entregas sync.WaitGroup
	filas    *resiliencia.Filas
}

// RecuoPadrao vai de 10 s a 10 min.
func RecuoPadrao(n int) time.Duration { return min(10*time.Second<<min(n-1, 10), 10*time.Minute) }

// fim é o que decidir com um job depois de tentar.
type fim struct {
	resumo proxy.Resumo
	motivo string
	// definitivo não adianta tentar de novo.
	definitivo bool
	// semVez não é falha: o pedido nem chegou a um modelo.
	semVez bool
}

// processar executa e, se houver webhook, deixa a entrega para outra goroutine: um destino lento não
// segura o trabalhador nem a vaga do perfil.
func (a *ProcessarJobActor) processar(pai context.Context, j *Job) {
	ctx, cancelar := context.WithCancelCause(pai)
	go a.renovar(ctx, cancelar, j)

	cli, err := a.Clientes.ClientePorNome(ctx, j.Cliente)
	f := fim{motivo: "cliente_sem_acesso", definitivo: errors.Is(err, acesso.ErrAusente)}
	if err == nil {
		f = a.executar(ctx, cli, j)
	}
	terminou := f.motivo == "" || f.definitivo || j.Tentativas >= j.Max
	if !errors.Is(context.Cause(ctx), ErrPerdeuPosse) && pai.Err() == nil && !f.semVez && terminou && cli.Webhook != "" {
		a.entregas.Go(func() {
			defer cancelar(nil)
			a.finalizar(pai, ctx, cli, j, f, a.entregar(ctx, cli, j, f))
		})
		return
	}
	defer cancelar(nil)
	switch {
	case errors.Is(context.Cause(ctx), ErrPerdeuPosse):
	case pai.Err() != nil:
		a.gravar(pai, j, func(c context.Context) error { return a.DAO.Devolver(c, j, 0) })
	case f.semVez:
		a.gravar(pai, j, func(c context.Context) error { return a.DAO.Devolver(c, j, a.EsperaCota) })
	case !terminou:
		a.gravar(pai, j, func(c context.Context) error { return a.DAO.Adiar(c, j, a.Recuo(j.Tentativas), f.motivo) })
	default:
		a.finalizar(pai, ctx, cli, j, f, SemWebhook)
	}
}

// falhou: na última tentativa, a reserva do perfil ainda vale como resposta degradada.
func (f fim) falhou() bool { return f.motivo != "" && !f.resumo.Degradado }

func (a *ProcessarJobActor) finalizar(pai, ctx context.Context, cli acesso.Cliente, j *Job, f fim, webhook string) {
	switch {
	case errors.Is(context.Cause(ctx), ErrPerdeuPosse):
	case pai.Err() != nil && webhook == WebhookFalhou:
		a.gravar(pai, j, func(c context.Context) error { return a.DAO.Devolver(c, j, 0) })
	case f.falhou():
		a.gravar(pai, j, func(c context.Context) error { return a.DAO.Falhar(c, j, f.motivo, webhook) })
	default:
		// Antes de Concluir, para o GET nunca ver "concluído" sem o texto. A posse na chave impede que um
		// trabalhador atrasado troque o texto do atual.
		a.Resultados.guardar(j.ID, j.Posse, f.resumo.Texto)
		a.gravar(pai, j, func(c context.Context) error {
			return a.DAO.Concluir(c, j, f.resumo.ID, f.resumo.Modelo, f.resumo.Degradado, webhook)
		})
	}
}

// gravar usa prazo próprio: a gravação final não pode morrer com o desligamento.
func (a *ProcessarJobActor) gravar(pai context.Context, j *Job, fn func(context.Context) error) {
	c, soltar := context.WithTimeout(context.WithoutCancel(pai), 5*time.Second)
	defer soltar()
	a.avisar(j, fn(c))
}

func (a *ProcessarJobActor) avisar(j *Job, err error) {
	if err != nil {
		slog.Warn("job sem gravação", "job", j.ID, "erro", err)
	}
}

func (a *ProcessarJobActor) renovar(ctx context.Context, cancelar context.CancelCauseFunc, j *Job) {
	relogio := time.NewTicker(a.Posse / 3)
	defer relogio.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-relogio.C:
			if err := a.DAO.Renovar(ctx, j, a.Posse); errors.Is(err, ErrPerdeuPosse) {
				cancelar(ErrPerdeuPosse)
				return
			}
		}
	}
}

func (a *ProcessarJobActor) executar(ctx context.Context, cli acesso.Cliente, j *Job) fim {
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
	r, err := a.Servico.Atender(ctx, cli, p, proxy.Opcoes{Origem: "job", Validar: validar}, muda{})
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
