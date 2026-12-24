package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/samba"
)

// Pastas de um usuário, escolhidas na tela Usuários (grava o "valid users" de cada compartilhamento).

type userShareRow struct {
	Name, Path string
	Mode       string // restrito | todos | publico
	Checked    bool
	Others     []string // outros usuários com acesso (pastas restritas)
}

type userSharesForm struct {
	Name   string
	Rows   []userShareRow
	Output string
}

// userShareRows monta a lista de pastas com o acesso atual do usuário (name pode ser "" no cadastro).
func (s *Server) userShareRows(ctx context.Context, name string, selected map[string]bool) ([]userShareRow, error) {
	doc, err := s.loadConf(ctx)
	if err != nil {
		return nil, err
	}
	var rows []userShareRow
	for _, sh := range samba.List(doc) {
		row := userShareRow{Name: sh.Name, Path: sh.Path}
		switch {
		case sh.GuestOK:
			row.Mode = "publico"
		case len(sh.ValidUsers) == 0:
			row.Mode = "todos"
		default:
			row.Mode = "restrito"
			for _, u := range sh.ValidUsers {
				if u == name && name != "" {
					row.Checked = true
				} else {
					row.Others = append(row.Others, u)
				}
			}
		}
		if selected != nil && row.Mode == "restrito" {
			row.Checked = selected[sh.Name]
		}
		rows = append(rows, row)
	}
	return rows, nil
}

var errEmptyShare = errors.New("pasta ficaria sem ninguém")

// setUserShares coloca ou tira o usuário do "valid users" das pastas restritas e aplica uma vez só.
func (s *Server) setUserShares(ctx context.Context, name string, selected map[string]bool) (string, error) {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	doc, err := s.loadConf(ctx)
	if err != nil {
		return falha("Não foi possível ler a configuração do Samba", err), err
	}
	changed := false
	for _, sh := range samba.List(doc) {
		if sh.GuestOK || len(sh.ValidUsers) == 0 {
			continue // pública ou aberta a todos: o usuário já tem acesso
		}
		var users []string
		has := false
		for _, u := range sh.ValidUsers {
			if u == name {
				has = true
				continue
			}
			users = append(users, u)
		}
		want := selected[sh.Name]
		if want == has {
			continue
		}
		if want {
			users = append(users, name)
		}
		if len(users) == 0 {
			return "Se “" + name + "” sair de “" + sh.Name + "”, a pasta ficaria aberta a todos os usuários. " +
				"Coloque outro usuário nela (ou exclua a pasta) antes.", errEmptyShare
		}
		sh.ValidUsers = users
		sh.ApplyTo(doc.Section(sh.Name))
		changed = true
	}
	if !changed {
		return "", nil
	}
	if out, err := s.sys.ApplyConfig(ctx, []byte(doc.String())); err != nil {
		return recusada(out, err), err
	}
	return "", nil
}

func checkedSet(r *http.Request) map[string]bool {
	m := map[string]bool{}
	for _, v := range r.PostForm["shares"] {
		m[v] = true
	}
	return m
}

func (s *Server) userSharesForm(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	f := userSharesForm{Name: r.URL.Query().Get("name")}
	if !samba.ReUser.MatchString(f.Name) {
		http.Error(w, "Usuário inválido.", http.StatusBadRequest)
		return
	}
	rows, err := s.userShareRows(ctx, f.Name, nil)
	if err != nil {
		f.Output = falha("Não foi possível listar as pastas", err)
	}
	f.Rows = rows
	s.renderPartial(w, "user_shares", f)
}

func (s *Server) userSharesSave(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulário inválido.", http.StatusBadRequest)
		return
	}
	f := userSharesForm{Name: r.PostFormValue("name")}
	if !samba.ReUser.MatchString(f.Name) {
		http.Error(w, "Usuário inválido.", http.StatusBadRequest)
		return
	}
	sel := checkedSet(r)
	if out, err := s.setUserShares(ctx, f.Name, sel); err != nil {
		f.Output = out
		f.Rows, _ = s.userShareRows(ctx, f.Name, sel)
		s.renderPartial(w, "user_shares", f)
		return
	}
	s.setFlash(w, "ok", "Pastas de “"+f.Name+"” atualizadas.")
	s.redirect(w, r, "/settings/users")
}
