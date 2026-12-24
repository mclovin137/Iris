// Package custo calcula o custo pela tabela datada. Valor ausente fica sem número, nunca zero.
// Portado do pricing.py do Puck IA; os casos de teste são exportados de lá.
package custo

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"time"

	"go.yaml.in/yaml/v3"
)

// Situações do cálculo.
const (
	Calculado      = "calculado"
	LimiteInferior = "limite_inferior"
	SemUso         = "sem_uso"
	SemPreco       = "sem_preco"
	ForaDaTabela   = "fora_da_tabela"
)

// Uso tem ponteiros porque "não informado" é diferente de zero.
type Uso struct {
	Entrada      *int `json:"entrada"`
	Saida        *int `json:"saida"`
	CacheLeitura *int `json:"cache_leitura"`
	CacheEscrita *int `json:"cache_escrita"`
}

// Total soma o que foi informado.
func (u Uso) Total() int {
	t := 0
	for _, n := range []*int{u.Entrada, u.Saida, u.CacheLeitura} {
		if n != nil {
			t += *n
		}
	}
	return t
}

type Preco struct {
	Input      *float64 `yaml:"input"`
	Output     *float64 `yaml:"output"`
	CacheRead  *float64 `yaml:"cache_read"`
	CacheWrite *float64 `yaml:"cache_write"`
	ValidoAte  string   `yaml:"valido_ate"`
}

type vigencia struct {
	ID           string            `yaml:"id"`
	VigenteDesde string            `yaml:"vigente_desde"`
	ConferidoEm  string            `yaml:"conferido_em"`
	Fontes       map[string]string `yaml:"fontes"`
	Modelos      map[string]Preco  `yaml:"modelos"`
	Fora         map[string]string `yaml:"fora_da_tabela"`
}

type Tabela struct {
	Version int        `yaml:"version"`
	Moeda   string     `yaml:"moeda"`
	Unidade string     `yaml:"unidade"`
	Tabelas []vigencia `yaml:"tabelas"`
}

var errTabela = errors.New("tabela de preços inválida")

// LerArquivo devolve tabela vazia se o caminho for vazio: sem tabela, nenhum custo é informado.
func LerArquivo(caminho string) (*Tabela, error) {
	if caminho == "" {
		return &Tabela{}, nil
	}
	b, err := os.ReadFile(caminho)
	if err != nil {
		return nil, err
	}
	return Ler(b)
}

func Ler(b []byte) (*Tabela, error) {
	if len(b) > 64*1024 {
		return nil, fmt.Errorf("%w: acima de 64 KiB", errTabela)
	}
	t := &Tabela{}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if err := d.Decode(t); err != nil {
		return nil, fmt.Errorf("%w: %v", errTabela, err)
	}
	if t.Version != 1 || t.Moeda != "USD" || t.Unidade != "por_milhao_tokens" {
		return nil, fmt.Errorf("%w: cabeçalho", errTabela)
	}
	datas := map[string]bool{}
	for _, v := range t.Tabelas {
		if v.ID == "" || !dia(v.VigenteDesde) || !dia(v.ConferidoEm) || datas[v.VigenteDesde] {
			return nil, fmt.Errorf("%w: vigência %q", errTabela, v.ID)
		}
		datas[v.VigenteDesde] = true
		for nome, p := range v.Modelos {
			if p.Input == nil || p.Output == nil || (p.ValidoAte != "" && !dia(p.ValidoAte)) {
				return nil, fmt.Errorf("%w: modelo %q", errTabela, nome)
			}
			for _, x := range []*float64{p.Input, p.Output, p.CacheRead, p.CacheWrite} {
				if x != nil && (math.IsNaN(*x) || *x < 0 || *x > 10_000) {
					return nil, fmt.Errorf("%w: valor em %q", errTabela, nome)
				}
			}
		}
	}
	sort.Slice(t.Tabelas, func(i, j int) bool { return t.Tabelas[i].VigenteDesde < t.Tabelas[j].VigenteDesde })
	return t, nil
}

func dia(s string) bool { _, err := time.Parse(time.DateOnly, s); return err == nil }

// Calcular devolve o valor em USD (nil sem número) e a situação.
func (t *Tabela) Calcular(modelo string, u Uso, quando time.Time) (*float64, string) {
	if u.Entrada == nil && u.Saida == nil && u.CacheLeitura == nil && u.CacheEscrita == nil {
		return nil, SemUso
	}
	hoje := quando.UTC().Format(time.DateOnly)
	var v *vigencia
	for i := range t.Tabelas {
		if t.Tabelas[i].VigenteDesde <= hoje {
			v = &t.Tabelas[i]
		}
	}
	if v == nil {
		return nil, SemPreco
	}
	if _, fora := v.Fora[modelo]; fora {
		return nil, ForaDaTabela
	}
	p, ok := v.Modelos[modelo]
	if !ok || (p.ValidoAte != "" && hoje > p.ValidoAte) {
		return nil, SemPreco
	}
	total, inferior := 0.0, u.Entrada == nil || u.Saida == nil
	for _, x := range []struct {
		n     *int
		preco *float64
	}{{u.Entrada, p.Input}, {u.Saida, p.Output}, {u.CacheLeitura, p.CacheRead}, {u.CacheEscrita, p.CacheWrite}} {
		switch {
		case x.n == nil:
			inferior = inferior || x.preco != nil
		case *x.n != 0 && x.preco == nil:
			return nil, SemPreco
		case x.preco != nil:
			total += float64(*x.n) * *x.preco
		}
	}
	usd := math.Round(total) / 1e6
	if inferior {
		return &usd, LimiteInferior
	}
	return &usd, Calculado
}

// Estimar serve ao roteador, antes de existir uso real.
func (t *Tabela) Estimar(modelo string, entrada, saida int, quando time.Time) (float64, bool) {
	zero := 0
	usd, s := t.Calcular(modelo, Uso{&entrada, &saida, &zero, &zero}, quando)
	return deref(usd), s == Calculado
}

func deref(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}
