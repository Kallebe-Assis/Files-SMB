package web

import (
	"context"
	"log"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/samba"
	"github.com/Kallebe-Assis/Files-SMB/internal/system"
)

// Configurações → Servidor: backup e remoção do Files-SMB. Só administradores. O helper repete as conferências e
// roda os mesmos scripts do servidor (backup.sh e desinstalar.sh) fora do serviço do painel.

const pastaBackup = "/var/backups/files-smb"

// jobView é a situação do último backup ou da remoção.
type jobView struct {
	*statusData
	File string // arquivo gerado pelo backup
	Err  string
}

func (s *Server) jobStatus(ctx context.Context, job string) jobView {
	running, raw, err := s.sys.JobLog(ctx, job)
	if err != nil {
		return jobView{statusData: &statusData{}, Err: falha("Não foi possível ler a situação", err)}
	}
	v := jobView{statusData: parseUpdateLog(running, raw)}
	if v.statusData == nil {
		v.statusData = &statusData{}
	}
	for _, l := range strings.Split(raw, "\n") {
		if f, ok := strings.CutPrefix(strings.TrimSpace(l), "::arquivo:: "); ok {
			v.File = f
		}
	}
	return v
}

// Failed: o trabalho terminou sem concluir.
func (v jobView) Failed() bool { return !v.Running && !v.OK && len(v.Steps) > 0 }

// Why é a última mensagem de erro do script (já escrita para a pessoa).
func (v jobView) Why() string {
	if v.Detail != "" {
		return maiuscula(ponto(v.Detail))
	}
	return "Foi interrompido antes do fim."
}

type backupForm struct {
	Files bool
	Dest  string
	Roots string
	Def   string
	Err   string
}

func (s *Server) backupPanel(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	s.renderPartial(w, "backup_state", s.jobStatus(ctx, system.JobBackup))
}

func (s *Server) backupNew(w http.ResponseWriter, _ *http.Request, _ *auth.Session) {
	s.renderPartial(w, "backup_form", backupForm{Dest: pastaBackup, Def: pastaBackup, Roots: strings.Join(s.cfg.AllowedRoots, ", ")})
}

func (s *Server) backupStart(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	f := backupForm{Files: r.PostFormValue("what") == "arquivos", Dest: strings.TrimSpace(r.PostFormValue("dest")),
		Def: pastaBackup, Roots: strings.Join(s.cfg.AllowedRoots, ", ")}
	if f.Err = s.checkBackupDest(ctx, f.Dest); f.Err == "" {
		if err := s.sys.StartBackup(ctx, f.Files, path.Clean(f.Dest)); err != nil {
			f.Err = falha("O backup não começou", err)
		}
	}
	if f.Err != "" {
		s.renderPartial(w, "backup_form", f)
		return
	}
	log.Printf("backup: %s pediu um backup (arquivos=%v) em %s, de %s", sess.User, f.Files, f.Dest, clientIP(r))
	s.redirect(w, r, "/settings/server")
}

func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// checkBackupDest avisa cedo sobre um destino que o backup.sh recusaria.
func (s *Server) checkBackupDest(ctx context.Context, dest string) string {
	if !strings.HasPrefix(dest, "/") || !samba.SafeValue(dest) || len(dest) > 400 {
		return "Informe o caminho completo de uma pasta do servidor, começando por /."
	}
	dest = path.Clean(dest)
	if dest != pastaBackup && !slices.ContainsFunc(s.cfg.AllowedRoots, func(r string) bool { return within(dest, r) }) {
		return "Escolha uma pasta dentro de " + strings.Join(s.cfg.AllowedRoots, ", ") + " ou " + pastaBackup + "."
	}
	if doc, err := s.loadConf(ctx); err == nil {
		for _, sh := range samba.List(doc) {
			if within(dest, path.Clean(sh.Path)) {
				return "Essa pasta fica dentro do compartilhamento “" + sh.Name + "”: qualquer pessoa com acesso a ele veria o backup. Escolha outra."
			}
		}
	}
	return ""
}

// ---------- Remover ----------

// removeModes: o que cada opção apaga e a frase que precisa ser digitada.
var removeModes = map[string]string{"simples": "DESINSTALAR", "completa": "DESINSTALAR", "arquivos": "APAGAR ARQUIVOS"}

type removeForm struct {
	Step    int
	Mode    string
	Shares  []samba.Share // pastas que seriam esvaziadas
	Outside []samba.Share // fora das pastas permitidas: não são apagadas
	Backup  jobView
	Err     string
	User    string
}

func (s *Server) newRemoveForm(ctx context.Context, sess *auth.Session) removeForm {
	f := removeForm{Step: 1, Mode: "simples", Backup: s.jobStatus(ctx, system.JobBackup), User: sess.User}
	if doc, err := s.loadConf(ctx); err == nil {
		for _, sh := range samba.List(doc) {
			p := path.Clean(sh.Path)
			if slices.ContainsFunc(s.cfg.AllowedRoots, func(r string) bool { return p != r && within(p, r) }) {
				f.Shares = append(f.Shares, sh)
			} else {
				f.Outside = append(f.Outside, sh)
			}
		}
	}
	return f
}

func (s *Server) removeNew(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	s.renderPartial(w, "remove_form", s.newRemoveForm(ctx, sess))
}

// removeStart só aceita com todas as camadas: opção escolhida, ciência marcada, frase digitada e senha da conta.
// (Segurar o botão é a última, na tela.)
func (s *Server) removeStart(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	f := s.newRemoveForm(ctx, sess)
	f.Mode = r.PostFormValue("mode")
	fail := func(step int, msg string) {
		f.Step, f.Err = step, msg
		s.renderPartial(w, "remove_form", f)
	}
	phrase, ok := removeModes[f.Mode]
	switch {
	case !ok:
		f.Mode = "simples"
		fail(2, "Escolha o que remover.")
		return
	case r.PostFormValue("aware") != "on":
		fail(2, "Marque que você entende o que será removido.")
		return
	case strings.TrimSpace(r.PostFormValue("phrase")) != phrase:
		fail(3, "A frase digitada não confere. Digite exatamente: "+phrase)
		return
	}
	if msg := s.confirmPassword(ctx, r, sess, r.PostFormValue("password")); msg != "" {
		fail(3, msg)
		return
	}
	if err := s.sys.StartUninstall(ctx, f.Mode, phrase); err != nil {
		fail(3, falha("A remoção não começou", err))
		return
	}
	log.Printf("remoção: %s confirmou a remoção do Files-SMB (%s) de %s", sess.User, f.Mode, clientIP(r))
	s.redirect(w, r, "/settings/server")
}

// confirmPassword confere de novo a senha de quem está logado ("" = certa).
func (s *Server) confirmPassword(ctx context.Context, r *http.Request, sess *auth.Session, pw string) string {
	ip := clientIP(r)
	if blocked, _ := s.limiter.Blocked(ip); blocked {
		return "Muitas tentativas. Aguarde um minuto."
	}
	ok := false
	if sess.Local {
		if admin, err := auth.LoadAdmin(s.cfg.AdminFile); err == nil && admin.User == sess.User {
			ok = auth.VerifyPassword(pw, admin.Hash)
		}
	} else {
		ok = pw != "" && len(pw) <= 128 && s.sys.CheckPassword(ctx, sess.User, pw) == nil
	}
	if !ok {
		s.limiter.Fail(ip)
		time.Sleep(300 * time.Millisecond)
		return "Senha incorreta."
	}
	s.limiter.Reset(ip)
	return ""
}

func (s *Server) removeStatus(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	s.renderPartial(w, "remove_progress", s.jobStatus(ctx, system.JobUninstall))
}
