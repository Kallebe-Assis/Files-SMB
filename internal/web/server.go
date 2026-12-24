// Package web é a interface HTTP do painel (Go + templates + HTMX).
package web

import (
	"bytes"
	"context"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/buildinfo"
	"github.com/Kallebe-Assis/Files-SMB/internal/files"
	"github.com/Kallebe-Assis/Files-SMB/internal/smbconf"
	"github.com/Kallebe-Assis/Files-SMB/internal/support"
	"github.com/Kallebe-Assis/Files-SMB/internal/system"
	"github.com/Kallebe-Assis/Files-SMB/internal/update"
)

//go:embed templates static
var assets embed.FS

// Config são as opções do servidor web.
type Config struct {
	AllowedRoots  []string
	SecureCookies bool
	Demo          bool
	AdminFile     string
	PermsFile     string        // quem pode enviar e excluir arquivos pelo painel
	AdminsFile    string        // usuários do Samba marcados como administradores do painel
	SettingsFile  string        // configurações feitas pela tela (domínio, porta 80)
	ExtraAddr     string        // endereço da porta extra do acesso pelo domínio (":80")
	Updates       update.Source // versões publicadas (aba Servidor)
	Support       support.Desk  // chamados de suporte (nil = desligado)
}

// Server é o painel.
type Server struct {
	cfg       Config
	sys       system.System
	sessions  *auth.Sessions
	limiter   *auth.Limiter
	pages     map[string]*template.Template
	partials  *template.Template
	applyMu   sync.Mutex // uma alteração do smb.conf por vez
	admins    *auth.Admins
	perms     *auth.Perms
	idxMu     sync.Mutex
	idx       map[string]*idxCache // índice de arquivos por pasta de compartilhamento
	flushedAt time.Time
	settings  Settings
	extraMu   sync.Mutex
	extra     *http.Server // porta 80 (acesso pelo domínio), quando ligada
	extraErr  string
	htmxLocal bool
	upd       updCache
	zips      chan struct{} // vagas para baixar pastas em zip
	ativ      atividade     // gravações em andamento, para a atualização esperar
	saude     saude
	tickets   listaCache
}

const (
	cookieSession = "sp_session"
	cookieFlash   = "sp_flash"
	htmxCDN       = "https://unpkg.com/htmx.org@2.0.4/dist/htmx.min.js"
)

var funcs = template.FuncMap{
	"join": strings.Join,
	"bytes": func(n any) string {
		switch v := n.(type) {
		case uint64:
			return human(v)
		case int64:
			return human(uint64(max(v, 0)))
		case int:
			return human(uint64(max(v, 0)))
		}
		return "—"
	},
	"num": milhar,
	"dict": func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	},
	"kind": files.KindLabel,
	"item": func(share, rel string, dir bool, can rights) itemRef {
		return itemRef{folderRef{share, rel}, dir, can}
	},
	"pasta": func(share, rel string) folderRef { return folderRef{share, rel} },
	// data e hora viram <time>: o app.js mostra no fuso do navegador (o servidor costuma estar em UTC).
	"data": func(t time.Time) template.HTML { return quando(t, "data") },
	"hora": func(t time.Time) template.HTML { return quando(t, "hora") },
	// estado traduz a saída do "systemctl is-active".
	"estado": func(s string) string {
		switch s {
		case "active":
			return "Ativo"
		case "inactive":
			return "Parado"
		case "failed":
			return "Falhou"
		case "activating":
			return "Iniciando"
		case "deactivating":
			return "Parando"
		}
		return s
	},
}

// New monta o servidor e carrega os templates embutidos no binário.
func New(cfg Config, sys system.System) (*Server, error) {
	s := &Server{
		cfg:      cfg,
		sys:      sys,
		sessions: auth.NewSessions(30*time.Minute, 12*time.Hour),
		limiter:  auth.NewLimiter(5, time.Minute),
		pages:    map[string]*template.Template{},
		idx:      map[string]*idxCache{},
		zips:     make(chan struct{}, maxZips),
	}
	admins, err := auth.LoadAdmins(cfg.AdminsFile)
	if err != nil {
		return nil, err
	}
	s.admins = admins
	if s.perms, err = auth.LoadPerms(cfg.PermsFile); err != nil {
		return nil, err
	}
	if s.settings, err = loadSettings(cfg.SettingsFile); err != nil {
		return nil, err
	}
	for _, p := range []string{"login", "setup", "dashboard", "shares", "users", "files", "explorer", "account", "settings", "server", "ajuda"} {
		t, err := template.New("").Funcs(funcs).ParseFS(assets, "templates/layout.html", "templates/"+p+".html", "templates/partials/net_scene.html", "templates/partials/tree.html", "templates/partials/update.html", "templates/partials/files_ui.html", "templates/partials/file_actions.html", "templates/partials/server_jobs.html", "templates/partials/support.html")
		if err != nil {
			return nil, err
		}
		s.pages[p] = t
	}
	pt, err2 := template.New("").Funcs(funcs).ParseFS(assets, "templates/partials/*.html")
	if err2 != nil {
		return nil, err2
	}
	s.partials = pt
	_, err = fs.Stat(assets, "static/htmx.min.js")
	s.htmxLocal = err == nil
	return s, nil
}

// Handler devolve as rotas com os cabeçalhos de segurança.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(assets, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))

	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, assets, "static/favicon.png")
	})
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("GET /api/v1/aviso", s.aviso)
	mux.HandleFunc("GET /api/health", s.healthCheck)
	mux.HandleFunc("GET /setup", s.setupPage)
	mux.HandleFunc("POST /setup", s.setupSubmit)
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.loginSubmit)
	mux.Handle("POST /logout", s.auth(s.logout))

	// Todos os usuários logados (administradores e usuários do Samba).
	mux.Handle("GET /{$}", s.auth(s.dashboard))
	mux.Handle("GET /dash/storage", s.auth(s.dashStorage))
	mux.Handle("GET /files", s.auth(s.explorerPage))
	mux.Handle("GET /files/summary", s.auth(s.explorerSummary))
	mux.Handle("GET /files/browse", s.auth(s.filesPage))
	mux.Handle("GET /files/tree", s.auth(s.filesTree))
	mux.Handle("GET /files/download", s.auth(s.fileDownload))
	mux.Handle("GET /files/zip", s.auth(s.folderZip))
	mux.Handle("POST /files/upload", s.auth(s.fileUpload))
	mux.Handle("POST /files/upload/conflicts", s.auth(s.uploadConflicts))
	mux.Handle("GET /files/move", s.auth(s.moveForm))
	mux.Handle("POST /files/move", s.auth(s.moveSave))
	mux.Handle("GET /files/delete", s.auth(s.deleteForm))
	mux.Handle("POST /files/delete", s.auth(s.deleteSave))
	mux.Handle("GET /ajuda", s.auth(s.ajudaPage))
	mux.Handle("GET /ajuda/lista", s.auth(s.ajudaLista))
	mux.Handle("GET /ajuda/contador", s.auth(s.ajudaContador))
	mux.Handle("GET /ajuda/novo", s.auth(s.chamadoNovo))
	mux.Handle("POST /ajuda/novo", s.auth(s.chamadoAbrir))
	mux.Handle("GET /ajuda/chamado", s.auth(s.chamadoPage))
	mux.Handle("GET /ajuda/mensagens", s.auth(s.chamadoMensagens))
	mux.Handle("POST /ajuda/responder", s.auth(s.chamadoResponder))
	mux.Handle("POST /ajuda/avaliar", s.auth(s.chamadoAvaliar))
	mux.Handle("GET /account", s.auth(s.accountPage))
	mux.Handle("POST /account/password", s.auth(s.accountPassword))

	// Somente administradores.
	mux.Handle("POST /service/{action}", s.admin(s.serviceAction))
	mux.Handle("GET /shares", s.admin(s.sharesPage))
	mux.Handle("GET /shares/new", s.admin(s.shareNew))
	mux.Handle("GET /shares/edit", s.admin(s.shareEdit))
	mux.Handle("POST /shares/save", s.admin(s.shareSave))
	mux.Handle("POST /shares/delete", s.admin(s.shareDelete))
	mux.Handle("GET /shares/stats", s.admin(s.shareStats))
	mux.Handle("GET /users", s.admin(toUsersTab)) // endereço antigo da tela
	mux.Handle("GET /users/new", s.admin(s.userNew))
	mux.Handle("POST /users/new", s.admin(s.userCreate))
	mux.Handle("GET /users/password", s.admin(s.userPasswordForm))
	mux.Handle("POST /users/password", s.admin(s.userPasswordSave))
	mux.Handle("POST /users/toggle", s.admin(s.userToggle))
	mux.Handle("POST /users/delete", s.admin(s.userDelete))
	mux.Handle("POST /users/admin", s.admin(s.userAdmin))
	mux.Handle("GET /settings", s.admin(toUsersTab))
	mux.Handle("GET /settings/users", s.admin(s.usersPage))
	mux.Handle("GET /settings/domain", s.admin(s.settingsPage))
	mux.Handle("POST /settings/domain", s.admin(s.settingsSave))
	mux.Handle("GET /settings/server", s.admin(s.serverPage))
	mux.Handle("GET /settings/server/check", s.admin(s.serverCheck))
	mux.Handle("GET /settings/server/status", s.admin(s.serverStatus))
	mux.Handle("POST /settings/server/update", s.admin(s.serverUpdate))
	mux.Handle("GET /settings/server/backup", s.admin(s.backupPanel))
	mux.Handle("GET /settings/server/backup/new", s.admin(s.backupNew))
	mux.Handle("POST /settings/server/backup", s.admin(s.backupStart))
	mux.Handle("GET /settings/server/remove", s.admin(s.removeNew))
	mux.Handle("POST /settings/server/remove", s.admin(s.removeStart))
	mux.Handle("GET /settings/server/remove/status", s.admin(s.removeStatus))
	mux.Handle("GET /users/shares", s.admin(s.userSharesForm))
	mux.Handle("GET /users/perms", s.admin(s.userPermsForm))
	mux.Handle("POST /users/perms", s.admin(s.userPermsSave))
	mux.Handle("POST /users/shares", s.admin(s.userSharesSave))

	return s.headers(mux)
}

func (s *Server) headers(next http.Handler) http.Handler {
	scriptSrc := "'self'"
	if !s.htmxLocal {
		scriptSrc += " https://unpkg.com"
	}
	csp := "default-src 'self'; script-src " + scriptSrc + "; style-src 'self'; img-src 'self' data:; " +
		"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		if !strings.HasPrefix(r.URL.Path, "/static/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

type handlerFunc func(http.ResponseWriter, *http.Request, *auth.Session)

// sameOrigin recusa POST vindo de outro site (defesa extra além do token CSRF).
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	return err == nil && u.Host == r.Host
}

func (s *Server) auth(h handlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var sess *auth.Session
		if c, err := r.Cookie(cookieSession); err == nil {
			sess = s.sessions.Get(c.Value)
		}
		if sess == nil {
			s.redirect(w, r, "/login")
			return
		}
		if r.Header.Get("X-QF-Refresh") == "1" {
			s.flushIndex() // botão Atualizar: recalcula tamanhos e índices
		}
		if r.Method == http.MethodPost {
			tok := r.Header.Get("X-CSRF-Token")
			if tok == "" {
				tok = r.PostFormValue("csrf")
			}
			if !sameOrigin(r) || subtle.ConstantTimeCompare([]byte(tok), []byte(sess.CSRF)) != 1 {
				http.Error(w, "Requisição recusada (CSRF). Recarregue a página.", http.StatusForbidden)
				return
			}
		}
		if s.bloqueado(w, r, sess) {
			return
		}
		h(w, r, sess)
	})
}

// isAdmin: o administrador do 1º acesso sempre; usuários do Samba só se marcados na aba Usuários.
func (s *Server) isAdmin(sess *auth.Session) bool {
	return sess != nil && (sess.Local || s.admins.Is(sess.User))
}

// admin é como auth, mas só deixa passar administradores.
func (s *Server) admin(h handlerFunc) http.Handler {
	return s.auth(func(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
		if !s.isAdmin(sess) {
			if r.Method == http.MethodGet && r.Header.Get("HX-Request") == "" {
				s.setFlash(w, "error", "Essa área é só para administradores.")
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
			http.Error(w, "Somente administradores.", http.StatusForbidden)
			return
		}
		h(w, r, sess)
	})
}

// redirect funciona tanto para HTMX quanto para navegação normal.
func (s *Server) redirect(w http.ResponseWriter, r *http.Request, to string) {
	if r.Header.Get("HX-Request") != "" {
		w.Header().Set("HX-Redirect", to)
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

type flash struct{ Kind, Msg string }

func (s *Server) setFlash(w http.ResponseWriter, kind, msg string) {
	if len(msg) > 1500 {
		msg = msg[:1500] + "…"
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieFlash, Value: base64.RawURLEncoding.EncodeToString([]byte(kind + "|" + msg)),
		Path: "/", MaxAge: 60, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: s.cfg.SecureCookies,
	})
}

func (s *Server) takeFlash(w http.ResponseWriter, r *http.Request) *flash {
	c, err := r.Cookie(cookieFlash)
	if err != nil {
		return nil
	}
	http.SetCookie(w, &http.Cookie{Name: cookieFlash, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: s.cfg.SecureCookies})
	b, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return nil
	}
	kind, msg, _ := strings.Cut(string(b), "|")
	if kind != "ok" && kind != "error" {
		return nil
	}
	return &flash{Kind: kind, Msg: msg}
}

type pageData struct {
	Title     string
	Active    string
	Tab       string // aba das Configurações
	Version   string
	User      string
	IsAdmin   bool
	CSRF      string
	Flash     *flash
	Demo      bool
	HtmxLocal bool
	HtmxCDN   string
	Data      any
}

func (s *Server) page(sess *auth.Session, title, active string, data any) pageData {
	pd := pageData{Title: title, Active: active, Data: data}
	if sess != nil {
		pd.User, pd.CSRF, pd.IsAdmin = sess.User, sess.CSRF, s.isAdmin(sess)
	}
	return pd
}

// settingsTab é page para as abas das Configurações.
func (s *Server) settingsTab(sess *auth.Session, title, tab string, data any) pageData {
	pd := s.page(sess, title+" · Configurações", "settings", data)
	pd.Tab = tab
	return pd
}

func toUsersTab(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	http.Redirect(w, r, "/settings/users", http.StatusSeeOther)
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, pd pageData) {
	pd.Version = buildinfo.Version
	pd.Demo, pd.HtmxLocal, pd.HtmxCDN = s.cfg.Demo, s.htmxLocal, htmxCDN
	if pd.Flash == nil {
		pd.Flash = s.takeFlash(w, r)
	}
	var buf bytes.Buffer
	if err := s.pages[name].ExecuteTemplate(&buf, "layout", pd); err != nil {
		log.Printf("template %s: %v", name, err)
		http.Error(w, "Erro interno ao montar a página.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	buf.WriteTo(w)
}

func (s *Server) renderPartial(w http.ResponseWriter, name string, data any) {
	var buf bytes.Buffer
	if err := s.partials.ExecuteTemplate(&buf, name, data); err != nil {
		log.Printf("partial %s: %v", name, err)
		http.Error(w, "Erro interno ao montar o formulário.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	buf.WriteTo(w)
}

// ctxLimit é o tempo máximo das operações comuns de uma tela.
const ctxLimit = 60 * time.Second

func ctxFor(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), ctxLimit)
}

func (s *Server) loadConf(ctx context.Context) (*smbconf.Document, error) {
	b, err := s.sys.ReadConfig(ctx)
	if err != nil {
		return nil, err
	}
	return smbconf.Parse(bytes.NewReader(b))
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		return strings.Trim(host, "[]")
	}
	return h
}

// quando gera <time datetime="…" data-local="data|hora">; o texto é só a reserva sem JavaScript (UTC).
func quando(t time.Time, modo string) template.HTML {
	if t.IsZero() {
		return ""
	}
	u := t.UTC()
	txt := u.Format("02/01/2006 15:04") + " UTC"
	if modo == "hora" {
		txt = u.Format("15:04") + " UTC"
	}
	return template.HTML(`<time datetime="` + u.Format(time.RFC3339) + `" data-local="` + modo + `">` + txt + `</time>`)
}
