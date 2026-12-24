// Package mascara troca dados pessoais e segredos por marcadores. É a segunda barreira: a principal é
// proibir a saída no perfil. Não reconhece nomes de pessoas nem endereços.
package mascara

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

const redigido = "[redigido]"

// segredos vem do telemetry.py do Puck IA, na mesma ordem.
var segredos = compilar(
	`sk-[A-Za-z0-9_-]{16,}`,
	`gh[pousr]_[A-Za-z0-9]{20,}`,
	`github_pat_[A-Za-z0-9_]{20,}`,
	`(?i)bearer\s+[A-Za-z0-9._~+/=-]{8,}`,
	`(?i)\bbasic\s+[A-Za-z0-9+/=]{8,}`,
	`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`,
	`eyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}`,
	`AIza[A-Za-z0-9_-]{30,}`,
	`xox[baprs]-[A-Za-z0-9-]{10,}`,
	`glpat-[A-Za-z0-9_-]{16,}`,
	`-----BEGIN [A-Z ]*PRIVATE KEY-----(?:[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----|[\s\S]*)`,
	`(?i)[a-z][a-z0-9+.-]*://[^\s/:@]+:[^\s/@]+@`,
	`(?i)[\w-]*(?:password|passwd|secret|token|api[_-]?key)[\w-]*["']?\s*(?:=|:|%3d|%3a)\s*(?:"[^"]*"|'[^']*'|\S+)`,
	`(?i)/(?:home|Users|root)(?:/[^/\s]+)?`,
	`(?i)\b[a-z]:\\Users\\[^\\\s]+`,
	`\biris_[A-Za-z0-9_-]{20,}`,
)

func compilar(ps ...string) []*regexp.Regexp {
	r := make([]*regexp.Regexp, len(ps))
	for i, p := range ps {
		r[i] = regexp.MustCompile(p)
	}
	return r
}

var (
	reEmail = regexp.MustCompile(`(?i)[a-z0-9._%+-]+@[a-z0-9-]+(?:\.[a-z0-9-]+)+`)
	// CNPJ alfanumérico: 12 posições com letra ou dígito e 2 dígitos verificadores.
	reCNPJ   = regexp.MustCompile(`(?i)\b[0-9a-z]{2}\.?[0-9a-z]{3}\.?[0-9a-z]{3}/?[0-9a-z]{4}-?[0-9]{2}\b`)
	reCPF    = regexp.MustCompile(`\b\d{3}[. ]?\d{3}[. ]?\d{3}[-. ]?\d{2}\b`)
	reCartao = regexp.MustCompile(`\b\d(?:[ -]?\d){12,18}\b`)
	reFone   = regexp.MustCompile(`(?:\+?55[ .-]?)?(?:\(\d{2}\)|\b\d{2})[ .-]?(?:9[ .]?\d{4}|[2-5]\d{3})[ .-]?\d{4}\b`)
	reCEP    = regexp.MustCompile(`\b\d{5}-\d{3}\b`)
)

// Segredos remove só credenciais e caminhos pessoais.
func Segredos(s string) string {
	for _, r := range segredos {
		s = r.ReplaceAllLiteralString(s, redigido)
	}
	return s
}

// Texto remove credenciais e dados pessoais brasileiros.
func Texto(s string) string {
	s = Segredos(s)
	s = reEmail.ReplaceAllLiteralString(s, "[email]")
	s = trocar(s, reCNPJ, "[cnpj]", cnpjValido)
	s = trocar(s, reCartao, "[cartao]", luhn)
	s = trocar(s, reCPF, "[cpf]", func(v string) bool {
		// Com pontuação de CPF, mascara mesmo se o dígito não fechar: pode ser erro de digitação.
		return strings.Count(v, ".") == 2 || cpfValido(digitos(v))
	})
	s = reFone.ReplaceAllLiteralString(s, "[telefone]")
	return reCEP.ReplaceAllLiteralString(s, "[cep]")
}

func trocar(s string, r *regexp.Regexp, por string, vale func(string) bool) string {
	return r.ReplaceAllStringFunc(s, func(v string) string {
		if vale(v) {
			return por
		}
		return v
	})
}

func digitos(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

func cpfValido(d string) bool {
	if len(d) != 11 || strings.Count(d, d[:1]) == 11 {
		return false
	}
	for n := 9; n <= 10; n++ {
		soma := 0
		for i := range n {
			soma += int(d[i]-'0') * (n + 1 - i)
		}
		if soma*10%11%10 != int(d[n]-'0') {
			return false
		}
	}
	return true
}

func cnpjValido(s string) bool {
	v := strings.NewReplacer(".", "", "/", "", "-", "").Replace(strings.ToUpper(s))
	if len(v) != 14 || strings.Count(v, v[:1]) == 14 {
		return false
	}
	for n := 12; n <= 13; n++ {
		soma, peso := 0, 2
		for i := n - 1; i >= 0; i-- {
			soma += int(v[i]-'0') * peso
			if peso++; peso > 9 {
				peso = 2
			}
		}
		dv := 11 - soma%11
		if dv > 9 {
			dv = 0
		}
		if dv != int(v[n]-'0') {
			return false
		}
	}
	return true
}

func luhn(s string) bool {
	d, soma := digitos(s), 0
	for i := range len(d) {
		x := int(d[len(d)-1-i] - '0')
		if i%2 == 1 {
			if x *= 2; x > 9 {
				x -= 9
			}
		}
		soma += x
	}
	return soma%10 == 0
}

// Mensagens mascara todo texto dentro do JSON de messages. Falha fecha: se não der para ler, erro.
func Mensagens(bruto json.RawMessage) (json.RawMessage, error) {
	v, err := decodificar(bruto)
	if err != nil {
		return nil, err
	}
	return json.Marshal(andar(v, ""))
}

func decodificar(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	err := d.Decode(&v)
	return v, err
}

var reProtocolo = regexp.MustCompile(`^[a-z_]{1,20}$`)

// estrutura são campos de protocolo: mudar o valor quebra o pedido.
var estrutura = map[string]bool{"role": true, "type": true}

func andar(v any, campo string) any {
	switch x := v.(type) {
	case string:
		if estrutura[campo] && reProtocolo.MatchString(x) {
			return x
		}
		// Argumentos de ferramenta são JSON dentro de texto e precisam continuar válidos.
		if campo == "arguments" {
			if dentro, err := decodificar([]byte(x)); err == nil {
				if b, err := json.Marshal(andar(dentro, "")); err == nil {
					return string(b)
				}
			}
		}
		return Texto(x)
	case json.Number:
		if t := Texto(x.String()); t != x.String() {
			return t
		}
		return x
	case []any:
		for i := range x {
			x[i] = andar(x[i], "")
		}
		return x
	case map[string]any:
		for k := range x {
			x[k] = andar(x[k], k)
		}
		return x
	}
	return v
}
