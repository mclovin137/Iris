package perfil

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"
)

// Vigia guarda a configuração em vigor e a troca sem reiniciar. Quem atende um pedido lê Atual uma
// vez e usa o mesmo valor até o fim, então a troca nunca muda um pedido em andamento.
type Vigia struct {
	caminho string
	atual   atomic.Pointer[Config]
	ultimo  atomic.Pointer[string]
}

// NovoVigia falha se a primeira leitura for inválida: a Íris não inicia com regra errada.
func NovoVigia(caminho string) (*Vigia, error) {
	c, err := LerArquivo(caminho)
	if err != nil {
		return nil, err
	}
	v := &Vigia{caminho: caminho}
	v.atual.Store(c)
	return v, nil
}

// Fixo cria um vigia que nunca muda, para testes.
func Fixo(c *Config) *Vigia {
	v := &Vigia{}
	v.atual.Store(c)
	return v
}

func (v *Vigia) Atual() *Config { return v.atual.Load() }

// UltimoErro devolve o motivo da última recusa, ou vazio.
func (v *Vigia) UltimoErro() string {
	if e := v.ultimo.Load(); e != nil {
		return *e
	}
	return ""
}

// Recarregar troca a configuração se o arquivo mudou e é válido. Inválido mantém a anterior.
func (v *Vigia) Recarregar() (bool, error) {
	novo, err := LerArquivo(v.caminho)
	if err != nil {
		texto := err.Error()
		if v.UltimoErro() != texto {
			slog.Error("configuração recusada; a anterior continua em vigor", "erro", texto)
		}
		v.ultimo.Store(&texto)
		return false, err
	}
	v.ultimo.Store(nil)
	if novo.Hash == v.Atual().Hash {
		return false, nil
	}
	v.atual.Store(novo)
	slog.Info("configuração trocada", "versao", novo.Hash)
	return true, nil
}

// Vigiar relê o arquivo a cada intervalo até o contexto acabar.
func (v *Vigia) Vigiar(ctx context.Context, intervalo time.Duration) {
	t := time.NewTicker(intervalo)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_, _ = v.Recarregar() // o erro já foi registrado e fica em UltimoErro
		}
	}
}
