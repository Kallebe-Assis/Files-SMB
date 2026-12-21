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

	"github.com/Kallebe-Assis/QuasarFiles/internal/auth"
	"github.com/Kallebe-Assis/QuasarFiles/internal/files"
	"github.com/Kallebe-Assis/QuasarFiles/internal/smbconf"
	"github.com/Kallebe-Assis/QuasarFiles/internal/system"
)

//go:embed templates static
var assets embed.FS

// Config são as opções do servidor web.
type Config struct {
	AllowedRoots  []string
	SecureCookies bool
	Demo          bool
	AdminFile     string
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
	statsMu   sync.Mutex
	stats     map[string]files.Totals // resumo por pasta de compartilhamento (cache curto)
	htmxLocal bool
}

const (
	cookieSession = "sp_session"
	cookieFlash   = "sp_flash"
	htmxCDN       = "https://unpkg.com/htmx.org@2.0.4/dist/htmx.min.js"
)

var funcs = template.FuncMap{
	"join":  strings.Join,
	"bytes": func(n int64) string { return human(uint64(max(n, 0))) },
	"num":   milhar,
	"data":  func(t time.Time) string { return t.Local().Format("02/01/2006 15:04") },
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
		stats:    map[string]files.Totals{},
	}
	for _, p := range []string{"login", "setup", "dashboard", "shares", "users", "files"} {
		t, err := template.New("").Funcs(funcs).ParseFS(assets, "templates/layout.html", "templates/"+p+".html")
		if err != nil {
			return nil, err
		}
		s.pages[p] = t
	}
	pt, err := template.New("").Funcs(funcs).ParseFS(assets, "templates/partials/*.html")
	if err != nil {
		return nil, err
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

	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("GET /setup", s.setupPage)
	mux.HandleFunc("POST /setup", s.setupSubmit)
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.loginSubmit)
	mux.Handle("POST /logout", s.auth(s.logout))

	mux.Handle("GET /{$}", s.auth(s.dashboard))
	mux.Handle("POST /service/{action}", s.auth(s.serviceAction))

	mux.Handle("GET /shares", s.auth(s.sharesPage))
	mux.Handle("GET /shares/new", s.auth(s.shareNew))
	mux.Handle("GET /shares/edit", s.auth(s.shareEdit))
	mux.Handle("POST /shares/save", s.auth(s.shareSave))
	mux.Handle("POST /shares/delete", s.auth(s.shareDelete))
	mux.Handle("GET /shares/stats", s.auth(s.shareStats))
	mux.Handle("GET /files", s.auth(s.filesPage))
	mux.Handle("GET /files/download", s.auth(s.fileDownload))

	mux.Handle("GET /users", s.auth(s.usersPage))
	mux.Handle("GET /users/new", s.auth(s.userNew))
	mux.Handle("POST /users/new", s.auth(s.userCreate))
	mux.Handle("GET /users/password", s.auth(s.userPasswordForm))
	mux.Handle("POST /users/password", s.auth(s.userPasswordSave))
	mux.Handle("POST /users/toggle", s.auth(s.userToggle))
	mux.Handle("POST /users/delete", s.auth(s.userDelete))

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
	User      string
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
		pd.User, pd.CSRF = sess.User, sess.CSRF
	}
	return pd
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, pd pageData) {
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

func ctxFor(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 60*time.Second)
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

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
