package consulta

import (
	"time"

	"github.com/mclovin137/Iris/internal/perfil"
	"github.com/mclovin137/Iris/internal/registro"
	"github.com/mclovin137/Iris/internal/resiliencia"
	"github.com/mclovin137/Iris/internal/rota"
)

// Os DTOs saem iguais pelo painel (HTTP) e pelo MCP. Campo novo no domínio não aparece aqui sozinho.

type PerfisDTO struct {
	Versao       string      `json:"versao"`
	UltimaRecusa string      `json:"ultima_recusa,omitempty" jsonschema:"por que o último arquivo não entrou em vigor"`
	Perfis       []PerfilDTO `json:"perfis"`
}

type PerfilDTO struct {
	Nome               string             `json:"nome"`
	Apelidos           []string           `json:"apelidos,omitempty"`
	PrazoTotal         string             `json:"prazo_total"`
	PrazoPrimeiroToken string             `json:"prazo_primeiro_token,omitempty"`
	SaidaDeDados       string             `json:"saida_de_dados"`
	Cadeia             []string           `json:"cadeia"`
	Reserva            ReservaDTO         `json:"reserva"`
	MaxSaida           int                `json:"max_saida"`
	CustoMaximoUSD     *float64           `json:"custo_maximo_usd,omitempty"`
	Prioridade         int                `json:"prioridade"`
	Simultaneos        int                `json:"simultaneos"`
	SomenteJob         bool               `json:"somente_job"`
	Cotas              map[string]CotaDTO `json:"cotas,omitempty"`
	Cache              *CacheDTO          `json:"cache,omitempty"`
	Canario            *CanarioDTO        `json:"canario,omitempty"`
	SegundaTentativa   string             `json:"segunda_tentativa,omitempty"`
	DadosPodemSair     string             `json:"dados_podem_sair"`
}

type ReservaDTO struct {
	Tipo   string     `json:"tipo"`
	Texto  string     `json:"texto,omitempty"`
	Regras []RegraDTO `json:"regras,omitempty"`
}

type RegraDTO struct {
	Contem   []string `json:"contem"`
	Resposta string   `json:"resposta"`
}

type CotaDTO struct {
	PedidosMinuto int   `json:"pedidos_minuto"`
	TokensMes     int64 `json:"tokens_mes"`
}

type CacheDTO struct {
	Validade    string  `json:"validade"`
	Semantico   bool    `json:"semantico"`
	ModeloVetor string  `json:"modelo_vetor,omitempty"`
	Semelhanca  float64 `json:"semelhanca,omitempty"`
}

type CanarioDTO struct {
	Modelo   string `json:"modelo"`
	Porcento int    `json:"porcento"`
}

type ValidacaoDTO struct {
	Valido bool     `json:"valido"`
	Versao string   `json:"versao,omitempty"`
	Perfis []string `json:"perfis,omitempty"`
	Erro   string   `json:"erro,omitempty"`
}

type SimulacaoDTO struct {
	Perfil    string        `json:"perfil"`
	Versao    string        `json:"versao"`
	Cadeia    []string      `json:"cadeia"`
	Removidos []RemovidoDTO `json:"removidos"`
	Canario   bool          `json:"canario"`
	Escolhido string        `json:"escolhido" jsonschema:"vazio significa que a reserva do perfil responderia"`
	Reserva   string        `json:"reserva"`
}

type RemovidoDTO struct {
	Modelo string `json:"modelo"`
	Motivo string `json:"motivo"`
}

type SaudeDTO struct {
	Modelos []ModeloDTO        `json:"modelos"`
	Filas   map[string]FilaDTO `json:"filas"`
	Jobs    *JobsAtivosDTO     `json:"jobs" jsonschema:"nulo sem banco"`
}

type ModeloDTO struct {
	ID             string     `json:"id"`
	Provedor       string     `json:"provedor"`
	Local          bool       `json:"local"`
	TemChave       bool       `json:"tem_chave"`
	NomeExiste     *bool      `json:"nome_existe" jsonschema:"nulo enquanto o provedor não foi consultado"`
	Situacao       string     `json:"situacao"`
	FalhasSeguidas int        `json:"falhas_seguidas"`
	PausaAte       *time.Time `json:"pausa_ate,omitempty"`
}

type FilaDTO struct {
	EmUso     int `json:"em_uso"`
	Esperando int `json:"esperando"`
}

type JobsAtivosDTO struct {
	Executando int `json:"executando"`
	Fila       int `json:"fila"`
}

type UsoDTO struct {
	Dias      int            `json:"dias"`
	Uso       []UsoModeloDTO `json:"uso"`
	Vereditos []VereditoDTO  `json:"vereditos"`
}

// UsoModeloDTO deixa nulo o que não foi medido; zero seria um número inventado.
type UsoModeloDTO struct {
	Perfil        string    `json:"perfil"`
	Modelo        string    `json:"modelo"`
	Pedidos       int       `json:"pedidos"`
	Sucessos      int       `json:"sucessos"`
	Degradados    int       `json:"degradados"`
	Cancelados    int       `json:"cancelados"`
	P50MS         *float64  `json:"p50_ms"`
	P95MS         *float64  `json:"p95_ms"`
	PrimeiroP95MS *float64  `json:"primeiro_token_p95_ms"`
	TokensEntrada int64     `json:"tokens_entrada"`
	TokensSaida   int64     `json:"tokens_saida"`
	CustoUSD      *float64  `json:"custo_usd"`
	SemCusto      int       `json:"pedidos_sem_custo"`
	Uteis         int       `json:"uteis"`
	Avaliacoes    int       `json:"avaliacoes"`
	Aprovacao     *FaixaDTO `json:"aprovacao"`
}

type FaixaDTO struct {
	Valor  float64 `json:"valor"`
	Minimo float64 `json:"minimo"`
	Maximo float64 `json:"maximo"`
}

type VereditoDTO struct {
	Perfil     string   `json:"perfil"`
	Melhor     string   `json:"melhor,omitempty"`
	Situacao   string   `json:"situacao" jsonschema:"decidido, empate ou amostra_insuficiente"`
	Avaliacoes int      `json:"avaliacoes"`
	SemAmostra []string `json:"sem_amostra,omitempty"`
}

var podemSair = map[perfil.Saida]string{perfil.SaidaProibida: "não", perfil.SaidaMascarada: "só mascarados", perfil.SaidaLivre: "sim"}

// duracao fica vazia em zero, e o campo opcional some.
func duracao(d perfil.Duracao) string {
	if d == 0 {
		return ""
	}
	return d.D().String()
}

func perfilDTO(nome string, p perfil.Perfil) PerfilDTO {
	d := PerfilDTO{Nome: nome, Apelidos: p.Apelidos, PrazoTotal: p.PrazoTotal.D().String(), PrazoPrimeiroToken: duracao(p.PrazoPrimeiroToken),
		SaidaDeDados: string(p.SaidaDeDados), Cadeia: p.Cadeia, Reserva: ReservaDTO{Tipo: p.Reserva.Tipo, Texto: p.Reserva.Texto},
		MaxSaida: p.MaxSaida, CustoMaximoUSD: p.CustoMaximoUSD, Prioridade: p.Prioridade, Simultaneos: p.Simultaneos,
		SomenteJob: p.SomenteJob, SegundaTentativa: duracao(p.SegundaTentativa), DadosPodemSair: podemSair[p.SaidaDeDados],
		Cotas: make(map[string]CotaDTO, len(p.Cotas))}
	for _, r := range p.Reserva.Regras {
		d.Reserva.Regras = append(d.Reserva.Regras, RegraDTO{r.Contem, r.Resposta})
	}
	for cliente, c := range p.Cotas {
		d.Cotas[cliente] = CotaDTO{c.PedidosMinuto, c.TokensMes}
	}
	if k := p.Cache; k != nil {
		d.Cache = &CacheDTO{k.Validade.D().String(), k.Semantico, k.ModeloVetor, k.Semelhanca}
	}
	if k := p.Canario; k != nil {
		d.Canario = &CanarioDTO{k.Modelo, k.Porcento}
	}
	return d
}

func simulacaoDTO(d rota.Decisao, reserva string) SimulacaoDTO {
	s := SimulacaoDTO{Perfil: d.Perfil, Versao: d.Versao, Cadeia: d.Cadeia, Canario: d.Canario, Reserva: reserva,
		Removidos: make([]RemovidoDTO, 0, len(d.Removidos))}
	for _, r := range d.Removidos {
		s.Removidos = append(s.Removidos, RemovidoDTO{r.Modelo, r.Motivo})
	}
	if len(d.Cadeia) > 0 {
		s.Escolhido = d.Cadeia[0]
	}
	return s
}

func filasDTO(estado map[string]resiliencia.Ocupacao) map[string]FilaDTO {
	r := make(map[string]FilaDTO, len(estado))
	for nome, o := range estado {
		r[nome] = FilaDTO{o.EmUso, o.Esperando}
	}
	return r
}

func usoDTO(dias int, usos []registro.Uso) UsoDTO {
	d := UsoDTO{Dias: dias, Uso: make([]UsoModeloDTO, 0, len(usos)), Vereditos: []VereditoDTO{}}
	for _, u := range usos {
		x := UsoModeloDTO{Perfil: u.Perfil, Modelo: u.Modelo, Pedidos: u.Pedidos, Sucessos: u.Sucessos, Degradados: u.Degradados,
			Cancelados: u.Cancelados, P50MS: u.P50MS, P95MS: u.P95MS, PrimeiroP95MS: u.PrimeiroP95MS, TokensEntrada: u.TokensEntrada,
			TokensSaida: u.TokensSaida, CustoUSD: u.CustoUSD, SemCusto: u.SemCusto, Uteis: u.Uteis, Avaliacoes: u.Avaliacoes}
		if a := u.Aprovacao; a != nil {
			x.Aprovacao = &FaixaDTO{a.Valor, a.Minimo, a.Maximo}
		}
		d.Uso = append(d.Uso, x)
	}
	for _, v := range registro.Comparar(usos) {
		d.Vereditos = append(d.Vereditos, VereditoDTO{v.Perfil, v.Melhor, v.Situacao, v.Avaliacao, v.SemAmostra})
	}
	return d
}
