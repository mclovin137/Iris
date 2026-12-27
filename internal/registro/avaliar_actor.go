package registro

import (
	"context"
	"errors"
)

var (
	// ErrChamada cobre chamada inexistente e chamada de outro cliente: a resposta não diz qual.
	ErrChamada = errors.New("chamada não encontrada")
	// ErrID evita consultar o banco com qualquer texto.
	ErrID = errors.New("id de chamada inválido")
)

// AvaliacaoDAO devolve ErrChamada se a chamada não é deste cliente ou não teve modelo.
type AvaliacaoDAO interface {
	Avaliar(ctx context.Context, cliente string, a Avaliacao) error
}

// AvaliarRespostaActor guarda se uma resposta foi útil. Mandar de novo troca a avaliação.
type AvaliarRespostaActor struct{ DAO AvaliacaoDAO }

func (a *AvaliarRespostaActor) Executar(ctx context.Context, cliente string, av Avaliacao) error {
	if !IDValido(av.ChamadaID) {
		return ErrID
	}
	return a.DAO.Avaliar(ctx, cliente, av)
}
