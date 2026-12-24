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

// Usos lê as medidas agregadas.
type Usos interface {
	Uso(ctx context.Context, dias int) ([]registro.Uso, error)
}

// Jobs conta os jobs ativos; nil quando não há banco.
type Jobs interface {
	Contagem(ctx context.Context) (map[string]int, error)
}

type Consultas struct {
	Vigia       *perfil.Vigia
	Disjuntores *resiliencia.Disjuntores
	Filas       *resiliencia.Filas
	Precos      *custo.Tabela
	Usos        Usos
	Jobs        Jobs
	Nomes       *Nomes
}

type PerfilVisto struct {
	Nome string `json:"nome"`
	perfil.Perfil
	DadosPodemSair string `json:"dados_podem_sair"`
}

type Perfis struct {
	Versao     string        `json:"versao"`
	UltimoErro string        `json:"ultima_recusa,omitempty"`
	Perfis     []PerfilVisto `json:"perfis"`
}

func (c *Consultas) Perfis() Perfis {
	cfg := c.Vigia.Atual()
	r := Perfis{Versao: cfg.Hash, UltimoErro: c.Vigia.UltimoErro(), Perfis: []PerfilVisto{}}
	texto := map[perfil.Saida]string{perfil.SaidaProibida: "não", perfil.SaidaMascarada: "só mascarados", perfil.SaidaLivre: "sim"}
	for _, n := range cfg.Nomes() {
		p := cfg.Perfis[n]
		r.Perfis = append(r.Perfis, PerfilVisto{n, p, texto[p.SaidaDeDados]})
	}
	return r
}

type Validacao struct {
	Valido bool     `json:"valido"`
	Versao string   `json:"versao,omitempty"`
	Perfis []string `json:"perfis,omitempty"`
	Erro   string   `json:"erro,omitempty"`
}

// Validar confere um YAML inteiro, sem gravar.
func (c *Consultas) Validar(yaml string) Validacao {
	cfg, err := perfil.Conferir([]byte(yaml))
	if err != nil {
		return Validacao{Erro: err.Error()}
	}
	return Validacao{Valido: true, Versao: cfg.Hash, Perfis: cfg.Nomes()}
}

type Simulacao struct {
	rota.Decisao
	// Escolhido vazio significa que a reserva do perfil responderia.
	Escolhido string `json:"escolhido"`
	Reserva   string `json:"reserva"`
}

// Simular usa o estado atual de disjuntores e credenciais.
func (c *Consultas) Simular(nome string, tokens, maxSaida int, soTexto bool) (Simulacao, bool) {
	cfg := c.Vigia.Atual()
	canonico, p, ok := cfg.Perfil(nome)
	if !ok {
		return Simulacao{}, false
	}
	if maxSaida <= 0 || maxSaida > p.MaxSaida {
		maxSaida = p.MaxSaida
	}
	agora := time.Now()
	d := rota.Decidir(cfg, canonico, rota.Entrada{TokensEntrada: tokens, MaxSaida: maxSaida, SoTexto: soTexto,
		Bloqueados: c.Disjuntores.Bloqueados(), SemChave: SemChave(cfg),
		Custo: func(m string, e, s int) (float64, bool) { return c.Precos.Estimar(m, e, s, agora) }})
	r := Simulacao{Decisao: d, Reserva: p.Reserva.Tipo}
	if len(d.Cadeia) > 0 {
		r.Escolhido = d.Cadeia[0]
	}
	return r, true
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

type ModeloVisto struct {
	ID       string `json:"id"`
	Provedor string `json:"provedor"`
	Local    bool   `json:"local"`
	TemChave bool   `json:"tem_chave"`
	// NomeExiste vem da verificação diária; nil quando ainda não foi possível conferir.
	NomeExiste *bool `json:"nome_existe"`
	resiliencia.Saude
}

type Saude struct {
	Modelos []ModeloVisto                   `json:"modelos"`
	Filas   map[string]resiliencia.Ocupacao `json:"filas"`
	Jobs    map[string]int                  `json:"jobs"`
}

func (c *Consultas) Saude(ctx context.Context) Saude {
	cfg := c.Vigia.Atual()
	sem := SemChave(cfg)
	s := Saude{Modelos: []ModeloVisto{}, Filas: c.Filas.Estado()}
	for _, id := range ordenados(cfg.Modelos) {
		m := cfg.Modelos[id]
		s.Modelos = append(s.Modelos, ModeloVisto{ID: id, Provedor: m.Provedor, Local: cfg.Provedores[m.Provedor].Local(),
			TemChave: !sem[m.Provedor], NomeExiste: c.Nomes.Existe(id), Saude: c.Disjuntores.Saude(id)})
	}
	if c.Jobs != nil {
		s.Jobs, _ = c.Jobs.Contagem(ctx) // sem banco agora, o painel mostra o resto
	}
	return s
}

type Uso struct {
	Dias      int                 `json:"dias"`
	Uso       []registro.Uso      `json:"uso"`
	Vereditos []registro.Veredito `json:"vereditos"`
}

// Uso aceita de 1 a 90 dias.
func (c *Consultas) Uso(ctx context.Context, dias int) (Uso, error) {
	if dias <= 0 {
		dias = 7
	}
	dias = min(dias, 90)
	u, err := c.Usos.Uso(ctx, dias)
	if u == nil {
		u = []registro.Uso{}
	}
	return Uso{dias, u, registro.Comparar(u)}, err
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
func (n *Nomes) Verificar(ctx context.Context, cfg *perfil.Config, cs *provedor.Clientes) (sumidos []string, falhas map[string]error) {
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
