// Package acesso confere chave, escopo e cota. Não conhece modelos.
package acesso

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"sync"
	"time"
)

// Tipos de chave. Cada uma só abre a sua porta.
const (
	Produto  = "produto"  // pedidos, jobs e avaliação
	Leitura  = "leitura"  // MCP
	Operacao = "operacao" // painel e métricas
)

type Cliente struct {
	Nome     string
	Tipo     string
	Perfis   []string
	Webhook  string
	ExpiraEm *time.Time
	Revogada bool
}

// Situacao resume a chave para a listagem.
func (c Cliente) Situacao(agora time.Time) string {
	if c.Revogada {
		return "revogada"
	}
	if c.ExpiraEm != nil && agora.After(*c.ExpiraEm) {
		return "expirada"
	}
	return "ativa"
}

// PodeUsar confere o escopo da chave pelo nome canônico do perfil.
func (c Cliente) PodeUsar(perfil string) bool {
	return c.Tipo == Produto && slices.Contains(c.Perfis, perfil)
}

var (
	ErrChave    = errors.New("chave inválida, expirada ou revogada")
	ErrAusente  = errors.New("cliente não encontrado")
	reChave     = regexp.MustCompile(`^iris_[A-Za-z0-9_-]{43}$`)
	ReCliente   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	validadeMem = 5 * time.Second
)

// ClienteDAO busca o cliente pelo hash da chave; devolve ErrAusente se não existir.
type ClienteDAO interface {
	ClientePorHash(ctx context.Context, hash string) (Cliente, error)
}

// NovaChave gera 256 bits de acaso. Só o hash é guardado; a chave aparece uma vez.
func NovaChave() (chave, hash string) {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand encerra o programa se faltar entropia
	chave = "iris_" + base64.RawURLEncoding.EncodeToString(b)
	return chave, Hash(chave)
}

// Hash usa SHA-256 simples: a chave é aleatória e longa, então não há o que adivinhar.
func Hash(chave string) string {
	h := sha256.Sum256([]byte(chave))
	return hex.EncodeToString(h[:])
}

type lembrado struct {
	c   Cliente
	ate time.Time
}

// Porteiro confere chaves com uma memória curta, para não consultar o banco em todo pedido.
//
// Chave da memória: hash da chave. Prazo: 5 segundos. Invalidação: só pelo prazo, porque quem revoga é
// outro processo (iris chave revogar); por isso uma chave revogada ainda vale por até 5 segundos.
type Porteiro struct {
	Fonte ClienteDAO
	Agora func() time.Time

	mu sync.Mutex
	m  map[string]lembrado
}

func NovoPorteiro(f ClienteDAO) *Porteiro {
	return &Porteiro{Fonte: f, Agora: time.Now, m: map[string]lembrado{}}
}

func (p *Porteiro) Conferir(ctx context.Context, chave string) (Cliente, error) {
	if !reChave.MatchString(chave) {
		return Cliente{}, ErrChave
	}
	h, agora := Hash(chave), p.Agora()
	p.mu.Lock()
	l, ok := p.m[h]
	p.mu.Unlock()
	if !ok || !agora.Before(l.ate) {
		c, err := p.Fonte.ClientePorHash(ctx, h)
		if errors.Is(err, ErrAusente) {
			return Cliente{}, ErrChave
		}
		if err != nil {
			return Cliente{}, err
		}
		l = lembrado{c, agora.Add(validadeMem)}
		p.mu.Lock()
		if len(p.m) > 1000 {
			clear(p.m)
		}
		p.m[h] = l
		p.mu.Unlock()
	}
	if l.c.Revogada || (l.c.ExpiraEm != nil && !agora.Before(*l.c.ExpiraEm)) {
		return Cliente{}, ErrChave
	}
	return l.c, nil
}
