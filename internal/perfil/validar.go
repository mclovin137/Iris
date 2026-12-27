package perfil

import (
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
)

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
		if err := c.validarProvedor(nome, p); err != nil {
			return err
		}
	}
	for nome, m := range c.Modelos {
		if err := c.validarModelo(nome, m); err != nil {
			return err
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

func (c *Config) validarProvedor(nome string, p Provedor) error {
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
	return nil
}

func (c *Config) validarModelo(nome string, m Modelo) error {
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
	return nil
}

// validarPerfil confere na ordem em que o dono lê o arquivo e para no primeiro erro.
func (c *Config) validarPerfil(nome string, p Perfil) error {
	onde := "perfis." + nome
	if err := c.registrarNomes(onde, nome, p.Apelidos); err != nil {
		return err
	}
	if err := validarPrazos(onde, p); err != nil {
		return err
	}
	switch p.SaidaDeDados {
	case SaidaProibida, SaidaMascarada, SaidaLivre:
	default:
		return falha("%s: saida_de_dados deve ser proibida, mascarada ou livre", onde)
	}
	if err := c.validarCadeia(onde, p); err != nil {
		return err
	}
	if err := validarLimites(onde, p); err != nil {
		return err
	}
	if err := c.validarCanario(onde, p); err != nil {
		return err
	}
	if err := c.validarCache(onde, p); err != nil {
		return err
	}
	return validarReserva(onde, p)
}

func (c *Config) registrarNomes(onde, nome string, apelidos []string) error {
	for _, n := range append([]string{nome}, apelidos...) {
		if !rePerfil.MatchString(n) {
			return falha("%s: nome ou apelido inválido %q", onde, n)
		}
		if _, repetido := c.nome[n]; repetido {
			return falha("%s: nome ou apelido repetido %q", onde, n)
		}
		c.nome[n] = nome
	}
	return nil
}

func validarPrazos(onde string, p Perfil) error {
	total, primeiro := p.PrazoTotal.D(), p.PrazoPrimeiroToken.D()
	if total <= 0 || total > time.Hour {
		return falha("%s: prazo_total deve ficar entre 0 e 1h", onde)
	}
	if primeiro < 0 || primeiro > total {
		return falha("%s: prazo_primeiro_token não pode passar do prazo_total", onde)
	}
	return nil
}

func (c *Config) validarCadeia(onde string, p Perfil) error {
	if n := len(p.Cadeia); n < 1 || n > 3 {
		return falha("%s: cadeia de 1 a 3 modelos", onde)
	}
	for i, m := range p.Cadeia {
		if err := c.modeloPermitido(onde, m, p.SaidaDeDados); err != nil {
			return err
		}
		if slices.Contains(p.Cadeia[:i], m) {
			return falha("%s: modelo %q repetido", onde, m)
		}
	}
	return nil
}

func validarLimites(onde string, p Perfil) error {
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
	return nil
}

func (c *Config) validarCanario(onde string, p Perfil) error {
	k := p.Canario
	if k == nil {
		return nil
	}
	if err := c.modeloPermitido(onde+".canario", k.Modelo, p.SaidaDeDados); err != nil {
		return err
	}
	if k.Porcento < 0 || k.Porcento > 100 || slices.Contains(p.Cadeia, k.Modelo) {
		return falha("%s: canario exige porcento de 0 a 100 e modelo fora da cadeia", onde)
	}
	return nil
}

func (c *Config) validarCache(onde string, p Perfil) error {
	k := p.Cache
	if k == nil {
		return nil
	}
	if k.Validade <= 0 || k.Validade.D() > 24*time.Hour {
		return falha("%s: cache.validade deve ficar entre 0 e 24h", onde)
	}
	if !k.Semantico {
		return nil
	}
	if err := c.modeloPermitido(onde+".cache", k.ModeloVetor, p.SaidaDeDados); err != nil {
		return err
	}
	if k.Semelhanca < 0.9 || k.Semelhanca > 1 {
		return falha("%s: cache.semelhanca deve ficar entre 0.9 e 1", onde)
	}
	return nil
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
