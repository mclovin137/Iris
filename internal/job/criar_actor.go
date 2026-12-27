package job

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/perfil"
	"github.com/mclovin137/Iris/internal/proxy"
	"github.com/mclovin137/Iris/internal/registro"
)

// MaxEntrada limita o pedido, que fica no banco enquanto espera.
const MaxEntrada = 1 << 20

const (
	maxTentativas    = 20
	tentativasPadrao = 5
	maxIdempotencia  = 128
)

var (
	ErrGrande       = errors.New("o pedido é grande demais para virar job")
	ErrTentativas   = errors.New("max_tentativas deve ficar entre 1 e 20")
	ErrIdempotencia = errors.New("Idempotency-Key aceita até 128 caracteres")
)

// Solicitacao é o que o cliente pede, ainda sem conferir.
type Solicitacao struct {
	Pedido, Esquema json.RawMessage
	Idempotencia    string
	// MaxTentativas zero usa o padrão.
	MaxTentativas int
}

// CriarJobActor confere a solicitação e a põe na fila.
type CriarJobActor struct {
	DAO   CriarDAO
	Vigia *perfil.Vigia
}

func (a *CriarJobActor) Executar(ctx context.Context, cli acesso.Cliente, s Solicitacao) (id string, repetido bool, err error) {
	if len(s.Pedido) > MaxEntrada {
		return "", false, ErrGrande
	}
	p, err := proxy.LerPedido(s.Pedido)
	if err != nil {
		return "", false, err
	}
	if err := s.conferir(); err != nil {
		return "", false, err
	}
	canonico, _, ok := a.Vigia.Atual().Perfil(p.Perfil)
	if !ok || !cli.PodeUsar(canonico) {
		return "", false, proxy.ErrPerfil
	}
	return a.Criar(ctx, Novo{Cliente: cli.Nome, Perfil: canonico, Idempotencia: s.Idempotencia, Entrada: s.Pedido,
		Esquema: s.Esquema, MaxTentativas: s.MaxTentativas, TemWebhook: cli.Webhook != ""})
}

// conferir completa o que é opcional e recusa o que não cabe.
func (s *Solicitacao) conferir() error {
	if s.MaxTentativas == 0 {
		s.MaxTentativas = tentativasPadrao
	}
	if s.MaxTentativas < 1 || s.MaxTentativas > maxTentativas {
		return ErrTentativas
	}
	if string(s.Esquema) == "null" {
		s.Esquema = nil
	}
	if len(s.Esquema) > 0 {
		if _, err := Validador(s.Esquema); err != nil {
			return err
		}
	}
	if len(s.Idempotencia) > maxIdempotencia {
		return ErrIdempotencia
	}
	return nil
}

// Criar é idempotente por cliente e chave; repetido devolve o mesmo ID. Tudo em uma transação.
func (a *CriarJobActor) Criar(ctx context.Context, n Novo) (id string, repetido bool, err error) {
	err = a.DAO.Criando(ctx, n.Cliente, func(d CriacaoDAO) error {
		id, err = existente(ctx, d, n)
		if repetido = err == nil; repetido || !errors.Is(err, ErrAusente) {
			return err
		}
		ocupacao, err := d.Ocupacao(ctx, n.Cliente)
		if err != nil {
			return err
		}
		if !ocupacao.cabe(n.Tamanho()) {
			return ErrLotado
		}
		id = registro.NovoID()
		return d.Inserir(ctx, id, n)
	})
	if err != nil {
		return "", false, err
	}
	return id, repetido, nil
}

// existente acha o job da mesma chave. Depois do fim o hash já foi apagado e não há o que comparar.
func existente(ctx context.Context, d CriacaoDAO, n Novo) (string, error) {
	if n.Idempotencia == "" {
		return "", ErrAusente
	}
	id, hash, err := d.PorIdempotencia(ctx, n.Cliente, n.Idempotencia)
	if err != nil {
		return "", err
	}
	if hash != nil && *hash != n.Hash() {
		return "", ErrConflito
	}
	return id, nil
}
