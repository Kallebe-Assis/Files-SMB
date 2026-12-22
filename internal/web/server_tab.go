package web

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/buildinfo"
	"github.com/Kallebe-Assis/Files-SMB/internal/update"
)

// Configurações → Servidor: versão instalada, versões publicadas no GitHub e atualização pelo painel.
// O painel só pede: o helper confere a versão e roda o atualizar.sh como root, numa unidade própria do systemd.

const (
	updTTL   = 10 * time.Minute // validade da última consulta ao GitHub
	updForce = 10 * time.Second // intervalo mínimo do "Verificar agora"
)

type updCache struct {
	mu   sync.Mutex
	list []update.Release
	err  error
	at   time.Time
}

// releases devolve as versões publicadas, consultando o GitHub se o cache venceu.
func (s *Server) releases(ctx context.Context, force bool) ([]update.Release, time.Time, error) {
	s.upd.mu.Lock()
	defer s.upd.mu.Unlock()
	if s.cfg.Updates == nil {
		return nil, time.Time{}, errors.New("consulta de versões desligada")
	}
	max := updTTL
	if force || s.upd.err != nil {
		max = updForce
	}
	if s.upd.at.IsZero() || time.Since(s.upd.at) > max {
		s.upd.list, s.upd.err = s.cfg.Updates(ctx)
		s.upd.at = time.Now()
	}
	return s.upd.list, s.upd.at, s.upd.err
}

type checkData struct {
	Version string
	New     []update.Release // mais novas que a instalada, da maior para a menor
	At      time.Time
	Err     string
	CSRF    string
}

func (s *Server) serverCheck(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	list, at, err := s.releases(ctx, r.URL.Query().Get("agora") == "1")
	d := checkData{Version: buildinfo.Version, At: at, Err: errText(err), CSRF: sess.CSRF}
	for _, x := range list {
		if update.Newer(x.Version, buildinfo.Version) {
			d.New = append(d.New, x)
		}
	}
	s.renderPartial(w, "update_check", d)
}

type statusData struct {
	Running bool
	Target  string
	Step    string // etapa em andamento
	OK      bool
	Result  string
	Detail  string
	Log     string
}

// parseUpdateLog traduz a saída do atualizar.sh (marcadores da Central) para a tela.
func parseUpdateLog(running bool, raw string) *statusData {
	raw = strings.TrimSpace(raw)
	if raw == "" && !running {
		return nil
	}
	d := &statusData{Running: running}
	code, lastErr := "", ""
	var b strings.Builder
	for _, l := range strings.Split(raw, "\n") {
		l = strings.TrimRight(l, "\r ")
		if !strings.HasPrefix(l, "::") {
			b.WriteString(l + "\n")
			continue
		}
		kind, msg, _ := strings.Cut(l[2:], "::")
		msg = strings.TrimSpace(msg)
		switch kind {
		case "alvo":
			d.Target = msg
		case "fim":
			code = msg
		case "step":
			d.Step = msg
			b.WriteString("\n" + msg + "\n")
		case "ok":
			b.WriteString("  ok     " + msg + "\n")
		case "error":
			lastErr = msg
			b.WriteString("  ERRO   " + msg + "\n")
		case "info":
			b.WriteString("         " + msg + "\n")
		}
	}
	d.Log = strings.TrimSpace(b.String())
	if running {
		return d
	}
	switch code {
	case "0":
		d.OK, d.Result = true, "Atualização para a versão "+d.Target+" concluída e verificada."
	case "":
		d.Result = "A última atualização foi interrompida antes do fim."
	case "2":
		d.Result, d.Detail = "A atualização foi recusada; nada foi alterado.", lastErr
	default:
		d.Result, d.Detail = "A última atualização terminou com erro.", lastErr
	}
	return d
}

func (s *Server) updateStatus(ctx context.Context) *statusData {
	running, raw, err := s.sys.UpdateLog(ctx)
	if err != nil {
		log.Printf("situação da atualização: %v", err)
		return &statusData{Result: "Não foi possível ler a situação da atualização.", Detail: err.Error()}
	}
	return parseUpdateLog(running, raw)
}

type serverData struct {
	Version, Commit string
	Built           time.Time
	Status          *statusData
}

func (s *Server) serverPage(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	d := serverData{Version: buildinfo.Version, Commit: buildinfo.Commit, Status: s.updateStatus(ctx)}
	d.Built, _ = time.Parse(time.RFC3339, buildinfo.BuildDate)
	s.render(w, r, "server", s.settingsTab(sess, "Servidor", "server", d))
}

func (s *Server) serverStatus(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	s.renderPartial(w, "update_status", s.updateStatus(ctx))
}

// serverUpdate instala a versão mais nova publicada (a escolha é do servidor, não do formulário).
func (s *Server) serverUpdate(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	list, _, err := s.releases(ctx, false)
	switch {
	case err != nil:
		s.setFlash(w, "error", "Não foi possível consultar as versões: "+err.Error())
	case len(list) == 0 || !update.Newer(list[0].Version, buildinfo.Version):
		s.setFlash(w, "ok", "O Files-SMB já está na versão mais nova.")
	default:
		x := list[0]
		if err := s.sys.StartUpdate(ctx, x.Version, x.Commit); err != nil {
			s.setFlash(w, "error", "Não foi possível iniciar a atualização: "+err.Error())
			break
		}
		log.Printf("atualização: %s pediu %s (%s); instalada %s", sess.User, x.Version, x.Commit, buildinfo.Version)
	}
	s.redirect(w, r, "/settings/server")
}
