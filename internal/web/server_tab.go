package web

import (
	"cmp"
	"context"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/aviso"
	"github.com/Kallebe-Assis/Files-SMB/internal/buildinfo"
	"github.com/Kallebe-Assis/Files-SMB/internal/system"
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
		return nil, time.Time{}, aviso.Novo("a consulta de versões está desligada")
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
	d := checkData{Version: buildinfo.Version, At: at, CSRF: sess.CSRF}
	if err != nil {
		d.Err = falha("Não foi possível consultar as versões", err)
	}
	for _, x := range list {
		if update.Newer(x.Version, buildinfo.Version) {
			d.New = append(d.New, x)
		}
	}
	s.renderPartial(w, "update_check", d)
}

type statusData struct {
	Running        bool
	Target         string
	Step           string // etapa em andamento
	OK             bool
	Result         string
	Detail         string
	Log            string // registro em texto, para copiar
	Steps          []logStep
	Warns          int
	Started, Ended time.Time
}

// logStep é uma etapa do atualizar.sh. State: "ok", "warn", "bad" ou "now" (em andamento).
type logStep struct {
	Title, State string
	Lines        []logLine
}

type logLine struct{ Kind, Text string } // Kind: "ok", "warn", "bad" ou "" (informação)

// phaseTitles são as fases mostradas na janela; cada uma reúne várias etapas do atualizar.sh.
var phaseTitles = []string{"Baixar e conferir o pacote", "Guardar a versão atual", "Instalar a versão nova", "Reiniciar e verificar"}

type phase struct{ Title, State string }

// Phases diz em que fase a atualização está, pelas etapas que já apareceram no registro.
func (d *statusData) Phases() []phase {
	cur := 0
	for _, s := range d.Steps {
		switch t := s.Title; {
		case strings.HasPrefix(t, "Cópia de segurança"):
			cur = max(cur, 1)
		case strings.HasPrefix(t, "Trocando"):
			cur = max(cur, 2)
		case strings.HasPrefix(t, "Iniciando"), strings.HasPrefix(t, "Verificando"), strings.HasPrefix(t, "Voltando"):
			cur = max(cur, 3)
		}
	}
	out := make([]phase, len(phaseTitles))
	for i, t := range phaseTitles {
		out[i] = phase{t, map[int]string{-1: "ok", 0: "now", 1: ""}[cmp.Compare(i, cur)]}
	}
	return out
}

// Took é a duração, quando o registro traz o início e o fim.
func (d *statusData) Took() string {
	if d.Started.IsZero() || !d.Ended.After(d.Started) {
		return ""
	}
	sec := int(d.Ended.Sub(d.Started).Seconds())
	if sec < 60 {
		return strconv.Itoa(sec) + " s"
	}
	return strconv.Itoa(sec/60) + " min " + strconv.Itoa(sec%60) + " s"
}

// endView é o aviso final da janela de atualização.
type endView struct {
	OK                  bool
	Title, Text, Detail string
	Href, Button        string
}

// End é o aviso quando a atualização termina com a sessão ainda aberta.
func (d *statusData) End() endView {
	if d.OK {
		return endView{true, "Files-SMB atualizado", "A versão " + d.Target + " foi instalada e verificada. Recarregue a página para continuar.", "", "/settings/server", "Recarregar a página"}
	}
	return endView{false, "A atualização não foi concluída", d.Result, d.Detail, "/settings/server", "Ver o registro"}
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
	add := func(kind, text string) {
		if text == "" {
			return
		}
		if len(d.Steps) == 0 {
			d.Steps = append(d.Steps, logStep{Title: "Início", State: "ok"})
		}
		s := &d.Steps[len(d.Steps)-1]
		s.Lines = append(s.Lines, logLine{kind, text})
		switch {
		case kind == "bad":
			s.State = "bad"
		case kind == "warn":
			d.Warns++
			if s.State != "bad" {
				s.State = "warn"
			}
		}
	}
	for _, l := range strings.Split(raw, "\n") {
		l = strings.TrimRight(l, "\r ")
		if !strings.HasPrefix(l, "::") {
			b.WriteString(l + "\n")
			text := strings.TrimSpace(l)
			if msg, ok := strings.CutPrefix(text, "[aviso]"); ok {
				add("warn", strings.TrimSpace(msg))
			} else {
				add("", text)
			}
			continue
		}
		kind, msg, _ := strings.Cut(l[2:], "::")
		msg = strings.TrimSpace(msg)
		switch kind {
		case "alvo":
			d.Target = msg
		case "inicio":
			d.Started, _ = time.Parse(time.RFC3339, msg)
		case "termino":
			d.Ended, _ = time.Parse(time.RFC3339, msg)
		case "fim":
			code = msg
		case "step":
			d.Step = msg
			d.Steps = append(d.Steps, logStep{Title: msg, State: "ok"})
			b.WriteString("\n" + msg + "\n")
		case "ok":
			add("ok", msg)
			b.WriteString("  ok     " + msg + "\n")
		case "error":
			lastErr = msg
			add("bad", msg)
			b.WriteString("  ERRO   " + msg + "\n")
		case "info":
			add("", msg)
			b.WriteString("         " + msg + "\n")
		}
	}
	d.Log = strings.TrimSpace(b.String())
	if running {
		if n := len(d.Steps); n > 0 && d.Steps[n-1].State == "ok" {
			d.Steps[n-1].State = "now"
		}
		return d
	}
	switch code {
	case "0":
		d.OK, d.Result = true, "Versão "+d.Target+" instalada e verificada"
	case "":
		d.Result = "A última atualização foi interrompida antes do fim"
	case "2":
		d.Result, d.Detail = "A atualização foi recusada; nada foi alterado", lastErr
	default:
		d.Result, d.Detail = "A última atualização terminou com erro", lastErr
	}
	return d
}

func (s *Server) updateStatus(ctx context.Context) *statusData {
	running, raw, err := s.sys.JobLog(ctx, system.JobUpdate)
	if err != nil {
		return &statusData{Result: falha("Não foi possível ler a situação da atualização", err)}
	}
	return parseUpdateLog(running, raw)
}

type serverData struct {
	Version, Commit string
	Built           time.Time
	Status          *statusData
	Backup, Removal jobView
	EndOK, EndFail  endView // avisos usados quando o painel reinicia e a sessão acaba
}

func (s *Server) serverPage(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	d := serverData{Version: buildinfo.Version, Commit: buildinfo.Commit, Status: s.updateStatus(ctx),
		Backup: s.jobStatus(ctx, system.JobBackup), Removal: s.jobStatus(ctx, system.JobUninstall)}
	d.Built, _ = time.Parse(time.RFC3339, buildinfo.BuildDate)
	if d.Status != nil && d.Status.Running {
		d.EndOK = endView{true, "Files-SMB atualizado", "A versão " + d.Status.Target + " já está no ar. O painel reiniciou, por isso é preciso entrar de novo.", "", "/login", "Entrar de novo"}
		d.EndFail = endView{false, "A atualização não foi concluída", "A versão " + buildinfo.Version + " continua instalada e funcionando. Entre de novo e veja o motivo em Configurações → Servidor.", "", "/login", "Entrar de novo"}
	}
	s.render(w, r, "server", s.settingsTab(sess, "Servidor", "server", d))
}

func (s *Server) serverStatus(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	st := s.updateStatus(ctx)
	if st == nil {
		st = &statusData{Result: "O registro da atualização não foi encontrado."}
	}
	s.renderPartial(w, "update_progress", st)
}

// serverUpdate instala a versão mais nova publicada (a escolha é do servidor, não do formulário).
func (s *Server) serverUpdate(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	list, _, err := s.releases(ctx, false)
	switch {
	case err != nil:
		s.setFlash(w, "error", falha("Não foi possível consultar as versões", err))
	case len(list) == 0 || !update.Newer(list[0].Version, buildinfo.Version):
		s.setFlash(w, "ok", "O Files-SMB já está na versão mais nova.")
	default:
		x := list[0]
		if err := s.sys.StartUpdate(ctx, x.Version, x.Commit); err != nil {
			s.setFlash(w, "error", falha("Não foi possível iniciar a atualização", err))
			break
		}
		log.Printf("atualização: %s pediu %s (%s); instalada %s", sess.User, x.Version, x.Commit, buildinfo.Version)
	}
	s.redirect(w, r, "/settings/server")
}
