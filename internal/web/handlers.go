package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/buildinfo"
	"github.com/Kallebe-Assis/Files-SMB/internal/samba"
	"github.com/Kallebe-Assis/Files-SMB/internal/system"
)

// ---------- Login ----------

// ---------- Saúde (usada pelos scripts de instalação/atualização) ----------

// health diz que o painel está no ar (os scripts usam para saber se a versão nova subiu, mesmo com o Samba parado).
// A conferência completa é a healthCheck, em /api/health.
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"ok":               true,
		"version":          buildinfo.Version,
		"commit":           buildinfo.Commit,
		"smbd":             s.sys.ServiceStatus(ctx).Smbd,
		"busy":             s.ativ.ocupado(), // o atualizar.sh espera chegar a 0 antes de reiniciar
		"admin_configured": auth.AdminExists(s.cfg.AdminFile),
	})
}

// ---------- Primeiro acesso: criação do administrador ----------

var reAdminUser = regexp.MustCompile(`^[A-Za-z0-9._-]{3,32}$`)

func (s *Server) setupPage(w http.ResponseWriter, r *http.Request) {
	if auth.AdminExists(s.cfg.AdminFile) {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.render(w, r, "setup", s.page(nil, "Primeiro acesso", "", map[string]string{"User": "admin"}))
}

func (s *Server) setupSubmit(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "Origem inválida.", http.StatusForbidden)
		return
	}
	user := strings.TrimSpace(r.PostFormValue("user"))
	pw, pw2 := r.PostFormValue("password"), r.PostFormValue("password2")
	fail := func(msg string) {
		s.render(w, r, "setup", s.page(nil, "Primeiro acesso", "", map[string]string{"Error": msg, "User": user}))
	}
	switch {
	case !reAdminUser.MatchString(user):
		fail("Usuário: 3 a 32 caracteres (letras, números, ponto, hífen ou sublinhado).")
		return
	case pw != pw2:
		fail("As senhas não conferem.")
		return
	}
	if msg := validPassword(pw); msg != "" {
		fail(msg)
		return
	}
	if err := auth.CreateAdminOnce(s.cfg.AdminFile, user, pw); err != nil {
		if errors.Is(err, auth.ErrAdminExists) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		fail(falha("Não foi possível criar o administrador", err))
		return
	}
	sess := s.sessions.Create(user, true)
	http.SetCookie(w, &http.Cookie{
		Name: cookieSession, Value: sess.ID, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: s.cfg.SecureCookies,
	})
	s.setFlash(w, "ok", "Administrador “"+user+"” criado. Bem-vindo ao Files-SMB!")
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if !auth.AdminExists(s.cfg.AdminFile) {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if c, err := r.Cookie(cookieSession); err == nil && s.sessions.Get(c.Value) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.render(w, r, "login", s.page(nil, "Entrar", "", map[string]string{}))
}

func (s *Server) loginSubmit(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	fail := func(msg string) {
		s.render(w, r, "login", s.page(nil, "Entrar", "", map[string]string{"Error": msg, "User": r.PostFormValue("user")}))
	}
	if !sameOrigin(r) {
		http.Error(w, "Origem inválida.", http.StatusForbidden)
		return
	}
	if blocked, left := s.limiter.Blocked(ip); blocked {
		fail(fmt.Sprintf("Muitas tentativas. Aguarde %d segundos.", int(left.Seconds())+1))
		return
	}
	user, pw := strings.TrimSpace(r.PostFormValue("user")), r.PostFormValue("password")
	admin, err := auth.LoadAdmin(s.cfg.AdminFile)
	if err != nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	// 1) administrador do painel (1º acesso); 2) usuário do Samba, conferido pelo helper.
	local := auth.VerifyPassword(pw, admin.Hash) && user == admin.User // sempre roda, para não vazar tempo
	ok := local
	if !ok && samba.ReUser.MatchString(user) && pw != "" && len(pw) <= 128 && samba.SafeValue(pw) {
		ctx, cancel := ctxFor(r)
		ok = s.sys.CheckPassword(ctx, user, pw) == nil
		cancel()
	}
	if !ok {
		s.limiter.Fail(ip)
		log.Printf("login: falhou para %q de %s", user, ip)
		time.Sleep(300 * time.Millisecond)
		fail("Usuário ou senha incorretos.")
		return
	}
	s.limiter.Reset(ip)
	sess := s.sessions.Create(user, local)
	log.Printf("login: %s entrou de %s", user, ip)
	http.SetCookie(w, &http.Cookie{
		Name: cookieSession, Value: sess.ID, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: s.cfg.SecureCookies,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	s.sessions.Delete(sess.ID)
	http.SetCookie(w, &http.Cookie{Name: cookieSession, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: s.cfg.SecureCookies})
	s.redirect(w, r, "/login")
}

// ---------- Visão geral ----------

type dashData struct {
	Service       system.ServiceState
	Protocol      string
	SharesCount   int
	UsersCount    int
	UsersDisabled int
	AdminsCount   int
	ConfErr       string
	UsersErr      string
}

func human(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	d := dashData{Service: s.sys.ServiceStatus(ctx), Protocol: "—"}
	if doc, err := s.loadConf(ctx); err != nil {
		d.ConfErr = falha("Não foi possível ler a configuração do Samba", err)
	} else {
		d.Protocol = samba.MinProtocol(doc)
	}
	if shares, err := s.visibleShares(ctx, sess); err == nil {
		d.SharesCount = len(shares)
	}
	if s.isAdmin(sess) {
		if users, err := s.sys.ListUsers(ctx); err != nil {
			d.UsersErr = falha("Não foi possível listar os usuários", err)
		} else {
			d.UsersCount = len(users)
			for _, u := range users {
				if u.Disabled {
					d.UsersDisabled++
				}
			}
		}
		d.AdminsCount = len(s.admins.List()) + 1
	}
	s.render(w, r, "dashboard", s.page(sess, "Visão geral", "dashboard", d))
}

func (s *Server) serviceAction(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	action := r.PathValue("action")
	labels := map[string]string{"start": "iniciado", "stop": "parado", "restart": "reiniciado", "reload": "recarregado"}
	if labels[action] == "" {
		http.Error(w, "Ação inválida.", http.StatusBadRequest)
		return
	}
	if err := s.sys.ServiceAction(ctx, action); err != nil {
		s.setFlash(w, "error", falha("O serviço não pôde ser "+labels[action], err))
	} else {
		s.setFlash(w, "ok", "Serviço "+labels[action]+".")
	}
	s.redirect(w, r, "/")
}

// ---------- Compartilhamentos ----------

type shareRow struct {
	samba.Share
	Health     string // ok | missing | notdir | denied
	SystemDisk bool   // a pasta está no disco do sistema (/), não num disco montado
	NetPath    string
}

type sharesData struct {
	Rows  []shareRow
	Err   string
	Roots string
}

func (s *Server) sharesPage(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	d := sharesData{Roots: strings.Join(s.cfg.AllowedRoots, " ")}
	doc, err := s.loadConf(ctx)
	if err != nil {
		d.Err = falha("Não foi possível ler a configuração do Samba", err)
	} else {
		host := hostOnly(r.Host)
		for _, sh := range samba.List(doc) {
			st := s.sys.PathState(sh.Path)
			row := shareRow{Share: sh, Health: st.State, SystemDisk: st.SystemDisk, NetPath: `\\` + host + `\` + sh.Name}
			d.Rows = append(d.Rows, row)
		}
	}
	s.render(w, r, "shares", s.page(sess, "Compartilhamentos", "shares", d))
}

type shareForm struct {
	Share       samba.Share
	Original    string
	IsNew       bool
	MakeDir     bool
	Users       []string
	Extras      []string // já estão no smb.conf, mas não são usuários listados: grupos (@equipe), contas removidas
	UsersErr    string
	Selected    map[string]bool
	Errors      samba.FieldErrors
	ApplyOutput string
	Roots       string
}

func (s *Server) newShareForm(r *http.Request, sh samba.Share, original string) shareForm {
	ctx, cancel := ctxFor(r)
	defer cancel()
	f := shareForm{Share: sh, Original: original, IsNew: original == "", Selected: map[string]bool{},
		Errors: samba.FieldErrors{}, Roots: strings.Join(s.cfg.AllowedRoots, " ")}
	users, err := s.sys.ListUsers(ctx)
	if err != nil {
		f.UsersErr = falha("Não foi possível listar os usuários", err)
	}
	for _, u := range users {
		f.Users = append(f.Users, u.Name)
	}
	for _, u := range sh.ValidUsers {
		f.Selected[u] = true
	}
	return f
}

// keepExtras mostra no formulário as entradas do "valid users" atual que não estão na lista de usuários.
// Sem isso, salvar a pasta apagaria a restrição e ela ficaria aberta a todos.
func (f *shareForm) keepExtras(current []string) {
	for _, u := range current {
		if !slices.Contains(f.Users, u) && !slices.Contains(f.Extras, u) {
			f.Extras = append(f.Extras, u)
		}
	}
}

func (s *Server) shareNew(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	f := s.newShareForm(r, samba.NewShare(), "")
	f.MakeDir = true
	s.renderPartial(w, "share_form", f)
}

func (s *Server) shareEdit(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	doc, err := s.loadConf(ctx)
	if err != nil {
		s.setFlash(w, "error", falha("Não foi possível ler a configuração do Samba", err))
		s.redirect(w, r, "/shares")
		return
	}
	sec := doc.Section(r.URL.Query().Get("name"))
	if sec == nil || samba.IsReserved(sec.Name()) {
		s.setFlash(w, "error", "Compartilhamento não encontrado.")
		s.redirect(w, r, "/shares")
		return
	}
	f := s.newShareForm(r, samba.FromSection(sec), sec.Name())
	f.keepExtras(f.Share.ValidUsers)
	s.renderPartial(w, "share_form", f)
}

func parseShareForm(r *http.Request) samba.Share {
	v := func(k string) string { return strings.TrimSpace(r.PostFormValue(k)) }
	return samba.Share{
		Name:       v("name"),
		Path:       v("path"),
		Comment:    v("comment"),
		Available:  r.PostFormValue("available") == "on",
		Browseable: r.PostFormValue("browseable") == "on",
		ReadOnly:   r.PostFormValue("access") == "ro",
		GuestOK:    r.PostFormValue("guest") == "on",
		ValidUsers: r.PostForm["users"],
		ForceUser:  v("force_user"),
		ForceGroup: v("force_group"),
		CreateMask: v("create_mask"),
		DirMask:    v("dir_mask"),
	}
}

func (s *Server) shareSave(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulário inválido.", http.StatusBadRequest)
		return
	}
	sh := parseShareForm(r)
	original := r.PostFormValue("original")
	if sh.GuestOK {
		sh.ValidUsers = nil
	}

	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	ctx, cancel := ctxFor(r)
	defer cancel()

	form := s.newShareForm(r, sh, original)
	form.MakeDir = r.PostFormValue("mkdir") == "on"
	show := func() { s.renderPartial(w, "share_form", form) }

	doc, err := s.loadConf(ctx)
	if err != nil {
		form.ApplyOutput = falha("Não foi possível ler a configuração do Samba", err)
		show()
		return
	}
	if sec := doc.Section(original); original != "" && sec != nil {
		form.keepExtras(samba.FromSection(sec).ValidUsers)
	}
	known := map[string]bool{}
	for _, u := range append(slices.Clone(form.Users), form.Extras...) {
		known[u] = true
	}
	var names []string
	for _, x := range samba.List(doc) {
		names = append(names, x.Name)
	}
	if original != "" && doc.Section(original) == nil {
		form.ApplyOutput = "O compartilhamento original não existe mais no smb.conf. Feche e recarregue a página."
		show()
		return
	}

	form.Errors = samba.Validate(sh, original, names, known, s.cfg.AllowedRoots)
	state := s.sys.PathState(sh.Path).State
	exists := state != system.PathMissing
	if form.Errors["path"] == "" {
		if state == system.PathNotDir {
			form.Errors["path"] = "Esse caminho existe, mas não é uma pasta."
		} else if state == system.PathDenied {
			form.Errors["path"] = deniedMsg(sh.Path)
		} else if !exists && !form.MakeDir {
			form.Errors["path"] = "A pasta não existe. Marque “Criar diretório automaticamente”."
		}
	}
	if len(form.Errors) > 0 {
		show()
		return
	}

	if !exists {
		if err := s.sys.MakeDir(ctx, sh.Path); err != nil {
			form.ApplyOutput = falha("Não foi possível criar a pasta", err)
			show()
			return
		}
	}

	sec := doc.Section(original)
	if original == "" {
		sec = doc.AddSection(sh.Name)
	} else if sec.Name() != sh.Name {
		sec.Rename(sh.Name)
	}
	sh.ApplyTo(sec)
	if sh.GuestOK {
		g := doc.EnsureFirst("global")
		if _, ok := g.Get("map to guest"); !ok {
			g.Set("map to guest", "bad user")
		}
	}

	if out, err := s.sys.ApplyConfig(ctx, []byte(doc.String())); err != nil {
		form.ApplyOutput = recusada(out, err)
		show()
		return
	}
	s.setFlash(w, "ok", "Compartilhamento “"+sh.Name+"” salvo, conferido e aplicado.")
	s.redirect(w, r, "/shares")
}

func (s *Server) shareDelete(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	name := r.PostFormValue("name")
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	ctx, cancel := ctxFor(r)
	defer cancel()

	doc, err := s.loadConf(ctx)
	switch {
	case err != nil:
		s.setFlash(w, "error", falha("Não foi possível ler a configuração do Samba", err))
	case samba.IsReserved(name) || doc.Section(name) == nil:
		s.setFlash(w, "error", "Compartilhamento não encontrado.")
	default:
		doc.RemoveSection(name)
		if out, err := s.sys.ApplyConfig(ctx, []byte(doc.String())); err != nil {
			s.setFlash(w, "error", recusada(out, err))
		} else {
			s.setFlash(w, "ok", "Compartilhamento “"+name+"” removido. A pasta no disco foi mantida.")
		}
	}
	s.redirect(w, r, "/shares")
}

// ---------- Usuários ----------

type userRow struct {
	system.User
	Shares []string
	Admin  bool
	Perm   auth.Perm
}

type usersData struct {
	Rows []userRow
	Err  string
}

// userRefs devolve os compartilhamentos que citam o usuário (valid users ou force user).
func userRefs(shares []samba.Share, name string) (refs []string) {
	for _, sh := range shares {
		if slices.Contains(sh.ValidUsers, name) || sh.ForceUser == name {
			refs = append(refs, sh.Name)
		}
	}
	return
}

func (s *Server) usersPage(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	d := usersData{}
	users, err := s.sys.ListUsers(ctx)
	if err != nil {
		d.Err = falha("Não foi possível listar os usuários", err)
	}
	var shares []samba.Share
	if doc, err := s.loadConf(ctx); err == nil {
		shares = samba.List(doc)
	}
	for _, u := range users {
		var access []string
		for _, sh := range shares {
			if !sh.GuestOK && s.sambaAllows(u.Name, sh) {
				access = append(access, sh.Name)
			}
		}
		d.Rows = append(d.Rows, userRow{User: u, Shares: access, Admin: s.admins.Is(u.Name), Perm: s.perms.Get(u.Name)})
	}
	s.render(w, r, "users", s.settingsTab(sess, "Usuários", "users", d))
}

type userForm struct {
	Name   string
	Errors map[string]string
	Output string
	Rows   []userShareRow // pastas para escolher no cadastro
}

func validPassword(pw string) string {
	switch {
	case utf8.RuneCountInString(pw) < 8:
		return "A senha precisa de pelo menos 8 caracteres."
	case len(pw) > 128:
		return "A senha pode ter no máximo 128 caracteres."
	case !samba.SafeValue(pw) || strings.Contains(pw, "\\"):
		return "A senha não pode ter quebras de linha nem barra invertida."
	}
	return ""
}

func (s *Server) userNew(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	rows, _ := s.userShareRows(ctx, "", nil)
	s.renderPartial(w, "user_form", userForm{Errors: map[string]string{}, Rows: rows})
}

func (s *Server) userCreate(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	f := userForm{Name: strings.TrimSpace(r.PostFormValue("name")), Errors: map[string]string{}}
	pw := r.PostFormValue("password")
	sel := checkedSet(r)
	f.Rows, _ = s.userShareRows(ctx, "", sel)
	if !samba.ReUser.MatchString(f.Name) {
		f.Errors["name"] = "Use letras minúsculas, números, - ou _ (até 32), começando por letra."
	}
	if msg := validPassword(pw); msg != "" {
		f.Errors["password"] = msg
	}
	if users, err := s.sys.ListUsers(ctx); err == nil {
		for _, u := range users {
			if u.Name == f.Name {
				f.Errors["name"] = "Esse usuário já existe no Samba."
			}
		}
	}
	if len(f.Errors) == 0 {
		if err := s.sys.AddUser(ctx, f.Name, pw); err != nil {
			f.Output = falha("O usuário não foi criado", err)
		} else if out, err := s.setUserShares(ctx, f.Name, sel); err != nil {
			s.setFlash(w, "error", "Usuário “"+f.Name+"” criado, mas as pastas não foram aplicadas: "+out)
			s.redirect(w, r, "/settings/users")
			return
		} else {
			s.setFlash(w, "ok", "Usuário “"+f.Name+"” criado (sem acesso SSH).")
			s.redirect(w, r, "/settings/users")
			return
		}
	}
	s.renderPartial(w, "user_form", f)
}

func (s *Server) userPasswordForm(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	s.renderPartial(w, "user_password", userForm{Name: r.URL.Query().Get("name"), Errors: map[string]string{}})
}

func (s *Server) userPasswordSave(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	f := userForm{Name: r.PostFormValue("name"), Errors: map[string]string{}}
	if msg := validPassword(r.PostFormValue("password")); msg != "" {
		f.Errors["password"] = msg
	} else if !samba.ReUser.MatchString(f.Name) {
		f.Output = "Usuário inválido."
	} else if err := s.sys.SetPassword(ctx, f.Name, r.PostFormValue("password")); err != nil {
		f.Output = falha("A senha não foi alterada", err)
	} else {
		s.sessions.DeleteUser(f.Name) // quem entrou com a senha antiga precisa entrar de novo
		s.setFlash(w, "ok", "Senha de “"+f.Name+"” alterada.")
		s.redirect(w, r, "/settings/users")
		return
	}
	s.renderPartial(w, "user_password", f)
}

func (s *Server) userToggle(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	name, enable := r.PostFormValue("name"), r.PostFormValue("enable") == "1"
	if !samba.ReUser.MatchString(name) {
		s.setFlash(w, "error", "Usuário inválido.")
	} else if err := s.sys.SetUserEnabled(ctx, name, enable); err != nil {
		s.setFlash(w, "error", falha("O usuário não foi alterado", err))
	} else if enable {
		s.setFlash(w, "ok", "Usuário “"+name+"” desbloqueado.")
	} else {
		s.sessions.DeleteUser(name)
		s.setFlash(w, "ok", "Usuário “"+name+"” bloqueado.")
	}
	s.redirect(w, r, "/settings/users")
}

func (s *Server) userDelete(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	name := r.PostFormValue("name")
	if !samba.ReUser.MatchString(name) {
		s.setFlash(w, "error", "Usuário inválido.")
		s.redirect(w, r, "/settings/users")
		return
	}
	doc, err := s.loadConf(ctx)
	if err != nil {
		s.setFlash(w, "error", falha("Não foi possível ler a configuração do Samba", err))
		s.redirect(w, r, "/settings/users")
		return
	}
	if refs := userRefs(samba.List(doc), name); len(refs) > 0 {
		s.setFlash(w, "error", "“"+name+"” ainda está em: "+strings.Join(refs, ", ")+". Tire-o desses compartilhamentos antes de remover.")
		s.redirect(w, r, "/settings/users")
		return
	}
	if err := s.sys.DeleteUser(ctx, name); err != nil {
		s.setFlash(w, "error", falha("O usuário não foi removido", err))
	} else {
		s.sessions.DeleteUser(name)
		if s.admins.Is(name) {
			s.admins.Set(name, false)
		}
		if err := s.perms.Set(name, auth.Perm{}); err != nil {
			log.Printf("permissões: não foi possível apagar as de %s: %v", name, err)
		}
		s.setFlash(w, "ok", "Usuário “"+name+"” removido.")
	}
	s.redirect(w, r, "/settings/users")
}

// userAdmin marca ou desmarca um usuário do Samba como administrador do painel.
func (s *Server) userAdmin(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	name, on := r.PostFormValue("name"), r.PostFormValue("admin") == "1"
	switch {
	case !samba.ReUser.MatchString(name):
		s.setFlash(w, "error", "Usuário inválido.")
	case !on && name == sess.User && !sess.Local:
		s.setFlash(w, "error", "Você não pode tirar o seu próprio acesso de administrador.")
	default:
		if err := s.admins.Set(name, on); err != nil {
			s.setFlash(w, "error", falha("Não foi possível gravar", err))
		} else if on {
			log.Printf("admins: %s tornou %s administrador", sess.User, name)
			s.setFlash(w, "ok", "“"+name+"” agora é administrador do painel.")
		} else {
			log.Printf("admins: %s tirou %s dos administradores", sess.User, name)
			s.setFlash(w, "ok", "“"+name+"” agora é usuário comum do painel (só vê os arquivos dele).")
		}
	}
	s.redirect(w, r, "/settings/users")
}
