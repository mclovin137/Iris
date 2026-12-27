// Package consulta responde às leituras do painel e do MCP. Nada aqui altera a Íris nem chama modelo.
package consulta

import (
	"context"
	"sync"
	"time"

	"github.com/mclovin137/Iris/internal/custo"
	"github.com/mclovin137/Iris/internal/perfil"
	"github.com/mclovin137/Iris/internal/provedor"
	"github.com/mclovin137/Iris/internal/registro"
	"github.com/mclovin137/Iris/internal/resiliencia"
	"github.com/mclovin137/Iris/internal/rota"
)

// UsoDAO lê as medidas agregadas.
type UsoDAO interface {
	Uso(ctx context.Context, dias int) ([]registro.Uso, error)
}

// JobDAO conta os jobs ativos; nil quando não há banco.
type JobDAO interface {
	Contagem(ctx context.Context) (map[string]int, error)
}

type Consultas struct {
	Vigia       *perfil.Vigia
	Disjuntores *resiliencia.Disjuntores
	Filas       *resiliencia.Filas
	Precos      *custo.Tabela
	Usos        UsoDAO
	Jobs        JobDAO
	Nomes       *Nomes
}

func (c *Consultas) Perfis() PerfisDTO {
	cfg := c.Vigia.Atual()
	r := PerfisDTO{Versao: cfg.Hash, UltimaRecusa: c.Vigia.UltimoErro(), Perfis: []PerfilDTO{}}
	for _, n := range cfg.Nomes() {
		r.Perfis = append(r.Perfis, perfilDTO(n, cfg.Perfis[n]))
	}
	return r
}

// Validar confere um YAML inteiro, sem gravar.
func (c *Consultas) Validar(yaml string) ValidacaoDTO {
	cfg, err := perfil.Conferir([]byte(yaml))
	if err != nil {
		return ValidacaoDTO{Erro: err.Error()}
	}
	return ValidacaoDTO{Valido: true, Versao: cfg.Hash, Perfis: cfg.Nomes()}
}

// Simular usa o estado atual de disjuntores e credenciais.
func (c *Consultas) Simular(nome string, tokens, maxSaida int, soTexto bool) (SimulacaoDTO, bool) {
	cfg := c.Vigia.Atual()
	canonico, p, ok := cfg.Perfil(nome)
	if !ok {
		return SimulacaoDTO{}, false
	}
	if maxSaida <= 0 || maxSaida > p.MaxSaida {
		maxSaida = p.MaxSaida
	}
	agora := time.Now()
	d := rota.Decidir(cfg, canonico, rota.Entrada{TokensEntrada: tokens, MaxSaida: maxSaida, SoTexto: soTexto,
		Bloqueados: c.Disjuntores.Bloqueados(), SemChave: SemChave(cfg),
		Custo: func(m string, e, s int) (float64, bool) { return c.Precos.Estimar(m, e, s, agora) }})
	return simulacaoDTO(d, p.Reserva.Tipo), true
}

// SemChave lista os provedores sem credencial no ambiente.
func SemChave(cfg *perfil.Config) map[string]bool {
	r := map[string]bool{}
	for n, p := range cfg.Provedores {
		if _, ok := provedor.Chave(p); !ok {
			r[n] = true
		}
	}
	return r
}

func (c *Consultas) Saude(ctx context.Context) SaudeDTO {
	cfg := c.Vigia.Atual()
	sem := SemChave(cfg)
	s := SaudeDTO{Modelos: []ModeloDTO{}, Filas: filasDTO(c.Filas.Estado())}
	for _, id := range ordenados(cfg.Modelos) {
		m, disjuntor := cfg.Modelos[id], c.Disjuntores.Saude(id)
		s.Modelos = append(s.Modelos, ModeloDTO{ID: id, Provedor: m.Provedor, Local: cfg.Provedores[m.Provedor].Local(),
			TemChave: !sem[m.Provedor], NomeExiste: c.Nomes.Existe(id), Situacao: disjuntor.Situacao,
			FalhasSeguidas: disjuntor.Falhas, PausaAte: disjuntor.PausaAte})
	}
	if c.Jobs == nil {
		return s
	}
	// Sem banco agora, o painel mostra o resto.
	if n, err := c.Jobs.Contagem(ctx); err == nil {
		s.Jobs = &JobsAtivosDTO{Executando: n["executando"], Fila: n["fila"]}
	}
	return s
}

// Uso aceita de 1 a 90 dias.
func (c *Consultas) Uso(ctx context.Context, dias int) (UsoDTO, error) {
	if dias <= 0 {
		dias = 7
	}
	dias = min(dias, 90)
	u, err := c.Usos.Uso(ctx, dias)
	return usoDTO(dias, u), err
}

// IntegracaoProvedor lista o que um provedor oferece hoje.
type IntegracaoProvedor interface {
	Modelos(ctx context.Context, p perfil.Provedor) (map[string]bool, error)
}

// Nomes guarda a última verificação dos nomes de modelo nos provedores.
type Nomes struct {
	mu sync.Mutex
	m  map[string]bool
}

func (n *Nomes) Existe(id string) *bool {
	if n == nil {
		return nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if v, ok := n.m[id]; ok {
		return &v
	}
	return nil
}

// Verificar compara a configuração com a lista de cada provedor e devolve os que sumiram.
func (n *Nomes) Verificar(ctx context.Context, cfg *perfil.Config, cs IntegracaoProvedor) (sumidos []string, falhas map[string]error) {
	novo, falhas := map[string]bool{}, map[string]error{}
	sem := SemChave(cfg)
	for nome, p := range cfg.Provedores {
		if sem[nome] {
			continue
		}
		prazo, cancelar := context.WithTimeout(ctx, 15*time.Second)
		lista, err := cs.Modelos(prazo, p)
		cancelar()
		if err != nil || len(lista) == 0 {
			falhas[nome] = err
			continue
		}
		for _, id := range ordenados(cfg.Modelos) {
			if m := cfg.Modelos[id]; m.Provedor == nome {
				if novo[id] = lista[m.Nome]; !novo[id] {
					sumidos = append(sumidos, id)
				}
			}
		}
	}
	n.mu.Lock()
	n.m = novo
	n.mu.Unlock()
	return sumidos, falhas
}
