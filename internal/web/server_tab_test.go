package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Kallebe-Assis/Files-SMB/internal/update"
)

func TestParseUpdateLog(t *testing.T) {
	if parseUpdateLog(false, "") != nil {
		t.Error("sem registro não deveria mostrar nada")
	}
	d := parseUpdateLog(true, "::alvo:: 0.1.9\n::step:: Trocando os arquivos\n::ok:: painel parado")
	if !d.Running || d.Target != "0.1.9" || d.Step != "Trocando os arquivos" {
		t.Errorf("%+v", d)
	}
	if d = parseUpdateLog(false, "::alvo:: 0.1.9\n::check:: ok|a|b\n::fim:: 0"); !d.OK || strings.Contains(d.Log, "check") {
		t.Errorf("%+v", d)
	}
	if d = parseUpdateLog(false, "::error:: pacote corrompido\n::fim:: 2"); d.OK || d.Detail != "pacote corrompido" {
		t.Errorf("%+v", d)
	}
	if d = parseUpdateLog(false, "::step:: x"); d.OK || !strings.Contains(d.Result, "interrompida") {
		t.Errorf("%+v", d)
	}
}

func TestRegistroPorEtapas(t *testing.T) {
	raw := "::alvo:: 0.1.9\n::inicio:: 2026-12-24T09:00:00-03:00\nFiles-SMB — atualização\n::step:: Obtendo o pacote\n::ok:: íntegro\n::step:: Cópia de segurança\n  [aviso] pouco espaço"
	d := parseUpdateLog(true, raw)
	if len(d.Steps) != 3 || d.Steps[0].Title != "Início" || d.Steps[2].State != "warn" || d.Warns != 1 || d.Steps[2].Lines[0].Text != "pouco espaço" {
		t.Errorf("%+v", d.Steps)
	}
	if p := d.Phases(); p[0].State != "ok" || p[1].State != "now" || p[2].State != "" {
		t.Errorf("%+v", p)
	}
	d = parseUpdateLog(false, raw+"\n::step:: Trocando os arquivos\n::error:: falhou\n::termino:: 2026-12-24T09:01:05-03:00\n::fim:: 1")
	if d.OK || d.Steps[3].State != "bad" || d.Took() != "1 min 5 s" || d.End().OK || d.End().Detail != "falhou" {
		t.Errorf("%+v", d)
	}
	if d = parseUpdateLog(false, "::alvo:: 0.1.9\n::fim:: 0"); !d.End().OK || d.Took() != "" { // registro de um helper antigo, sem horários
		t.Errorf("%+v", d)
	}
}

func TestAtualizacaoPeloPainel(t *testing.T) {
	s, h := newTestServer(t)
	calls := 0
	s.cfg.Updates = func(context.Context) ([]update.Release, error) {
		calls++
		return []update.Release{{Version: "0.1.9", Commit: "abcdef0", Title: "<b>novo</b>"}}, nil
	}
	admin, joao := s.sessions.Create("admin", true), s.sessions.Create("joao", false)
	body := get(h, admin.ID, "/settings/server/check").Body.String()
	if !strings.Contains(body, "0.1.9") || !strings.Contains(body, "Atualizar agora") || strings.Contains(body, "<b>novo") {
		t.Error(body)
	}
	post := func(sid, csrf string) int {
		r := httptest.NewRequest("POST", "/settings/server/update", strings.NewReader(url.Values{"csrf": {csrf}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: cookieSession, Value: sid})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := post(joao.ID, joao.CSRF); c != http.StatusForbidden {
		t.Errorf("usuário comum: %d", c)
	}
	if c := post(admin.ID, "errado"); c != http.StatusForbidden {
		t.Errorf("sem CSRF: %d", c)
	}
	if run, _, _ := s.sys.JobLog(context.Background(), "update"); run {
		t.Error("a atualização não deveria ter começado")
	}
	if c := post(admin.ID, admin.CSRF); c != http.StatusSeeOther {
		t.Errorf("admin: %d", c)
	}
	if run, _, _ := s.sys.JobLog(context.Background(), "update"); !run {
		t.Error("a atualização deveria estar rodando")
	}
	if b := get(h, admin.ID, "/settings/server").Body.String(); !strings.Contains(b, `data-update-watch="0.1.9"`) || !strings.Contains(b, `id="upd-ok"`) || strings.Contains(b, "/settings/server/check") {
		t.Error("a tela deveria mostrar a janela de andamento", b)
	}
	if b := get(h, admin.ID, "/settings/server/status").Body.String(); !strings.Contains(b, "Baixar e conferir") {
		t.Error(b)
	}
	if calls != 1 {
		t.Errorf("consultou o GitHub %d vezes (esperado: cache)", calls)
	}
}

func TestArvore(t *testing.T) {
	s, h := newTestServer(t)
	admin, maria := s.sessions.Create("admin", true).ID, s.sessions.Create("maria", false).ID
	b := get(h, admin, "/files/browse?share=rede&path=switches/core").Body.String()
	for _, want := range []string{"Raiz", "path=switches%2Fcore", `aria-current="true"`, "aberta"} {
		if !strings.Contains(b, want) {
			t.Errorf("falta %q na árvore", want)
		}
	}
	if b := get(h, admin, "/files/tree?share=rede").Body.String(); !strings.Contains(b, "switches") || strings.Contains(b, "Relat") {
		t.Errorf("a árvore deve ter só pastas: %s", b)
	}
	for _, u := range []string{"/files/tree?share=rede", "/files/tree?share=aberta&path=../rede"} {
		if w := get(h, maria, u); w.Code != 404 {
			t.Errorf("maria %s: %d", u, w.Code)
		}
	}
	if b := get(h, maria, "/files").Body.String(); strings.Contains(b, "share=rede") {
		t.Error("maria vê rede na árvore")
	}
}
