package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mclovin137/Iris/internal/banco"
	"github.com/mclovin137/Iris/internal/banco/bancoteste"
	"github.com/mclovin137/Iris/internal/job"
)

// comJobs liga as rotas de job ao banco, sem trabalhador.
func (a *amb) comJobs(pg *banco.Postgres) {
	a.servidor.CriarJob = &job.CriarJobActor{DAO: pg.Jobs, Vigia: a.servidor.Servico.Vigia}
	a.servidor.VerJob = &job.VerJobActor{DAO: pg.Jobs, Resultados: job.NovosResultados()}
	a.servidor.Consultas.Jobs = pg.Jobs
}

func TestJobsPelaAPI(t *testing.T) {
	pg := bancoteste.Novo(t)
	a := montar(t, p("suporte", "bom", ""), p("revisao", "fora", "reserva: {tipo: job}"), p("relatorio", "bom", "somente_job: true"))
	a.comJobs(pg)
	if r, c := a.conversar("relatorio", "oi", false); r.StatusCode != 400 || !strings.Contains(c, "somente_job") {
		t.Fatal(r.StatusCode, c)
	}
	// Sem GPU, a revisão vira job em vez de falhar.
	r, c := a.conversar("revisao", "oi", true)
	var x struct{ ID, Situacao string }
	if json.Unmarshal([]byte(c), &x) != nil || r.StatusCode != 202 || x.Situacao != "fila" || r.Header.Get("Location") != "/api/v1/jobs/"+x.ID {
		t.Fatal(r.StatusCode, c)
	}
	if c := ler(a.pedir(t.Context(), "horatio", "GET", "/api/v1/jobs/"+x.ID, "")); !strings.Contains(c, `"perfil":"revisao"`) || !strings.Contains(c, `"resultado":null`) {
		t.Fatal(c)
	}
	ped := func(perfil string) string { return `{"pedido":` + msg(perfil, "oi", false) + `}` }
	for _, x := range []struct {
		cliente, corpo, idem string
		status               int
		contem               string
	}{
		{"horatio", ped("relatorio"), "k1", 202, `"repetido":false`},
		{"horatio", ped("relatorio"), "k1", 202, `"repetido":true`},
		{"horatio", ped("suporte"), "k1", 409, "idempotencia_em_conflito"},
		{"sem", ped("relatorio"), "", 403, "perfil_nao_permitido"},
		{"horatio", `{}`, "", 400, "job_invalido"},
		{"horatio", `{"pedido":{"model":"relatorio"}}`, "", 400, "mensagens_ausentes"},
		{"horatio", strings.TrimSuffix(ped("relatorio"), "}") + `,"max_tentativas":99}`, "", 400, "max_tentativas_invalido"},
		{"horatio", strings.TrimSuffix(ped("relatorio"), "}") + `,"esquema":{"type":7}}`, "", 400, "esquema_invalido"},
		{"horatio", strings.Repeat(" ", 1<<20+1), "", 413, "corpo_grande"},
	} {
		r := a.pedir(t.Context(), x.cliente, "POST", "/api/v1/jobs", x.corpo, "Idempotency-Key", x.idem)
		if c := ler(r); r.StatusCode != x.status || !strings.Contains(c, x.contem) {
			t.Errorf("%.60s: %d %s", x.corpo, r.StatusCode, c)
		}
	}
	if r := a.pedir(t.Context(), "outro", "GET", "/api/v1/jobs/"+x.ID, ""); r.StatusCode != 404 {
		t.Fatal("outro cliente viu o job", r.StatusCode)
	}
}
