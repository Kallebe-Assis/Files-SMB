package web

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/files"
	"github.com/Kallebe-Assis/Files-SMB/internal/samba"
)

// Árvore de pastas da aba Arquivos: Raiz → compartilhamentos que a sessão vê → pastas.
// O caminho até a pasta atual já vem aberto; o resto é buscado ao abrir cada pasta (/files/tree).

type treeNode struct {
	Name, Share, Rel, Err string
	Has, Open, Current    bool
	Kids                  []treeNode
}

func (n treeNode) query() string {
	v := url.Values{"share": {n.Share}}
	if n.Rel != "" {
		v.Set("path", n.Rel)
	}
	return v.Encode()
}
func (n treeNode) Link() string { return "/files/browse?" + n.query() }
func (n treeNode) Load() string { return "/files/tree?" + n.query() }

// tree monta a árvore; curShare/curRel é a pasta aberta ("" = nenhuma).
func (s *Server) tree(shares []samba.Share, curShare, curRel string) []treeNode {
	var out []treeNode
	for _, sh := range shares {
		n := treeNode{Name: sh.Name, Share: sh.Name}
		root, msg := s.rootOf(sh)
		if root == "" {
			n.Err = msg
			out = append(out, n)
			continue
		}
		kids, err := treeLevel(root, sh.Name, "", curShare, curRel)
		if err != nil {
			n.Err = "Não foi possível ler a pasta."
		}
		n.Has, n.Current = len(kids) > 0, sh.Name == curShare && curRel == ""
		if sh.Name == curShare {
			n.Kids, n.Open = kids, n.Has
		}
		out = append(out, n)
	}
	return out
}

func treeLevel(root, share, rel, curShare, curRel string) ([]treeNode, error) {
	dirs, err := files.Dirs(root, rel)
	if err != nil {
		return nil, err
	}
	var out []treeNode
	for _, d := range dirs {
		n := treeNode{Name: d.Name, Share: share, Rel: d.Rel, Has: d.HasSub, Current: share == curShare && d.Rel == curRel}
		if n.Has && share == curShare && (n.Current || strings.HasPrefix(curRel, d.Rel+"/")) {
			n.Kids, _ = treeLevel(root, share, d.Rel, curShare, curRel)
			n.Open = len(n.Kids) > 0
		}
		out = append(out, n)
	}
	return out, nil
}

// filesTree devolve as subpastas de uma pasta (ao abrir um nó).
func (s *Server) filesTree(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	sh, root, msg := s.shareRoot(ctx, sess, r.URL.Query().Get("share"))
	if root == "" {
		http.Error(w, msg, http.StatusNotFound)
		return
	}
	kids, err := treeLevel(root, sh.Name, r.URL.Query().Get("path"), "", "")
	if err != nil {
		http.Error(w, "Não foi possível ler a pasta.", http.StatusNotFound)
		return
	}
	s.renderPartial(w, "tree_nodes", kids)
}
