package job

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"syscall"
	"time"
)

// Entregador manda o resultado assinado. O endereço vem do cadastro do cliente, nunca do pedido.
type Entregador struct {
	// Segredo mestre; cada cliente recebe um derivado.
	Segredo []byte
	// Hosts permitidos, lidos da configuração em vigor.
	Hosts func() []string
	// RedeInterna libera endereço privado e http, só para uso local e testes.
	RedeInterna bool
	Esperas     []time.Duration

	http *http.Client
}

// MinSegredo é o tamanho mínimo do segredo mestre.
const MinSegredo = 32

var errSegredo = errors.New("IRIS_SEGREDO_WEBHOOK ausente ou curto: a entrega sairia com assinatura forjável")

var errEndereco = errors.New("endereço de webhook não permitido")

func NovoEntregador(segredo []byte, hosts func() []string, redeInterna bool) *Entregador {
	e := &Entregador{Segredo: segredo, Hosts: hosts, RedeInterna: redeInterna,
		Esperas: []time.Duration{time.Second, 4 * time.Second, 15 * time.Second, time.Minute}}
	d := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, endereco string, _ syscall.RawConn) error {
		// Confere o IP depois do DNS: um nome público pode apontar para a rede interna.
		ap, err := netip.ParseAddrPort(endereco)
		if err != nil {
			return err
		}
		if !redeInterna && !publico(ap.Addr().Unmap()) {
			return errEndereco
		}
		return nil
	}}
	e.http = &http.Client{Timeout: 10 * time.Second,
		Transport:     &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 5 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return e
}

var reservadas = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("2002::/16")}

func publico(ip netip.Addr) bool {
	return ip.IsGlobalUnicast() && !ip.IsPrivate() &&
		!slices.ContainsFunc(reservadas, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// Conferir valida o endereço no cadastro e de novo em cada entrega.
func (e *Entregador) Conferir(endereco string) error {
	u, err := url.Parse(endereco)
	if err != nil || u.User != nil || u.Fragment != "" || u.Hostname() == "" ||
		(u.Scheme != "https" && !(e.RedeInterna && u.Scheme == "http")) || !slices.Contains(e.Hosts(), u.Hostname()) {
		return errEndereco
	}
	return nil
}

// Cadastrar confere segredo e endereço antes de o cliente existir, e devolve o segredo dele.
func (e *Entregador) Cadastrar(cliente, endereco string) (string, error) {
	if len(e.Segredo) < MinSegredo {
		return "", fmt.Errorf("defina IRIS_SEGREDO_WEBHOOK com pelo menos %d caracteres", MinSegredo)
	}
	if err := e.Conferir(endereco); err != nil {
		return "", fmt.Errorf("%w: use https e inclua o host em hosts_webhook", err)
	}
	return e.SegredoDe(cliente), nil
}

// SegredoDe deriva o segredo do cliente, para o dono cadastrar no sistema que recebe.
func (e *Entregador) SegredoDe(cliente string) string {
	m := hmac.New(sha256.New, e.Segredo)
	m.Write([]byte("webhook:" + cliente))
	return hex.EncodeToString(m.Sum(nil))
}

// Assinar cobre a hora e o corpo; quem recebe recusa hora velha.
func Assinar(segredo string, hora int64, corpo []byte) string {
	m := hmac.New(sha256.New, []byte(segredo))
	m.Write([]byte(strconv.FormatInt(hora, 10) + "."))
	m.Write(corpo)
	return fmt.Sprintf("t=%d,v1=%s", hora, hex.EncodeToString(m.Sum(nil)))
}

// Entregar tenta algumas vezes. A entrega é ao menos uma vez: quem recebe ignora ID repetido.
func (e *Entregador) Entregar(ctx context.Context, cliente, endereco string, corpo []byte) error {
	if len(e.Segredo) < MinSegredo {
		return errSegredo
	}
	if err := e.Conferir(endereco); err != nil {
		return err
	}
	var err error
	for i := 0; ; i++ {
		if err = e.mandar(ctx, cliente, endereco, corpo); err == nil || errors.Is(err, errEndereco) || i == len(e.Esperas) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(e.Esperas[i]):
		}
	}
}

func (e *Entregador) mandar(ctx context.Context, cliente, endereco string, corpo []byte) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, endereco, bytes.NewReader(corpo))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Iris-Assinatura", Assinar(e.SegredoDe(cliente), time.Now().Unix(), corpo))
	resp, err := e.http.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.CopyN(io.Discard, resp.Body, 4<<10)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("webhook respondeu %d", resp.StatusCode)
	}
	return nil
}
