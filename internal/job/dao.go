package job

import (
	"context"
	"time"

	"github.com/mclovin137/Iris/internal/acesso"
)

// CriarDAO dá a transação ao caso de uso de criação, que é o dono dela.
type CriarDAO interface {
	Criando(ctx context.Context, cliente string, fn func(CriacaoDAO) error) error
}

// CriacaoDAO só vale dentro de Criando.
type CriacaoDAO interface {
	// PorIdempotencia devolve ErrAusente se a chave é nova. O hash é nulo depois que o job termina.
	PorIdempotencia(ctx context.Context, cliente, chave string) (id string, hash *string, err error)
	Ocupacao(ctx context.Context, cliente string) (Ocupacao, error)
	Inserir(ctx context.Context, id string, n Novo) error
}

type VerDAO interface {
	Ver(ctx context.Context, cliente, id string) (Situacao, error)
}

// FilaDAO tira jobs da fila; é o que a rotina usa.
type FilaDAO interface {
	Assumir(ctx context.Context, posse time.Duration, cheios []string) (*Job, error)
	EncerrarVencidos(ctx context.Context) (int64, error)
}

// PosseDAO grava em nome de quem assumiu. Todo método devolve ErrPerdeuPosse se o número mudou.
type PosseDAO interface {
	Renovar(ctx context.Context, j *Job, posse time.Duration) error
	Adiar(ctx context.Context, j *Job, em time.Duration, motivo string) error
	Devolver(ctx context.Context, j *Job, em time.Duration) error
	Concluir(ctx context.Context, j *Job, chamada, modelo string, degradado bool, webhook string) error
	Falhar(ctx context.Context, j *Job, motivo, webhook string) error
}

// ClienteDAO busca o cadastro atual: chave revogada para o job também.
type ClienteDAO interface {
	ClientePorNome(ctx context.Context, nome string) (acesso.Cliente, error)
}

// IntegracaoWebhook entrega o resultado ao sistema do cliente.
type IntegracaoWebhook interface {
	Entregar(ctx context.Context, cliente, endereco string, corpo []byte) error
}
