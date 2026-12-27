package job

import (
	"context"

	"github.com/mclovin137/Iris/internal/registro"
)

// VerJobActor junta a linha do banco com o texto ainda em memória.
type VerJobActor struct {
	DAO        VerDAO
	Resultados *Resultados
}

func (a *VerJobActor) Executar(ctx context.Context, cliente, id string) (Situacao, error) {
	if !registro.IDValido(id) {
		return Situacao{}, ErrAusente
	}
	s, err := a.DAO.Ver(ctx, cliente, id)
	if err != nil || s.Situacao != Concluido {
		return s, err
	}
	texto, ok := a.Resultados.ler(id, s.Posse)
	if ok {
		s.Resultado = &texto
	}
	s.ResultadoExpirado = !ok
	return s, nil
}
