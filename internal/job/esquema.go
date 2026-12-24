package job

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

// Limites do JSON Schema. Uma cadeia curta de referências pode dobrar o trabalho a cada nível, e a
// conferência não para no meio; por isso o custo é contado antes de aceitar.
const (
	maxEsquema  = 32 << 10
	maxNos      = 2000
	maxNiveis   = 64
	maxConferir = 1 << 20
)

// ErrEsquema cobre esquema grande, inválido ou caro demais.
var ErrEsquema = errors.New("esquema inválido, com referência externa ou cíclica, ou complexo demais")

type medidor struct {
	raiz  any
	custo map[string]int
	em    map[string]bool
}

// medir conta os nós com as referências expandidas; para cedo quando passa do limite.
func (m *medidor) medir(v any, nivel int) (int, error) {
	if nivel > maxNiveis {
		return 0, ErrEsquema
	}
	total := 1
	somar := func(x any) error {
		n, err := m.medir(x, nivel+1)
		if total += n; err == nil && total > maxNos {
			err = ErrEsquema
		}
		return err
	}
	switch x := v.(type) {
	case []any:
		for _, i := range x {
			if err := somar(i); err != nil {
				return 0, err
			}
		}
	case map[string]any:
		for k, i := range x {
			texto, ehTexto := i.(string)
			switch {
			case ehTexto && (k == "$dynamicRef" || k == "$recursiveRef" || k == "$id" || k == "$anchor" || k == "$dynamicAnchor"):
				return 0, ErrEsquema
			case ehTexto && k == "$ref":
				n, err := m.referencia(texto, nivel)
				if err != nil {
					return 0, err
				}
				if total += n; total > maxNos {
					return 0, ErrEsquema
				}
			default:
				if err := somar(i); err != nil {
					return 0, err
				}
			}
		}
	}
	return total, nil
}

// referencia aceita só #/$defs/nome e #/definitions/nome, sem ciclo.
func (m *medidor) referencia(ref string, nivel int) (int, error) {
	if n, ok := m.custo[ref]; ok {
		return n, nil
	}
	partes := strings.Split(ref, "/")
	if len(partes) != 3 || partes[0] != "#" || (partes[1] != "$defs" && partes[1] != "definitions") || strings.ContainsAny(partes[2], "~%") || m.em[ref] {
		return 0, ErrEsquema
	}
	raiz, _ := m.raiz.(map[string]any)
	defs, _ := raiz[partes[1]].(map[string]any)
	alvo, ok := defs[partes[2]]
	if !ok {
		return 0, ErrEsquema
	}
	m.em[ref] = true
	n, err := m.medir(alvo, nivel+1)
	delete(m.em, ref)
	if err == nil {
		m.custo[ref] = n
	}
	return n, err
}

// Validador compila um JSON Schema. Referência externa não é buscada.
func Validador(esquema json.RawMessage) (func(string) error, error) {
	if len(esquema) > maxEsquema {
		return nil, ErrEsquema
	}
	var s jsonschema.Schema
	if json.Unmarshal(esquema, &s) != nil {
		return nil, ErrEsquema
	}
	// Mede o que será executado, não o que foi escrito: a leitura aceita "$REF" como "$ref".
	lido, err := json.Marshal(&s)
	if err != nil {
		return nil, ErrEsquema
	}
	m := &medidor{custo: map[string]int{}, em: map[string]bool{}}
	if json.Unmarshal(lido, &m.raiz) != nil {
		return nil, ErrEsquema
	}
	if _, err := m.medir(m.raiz, 0); err != nil {
		return nil, err
	}
	r, err := s.Resolve(nil)
	if err != nil {
		return nil, ErrEsquema
	}
	return func(texto string) error {
		if len(texto) > maxConferir {
			return errors.New("resposta grande demais para conferir")
		}
		var v any
		if err := json.Unmarshal(limpar(texto), &v); err != nil {
			return err
		}
		return r.Validate(v)
	}, nil
}
