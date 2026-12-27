package acesso_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/perfil"
)

type guardadas struct {
	clientes  []acesso.Cliente
	hash      string
	revogadas int
}

func (g *guardadas) CriarCliente(_ context.Context, c acesso.Cliente, hash string) error {
	g.clientes, g.hash = append(g.clientes, c), hash
	return nil
}

func (g *guardadas) RevogarCliente(context.Context, string, bool) (int, error) {
	return g.revogadas, nil
}

type webhook struct{ erro error }

func (w webhook) Cadastrar(string, string) (string, error) { return "segredo", w.erro }

func TestCriarChave(t *testing.T) {
	cfg, err := perfil.Ler([]byte(`
versao: 1
provedores: {local: {url: "http://127.0.0.1:1/v1"}}
modelos: {m: {provedor: local, nome: m, janela: 9000}}
perfis: {suporte: {apelidos: [puck/local], prazo_total: 2s, saida_de_dados: livre, cadeia: [m], max_saida: 10, reserva: {tipo: erro}}}`))
	if err != nil {
		t.Fatal(err)
	}
	recusado := errors.New("recusado")
	for nome, x := range map[string]struct {
		pedido  acesso.NovoAcesso
		webhook error
		erro    bool
	}{
		"produto pelo apelido":       {pedido: acesso.NovoAcesso{Nome: "horatio", Tipo: acesso.Produto, Perfis: []string{" puck/local"}, Webhook: "https://x", Validade: time.Hour}},
		"leitura":                    {pedido: acesso.NovoAcesso{Nome: "puck", Tipo: acesso.Leitura}},
		"nome inválido":              {pedido: acesso.NovoAcesso{Nome: "Horatio!", Tipo: acesso.Leitura}, erro: true},
		"tipo inválido":              {pedido: acesso.NovoAcesso{Nome: "x", Tipo: "dono"}, erro: true},
		"perfil inexistente":         {pedido: acesso.NovoAcesso{Nome: "x", Tipo: acesso.Produto, Perfis: []string{"nao"}}, erro: true},
		"produto sem perfil":         {pedido: acesso.NovoAcesso{Nome: "x", Tipo: acesso.Produto}, erro: true},
		"operação não tem perfil":    {pedido: acesso.NovoAcesso{Nome: "x", Tipo: acesso.Operacao, Perfis: []string{"suporte"}}, erro: true},
		"webhook recusado não grava": {pedido: acesso.NovoAcesso{Nome: "x", Tipo: acesso.Produto, Perfis: []string{"suporte"}, Webhook: "http://x"}, webhook: recusado, erro: true},
	} {
		t.Run(nome, func(t *testing.T) {
			g := &guardadas{}
			a := &acesso.CriarChaveActor{DAO: g, Config: cfg, Webhook: webhook{x.webhook}}
			chave, err := a.Executar(t.Context(), x.pedido)
			if x.erro {
				if err == nil || len(g.clientes) != 0 || chave.Valor != "" {
					t.Fatal(chave, err, g.clientes)
				}
				return
			}
			if err != nil || g.hash != acesso.Hash(chave.Valor) || (chave.SegredoWebhook != "") != (x.pedido.Webhook != "") {
				t.Fatal(chave, err)
			}
			if c := g.clientes[0]; x.pedido.Tipo == acesso.Produto && (c.Perfis[0] != "suporte" || c.ExpiraEm == nil) {
				t.Fatalf("%+v", c)
			}
		})
	}
}

func TestRevogarChave(t *testing.T) {
	g := &guardadas{}
	a := &acesso.RevogarChaveActor{DAO: g}
	if _, err := a.Executar(t.Context(), "horatio", false); !errors.Is(err, acesso.ErrAusente) {
		t.Fatal(err)
	}
	g.revogadas = 2
	if n, err := a.Executar(t.Context(), "horatio", false); n != 2 || err != nil {
		t.Fatal(n, err)
	}
	if _, err := a.Executar(t.Context(), "", false); !errors.Is(err, acesso.ErrNome) {
		t.Fatal(err)
	}
}
