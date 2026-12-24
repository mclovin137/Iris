// Package mascara troca dados pessoais e segredos por marcadores. É a segunda barreira: a principal é
// proibir a saída no perfil. Não reconhece nomes de pessoas nem endereços.
package mascara

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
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

// Estes padrões não usam \b: "cpf52998224725" também precisa ser visto. A borda é conferida em trocar.
var (
	reEmail    = regexp.MustCompile(`[\p{L}0-9._%+-]+@[\p{L}0-9-]+(?:\.[\p{L}0-9-]+)+`)
	reCNPJ     = regexp.MustCompile(`\d{2}[. ]?\d{3}[. ]?\d{3} ?[/ ]? ?\d{4} ?[- ]? ?\d{2}`)
	reCNPJNovo = regexp.MustCompile(`(?i)[0-9a-z]{2}\.?[0-9a-z]{3}\.?[0-9a-z]{3}/?[0-9a-z]{4}-?[0-9]{2}`)
	reCPF      = regexp.MustCompile(`\d{3}[. -]?\d{3}[. -]?\d{3} ?[-. ]? ?\d{2}`)
	reCartao   = regexp.MustCompile(`\d(?:[ -]?\d){12,18}`)
	reFone     = regexp.MustCompile(`(?:\+?55[ .-]?)?(?:\(\d{2}\)|\d{2})[ .-]?(?:9[ .]?\d{4}|[2-5]\d{3})[ .-]?\d{4}`)
	reCEP      = regexp.MustCompile(`\d{5}-\d{3}`)
	// Além dos padrões do Puck IA: senha em português e chave da Groq.
	extras = compilar(`(?i)senha["']?\s*(?:=|:)\s*(?:"[^"]*"|'[^']*'|\S+)`, `gsk_[A-Za-z0-9]{16,}`)
	// Espaços e traços que parecem comuns, mas são outros caracteres.
	parecidos = strings.NewReplacer("\u00a0", " ", "\u202f", " ", "\u2007", " ", "\u2009", " ", "\u200b", "", "\ufeff", "",
		"\u2010", "-", "\u2011", "-", "\u2012", "-", "\u2013", "-", "\u2014", "-", "\u2212", "-")
)

// Segredos remove só credenciais e caminhos pessoais.
func Segredos(s string) string { return trocarTodos(s, segredos) }

func trocarTodos(s string, rs []*regexp.Regexp) string {
	for _, r := range rs {
		s = r.ReplaceAllLiteralString(s, redigido)
	}
	return s
}

// Texto remove credenciais e dados pessoais brasileiros.
func Texto(s string) string {
	s = trocarTodos(Segredos(parecidos.Replace(s)), extras)
	s = reEmail.ReplaceAllLiteralString(s, "[email]")
	s = trocar(s, reCNPJ, "[cnpj]", ehDigito, func(v string) bool { return cnpjValido(digitos(v)) })
	s = trocar(s, reCNPJNovo, "[cnpj]", ehLetraOuDigito, cnpjValido)
	s = trocar(s, reCartao, "[cartao]", ehDigito, luhn)
	s = trocar(s, reCPF, "[cpf]", ehDigito, func(v string) bool {
		// Com pontuação de CPF, mascara mesmo se o dígito não fechar: pode ser erro de digitação.
		return strings.Count(v, ".") >= 2 || cpfValido(digitos(v))
	})
	s = trocar(s, reFone, "[telefone]", ehDigito, func(string) bool { return true })
	return trocar(s, reCEP, "[cep]", ehDigito, func(string) bool { return true })
}

func ehDigito(c byte) bool { return c >= '0' && c <= '9' }

func ehLetraOuDigito(c byte) bool { return ehDigito(c) || c|0x20 >= 'a' && c|0x20 <= 'z' }

// Todo achado cabe em maxAchado bytes; a busca anda em janelas, para o custo não crescer com o quadrado
// do texto quando há muitos candidatos recusados.
const (
	maxAchado = 64
	janela    = 512
)

// trocar aceita só o achado que não continua para os lados; recusado, procura de novo adiante.
func trocar(s string, r *regexp.Regexp, por string, continua func(byte) bool, vale func(string) bool) string {
	var b strings.Builder
	copiado, de := 0, 0
	for de < len(s) {
		fim := min(de+janela, len(s))
		m := r.FindStringIndex(s[de:fim])
		if m == nil {
			if fim == len(s) {
				break
			}
			de = fim - maxAchado
			continue
		}
		i, f := de+m[0], de+m[1]
		if i > de && fim < len(s) && f > fim-maxAchado {
			de = i // pode continuar depois da janela: olha de novo a partir dele
			continue
		}
		if i > 0 && continua(s[i-1]) {
			for de = i; de < len(s) && continua(s[de]); de++ {
			}
			continue
		}
		if (f < len(s) && continua(s[f])) || !vale(s[i:f]) {
			de = i + 1
			continue
		}
		b.WriteString(s[copiado:i])
		b.WriteString(por)
		copiado, de = f, f
	}
	if copiado == 0 {
		return s
	}
	return b.String() + s[copiado:]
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

// JSON mascara todo texto dentro de um valor, inclusive os nomes dos campos. Se não der para ler, erro.
func JSON(bruto json.RawMessage) (json.RawMessage, error) {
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
		r := make(map[string]any, len(x))
		for k, v := range x {
			nome := Texto(k)
			for i := 2; ; i++ {
				if _, repetido := r[nome]; !repetido {
					break
				}
				nome = Texto(k) + "_" + strconv.Itoa(i)
			}
			r[nome] = andar(v, k)
		}
		return r
	}
	return v
}
