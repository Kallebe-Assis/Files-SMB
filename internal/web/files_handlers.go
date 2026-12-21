package web

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/Kallebe-Assis/QuasarFiles/internal/auth"
	"github.com/Kallebe-Assis/QuasarFiles/internal/files"
	"github.com/Kallebe-Assis/QuasarFiles/internal/samba"
	"github.com/Kallebe-Assis/QuasarFiles/internal/system"
)

// Navegador de arquivos (somente leitura + download) e resumo de cada compartilhamento.

// milhar formata 12345 como "12.345".
func milhar(n any) string {
	var v int64
	switch x := n.(type) {
	case int:
		v = int64(x)
	case int64:
		v = x
	}
	s := strconv.FormatInt(v, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// shareRoot encontra o compartilhamento pelo nome e devolve a pasta real dele no disco.
// Só vale para compartilhamentos dentro das pastas permitidas e com a pasta acessível.
func (s *Server) shareRoot(ctx context.Context, name string) (samba.Share, string, string) {
	doc, err := s.loadConf(ctx)
	if err != nil {
		return samba.Share{}, "", "Não foi possível ler o smb.conf: " + err.Error()
	}
	sec := doc.Section(name)
	if name == "" || sec == nil || samba.IsReserved(sec.Name()) {
		return samba.Share{}, "", "Compartilhamento não encontrado."
	}
	sh := samba.FromSection(sec)
	if !samba.UnderRoots(path.Clean(sh.Path), s.cfg.AllowedRoots) {
		return sh, "", "Este compartilhamento está fora das pastas permitidas (" + strings.Join(s.cfg.AllowedRoots, " ") + "); o painel não abre o conteúdo dele."
	}
	switch s.sys.PathState(sh.Path).State {
	case system.PathMissing:
		return sh, "", "A pasta " + sh.Path + " não existe."
	case system.PathNotDir:
		return sh, "", sh.Path + " não é uma pasta."
	case system.PathDenied:
		return sh, "", deniedMsg(sh.Path)
	}
	return sh, s.sys.FSRoot(sh.Path), ""
}

func deniedMsg(p string) string {
	return "O painel não tem permissão para entrar em " + p + " (ou numa pasta acima dela). " +
		"Os usuários do Samba provavelmente também não. No servidor: chgrp sambashare " + path.Dir(p) + " && chmod 2770 " + path.Dir(p)
}

type crumb struct {
	Name, Rel string
}

type filesData struct {
	Share   samba.Share
	Listing files.Listing
	Crumbs  []crumb
	Parent  string
	HasUp   bool
	Err     string
}

func (s *Server) filesPage(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	q := r.URL.Query()
	sh, root, msg := s.shareRoot(ctx, q.Get("share"))
	d := filesData{Share: sh, Err: msg}
	title := "Arquivos"
	if sh.Name != "" {
		title = "Arquivos · " + sh.Name
	}
	if root != "" {
		l, err := files.List(root, q.Get("path"))
		switch {
		case errors.Is(err, files.ErrInvalidPath):
			d.Err = "Caminho inválido."
		case errors.Is(err, fs.ErrNotExist):
			d.Err = "Essa pasta não existe mais."
		case errors.Is(err, fs.ErrPermission):
			d.Err = "O painel não tem permissão para ler esta pasta."
		case err != nil:
			d.Err = "Não foi possível ler a pasta: " + err.Error()
		default:
			d.Listing = l
		}
		rel, _ := files.CleanRel(q.Get("path"))
		if rel != "." {
			acc := ""
			for _, part := range strings.Split(rel, "/") {
				acc = path.Join(acc, part)
				d.Crumbs = append(d.Crumbs, crumb{Name: part, Rel: acc})
			}
			d.HasUp = true
			if parent := path.Dir(rel); parent != "." {
				d.Parent = parent
			}
		}
	}
	s.render(w, r, "files", s.page(sess, title, "shares", d))
}

func (s *Server) fileDownload(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	q := r.URL.Query()
	sh, root, msg := s.shareRoot(ctx, q.Get("share"))
	if root == "" {
		http.Error(w, msg, http.StatusNotFound)
		return
	}
	f, st, err := files.Open(root, q.Get("path"))
	if err != nil {
		code := http.StatusNotFound
		if errors.Is(err, fs.ErrPermission) {
			code = http.StatusForbidden
		}
		http.Error(w, "Não foi possível abrir o arquivo.", code)
		return
	}
	defer f.Close()
	log.Printf("download: %s baixou %s/%s (%d bytes) de %s", sess.User, sh.Name, q.Get("path"), st.Size(), clientIP(r))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": st.Name()}))
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, st.Name(), st.ModTime(), f)
}

// Resumo do compartilhamento (tamanho e quantidade), carregado depois da página pelo htmx.

const statsTTL = 30 * time.Second

type statsView struct {
	Totals files.Totals
	Err    string
	Fresh  bool
}

func (s *Server) shareStats(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	_, root, msg := s.shareRoot(ctx, r.URL.Query().Get("name"))
	if root == "" {
		s.renderPartial(w, "share_stats", statsView{Err: msg})
		return
	}
	s.statsMu.Lock()
	t, ok := s.stats[root]
	s.statsMu.Unlock()
	if !ok || time.Since(t.At) > statsTTL {
		cctx, ccancel := context.WithTimeout(ctx, 8*time.Second)
		defer ccancel()
		nt, err := files.Count(cctx, root)
		if err != nil {
			s.renderPartial(w, "share_stats", statsView{Err: "não foi possível contar: " + err.Error()})
			return
		}
		t = nt
		s.statsMu.Lock()
		s.stats[root] = t
		s.statsMu.Unlock()
	}
	s.renderPartial(w, "share_stats", statsView{Totals: t})
}
