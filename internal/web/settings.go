package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/aviso"
)

// Configurações → Domínio.
// O DNS da rede aponta o nome para o IP do servidor; o painel atende também na porta 80 para o
// nome abrir sem ":8445". A porta principal (8445) continua: é por ela que a Central confere o painel.

type Settings struct {
	Domain string `json:"domain"`
	Port80 bool   `json:"port80"`
}

func loadSettings(path string) (Settings, error) {
	var st Settings
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	return st, json.Unmarshal(b, &st)
}

func saveSettings(path string, st Settings) error {
	b, _ := json.MarshalIndent(st, "", "  ")
	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// reDomain: nome de rede interna, ex. arquivos.empresa.lan ou arquivos.
var reDomain = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// startExtra abre (ou fecha) a porta extra conforme as configurações. Erro = a porta não abriu.
func (s *Server) startExtra(on bool) (err error) {
	s.extraMu.Lock()
	defer s.extraMu.Unlock()
	defer func() {
		s.extraErr = ""
		if err != nil {
			s.extraErr = cmp.Or(aviso.Texto(err), "o motivo está no registro do painel")
		}
	}()
	if !on {
		if s.extra != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			s.extra.Shutdown(ctx)
			s.extra = nil
			log.Printf("acesso pelo domínio: porta %s fechada", s.cfg.ExtraAddr)
		}
		return nil
	}
	if s.extra != nil {
		return nil
	}
	if s.cfg.SecureCookies {
		return aviso.Novo("o painel está em HTTPS; a porta 80 (HTTP) não pode ser usada junto")
	}
	ln, lerr := net.Listen("tcp", s.cfg.ExtraAddr)
	if lerr != nil {
		if strings.Contains(lerr.Error(), "permission denied") {
			return aviso.Novo("sem permissão para abrir a porta 80 (atualize o painel pela Central para liberar)")
		}
		if strings.Contains(lerr.Error(), "address already in use") {
			return aviso.Novo("a porta 80 já está em uso por outro programa neste servidor")
		}
		return lerr
	}
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	s.extra = srv
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("acesso pelo domínio: porta %s parou: %v", s.cfg.ExtraAddr, err)
		}
	}()
	log.Printf("acesso pelo domínio: atendendo também em %s", s.cfg.ExtraAddr)
	return nil
}

// StartAccess aplica as configurações salvas ao iniciar o painel.
func (s *Server) StartAccess() {
	if s.settings.Port80 {
		if err := s.startExtra(true); err != nil {
			log.Printf("acesso pelo domínio: %v", err)
		}
	}
}

type settingsData struct {
	Settings
	Errors   map[string]string
	PortErr  string
	PortOpen bool
	Port     string
	MainPort string
	IP       string
}

func (s *Server) settingsView(st Settings, r *http.Request) settingsData {
	s.extraMu.Lock()
	open, perr := s.extra != nil, s.extraErr
	s.extraMu.Unlock()
	_, port, _ := net.SplitHostPort(s.cfg.ExtraAddr)
	_, main, _ := net.SplitHostPort(r.Host)
	return settingsData{Settings: st, Errors: map[string]string{}, PortErr: perr, PortOpen: open,
		Port: port, MainPort: main, IP: hostOnly(r.Host)}
}

func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	s.render(w, r, "settings", s.settingsTab(sess, "Domínio", "domain", s.settingsView(s.settings, r)))
}

func (s *Server) settingsSave(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	st := Settings{
		Domain: strings.ToLower(strings.TrimSuffix(strings.TrimSpace(r.PostFormValue("domain")), ".")),
		Port80: r.PostFormValue("port80") == "on",
	}
	d := s.settingsView(st, r)
	if st.Domain != "" && (len(st.Domain) > 253 || !reDomain.MatchString(st.Domain)) {
		d.Errors["domain"] = "Nome inválido. Use letras, números, hífen e pontos (ex.: arquivos.empresa.lan)."
		s.render(w, r, "settings", s.settingsTab(sess, "Domínio", "domain", d))
		return
	}
	if err := s.startExtra(st.Port80); err != nil {
		d.Errors["port80"] = falha("Não foi possível abrir a porta 80", err)
		st.Port80 = false
		d.Settings.Port80 = false
		s.render(w, r, "settings", s.settingsTab(sess, "Domínio", "domain", d))
		return
	}
	if err := saveSettings(s.cfg.SettingsFile, st); err != nil {
		d.Errors["domain"] = falha("Não foi possível gravar", err)
		s.render(w, r, "settings", s.settingsTab(sess, "Domínio", "domain", d))
		return
	}
	s.settings = st
	log.Printf("configurações: %s salvou domínio=%q porta80=%v", sess.User, st.Domain, st.Port80)
	s.setFlash(w, "ok", "Configurações salvas.")
	http.Redirect(w, r, "/settings/domain", http.StatusSeeOther)
}
