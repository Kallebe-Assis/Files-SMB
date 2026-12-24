package web

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/files"
	"github.com/Kallebe-Assis/Files-SMB/internal/samba"
	"github.com/Kallebe-Assis/Files-SMB/internal/system"
)

// Arquivos: navegação (somente leitura), download, pesquisa e resumos.
// Administradores veem todos os compartilhamentos; usuários do Samba, só os que acessam pela rede.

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

// ---------- Acesso ----------

// canSee diz se a sessão pode ver o compartilhamento.
func (s *Server) canSee(sess *auth.Session, sh samba.Share) bool {
	return s.isAdmin(sess) || s.sambaAllows(sess.User, sh)
}

// visibleShares lista os compartilhamentos que a sessão pode ver, dentro das pastas permitidas.
func (s *Server) visibleShares(ctx context.Context, sess *auth.Session) ([]samba.Share, error) {
	doc, err := s.loadConf(ctx)
	if err != nil {
		return nil, err
	}
	var out []samba.Share
	for _, sh := range samba.List(doc) {
		if sh.Path != "" && samba.UnderRoots(path.Clean(sh.Path), s.cfg.AllowedRoots) && s.canSee(sess, sh) {
			out = append(out, sh)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// rootOf confere o estado da pasta e devolve o caminho real no disco ("" + mensagem se não der).
func (s *Server) rootOf(sh samba.Share) (string, string) {
	switch s.sys.PathState(sh.Path).State {
	case system.PathMissing:
		return "", "A pasta " + sh.Path + " não existe."
	case system.PathNotDir:
		return "", sh.Path + " não é uma pasta."
	case system.PathDenied:
		return "", deniedMsg(sh.Path)
	}
	return s.sys.FSRoot(sh.Path), ""
}

// shareRoot encontra o compartilhamento pelo nome (entre os que a sessão vê) e devolve a pasta real.
func (s *Server) shareRoot(ctx context.Context, sess *auth.Session, name string) (samba.Share, string, string) {
	shares, err := s.visibleShares(ctx, sess)
	if err != nil {
		return samba.Share{}, "", falha("Não foi possível ler a configuração do Samba", err)
	}
	for _, sh := range shares {
		if sh.Name == name {
			root, msg := s.rootOf(sh)
			return sh, root, msg
		}
	}
	return samba.Share{}, "", "Compartilhamento não encontrado."
}

func deniedMsg(p string) string {
	return "O painel não tem permissão para entrar em " + p + " (ou numa pasta acima dela). " +
		"Os usuários do Samba provavelmente também não. No servidor: chgrp sambashare " + path.Dir(p) + " && chmod 2770 " + path.Dir(p)
}

// ---------- Índice (cache) ----------

const idxTTL = 60 * time.Second

type idxCache struct {
	mu  sync.Mutex
	idx *files.Index
	at  time.Time
}

// shareIndex devolve o índice da pasta, montando de novo se passou de idxTTL.
// Uma montagem por pasta de cada vez; quem chega junto espera e reaproveita.
func (s *Server) shareIndex(root string) (*files.Index, error) {
	s.idxMu.Lock()
	c := s.idx[root]
	if c == nil {
		c = &idxCache{}
		s.idx[root] = c
	}
	s.idxMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.idx != nil && time.Since(c.at) < idxTTL {
		return c.idx, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	idx, err := files.Build(ctx, root)
	if err != nil {
		return nil, err
	}
	c.idx, c.at = idx, time.Now()
	return idx, nil
}

// flushIndex descarta o cache (botão Atualizar). No máximo uma vez a cada 3 s.
func (s *Server) flushIndex() {
	s.idxMu.Lock()
	defer s.idxMu.Unlock()
	if time.Since(s.flushedAt) < 3*time.Second {
		return
	}
	s.flushedAt = time.Now()
	s.idx = map[string]*idxCache{}
}

// ---------- Navegar ----------

type crumb struct {
	Name, Rel string
}

type filesData struct {
	Share   samba.Share
	Rel     string
	Listing files.Listing
	Crumbs  []crumb
	Parent  string
	HasUp   bool
	Err     string
	Tree    []treeNode
	Cols    []sortCol
	Can     rights
}

// Up é o destino dos envios desta tela.
func (d filesData) Up() itemRef { return itemRef{folderRef{d.Share.Name, d.Rel}, true, d.Can} }

func (s *Server) filesPage(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	q := r.URL.Query()
	sh, root, msg := s.shareRoot(ctx, sess, q.Get("share"))
	d := filesData{Share: sh, Err: msg}
	title := "Arquivos"
	if sh.Name != "" {
		title = "Arquivos · " + sh.Name
	}
	if root != "" {
		d.Can = s.rightsOf(sess, sh)
		key, desc := sortBy(q, entryCols)
		d.Cols = sortHeads("/files/browse", q, entryCols, key, desc, "file-list", true)
		l, err := files.ListSorted(root, q.Get("path"), key, desc)
		switch {
		case errors.Is(err, files.ErrInvalidPath):
			d.Err = "Caminho inválido."
		case errors.Is(err, fs.ErrNotExist):
			d.Err = "Essa pasta não existe mais."
		case errors.Is(err, fs.ErrPermission):
			d.Err = "O painel não tem permissão para ler esta pasta."
		case err != nil:
			d.Err = falha("Não foi possível ler a pasta", err)
		default:
			d.Listing = l
		}
		rel, _ := files.CleanRel(q.Get("path"))
		if rel != "." {
			d.Rel = rel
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
	if shares, err := s.visibleShares(ctx, sess); err == nil {
		d.Tree = s.tree(shares, sh.Name, d.Rel)
	}
	s.render(w, r, "files", s.page(sess, title, "files", d))
}

// ---------- Resumo de um compartilhamento (aba Compartilhamentos) ----------

type statsView struct {
	Totals files.Totals
	Err    string
}

func (s *Server) shareStats(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	_, root, msg := s.shareRoot(ctx, sess, r.URL.Query().Get("name"))
	if root == "" {
		s.renderPartial(w, "share_stats", statsView{Err: msg})
		return
	}
	idx, err := s.shareIndex(root)
	if err != nil {
		s.renderPartial(w, "share_stats", statsView{Err: falha("Não foi possível contar", err)})
		return
	}
	s.renderPartial(w, "share_stats", statsView{Totals: idx.Totals})
}

// ---------- Aba Arquivos: visão ampla e pesquisa ----------

type hit struct {
	Share string
	files.Item
	Can rights
}

// FolderLink é o caminho da pasta do item para abrir no navegador.
func (h hit) FolderLink() string {
	return "/files/browse?" + url.Values{"share": {h.Share}, "path": {h.Folder()}}.Encode()
}

// Link abre a pasta (se for pasta) ou baixa o arquivo.
func (h hit) Link() string {
	if h.Dir {
		return "/files/browse?" + url.Values{"share": {h.Share}, "path": {h.Rel}}.Encode()
	}
	return "/files/download?" + url.Values{"share": {h.Share}, "path": {h.Rel}}.Encode()
}

type option struct{ Value, Label string }

var (
	sizeOptions = []option{{"", "Qualquer tamanho"}, {"p", "Até 1 MB"}, {"m", "1 MB a 100 MB"}, {"g", "100 MB a 1 GB"}, {"gg", "Mais de 1 GB"}}
	whenOptions = []option{{"", "Qualquer data"}, {"hoje", "Hoje"}, {"7d", "Últimos 7 dias"}, {"30d", "Últimos 30 dias"}, {"12m", "Últimos 12 meses"}, {"antigo", "Há mais de 1 ano"}, {"periodo", "Período (de/até)"}}
	whatOptions = []option{{"", "Arquivos e pastas"}, {"arquivos", "Só arquivos"}, {"pastas", "Só pastas"}}
)

const maxHits = 500

type explorerData struct {
	Shares                                   []samba.Share
	Kinds                                    []option
	SizeOpts, WhenOpts, WhatOpts             []option
	Q, Share, Folder, What, Kind, Size, When string
	Sort, Dir                                string // ordem em uso, mantida ao pesquisar de novo
	Cols                                     []sortCol
	De, Ate                                  string
	Active                                   bool
	Filters                                  int // quantos filtros estão ligados (número no botão)
	Hits                                     []hit
	Total                                    int
	Bytes                                    int64
	Partial                                  bool
	Errs                                     []string
	Err                                      string
	Tree                                     []treeNode
}

func pick(v string, opts []option) string {
	for _, o := range opts {
		if o.Value == v {
			return v
		}
	}
	return ""
}

// parseDay lê "2026-12-21" no fuso do navegador (tz = minutos a leste de UTC).
func parseDay(v string, loc *time.Location) time.Time {
	t, err := time.ParseInLocation("2006-01-02", v, loc)
	if err != nil {
		return time.Time{}
	}
	return t
}

func (s *Server) explorerPage(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	v := r.URL.Query()
	d := explorerData{SizeOpts: sizeOptions, WhenOpts: whenOptions, WhatOpts: whatOptions}
	for _, k := range files.Kinds {
		d.Kinds = append(d.Kinds, option{k.ID, k.Label})
	}
	shares, err := s.visibleShares(ctx, sess)
	if err != nil {
		d.Err = falha("Não foi possível ler a configuração do Samba", err)
	}
	d.Shares = shares

	q := strings.TrimSpace(v.Get("q"))
	if len([]rune(q)) > 200 {
		q = string([]rune(q)[:200])
	}
	d.Q, d.What, d.Size, d.When = q, pick(v.Get("tipo"), whatOptions), pick(v.Get("tam"), sizeOptions), pick(v.Get("quando"), whenOptions)
	key, desc := sortBy(v, hitCols)
	d.Sort, d.Dir = key, map[bool]string{true: "desc", false: "asc"}[desc]
	d.Cols = sortHeads("/files", v, hitCols, key, desc, "file-list", true)
	for _, k := range files.Kinds {
		if v.Get("cat") == k.ID {
			d.Kind = k.ID
		}
	}
	for _, sh := range shares {
		if sh.Name == v.Get("share") {
			d.Share = sh.Name
		}
	}
	if d.Share != "" {
		if rel, err := files.CleanRel(v.Get("pasta")); err == nil && rel != "." {
			d.Folder = rel
		}
	}

	// Datas no fuso de quem está usando (o app.js preenche tz; sem ele, o fuso do servidor).
	loc := time.Local
	if tz, err := strconv.Atoi(v.Get("tz")); err == nil && tz >= -840 && tz <= 840 {
		loc = time.FixedZone("navegador", tz*60)
	}
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	fq := files.Query{Text: q, Folder: d.Folder, What: d.What, Kind: d.Kind}
	switch d.Size {
	case "p":
		fq.MaxSize = 1 << 20
	case "m":
		fq.MinSize, fq.MaxSize = 1<<20, 100<<20
	case "g":
		fq.MinSize, fq.MaxSize = 100<<20, 1<<30
	case "gg":
		fq.MinSize = 1 << 30
	}
	switch d.When {
	case "hoje":
		fq.From = today
	case "7d":
		fq.From = today.AddDate(0, 0, -6)
	case "30d":
		fq.From = today.AddDate(0, 0, -29)
	case "12m":
		fq.From = today.AddDate(-1, 0, 0)
	case "antigo":
		fq.To = today.AddDate(-1, 0, 0)
	case "periodo":
		d.De, d.Ate = v.Get("de"), v.Get("ate")
		fq.From = parseDay(d.De, loc)
		if t := parseDay(d.Ate, loc); !t.IsZero() {
			fq.To = t.AddDate(0, 0, 1) // "até" inclui o dia inteiro
		}
	}
	d.Active = fq.Active() || d.Share != ""
	for _, f := range []string{d.Share, d.Folder, d.What, d.Kind, d.Size, d.When} {
		if f != "" {
			d.Filters++
		}
	}

	if d.Active {
		for _, sh := range shares {
			if d.Share != "" && sh.Name != d.Share {
				continue
			}
			root, msg := s.rootOf(sh)
			if root == "" {
				d.Errs = append(d.Errs, sh.Name+": "+msg)
				continue
			}
			idx, err := s.shareIndex(root)
			if err != nil {
				d.Errs = append(d.Errs, falha("Não foi possível pesquisar em "+sh.Name, err))
				continue
			}
			d.Partial = d.Partial || idx.Totals.Partial
			for _, it := range idx.Items {
				if fq.Match(it) {
					d.Hits = append(d.Hits, hit{Share: sh.Name, Item: it})
					d.Total++
					d.Bytes += it.Size
				}
			}
		}
		sortHits(d.Hits, key, desc)
		if len(d.Hits) > maxHits {
			d.Hits = d.Hits[:maxHits]
		}
		can := map[string]rights{}
		for _, sh := range shares {
			can[sh.Name] = s.rightsOf(sess, sh)
		}
		for i := range d.Hits {
			d.Hits[i].Can = can[d.Hits[i].Share]
		}
	}
	d.Tree = s.tree(shares, "", "")
	s.render(w, r, "explorer", s.page(sess, "Arquivos", "files", d))
}

// ---------- Visão ampla (carregada depois da página) ----------

type shareSummary struct {
	Name, Path string
	Totals     files.Totals
	Last       time.Time
	Err        string
}

type summaryData struct {
	Shares  []shareSummary
	Recent  []hit
	Biggest []hit
	Cols    []sortCol
	Files   int64
	Bytes   int64
}

func (s *Server) explorerSummary(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	shares, err := s.visibleShares(ctx, sess)
	if err != nil {
		http.Error(w, "Não foi possível ler o smb.conf.", http.StatusInternalServerError)
		return
	}
	var d summaryData
	var all []hit
	for _, sh := range shares {
		row := shareSummary{Name: sh.Name, Path: sh.Path}
		root, msg := s.rootOf(sh)
		if root == "" {
			row.Err = msg
			d.Shares = append(d.Shares, row)
			continue
		}
		idx, err := s.shareIndex(root)
		if err != nil {
			row.Err = falha("Não foi possível ler a pasta", err)
			d.Shares = append(d.Shares, row)
			continue
		}
		row.Totals = idx.Totals
		d.Files += idx.Totals.Files
		d.Bytes += idx.Totals.Bytes
		for _, it := range idx.Items {
			if it.Dir {
				continue
			}
			if it.Mod.After(row.Last) {
				row.Last = it.Mod
			}
			all = append(all, hit{Share: sh.Name, Item: it})
		}
		d.Shares = append(d.Shares, row)
	}
	key, desc := sortBy(r.URL.Query(), shareCols)
	d.Cols = sortHeads("/files/summary", nil, shareCols, key, desc, "share-list", false)
	sortShares(d.Shares, key, desc)
	top := func(by string, n int) []hit {
		c := make([]hit, len(all))
		copy(c, all)
		sort.SliceStable(c, func(i, j int) bool { return files.Less(c[i].Item, c[j].Item, by) })
		if len(c) > n {
			c = c[:n]
		}
		return c
	}
	d.Recent, d.Biggest = top("data", 10), top("tamanho", 10)
	s.renderPartial(w, "explorer_summary", d)
}
