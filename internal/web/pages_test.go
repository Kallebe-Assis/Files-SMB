package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kallebe-Assis/Files-SMB/internal/system"
)

const testConf = `[global]
   server min protocol = SMB3
[rede]
   path = /mnt/storage/rede
   read only = no
   valid users = joao
[aberta]
   path = /mnt/storage/aberta
[sumiu]
   path = /mnt/storage/sumiu
   valid users = maria
`

func newTestServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	conf := filepath.Join(dir, "smb.conf")
	fsDir := filepath.Join(dir, "fs")
	for _, d := range []string{"rede/switches/core", "aberta"} {
		if err := os.MkdirAll(filepath.Join(fsDir, "mnt/storage", d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for p, body := range map[string]string{"rede/switches/core.cfg": "config", "rede/Relatório final.txt": "x"} {
		if err := os.WriteFile(filepath.Join(fsDir, "mnt/storage", p), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(conf, []byte(testConf), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{
		AllowedRoots: []string{"/mnt"}, ExtraAddr: "127.0.0.1:0",
		AdminFile: filepath.Join(dir, "admin.json"), AdminsFile: filepath.Join(dir, "admins.json"),
		PermsFile:    filepath.Join(dir, "permissoes.json"),
		SettingsFile: filepath.Join(dir, "settings.json"),
	}, system.NewFake(conf, fsDir))
	if err != nil {
		t.Fatal(err)
	}
	return s, s.Handler()
}

func get(h http.Handler, sid, url string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", url, nil)
	r.AddCookie(&http.Cookie{Name: cookieSession, Value: sid})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// Toda tela e todo pedaço de tela precisa montar sem erro de template.
func TestTodasAsTelasAbrem(t *testing.T) {
	s, h := newTestServer(t)
	admin := s.sessions.Create("admin", true).ID
	joao := s.sessions.Create("joao", false).ID
	maria := s.sessions.Create("maria", false).ID

	todos := []string{"/", "/dash/storage", "/files", "/files?q=relatorio", "/files?share=rede&pasta=switches&ordem=data",
		"/files/summary", "/files/tree?share=rede", "/files/tree?share=rede&path=switches", "/files/browse?share=rede", "/files/browse?share=rede&path=switches",
		"/files/browse?share=rede&path=switches/core", "/files/browse?share=rede&path=../..", "/files/browse?share=aberta",
		"/files/browse?share=naoexiste", "/account",
		"/files?share=rede&ordem=local&dir=desc", "/files/summary?ordem=tamanho&dir=asc", "/files/browse?share=rede&ordem=tipo&dir=desc"}
	soAdmin := []string{"/files/browse?share=sumiu", "/shares", "/shares/new", "/shares/edit?name=rede", "/shares/stats?name=rede",
		"/shares/stats?name=sumiu", "/settings/users", "/settings/domain", "/settings/server", "/settings/server/check", "/settings/server/status", "/users/new", "/users/password?name=joao", "/users/shares?name=joao", "/users/perms?name=joao"}
	for _, u := range append(append([]string{}, todos...), soAdmin...) {
		if w := get(h, admin, u); w.Code != 200 {
			t.Errorf("admin %s: %d %s", u, w.Code, strings.TrimSpace(w.Body.String()))
		}
	}
	for _, u := range todos {
		if w := get(h, joao, u); w.Code != 200 {
			t.Errorf("joao %s: %d %s", u, w.Code, strings.TrimSpace(w.Body.String()))
		}
	}
	for _, u := range soAdmin[1:] {
		if w := get(h, joao, u); w.Code == 200 {
			t.Errorf("joao não deveria abrir %s", u)
		}
	}
	// Maria não está em "rede": não navega, não baixa e não encontra na pesquisa.
	if w := get(h, maria, "/files/browse?share=rede"); strings.Contains(w.Body.String(), "switches") {
		t.Error("maria viu o conteúdo de rede")
	}
	if w := get(h, maria, "/files/download?share=rede&path=switches/core.cfg"); w.Code != 404 {
		t.Errorf("maria baixou de rede: %d", w.Code)
	}
	if w := get(h, maria, "/files?q=core"); strings.Contains(w.Body.String(), "core.cfg") {
		t.Error("maria achou arquivo de rede na pesquisa")
	}
}
