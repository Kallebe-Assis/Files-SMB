package web

import (
	"io/fs"
	"os/user"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/files"
	"github.com/Kallebe-Assis/Files-SMB/internal/samba"
)

// inList diz se o usuário está numa lista do smb.conf, direto ou por um grupo ("@grupo", "+grupo", "&grupo").
func (s *Server) inList(list []string, name string) bool {
	for _, x := range list {
		if x == name {
			return true
		}
		if g := strings.TrimLeft(x, "@+&"); g != x && g != "" && s.sys.InGroup(name, g) {
			return true
		}
	}
	return false
}

// sambaAllows diz se o usuário do Samba entra no compartilhamento pela rede.
func (s *Server) sambaAllows(name string, sh samba.Share) bool {
	if s.inList(sh.InvalidUsers, name) {
		return false
	}
	return sh.GuestOK || len(sh.ValidUsers) == 0 || s.inList(sh.ValidUsers, name)
}

// rights é o que a sessão pode fazer com os arquivos de um compartilhamento.
type rights struct {
	Move   bool // o compartilhamento aceita gravação desta pessoa
	Upload bool // Move + permissão "Enviar"
	Delete bool // Move + permissão "Excluir"
}

// rightsOf junta a regra do Samba (quem só lê pela rede só lê no painel) com as permissões do painel.
// Administradores têm todas as permissões, mas também não gravam num compartilhamento somente leitura.
func (s *Server) rightsOf(sess *auth.Session, sh samba.Share) rights {
	if !sh.Available || !s.canSee(sess, sh) {
		return rights{}
	}
	write := !sh.ReadOnly
	if !sess.Local {
		if s.inList(sh.WriteList, sess.User) {
			write = true
		} else if s.inList(sh.ReadList, sess.User) {
			write = false
		}
	}
	if !write {
		return rights{}
	}
	if s.isAdmin(sess) {
		return rights{true, true, true}
	}
	p := s.perms.Get(sess.User)
	return rights{true, p.Upload, p.Delete}
}

// modesOf traduz as máscaras do compartilhamento. O grupo sempre pode gravar: o dono do que o painel cria é o
// usuário "quasarfiles", então é pelo grupo que os usuários do Samba alteram e apagam depois.
func modesOf(sh samba.Share) files.Modes {
	mask := func(v string, def, min, max fs.FileMode) fs.FileMode {
		if n, err := strconv.ParseUint(v, 8, 32); err == nil {
			def = fs.FileMode(n) & 0o777
		}
		return (def | min) & max
	}
	m := files.Modes{File: mask(sh.CreateMask, 0o664, 0o660, 0o666), Dir: mask(sh.DirMask, 0o775, 0o770, 0o777), GID: -1}
	if g, err := user.LookupGroup(strings.TrimLeft(sh.ForceGroup, "@+&")); err == nil && sh.ForceGroup != "" {
		if id, err := strconv.Atoi(g.Gid); err == nil {
			m.GID = id
		}
	}
	return m
}

// holdsShare devolve o nome de um compartilhamento cuja pasta é o item, ou está dentro dele ("" = nenhum).
func holdsShare(all []samba.Share, sh samba.Share, rel string) string {
	target := path.Join(path.Clean(sh.Path), rel)
	i := slices.IndexFunc(all, func(x samba.Share) bool {
		p := path.Clean(x.Path)
		return x.Path != "" && (p == target || strings.HasPrefix(p, target+"/"))
	})
	if i < 0 {
		return ""
	}
	return all[i].Name
}
