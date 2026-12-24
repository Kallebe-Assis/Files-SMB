package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/samba"
	"github.com/Kallebe-Assis/Files-SMB/internal/system"
)

func post(h http.Handler, sess *auth.Session, u, ctype, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", u, strings.NewReader(body))
	r.Header.Set("Content-Type", ctype)
	r.Header.Set("X-CSRF-Token", sess.CSRF)
	r.Header.Set("HX-Request", "true")
	r.AddCookie(&http.Cookie{Name: cookieSession, Value: sess.ID})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func form(h http.Handler, sess *auth.Session, u string, kv ...string) *httptest.ResponseRecorder {
	v := url.Values{}
	for i := 0; i < len(kv); i += 2 {
		v.Add(kv[i], kv[i+1])
	}
	return post(h, sess, u, "application/x-www-form-urlencoded", v.Encode())
}

func setConf(t *testing.T, s *Server, conf string) {
	t.Helper()
	if err := os.WriteFile(s.sys.(*system.Fake).ConfPath, []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPermissoesDeArquivos(t *testing.T) {
	s, h := newTestServer(t)
	admin, joao, maria := s.sessions.Create("admin", true), s.sessions.Create("joao", false), s.sessions.Create("maria", false)
	disk := func(p string) string { return filepath.Join(s.sys.(*system.Fake).FSRoot("/mnt/storage"), p) }
	has := func(p string) bool { _, err := os.Stat(disk(p)); return err == nil }
	up := func(x *auth.Session, share, name, extra string) *httptest.ResponseRecorder {
		return post(h, x, "/files/upload?"+url.Values{"share": {share}, "name": {name}}.Encode()+extra, "application/octet-stream", "dados")
	}
	del := func(x *auth.Session, share, p string) *httptest.ResponseRecorder {
		return form(h, x, "/files/delete", "share", share, "path", p)
	}
	mv := func(x *auth.Session, share, p, to, dir string) *httptest.ResponseRecorder {
		return form(h, x, "/files/move", "share", share, "path", p, "to", to, "dir", dir)
	}
	done := func(w *httptest.ResponseRecorder) bool { return w.Header().Get("HX-Refresh") == "true" }

	// Sem permissão: não envia nem exclui, mas move dentro do compartilhamento em que grava pela rede.
	if w := up(joao, "rede", "n.txt", ""); w.Code != 403 || has("rede/n.txt") {
		t.Error("joao enviou sem permissão", w.Code)
	}
	if done(del(joao, "rede", "switches")) || !has("rede/switches") {
		t.Error("joao excluiu sem permissão")
	}
	if b := get(h, joao.ID, "/files/browse?share=rede").Body.String(); strings.Contains(b, "data-upload-open") || strings.Contains(b, "/files/delete") || !strings.Contains(b, "/files/move") {
		t.Error("botões errados para joao sem permissões")
	}
	if !done(mv(joao, "rede", "Relatório final.txt", "rede", "switches")) || !has("rede/switches/Relatório final.txt") {
		t.Error("joao deveria mover")
	}
	// Maria não acessa "rede"; "aberta" é somente leitura para todos, inclusive o administrador.
	s.perms.Set("maria", auth.Perm{Upload: true, Delete: true})
	if w := up(maria, "rede", "n.txt", ""); w.Code != 404 {
		t.Error("maria enviou para rede", w.Code)
	}
	if done(del(maria, "rede", "switches")) || done(mv(maria, "rede", "switches", "rede", "")) {
		t.Error("maria mexeu em rede")
	}
	if w := up(admin, "aberta", "n.txt", ""); w.Code != 403 {
		t.Error("compartilhamento somente leitura aceitou envio", w.Code)
	}
	if done(mv(admin, "rede", "switches", "aberta", "")) {
		t.Error("moveu para compartilhamento somente leitura")
	}
	// Só Enviar: não substitui.
	if w := form(h, admin, "/users/perms", "name", "joao", "upload", "on"); w.Header().Get("HX-Redirect") == "" {
		t.Error("não gravou permissões", w.Body.String())
	}
	if w := up(joao, "rede", "sub/n.txt", ""); w.Code != 200 || !has("rede/sub/n.txt") {
		t.Error("joao deveria enviar", w.Code, w.Body.String())
	}
	if w := up(joao, "rede", "sub/n.txt", "&conflict=substituir"); w.Code != 403 {
		t.Error("substituiu sem permissão de excluir", w.Code)
	}
	if w := up(joao, "rede", "sub/n.txt", ""); !strings.Contains(w.Body.String(), "n (2).txt") {
		t.Error(w.Body.String())
	}
	if w := up(joao, "rede", "c.txt", "&check=1"); w.Code != 200 || has("rede/c.txt") {
		t.Error("check não pode gravar")
	}
	if w := up(joao, "rede", "g.bin", "&size=99999999999999&check=1"); w.Code != http.StatusInsufficientStorage {
		t.Error("deveria avisar que não cabe", w.Code)
	}
	if w := form(h, joao, "/users/perms", "name", "joao", "delete", "on"); w.Code != 403 || s.perms.Get("joao").Delete {
		t.Error("joao deu permissão a si mesmo")
	}
	s.perms.Set("joao", auth.Perm{Upload: true, Delete: true})
	if !done(del(joao, "rede", "sub")) || has("rede/sub") {
		t.Error("joao deveria excluir")
	}
	for _, p := range []string{"", ".", "../aberta", "nada"} {
		if done(del(admin, "rede", p)) {
			t.Errorf("excluiu %q", p)
		}
	}
	// Sem o token, nada feito.
	if w := post(h, &auth.Session{ID: joao.ID, CSRF: "x"}, "/files/upload?share=rede&name=n.txt", "application/octet-stream", "x"); w.Code != 403 {
		t.Error("CSRF", w.Code)
	}

	// Entre compartilhamentos; e uma pasta que contém outro compartilhamento fica protegida.
	setConf(t, s, testConf+"[dois]\n path = /mnt/storage/dois\n read only = no\n[dentro]\n path = /mnt/storage/rede/switches/core\n")
	os.MkdirAll(disk("dois"), 0o755)
	if done(del(admin, "rede", "switches")) || done(mv(admin, "rede", "switches", "dois", "")) || !has("rede/switches/core") {
		t.Error("mexeu numa pasta que contém outro compartilhamento")
	}
	s.perms.Set("joao", auth.Perm{Upload: true})
	if done(mv(joao, "rede", "switches/core.cfg", "dois", "")) {
		t.Error("tirou do compartilhamento sem permissão de excluir")
	}
	s.perms.Set("joao", auth.Perm{Upload: true, Delete: true})
	if !done(mv(joao, "rede", "switches/core.cfg", "dois", "")) || !has("dois/core.cfg") {
		t.Error("joao deveria mover entre compartilhamentos")
	}
	for _, u := range []string{"/files/move?share=dois&path=core.cfg", "/files/move?share=dois&path=core.cfg&to=&dir=", "/files/move?share=dois&path=core.cfg&to=rede&dir=switches", "/files/delete?share=rede&path=switches", "/files/delete?share=dois&path=core.cfg", "/files/move?share=x&path=y"} {
		if w := get(h, joao.ID, u); w.Code != 200 {
			t.Errorf("%s: %d %s", u, w.Code, w.Body.String())
		}
	}
	if b := get(h, joao.ID, "/files/move?share=dois&path=core.cfg&to=rede&dir=").Body.String(); strings.Contains(b, "alert error") || !strings.Contains(b, "dir=switches") {
		t.Error("a janela de mover não listou as pastas da raiz")
	}
	if w := get(h, admin.ID, "/users/perms?name=joao"); w.Code != 200 || strings.Count(w.Body.String(), "checked") != 2 {
		t.Error("janela de permissões", w.Code)
	}
	if p, err := auth.LoadPerms(s.cfg.PermsFile); err != nil || !p.Get("joao").Delete {
		t.Error("permissões não foram gravadas em disco", err)
	}
}

func TestConferirRepetidos(t *testing.T) {
	s, h := newTestServer(t)
	admin, joao := s.sessions.Create("admin", true), s.sessions.Create("joao", false)
	check := func(x *auth.Session, q, body string) *httptest.ResponseRecorder {
		return post(h, x, "/files/upload/conflicts?"+q, "application/json", body)
	}
	for _, c := range []struct{ q, body, want string }{
		{"share=rede", `{"names":["novo.txt","Relatório final.txt","Relatório final.pdf","switches/core.cfg","switches/x.cfg","../aberta",""]}`, `"existing":[1,3]`},
		{"share=rede&path=switches", `{"names":["Relatório final.txt","core.cfg"]}`, `"existing":[1]`},
		{"share=rede", `{"names":[]}`, `"existing":[]`},
	} {
		if w := check(admin, c.q, c.body); w.Code != 200 || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s %s: %d %s", c.q, c.body, w.Code, w.Body.String())
		}
	}
	for _, c := range []struct {
		x       *auth.Session
		q, body string
		code    int
	}{
		{joao, "share=rede", `{"names":["a"]}`, 403}, {admin, "share=aberta", `{"names":["a"]}`, 403}, {admin, "share=nada", `{"names":["a"]}`, 404},
		{admin, "share=rede&path=../aberta", `{"names":["a"]}`, 409}, {admin, "share=rede&path=nada", `{"names":["a"]}`, 409}, {admin, "share=rede", "x", 400},
		{admin, "share=rede", `{"names":["a"` + strings.Repeat(`,"a"`, maxCheck) + "]}", 400},
	} {
		if w := check(c.x, c.q, c.body); w.Code != c.code || !strings.Contains(w.Body.String(), "error") {
			t.Errorf("%s: %d %s", c.q, w.Code, w.Body.String())
		}
	}
}

func TestListasDoSamba(t *testing.T) {
	s, _ := newTestServer(t)
	s.sys.(*system.Fake).Groups = map[string][]string{"equipe": {"joao"}, "Domain Users": {"maria"}}
	setConf(t, s, `[g]
 path = /mnt/storage/rede
 valid users = @equipe @"Domain Users" ana
 invalid users = ana
 read only = yes
 write list = +equipe
`)
	for name, want := range map[string]string{"joao": "vê grava", "maria": "vê", "ana": "", "ze": ""} {
		sess := s.sessions.Create(name, false)
		doc, _ := s.loadConf(t.Context())
		sh := doc.Section("g")
		got := ""
		if x := samba.FromSection(sh); s.canSee(sess, x) {
			got = "vê"
			if s.rightsOf(sess, x).Move {
				got += " grava"
			}
		}
		if got != want {
			t.Errorf("%s: %q, esperado %q", name, got, want)
		}
	}
}

// Editar uma pasta liberada por grupo não pode abri-la para todos.
func TestEditarNaoPerdeGrupo(t *testing.T) {
	s, h := newTestServer(t)
	admin := s.sessions.Create("admin", true)
	setConf(t, s, "[g]\n path = /mnt/storage/rede\n valid users = @financeiro \"@Domain Users\" removido\n read only = no\n")
	b := get(h, admin.ID, "/shares/edit?name=g").Body.String()
	for _, v := range []string{"@financeiro", "@Domain Users", "removido"} {
		if !strings.Contains(b, `name="users" value="`+v+`" checked`) {
			t.Errorf("%s não aparece marcado", v)
		}
	}
	base := []string{"original", "g", "name", "g", "path", "/mnt/storage/rede", "available", "on", "access", "rw"}
	w := form(h, admin, "/shares/save", append(base, "users", "@financeiro", "users", "@Domain Users", "users", "joao")...)
	conf, _ := os.ReadFile(s.sys.(*system.Fake).ConfPath)
	if !strings.Contains(string(conf), `valid users = @financeiro "@Domain Users" joao`) {
		t.Errorf("%s\n%s", conf, w.Body.String())
	}
	if w := form(h, admin, "/shares/save", append(base, "users", "@inventado")...); w.Header().Get("HX-Redirect") != "" {
		t.Error("aceitou grupo que não estava no smb.conf")
	}
}

func TestTrocarSenhaEncerraSessoes(t *testing.T) {
	s, h := newTestServer(t)
	admin := s.sessions.Create("admin", true)
	a, b := s.sessions.Create("joao", false), s.sessions.Create("joao", false)
	maria := s.sessions.Create("maria", false)
	form(h, a, "/account/password", "current", "demo1234", "password", "outra-senha", "password2", "outra-senha")
	if s.sessions.Get(a.ID) == nil || s.sessions.Get(b.ID) != nil {
		t.Error("trocar a própria senha: só a sessão atual continua")
	}
	form(h, admin, "/users/password", "name", "joao", "password", "mais-uma-senha")
	if s.sessions.Get(a.ID) != nil || s.sessions.Get(maria.ID) == nil || s.sessions.Get(admin.ID) == nil {
		t.Error("o administrador trocou a senha de joao: só as sessões dele caem")
	}
}

// Envio mais lento que os prazos do servidor precisa chegar inteiro.
func TestEnvioLento(t *testing.T) {
	s, h := newTestServer(t)
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ReadTimeout, srv.Config.WriteTimeout = 400*time.Millisecond, 400*time.Millisecond
	srv.Start()
	defer srv.Close()
	sess := s.sessions.Create("admin", true)
	pr, pw := io.Pipe()
	go func() {
		for i := 0; i < 8; i++ {
			pw.Write(make([]byte, 1000))
			time.Sleep(150 * time.Millisecond)
		}
		pw.Close()
	}()
	r, _ := http.NewRequest("POST", srv.URL+"/files/upload?share=rede&name=lento.bin", pr)
	r.Header.Set("X-CSRF-Token", sess.CSRF)
	r.AddCookie(&http.Cookie{Name: cookieSession, Value: sess.ID})
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	st, err := os.Stat(filepath.Join(s.sys.(*system.Fake).FSRoot("/mnt/storage/rede"), "lento.bin"))
	if res.StatusCode != 200 || err != nil || st.Size() != 8000 {
		t.Error(res.StatusCode, st, err)
	}
}
