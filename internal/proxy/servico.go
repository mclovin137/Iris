package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/mclovin137/Iris/internal/acesso"
	"github.com/mclovin137/Iris/internal/cache"
	"github.com/mclovin137/Iris/internal/custo"
	"github.com/mclovin137/Iris/internal/mascara"
	"github.com/mclovin137/Iris/internal/perfil"
	"github.com/mclovin137/Iris/internal/provedor"
	"github.com/mclovin137/Iris/internal/registro"
	"github.com/mclovin137/Iris/internal/rota"
)

// Erros que quem chama recebe com código próprio.
var (
	ErrPerfil     = errors.New("perfil inexistente ou sem permissão")
	ErrSomenteJob = errors.New("este perfil só aceita jobs")
	ErrOcupado    = errors.New("fila do perfil cheia")
	ErrCliente    = errors.New("o cliente encerrou a conexão")
)

// Servico junta as peças de um pedido.
type Servico struct {
	Vigia    *perfil.Vigia
	Executor *Executor
	Cotas    *acesso.Cotas
	Precos   *custo.Tabela
	Gravador registro.Gravador
	Cache    *cache.Cache
}

// Opcoes vêm dos cabeçalhos ou da fila de jobs.
type Opcoes struct {
	Conversa string
	// Geral é a marca de quem chama: a resposta não depende da pessoa.
	Geral  bool
	Origem string
	// Validar confere o texto final; erro conta como falha do modelo. Só sem streaming.
	Validar func(texto string) error
}

// Saida recebe a resposta. Cabecalho é chamado uma vez, antes do primeiro byte.
type Saida interface {
	Cabecalho(Resumo)
	Inteira(corpo []byte) error
	Evento(dados []byte) error
	// Fim encerra o streaming; com erro, avisa em vez de fingir que terminou.
	Fim(erro error) error
}

// Resumo identifica a resposta, sem texto.
type Resumo struct {
	ID, Modelo, Versao, Origem string
	Degradado, Fluxo           bool
	// Job pede que o chamador transforme o pedido em job (reserva do perfil).
	Job bool
	// Texto da resposta inteira ou da reserva, só em memória.
	Texto string
}

// Atender conduz o pedido até o fim e registra as medidas. O erro devolvido só aparece antes do
// primeiro byte; depois dele, a falha segue pela Saida.
func (s *Servico) Atender(ctx context.Context, cli acesso.Cliente, p *Pedido, o Opcoes, saida Saida) (Resumo, error) {
	inicio, cfg := time.Now(), s.Vigia.Atual()
	nome, pf, ok := cfg.Perfil(p.Perfil)
	if !ok || !cli.PodeUsar(nome) {
		return Resumo{}, ErrPerfil
	}
	if pf.SomenteJob && o.Origem != "job" {
		return Resumo{}, ErrSomenteJob
	}
	maxSaida := pf.MaxSaida
	if p.MaxSaida > 0 {
		maxSaida = min(maxSaida, p.MaxSaida)
	}
	reserva, err := s.Cotas.Reservar(ctx, cli.Nome, nome, acesso.LimiteDe(pf, cli.Nome), int64(p.Tokens+maxSaida))
	if err != nil {
		return Resumo{}, err
	}
	a := &atendimento{s: s, cfg: cfg, nome: nome, pf: pf, p: p, o: o, saida: saida, inicio: inicio, maxSaida: maxSaida,
		cli: cli, ch: registro.Chamada{ID: registro.NovoID(), Cliente: cli.Nome, Perfil: nome, Versao: cfg.Hash,
			Inicio: inicio, Origem: o.Origem, Tentativas: []registro.Tentativa{}}}
	total, cancelar := context.WithDeadline(ctx, inicio.Add(pf.PrazoTotal.D()))
	defer cancelar()
	// Em defer: nem um pânico deixa a cota presa.
	defer a.fechar(ctx, reserva)
	return a.rodar(ctx, total)
}

type atendimento struct {
	s        *Servico
	cfg      *perfil.Config
	nome     string
	pf       perfil.Perfil
	p        *Pedido
	o        Opcoes
	saida    Saida
	cli      acesso.Cliente
	inicio   time.Time
	maxSaida int
	ch       registro.Chamada
	letras   int
}

func (a *atendimento) resumo() Resumo {
	return Resumo{ID: a.ch.ID, Modelo: a.ch.Modelo, Versao: a.cfg.Hash, Fluxo: a.p.Fluxo,
		Degradado: a.ch.Resultado == registro.Degradado, Origem: a.ch.Resultado}
}

func (a *atendimento) rodar(ctx, total context.Context) (Resumo, error) {
	limite := a.inicio.Add(a.pf.PrazoTotal.D())
	if d := a.pf.PrazoPrimeiroToken.D(); d > 0 && a.p.Fluxo {
		limite = a.inicio.Add(d)
	}
	guardar, texto, achou := a.doCache(total, limite)
	if achou {
		a.ch.Resultado = registro.DoCache
		return a.entregarTexto(texto)
	}
	// A espera na fila do perfil sai do mesmo prazo do pedido.
	naFila, pararFila := context.WithDeadline(total, limite)
	liberar, err := a.s.Executor.Filas.Entrar(naFila, "perfil:"+a.nome, a.pf.Simultaneos, a.pf.Prioridade)
	pararFila()
	if ctx.Err() != nil {
		a.ch.Resultado = registro.Cancelado
		if err == nil {
			liberar()
		}
		return Resumo{}, ErrCliente
	}
	if err != nil {
		return a.reservar()
	}
	defer liberar()

	d := rota.Decidir(a.cfg, a.nome, a.s.Entrada(a.cfg, a.p, a.maxSaida, a.o.Conversa))
	a.ch.Canario = d.Canario
	aberta, feitas, err := a.s.Executor.abrir(total, plano{cfg: a.cfg, perfil: a.pf, cadeia: d.Cadeia, fluxo: a.p.Fluxo,
		limite: limite, corpo: a.corpo, validar: a.o.Validar, tokens: a.p.Tokens})
	a.ch.Tentativas = feitas
	for _, r := range d.Removidos {
		a.ch.Tentativas = append(a.ch.Tentativas, registro.Tentativa{Modelo: r.Modelo, Resultado: "removido:" + r.Motivo})
	}
	switch {
	case ctx.Err() != nil:
		if aberta != nil {
			aberta.encerra(context.Canceled)
		}
		a.ch.Resultado = registro.Cancelado
		return Resumo{}, ErrCliente
	case errors.Is(err, ErrRecusado):
		a.ch.Resultado = registro.Falhou
		return Resumo{}, err
	case err != nil:
		return a.reservar()
	}
	a.ch.Modelo = aberta.modelo
	a.marcarPrimeiro()
	if aberta.inteira != nil {
		return a.entregarInteira(aberta, guardar)
	}
	return a.repassar(ctx, total, aberta)
}

func (a *atendimento) marcarPrimeiro() {
	ms := time.Since(a.inicio).Milliseconds()
	a.ch.PrimeiroTokenMS = &ms
}

func (a *atendimento) corpo(modelo string) ([]byte, error) {
	m := a.cfg.Modelos[modelo]
	prov := a.cfg.Provedores[m.Provedor]
	mascarar := !prov.Local() && a.pf.SaidaDeDados == perfil.SaidaMascarada
	// Última conferência antes da rede, mesmo que a rota já tenha tirado o modelo.
	if !prov.Local() && a.pf.SaidaDeDados == perfil.SaidaProibida {
		return nil, errors.New("saída proibida")
	}
	return a.p.Corpo(m.Nome, a.maxSaida, a.p.Fluxo, !prov.SemUsoNoFluxo, mascarar)
}

func (a *atendimento) entregarInteira(ab *aberta, guardar func(string)) (Resumo, error) {
	a.ch.Uso, a.ch.Resultado = ab.inteira.Uso, registro.OK
	a.letras = len(ab.inteira.Texto)
	r := a.resumo()
	r.Texto = ab.inteira.Texto
	a.saida.Cabecalho(r)
	err := a.saida.Inteira(ab.inteira.Corpo)
	ab.encerra(nil)
	if err != nil {
		a.ch.Resultado = registro.Cancelado
	} else if guardar != nil && !ab.inteira.Ferramentas {
		guardar(ab.inteira.Texto)
	}
	return r, nil
}

// repassar manda os pedaços como chegam. A partir daqui não há mais troca de modelo.
func (a *atendimento) repassar(ctx, total context.Context, ab *aberta) (Resumo, error) {
	r := a.resumo()
	a.saida.Cabecalho(r)
	mandar := func(e provedor.Evento) error {
		a.letras += e.Letras
		if e.SoUso && !a.p.QuerUso {
			return nil
		}
		return a.saida.Evento(e.Dados)
	}
	var errSaida, errModelo error
	for _, e := range ab.inicio {
		if errSaida = mandar(e); errSaida != nil {
			break
		}
	}
	for errSaida == nil {
		e, err := ab.fluxo.Proximo()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			errModelo = err
			break
		}
		errSaida = mandar(e)
	}
	a.ch.Uso = ab.fluxo.Uso
	switch {
	case errSaida != nil || ctx.Err() != nil:
		a.ch.Resultado = registro.Cancelado
		ab.encerra(context.Canceled)
	case errModelo != nil:
		a.ch.Resultado = registro.Interrompido
		if total.Err() != nil {
			errModelo = total.Err()
		}
		ab.encerra(errModelo)
		_ = a.saida.Fim(errModelo)
	default:
		a.ch.Resultado = registro.OK
		ab.encerra(nil)
		_ = a.saida.Fim(nil)
	}
	return r, nil
}

// reservar responde sem modelo, do jeito que o perfil definiu.
func (a *atendimento) reservar() (Resumo, error) {
	a.ch.Resultado = registro.Degradado
	r := a.pf.Reserva
	switch r.Tipo {
	case perfil.ReservaErro:
		a.ch.Resultado = registro.Falhou
		return Resumo{ID: a.ch.ID}, ErrSemModelo
	case perfil.ReservaJob:
		x := a.resumo()
		x.Job = true
		return x, nil
	case perfil.ReservaPalavras:
		return a.entregarTexto(porPalavra(r, a.p.Ultima))
	}
	return a.entregarTexto(r.Texto)
}

var semAcento = strings.NewReplacer("á", "a", "à", "a", "â", "a", "ã", "a", "é", "e", "ê", "e", "í", "i",
	"ó", "o", "ô", "o", "õ", "o", "ú", "u", "ü", "u", "ç", "c")

func plana(s string) string { return semAcento.Replace(strings.ToLower(s)) }

func porPalavra(r perfil.Reserva, texto string) string {
	texto = plana(texto)
	for _, g := range r.Regras {
		for _, c := range g.Contem {
			if strings.Contains(texto, plana(c)) {
				return g.Resposta
			}
		}
	}
	return r.Texto
}

// entregarTexto monta uma resposta no formato da OpenAI para reserva e cache.
func (a *atendimento) entregarTexto(texto string) (Resumo, error) {
	r := a.resumo()
	r.Texto = texto
	a.saida.Cabecalho(r)
	base := func(objeto string, escolha map[string]any) []byte {
		escolha["index"] = 0
		b, _ := json.Marshal(map[string]any{"id": a.ch.ID, "object": objeto, "created": a.inicio.Unix(),
			"model": "iris/" + a.ch.Resultado, "choices": []any{escolha}})
		return b
	}
	var err error
	if !a.p.Fluxo {
		err = a.saida.Inteira(base("chat.completion", map[string]any{
			"message": map[string]any{"role": "assistant", "content": texto}, "finish_reason": "stop"}))
	} else {
		err = errors.Join(
			a.saida.Evento(base("chat.completion.chunk", map[string]any{
				"delta": map[string]any{"role": "assistant", "content": texto}, "finish_reason": nil})),
			a.saida.Evento(base("chat.completion.chunk", map[string]any{"delta": map[string]any{}, "finish_reason": "stop"})),
			a.saida.Fim(nil))
	}
	if err != nil {
		a.ch.Resultado = registro.Cancelado
	}
	return r, nil
}

// doCache só age com cache no perfil, marca de pergunta geral e pergunta única.
func (a *atendimento) doCache(ctx context.Context, limite time.Time) (guardar func(string), texto string, achou bool) {
	k := a.pf.Cache
	if k == nil || a.s.Cache == nil || !a.o.Geral || !a.p.Unica || !a.p.SoTexto || a.o.Validar != nil {
		return nil, "", false
	}
	corpo, err := a.p.Assinatura(a.maxSaida, false)
	if err != nil {
		return nil, "", false
	}
	chave := cache.Chave(a.cli.Nome, a.nome, a.cfg.Hash, corpo)
	if t, ok := a.s.Cache.Ler(chave); ok {
		return nil, t, true
	}
	var grupo string
	var vetor []float32
	if k.Semantico {
		// O grupo tem tudo menos a pergunta: outra instrução de sistema nunca se mistura.
		if resto, err := a.p.Assinatura(a.maxSaida, true); err == nil {
			grupo = cache.Chave(a.cli.Nome, a.nome, a.cfg.Hash, resto)
			vetor = a.vetor(ctx, k.ModeloVetor, limite)
		}
		if vetor != nil {
			if t, ok := a.s.Cache.Parecido(grupo, vetor, k.Semelhanca); ok {
				return nil, t, true
			}
		}
	}
	return func(t string) { a.s.Cache.Guardar(chave, grupo, vetor, t, k.Validade.D()) }, "", false
}

// vetor gasta no máximo um quarto do prazo; sem ele, o pedido segue sem cache por semelhança.
func (a *atendimento) vetor(ctx context.Context, modelo string, limite time.Time) []float32 {
	m := a.cfg.Modelos[modelo]
	prov := a.cfg.Provedores[m.Provedor]
	pergunta := a.p.Ultima
	if !prov.Local() {
		if a.pf.SaidaDeDados == perfil.SaidaProibida {
			return nil
		}
		if a.pf.SaidaDeDados == perfil.SaidaMascarada {
			pergunta = mascara.Texto(pergunta)
		}
	}
	if _, ok := provedor.Chave(prov); !ok {
		return nil
	}
	ctx, cancelar := context.WithTimeout(ctx, time.Until(limite)/4)
	defer cancelar()
	v, err := a.s.Executor.Provedores.Vetor(ctx, prov, m.Nome, pergunta)
	if err != nil {
		return nil
	}
	return v
}

// fechar acerta a cota e registra. Usa um contexto próprio: o do cliente pode já ter acabado.
func (a *atendimento) fechar(ctx context.Context, reserva *acesso.Reserva) {
	c := &a.ch
	c.TotalMS = time.Since(a.inicio).Milliseconds()
	usou := c.Modelo != ""
	if usou && c.Uso.Entrada == nil && c.Uso.Saida == nil {
		entrada, saida := a.p.Tokens, a.letras/3+1
		c.Uso.Entrada, c.Uso.Saida, c.TokensEstimados = &entrada, &saida, true
	}
	tokens := int64(c.Uso.Total())
	for _, t := range c.Tentativas {
		tokens += int64(t.Tokens)
	}
	if c.Resultado == "" {
		c.Resultado = registro.Falhou
	}
	if usou && !c.TokensEstimados {
		c.CustoUSD, c.CustoSituacao = a.s.Precos.Calcular(c.Modelo, c.Uso, c.Inicio)
	} else if usou {
		c.CustoSituacao = custo.SemUso // estimativa de token não vira dinheiro
	}
	acerto, cancelar := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancelar()
	if err := reserva.Acertar(acerto, tokens); err != nil {
		slog.Error("não foi possível somar o consumo", "chamada", c.ID, "erro", err)
	}
	a.s.Gravador.Gravar(*c)
}

// Entrada observa o mundo para a rota: tokens, disjuntores, credenciais e preços.
func (s *Servico) Entrada(cfg *perfil.Config, p *Pedido, maxSaida int, conversa string) rota.Entrada {
	e := rota.Entrada{TokensEntrada: p.Tokens, MaxSaida: maxSaida, SoTexto: p.SoTexto, Conversa: conversa,
		Bloqueados: s.Executor.Disjuntores.Bloqueados(), SemChave: map[string]bool{}}
	for n, prov := range cfg.Provedores {
		if _, ok := provedor.Chave(prov); !ok {
			e.SemChave[n] = true
		}
	}
	agora := time.Now()
	e.Custo = func(m string, ent, sai int) (float64, bool) { return s.Precos.Estimar(m, ent, sai, agora) }
	return e
}
