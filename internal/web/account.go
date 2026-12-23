package web

import (
	"log"
	"net/http"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
)

// Minha conta: troca da própria senha.
// Administrador do 1º acesso: senha do painel. Usuário do Samba: a mesma senha das pastas de rede.

type accountData struct {
	Local  bool
	Errors map[string]string
}

func (s *Server) accountPage(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	s.render(w, r, "account", s.page(sess, "Minha conta", "account", accountData{Local: sess.Local, Errors: map[string]string{}}))
}

func (s *Server) accountPassword(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	d := accountData{Local: sess.Local, Errors: map[string]string{}}
	show := func() { s.render(w, r, "account", s.page(sess, "Minha conta", "account", d)) }
	ip := clientIP(r)
	if blocked, _ := s.limiter.Blocked(ip); blocked {
		d.Errors["current"] = "Muitas tentativas. Aguarde um minuto."
		show()
		return
	}
	cur, pw, pw2 := r.PostFormValue("current"), r.PostFormValue("password"), r.PostFormValue("password2")
	if msg := validPassword(pw); msg != "" {
		d.Errors["password"] = msg
	} else if pw != pw2 {
		d.Errors["password2"] = "As senhas não conferem."
	} else if pw == cur {
		d.Errors["password"] = "A senha nova é igual à atual."
	}
	if len(d.Errors) > 0 {
		show()
		return
	}

	ctx, cancel := ctxFor(r)
	defer cancel()
	var okCur bool
	if sess.Local {
		if admin, err := auth.LoadAdmin(s.cfg.AdminFile); err == nil && admin.User == sess.User {
			okCur = auth.VerifyPassword(cur, admin.Hash)
		}
	} else {
		okCur = cur != "" && len(cur) <= 128 && s.sys.CheckPassword(ctx, sess.User, cur) == nil
	}
	if !okCur {
		s.limiter.Fail(ip)
		time.Sleep(300 * time.Millisecond)
		d.Errors["current"] = "Senha atual incorreta."
		show()
		return
	}
	s.limiter.Reset(ip)

	var err error
	if sess.Local {
		err = auth.SaveAdmin(s.cfg.AdminFile, sess.User, pw)
	} else {
		err = s.sys.SetPassword(ctx, sess.User, pw)
	}
	if err != nil {
		d.Errors["password"] = "Não foi possível trocar a senha: " + err.Error()
		show()
		return
	}
	s.sessions.DeleteOthers(sess) // outros aparelhos entram de novo com a senha nova
	log.Printf("conta: %s trocou a própria senha (de %s)", sess.User, ip)
	msg := "Senha do painel alterada."
	if !sess.Local {
		msg = "Senha alterada. Use a senha nova também para abrir as pastas de rede no Windows."
	}
	s.setFlash(w, "ok", msg)
	http.Redirect(w, r, "/account", http.StatusSeeOther)
}
