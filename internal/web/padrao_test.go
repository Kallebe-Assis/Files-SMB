package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/aviso"
	"github.com/Kallebe-Assis/Files-SMB/internal/support"
	"github.com/Kallebe-Assis/Files-SMB/internal/system"
)

func enviar(h http.Handler, sess *auth.Session, alvo, tipo, corpo string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", alvo, strings.NewReader(corpo))
	r.Header.Set("Content-Type", tipo)
	r.Header.Set("X-CSRF-Token", sess.CSRF)
	r.Header.Set("HX-Request", "true")
	r.AddCookie(&http.Cookie{Name: cookieSession, Value: sess.ID})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func postar(h http.Handler, sess *auth.Session, alvo string, kv ...string) *httptest.ResponseRecorder {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return enviar(h, sess, alvo, "application/x-www-form-urlencoded", v.Encode())
}

func TestManutencaoBloqueiaEEsperaOLote(t *testing.T) {
	s, h := newTestServer(t)
	admin := s.sessions.Create("admin", true)
	f := s.sys.(*system.Fake)
	const oct = "application/octet-stream"
	up := func(lote, nome, mais string) int {
		return enviar(h, admin, "/files/upload?share=rede&path=&name="+nome+"&lote="+lote+mais, oct, "x").Code
	}
	if c := up("A", "a1.txt", ""); c != 200 {
		t.Fatalf("1º arquivo: %d", c)
	}
	if s.ativ.ocupado() == 0 {
		t.Error("entre um arquivo e outro a lista ainda está em andamento")
	}
	f.Maint = "0.1.99"
	if c := up("B", "b1.txt", ""); c != 503 {
		t.Errorf("lista nova durante a atualização: %d", c)
	}
	if c := up("A", "a2.txt", "&fim=1"); c != 200 {
		t.Errorf("a lista que já andava precisa terminar: %d", c)
	}
	if n := s.ativ.ocupado(); n != 0 {
		t.Errorf("depois do último arquivo: %d", n)
	}
	if w := postar(h, admin, "/service/stop"); w.Code != 503 {
		t.Errorf("ação durante a atualização: %d", w.Code)
	}
	if w := get(h, admin.ID, "/files"); w.Code != 200 {
		t.Errorf("ler continua permitido: %d", w.Code)
	}
	if w := get(h, "", "/api/v1/aviso"); !strings.Contains(w.Body.String(), `"atualizando":true`) {
		t.Errorf("aviso: %s", w.Body)
	}
	f.Maint = ""
	s.Shutdown(context.Background())
	if w := postar(h, admin, "/service/stop"); w.Code != 503 {
		t.Errorf("com o serviço parando: %d", w.Code)
	}
}

func TestSaudeConfereDeVerdade(t *testing.T) {
	s, h := newTestServer(t)
	ver := func() (int, map[string]any) {
		s.saude.at = s.saude.at.Add(-1e10)
		w := get(h, "", "/api/health")
		var m map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	if c, m := ver(); c != 200 || m["ok"] != true {
		t.Fatalf("tudo certo: %d %v", c, m)
	}
	_ = s.sys.ServiceAction(context.Background(), "stop")
	if c, m := ver(); c != 503 || m["checks"].(map[string]any)["samba"] != "parado" {
		t.Errorf("samba parado: %d %v", c, m)
	}
	_ = s.sys.ServiceAction(context.Background(), "start")
	if err := os.Remove(s.sys.(*system.Fake).ConfPath); err != nil {
		t.Fatal(err)
	}
	if c, m := ver(); c != 503 || m["checks"].(map[string]any)["configuracao"] != "falha" {
		t.Errorf("sem smb.conf: %d %v", c, m)
	}
	// Os scripts usam a v1 para saber se o painel subiu: não depende do Samba.
	if w := get(h, "", "/api/v1/health"); !strings.Contains(w.Body.String(), `"ok":true`) || !strings.Contains(w.Body.String(), `"busy":0`) {
		t.Errorf("v1: %s", w.Body)
	}
}

func TestErroSemDetalheTecnico(t *testing.T) {
	m := falha("A senha não foi alterada", &system.CommandError{Output: "sudo: /opt/x: permission denied"})
	if strings.Contains(m, "sudo") || !strings.Contains(m, "código") {
		t.Errorf("técnico: %q", m)
	}
	m = falha("A senha não foi alterada", &aviso.Erro{Texto: "Usuário não existe no Samba.", Causa: errors.New("exit status 1")})
	if m != "A senha não foi alterada: usuário não existe no Samba." {
		t.Errorf("mensagem escrita: %q", m)
	}
	// Sem o smb.conf, nenhuma tela mostra o caminho nem o erro do sistema.
	s, h := newTestServer(t)
	id := s.sessions.Create("admin", true).ID
	os.Remove(s.sys.(*system.Fake).ConfPath)
	for _, u := range []string{"/", "/shares", "/files", "/files/browse?share=rede"} {
		b := get(h, id, u).Body.String()
		if strings.Contains(b, "cannot find") || strings.Contains(b, "no such file") || strings.Contains(b, "smb.conf:") {
			t.Errorf("%s mostra detalhe técnico", u)
		}
	}
}

func TestBackupERemocao(t *testing.T) {
	s, h := newTestServer(t)
	if err := auth.SaveAdmin(s.cfg.AdminFile, "admin", "senha-certa-1"); err != nil {
		t.Fatal(err)
	}
	admin, joao := s.sessions.Create("admin", true), s.sessions.Create("joao", false)
	rodando := func(job string) bool { _, l, _ := s.sys.JobLog(context.Background(), job); return l != "" }

	for _, u := range []string{"/settings/server/remove", "/settings/server/backup"} {
		if w := postar(h, joao, u, "mode", "arquivos", "aware", "on", "phrase", "APAGAR ARQUIVOS", "password", "demo1234"); w.Code != 403 {
			t.Errorf("usuário comum em %s: %d", u, w.Code)
		}
	}
	for dest, ok := range map[string]bool{"/etc": false, "relativo": false, "/mnt/storage/rede/x": false, "/mnt/storage/rede/../rede": false, "/mnt/storage/backup": true} {
		if msg := s.checkBackupDest(context.Background(), dest); (msg == "") != ok {
			t.Errorf("destino %s: %q", dest, msg)
		}
	}
	if w := postar(h, admin, "/settings/server/backup", "what", "arquivos", "dest", "/mnt/storage/backup"); w.Header().Get("HX-Redirect") == "" || !rodando(system.JobBackup) {
		t.Errorf("backup: %d %s", w.Code, w.Body)
	}

	base := map[string]string{"mode": "arquivos", "aware": "on", "phrase": "APAGAR ARQUIVOS", "password": "senha-certa-1"}
	for campo, ruim := range map[string]string{"mode": "x", "aware": "", "phrase": "DESINSTALAR", "password": "errada"} {
		var kv []string
		for k, v := range base {
			if k == campo {
				v = ruim
			}
			kv = append(kv, k, v)
		}
		if w := postar(h, admin, "/settings/server/remove", kv...); w.Header().Get("HX-Redirect") != "" || rodando(system.JobUninstall) {
			t.Fatalf("removeu com %s inválido", campo)
		}
	}
	if b := get(h, admin.ID, "/settings/server/remove").Body.String(); !strings.Contains(b, "/mnt/storage/rede") || !strings.Contains(b, `hx-target="this" hx-disabled-elt="unset" hx-get="/shares/stats`) {
		t.Error("a janela precisa listar as pastas, e o tamanho delas não pode substituir a janela")
	}
	if w := postar(h, admin, "/settings/server/remove", "mode", "arquivos", "aware", "on", "phrase", "APAGAR ARQUIVOS", "password", "senha-certa-1"); w.Header().Get("HX-Redirect") == "" || !rodando(system.JobUninstall) {
		t.Errorf("remoção confirmada: %d", w.Code)
	}
	if w := get(h, admin.ID, "/settings/server"); w.Code != 200 || !strings.Contains(w.Body.String(), "data-remove-watch") {
		t.Errorf("tela durante a remoção: %d", w.Code)
	}
}

func TestChamados(t *testing.T) {
	s, h := newTestServer(t)
	admin, joao, maria := s.sessions.Create("admin", true), s.sessions.Create("joao", false), s.sessions.Create("maria", false)
	if w := get(h, joao.ID, "/ajuda/lista"); w.Code != 200 || !strings.Contains(w.Body.String(), "Suporte indisponível") {
		t.Errorf("sem Central: %d %s", w.Code, w.Body)
	}
	desk := support.NewDemo(supportUser(joao))
	s.cfg.Support = desk
	s.esqueceLista()
	list, _ := desk.List(context.Background(), support.User{})
	id := list[0].ID
	for _, u := range []string{"/ajuda", "/ajuda/lista", "/ajuda/novo", "/ajuda/chamado?id=" + id, "/ajuda/mensagens?id=" + id, "/ajuda/chamado?id=" + list[1].ID} {
		if w := get(h, joao.ID, u); w.Code != 200 {
			t.Errorf("%s: %d", u, w.Code)
		}
	}
	if w := get(h, maria.ID, "/ajuda/chamado?id="+id); strings.Contains(w.Body.String(), list[0].Subject) || !strings.Contains(w.Body.String(), "não encontrado") {
		t.Error("maria abriu o chamado do joao")
	}
	if postar(h, maria, "/ajuda/responder", "id", id, "body", "oi"); len(list[0].Messages) != 2 {
		t.Error("maria respondeu o chamado do joao")
	}
	if w := get(h, admin.ID, "/ajuda/chamado?id="+id); !strings.Contains(w.Body.String(), list[0].Subject) {
		t.Error("o administrador vê os de todos")
	}
	if w := postar(h, maria, "/ajuda/avaliar", "id", id, "score", "1"); w.Code != 200 {
		t.Errorf("avaliar: %d", w.Code)
	}
	if x, _ := desk.Get(context.Background(), support.User{}, id); x.Status == "fechado" {
		t.Error("maria encerrou o chamado do joao")
	}
	corpo := "--b\r\nContent-Disposition: form-data; name=\"subject\"\r\n\r\nTeste\r\n--b\r\nContent-Disposition: form-data; name=\"category\"\r\n\r\nbug\r\n--b\r\nContent-Disposition: form-data; name=\"message\"\r\n\r\nNão abre\r\n" +
		"--b\r\nContent-Disposition: form-data; name=\"files\"; filename=\"tela.png\"\r\nContent-Type: image/png\r\n\r\nxyz\r\n--b--\r\n"
	if w := enviar(h, maria, "/ajuda/novo", "multipart/form-data; boundary=b", corpo); !strings.HasPrefix(w.Header().Get("HX-Redirect"), "/ajuda/chamado?id=") {
		t.Fatalf("abrir com anexo: %d %s", w.Code, w.Body)
	}
	all, _ := desk.List(context.Background(), support.User{})
	if n := all[len(all)-1]; !n.OwnedBy("smb-maria") || len(n.Messages[0].Attachments) != 1 || n.Messages[0].Attachments[0].Name != "tela.png" {
		t.Errorf("chamado aberto: %+v", n)
	}
	desk.Down = true
	s.esqueceLista()
	if w := get(h, joao.ID, "/ajuda/contador"); w.Code != 200 {
		t.Errorf("contador com o suporte fora: %d", w.Code)
	}
	if w := get(h, joao.ID, "/files"); w.Code != 200 {
		t.Errorf("o resto do painel não depende do suporte: %d", w.Code)
	}
}
