// Package perfil lê, valida e troca a configuração da Íris. Não faz chamadas de rede.
package perfil

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"sort"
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

// D converte para time.Duration.
func (d Duracao) D() time.Duration { return time.Duration(d) }

type Provedor struct {
	URL      string `yaml:"url" json:"-"`
	ChaveEnv string `yaml:"chave_env" json:"-"`
	// Interno marca um provedor na rede privada (ex.: Ollama em outro contêiner). A conexão é
	// recusada se o endereço resolvido for público.
	Interno bool `yaml:"interno"`
	// Simultaneos limita as gerações ao mesmo tempo; 0 não limita.
	Simultaneos int `yaml:"simultaneos"`
	// SemUsoNoFluxo desliga o pedido de contagem de tokens no streaming.
	SemUsoNoFluxo bool `yaml:"sem_uso_no_fluxo" json:"-"`
	// Incompleto indica que a URL cita uma variável de ambiente que não existe.
	Incompleto bool `yaml:"-" json:"-"`
}

// Local informa se o texto enviado a este provedor continua na rede do dono.
func (p Provedor) Local() bool { return p.Interno || Loopback(p.URL) }

type Modelo struct {
	Provedor string `yaml:"provedor"`
	Nome     string `yaml:"nome"`
	// Janela é o total de tokens de entrada mais saída.
	Janela int `yaml:"janela"`
}

type Regra struct {
	Contem   []string `yaml:"contem"`
	Resposta string   `yaml:"resposta"`
}

type Reserva struct {
	Tipo   string  `yaml:"tipo"`
	Texto  string  `yaml:"texto"`
	Regras []Regra `yaml:"regras"`
}

type Cota struct {
	PedidosMinuto int   `yaml:"pedidos_minuto"`
	TokensMes     int64 `yaml:"tokens_mes"`
}

type Canario struct {
	Modelo   string `yaml:"modelo"`
	Porcento int    `yaml:"porcento"`
}

type Cache struct {
	Validade Duracao `yaml:"validade"`
	// Semantico liga a busca por semelhança; exige ModeloVetor.
	Semantico   bool    `yaml:"semantico"`
	ModeloVetor string  `yaml:"modelo_vetor"`
	Semelhanca  float64 `yaml:"semelhanca"`
}

type Perfil struct {
	Apelidos           []string        `yaml:"apelidos"`
	PrazoTotal         Duracao         `yaml:"prazo_total"`
	PrazoPrimeiroToken Duracao         `yaml:"prazo_primeiro_token"`
	SaidaDeDados       Saida           `yaml:"saida_de_dados"`
	Cadeia             []string        `yaml:"cadeia"`
	Reserva            Reserva         `yaml:"reserva"`
	MaxSaida           int             `yaml:"max_saida"`
	CustoMaximoUSD     *float64        `yaml:"custo_maximo_usd"`
	Prioridade         int             `yaml:"prioridade"`
	Simultaneos        int             `yaml:"simultaneos"`
	SomenteJob         bool            `yaml:"somente_job"`
	Cotas              map[string]Cota `yaml:"cotas"`
	Cache              *Cache          `yaml:"cache"`
	Canario            *Canario        `yaml:"canario"`
	// SegundaTentativa abre o próximo modelo em paralelo se o primeiro não falou até aqui.
	SegundaTentativa Duracao `yaml:"segunda_tentativa"`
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
