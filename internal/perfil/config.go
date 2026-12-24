// Package perfil lê, valida e troca a configuração da Íris. Não faz chamadas de rede.
package perfil

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Versao é a única versão de formato aceita.
const Versao = 1

// MaxBytes limita o arquivo de configuração.
const MaxBytes = 64 * 1024

// Saida diz se o texto do pedido pode ir para um provedor externo.
type Saida string

const (
	SaidaProibida  Saida = "proibida"
	SaidaMascarada Saida = "mascarada"
	SaidaLivre     Saida = "livre"
)

// Tipos de reserva, usada quando nenhum modelo responde.
const (
	ReservaMensagem = "mensagem"
	ReservaPalavras = "palavras_chave"
	ReservaJob      = "job"
	ReservaErro     = "erro"
)

// Duracao aceita "20s", "1500ms" no YAML.
type Duracao time.Duration

func (d *Duracao) UnmarshalYAML(no *yaml.Node) error {
	v, err := time.ParseDuration(no.Value)
	if err != nil {
		return fmt.Errorf("linha %d: duração inválida %q", no.Line, no.Value)
	}
	*d = Duracao(v)
	return nil
}

func (d Duracao) MarshalText() ([]byte, error) { return []byte(time.Duration(d).String()), nil }

// D converte para time.Duration.
func (d Duracao) D() time.Duration { return time.Duration(d) }

type Provedor struct {
	URL      string `yaml:"url" json:"-"`
	ChaveEnv string `yaml:"chave_env" json:"-"`
	// Interno marca um provedor na rede privada (ex.: Ollama em outro contêiner). A conexão é
	// recusada se o endereço resolvido for público.
	Interno bool `yaml:"interno" json:"interno"`
	// Simultaneos limita as gerações ao mesmo tempo; 0 não limita.
	Simultaneos int `yaml:"simultaneos" json:"simultaneos"`
	// SemUsoNoFluxo desliga o pedido de contagem de tokens no streaming.
	SemUsoNoFluxo bool `yaml:"sem_uso_no_fluxo" json:"-"`
	// Incompleto indica que a URL cita uma variável de ambiente que não existe.
	Incompleto bool `yaml:"-" json:"-"`
}

// Local informa se o texto enviado a este provedor continua na rede do dono.
func (p Provedor) Local() bool { return p.Interno || Loopback(p.URL) }

type Modelo struct {
	Provedor string `yaml:"provedor" json:"provedor"`
	Nome     string `yaml:"nome" json:"nome"`
	// Janela é o total de tokens de entrada mais saída.
	Janela int `yaml:"janela" json:"janela"`
}

type Regra struct {
	Contem   []string `yaml:"contem" json:"contem"`
	Resposta string   `yaml:"resposta" json:"resposta"`
}

type Reserva struct {
	Tipo   string  `yaml:"tipo" json:"tipo"`
	Texto  string  `yaml:"texto" json:"texto,omitempty"`
	Regras []Regra `yaml:"regras" json:"regras,omitempty"`
}

type Cota struct {
	PedidosMinuto int   `yaml:"pedidos_minuto" json:"pedidos_minuto"`
	TokensMes     int64 `yaml:"tokens_mes" json:"tokens_mes"`
}

type Canario struct {
	Modelo   string `yaml:"modelo" json:"modelo"`
	Porcento int    `yaml:"porcento" json:"porcento"`
}

type Cache struct {
	Validade Duracao `yaml:"validade" json:"validade"`
	// Semantico liga a busca por semelhança; exige ModeloVetor.
	Semantico   bool    `yaml:"semantico" json:"semantico"`
	ModeloVetor string  `yaml:"modelo_vetor" json:"modelo_vetor,omitempty"`
	Semelhanca  float64 `yaml:"semelhanca" json:"semelhanca,omitempty"`
}

type Perfil struct {
	Apelidos           []string        `yaml:"apelidos" json:"apelidos,omitempty"`
	PrazoTotal         Duracao         `yaml:"prazo_total" json:"prazo_total"`
	PrazoPrimeiroToken Duracao         `yaml:"prazo_primeiro_token" json:"prazo_primeiro_token,omitempty"`
	SaidaDeDados       Saida           `yaml:"saida_de_dados" json:"saida_de_dados"`
	Cadeia             []string        `yaml:"cadeia" json:"cadeia"`
	Reserva            Reserva         `yaml:"reserva" json:"reserva"`
	MaxSaida           int             `yaml:"max_saida" json:"max_saida"`
	CustoMaximoUSD     *float64        `yaml:"custo_maximo_usd" json:"custo_maximo_usd,omitempty"`
	Prioridade         int             `yaml:"prioridade" json:"prioridade"`
	Simultaneos        int             `yaml:"simultaneos" json:"simultaneos"`
	SomenteJob         bool            `yaml:"somente_job" json:"somente_job"`
	Cotas              map[string]Cota `yaml:"cotas" json:"cotas,omitempty"`
	Cache              *Cache          `yaml:"cache" json:"cache,omitempty"`
	Canario            *Canario        `yaml:"canario" json:"canario,omitempty"`
	// SegundaTentativa abre o próximo modelo em paralelo se o primeiro não falou até aqui.
	SegundaTentativa Duracao `yaml:"segunda_tentativa" json:"segunda_tentativa,omitempty"`
}

type Config struct {
	Versao int `yaml:"versao"`
	// SomenteLocal recusa qualquer provedor fora do loopback (uso no computador do dono).
	SomenteLocal       bool                `yaml:"somente_local"`
	PerfisObrigatorios []string            `yaml:"perfis_obrigatorios"`
	HostsWebhook       []string            `yaml:"hosts_webhook"`
	Provedores         map[string]Provedor `yaml:"provedores"`
	Modelos            map[string]Modelo   `yaml:"modelos"`
	Perfis             map[string]Perfil   `yaml:"perfis"`

	// Hash identifica a versão em vigor; muda com qualquer byte do arquivo.
	Hash string `yaml:"-"`
	nome map[string]string
}

var (
	reID     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	rePerfil = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}(/[a-z0-9][a-z0-9-]{0,31})?$`)
	reModelo = regexp.MustCompile(`^[A-Za-z0-9@][A-Za-z0-9._:/@-]{0,127}$`)
	reEnv    = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
)

// ErrInvalida envolve todo erro de validação.
var ErrInvalida = errors.New("configuração inválida")

func falha(f string, a ...any) error {
	return fmt.Errorf("%w: "+f, append([]any{ErrInvalida}, a...)...)
}

// LerArquivo lê e valida um arquivo.
func LerArquivo(caminho string) (*Config, error) {
	f, err := os.Open(caminho)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return nil, err
	}
	return Ler(b)
}

// Ler valida o conteúdo. Campo desconhecido é erro: evita regra escrita errada e chave colada no arquivo.
func Ler(b []byte) (*Config, error) { return ler(b, os.Getenv) }

// Conferir valida sem olhar o ambiente: quem só pergunta não descobre o que há nele.
func Conferir(b []byte) (*Config, error) { return ler(b, func(string) string { return "" }) }

func ler(b []byte, ambiente func(string) string) (*Config, error) {
	if len(b) > MaxBytes {
		return nil, falha("arquivo acima de 64 KiB")
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	c := &Config{}
	if err := dec.Decode(c); err != nil {
		return nil, falha("%v", err)
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, falha("o arquivo deve ter um documento só")
	}
	soma := sha256.Sum256(b)
	c.Hash = hex.EncodeToString(soma[:])[:12]
	for nome, p := range c.Provedores {
		p.URL, p.Incompleto = expandir(p.URL, ambiente)
		c.Provedores[nome] = p
	}
	if err := c.validar(); err != nil {
		return nil, err
	}
	return c, nil
}

// Perfil resolve um nome ou apelido e devolve o nome canônico.
func (c *Config) Perfil(nome string) (string, Perfil, bool) {
	canonico, ok := c.nome[nome]
	return canonico, c.Perfis[canonico], ok
}

// Nomes devolve os perfis em ordem.
func (c *Config) Nomes() []string {
	n := make([]string, 0, len(c.Perfis))
	for k := range c.Perfis {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

// Loopback informa se a URL aponta para a própria máquina.
func Loopback(endereco string) bool {
	u, err := url.Parse(endereco)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(h)
	return err == nil && ip.Unmap().IsLoopback()
}

var reVar = regexp.MustCompile(`\$\{([A-Z][A-Z0-9_]{0,63})\}`)

// expandir troca ${NOME} pelo ambiente. Serve ao que não é segredo, como o número da conta.
func expandir(s string, ambiente func(string) string) (string, bool) {
	falta := false
	pronta := reVar.ReplaceAllStringFunc(s, func(v string) string {
		x := ambiente(v[2 : len(v)-1])
		if x == "" {
			falta = true
			return "ausente"
		}
		return url.PathEscape(x)
	})
	return pronta, falta
}

func validarURL(onde, s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return falha("%s: url precisa ser http(s) com host", onde)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return falha("%s: url não pode ter credencial, query ou fragmento", onde)
	}
	return nil
}

func (c *Config) validar() error {
	if c.Versao != Versao {
		return falha("versao deve ser %d", Versao)
	}
	if len(c.Provedores) == 0 || len(c.Modelos) == 0 || len(c.Perfis) == 0 {
		return falha("declare ao menos um provedor, um modelo e um perfil")
	}
	for _, h := range c.HostsWebhook {
		if _, _, err := net.SplitHostPort(h); err == nil || h == "" || strings.ContainsAny(h, "/*@ ") {
			return falha("hosts_webhook: %q deve ser só o nome do host", h)
		}
	}
	for nome, p := range c.Provedores {
		onde := "provedores." + nome
		if !reID.MatchString(nome) {
			return falha("%s: nome inválido", onde)
		}
		if err := validarURL(onde, p.URL); err != nil {
			return err
		}
		if p.ChaveEnv != "" && !reEnv.MatchString(p.ChaveEnv) {
			return falha("%s: chave_env deve ser o NOME de uma variável de ambiente", onde)
		}
		if p.Simultaneos < 0 {
			return falha("%s: simultaneos negativo", onde)
		}
		if c.SomenteLocal && !Loopback(p.URL) {
			return falha("%s: somente_local só aceita loopback", onde)
		}
		if !p.Local() && !strings.HasPrefix(p.URL, "https://") {
			return falha("%s: provedor externo exige https", onde)
		}
	}
	for nome, m := range c.Modelos {
		onde := "modelos." + nome
		if !reID.MatchString(nome) || !reModelo.MatchString(m.Nome) {
			return falha("%s: nome inválido", onde)
		}
		if _, ok := c.Provedores[m.Provedor]; !ok {
			return falha("%s: provedor %q não declarado", onde, m.Provedor)
		}
		if m.Janela < 256 {
			return falha("%s: janela deve ser de pelo menos 256 tokens", onde)
		}
	}
	c.nome = map[string]string{}
	for _, nome := range c.Nomes() {
		if err := c.validarPerfil(nome, c.Perfis[nome]); err != nil {
			return err
		}
	}
	for _, o := range c.PerfisObrigatorios {
		if _, ok := c.nome[o]; !ok {
			return falha("perfil obrigatório ausente: %q", o)
		}
	}
	return nil
}

func (c *Config) validarPerfil(nome string, p Perfil) error {
	onde := "perfis." + nome
	for _, n := range append([]string{nome}, p.Apelidos...) {
		if !rePerfil.MatchString(n) {
			return falha("%s: nome ou apelido inválido %q", onde, n)
		}
		if _, repetido := c.nome[n]; repetido {
			return falha("%s: nome ou apelido repetido %q", onde, n)
		}
		c.nome[n] = nome
	}
	total, primeiro := p.PrazoTotal.D(), p.PrazoPrimeiroToken.D()
	if total <= 0 || total > time.Hour {
		return falha("%s: prazo_total deve ficar entre 0 e 1h", onde)
	}
	if primeiro < 0 || primeiro > total {
		return falha("%s: prazo_primeiro_token não pode passar do prazo_total", onde)
	}
	switch p.SaidaDeDados {
	case SaidaProibida, SaidaMascarada, SaidaLivre:
	default:
		return falha("%s: saida_de_dados deve ser proibida, mascarada ou livre", onde)
	}
	if n := len(p.Cadeia); n < 1 || n > 3 {
		return falha("%s: cadeia de 1 a 3 modelos", onde)
	}
	vistos := map[string]bool{}
	for _, m := range p.Cadeia {
		if err := c.modeloPermitido(onde, m, p.SaidaDeDados); err != nil {
			return err
		}
		if vistos[m] {
			return falha("%s: modelo %q repetido", onde, m)
		}
		vistos[m] = true
	}
	if p.MaxSaida < 1 {
		return falha("%s: max_saida é obrigatório", onde)
	}
	if p.Simultaneos < 0 || p.Prioridade < 0 || p.SegundaTentativa < 0 {
		return falha("%s: valor negativo", onde)
	}
	if p.CustoMaximoUSD != nil && *p.CustoMaximoUSD < 0 {
		return falha("%s: custo_maximo_usd negativo", onde)
	}
	for cli, q := range p.Cotas {
		if q.PedidosMinuto < 0 || q.TokensMes < 0 {
			return falha("%s: cota negativa para %q", onde, cli)
		}
	}
	if k := p.Canario; k != nil {
		if err := c.modeloPermitido(onde+".canario", k.Modelo, p.SaidaDeDados); err != nil {
			return err
		}
		if k.Porcento < 0 || k.Porcento > 100 || vistos[k.Modelo] {
			return falha("%s: canario exige porcento de 0 a 100 e modelo fora da cadeia", onde)
		}
	}
	if k := p.Cache; k != nil {
		if k.Validade <= 0 || k.Validade.D() > 24*time.Hour {
			return falha("%s: cache.validade deve ficar entre 0 e 24h", onde)
		}
		if k.Semantico {
			if err := c.modeloPermitido(onde+".cache", k.ModeloVetor, p.SaidaDeDados); err != nil {
				return err
			}
			if k.Semelhanca < 0.9 || k.Semelhanca > 1 {
				return falha("%s: cache.semelhanca deve ficar entre 0.9 e 1", onde)
			}
		}
	}
	return validarReserva(onde, p)
}

// modeloPermitido recusa já na carga um perfil proibido que cite provedor externo.
func (c *Config) modeloPermitido(onde, modelo string, s Saida) error {
	m, ok := c.Modelos[modelo]
	if !ok {
		return falha("%s: modelo %q não declarado", onde, modelo)
	}
	if s == SaidaProibida && !c.Provedores[m.Provedor].Local() {
		return falha("%s: saida_de_dados proibida, mas %q usa provedor externo", onde, modelo)
	}
	return nil
}

func validarReserva(onde string, p Perfil) error {
	r := p.Reserva
	switch r.Tipo {
	case ReservaErro, ReservaJob:
		if r.Texto != "" || len(r.Regras) > 0 {
			return falha("%s: reserva %s não aceita texto nem regras", onde, r.Tipo)
		}
	case ReservaMensagem:
		if r.Texto == "" || len(r.Regras) > 0 {
			return falha("%s: reserva mensagem exige só texto", onde)
		}
	case ReservaPalavras:
		if r.Texto == "" || len(r.Regras) == 0 {
			return falha("%s: reserva palavras_chave exige regras e o texto padrão", onde)
		}
		for _, x := range r.Regras {
			if x.Resposta == "" || len(x.Contem) == 0 {
				return falha("%s: regra sem contem ou resposta", onde)
			}
		}
	default:
		return falha("%s: reserva.tipo deve ser mensagem, palavras_chave, job ou erro", onde)
	}
	if p.SomenteJob && r.Tipo == ReservaJob {
		return falha("%s: perfil somente_job não pode ter reserva job", onde)
	}
	return nil
}
