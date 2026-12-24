package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"syscall"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/aviso"
	"github.com/Kallebe-Assis/Files-SMB/internal/files"
	"github.com/Kallebe-Assis/Files-SMB/internal/samba"
)

// Enviar, mover e excluir. As permissões são conferidas aqui a cada pedido; esconder o botão é só conforto.

func writeErr(err error) string {
	switch {
	case errors.Is(err, files.ErrInvalidPath):
		return "Caminho inválido."
	case errors.Is(err, fs.ErrPermission):
		return "O painel não tem permissão no Linux para alterar esta pasta. Ela precisa ser gravável pelo grupo sambashare."
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return "O disco do servidor está cheio."
	case errors.Is(err, syscall.EROFS):
		return "O disco está montado como somente leitura."
	case errors.Is(err, syscall.ENAMETOOLONG):
		return "O nome é grande demais."
	case errors.Is(err, syscall.EBUSY):
		return "A pasta é um ponto de montagem ou está em uso pelo sistema."
	case errors.Is(err, fs.ErrNotExist):
		return "O item ou a pasta não existe mais. Atualize a tela."
	case errors.Is(err, context.Canceled):
		return "A operação foi cancelada."
	}
	if t := aviso.Texto(err); t != "" {
		return ponto(maiuscula(t))
	}
	return falha("A operação não foi concluída", err)
}

// dropIndex descarta os índices depois de uma alteração feita pelo painel.
func (s *Server) dropIndex() {
	s.idxMu.Lock()
	s.idx = map[string]*idxCache{}
	s.idxMu.Unlock()
}

// keepAlive renova os prazos da conexão e a sessão enquanto uma operação longa anda.
func (s *Server) keepAlive(w http.ResponseWriter, sess *auth.Session) *deadline {
	return &deadline{rc: http.NewResponseController(w), reading: true, touch: func() { s.sessions.Get(sess.ID) }}
}

type liveBody struct {
	io.Reader
	d *deadline
}

func (l liveBody) Read(p []byte) (int, error) { l.d.extend(); return l.Reader.Read(p) }

// ---------- Enviar ----------

type uploadReply struct {
	Name    string `json:"name,omitempty"` // nome gravado, se mudou
	Skipped bool   `json:"skipped,omitempty"`
	Error   string `json:"error,omitempty"`
}

// fileUpload recebe um arquivo por pedido, com o conteúdo no corpo. "name" pode trazer subpastas
// ("fotos/2026/a.jpg"), criadas se faltarem. Com check=1 só responde se o envio seria aceito.
func (s *Server) fileUpload(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	live := s.keepAlive(w, sess)
	live.extend()
	reply := func(code int, v uploadReply) {
		// Sem consumir o corpo, o navegador mostraria "conexão perdida" em vez da resposta.
		_, _ = io.Copy(io.Discard, liveBody{r.Body, live})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	ctx, cancel := ctxFor(r)
	defer cancel()
	q := r.URL.Query()
	sh, root, msg := s.shareRoot(ctx, sess, q.Get("share"))
	if root == "" {
		reply(http.StatusNotFound, uploadReply{Error: msg})
		return
	}
	rt := s.rightsOf(sess, sh)
	conflict := q.Get("conflict")
	switch {
	case !rt.Upload:
		reply(http.StatusForbidden, uploadReply{Error: "Você não tem permissão para enviar arquivos nesta pasta."})
		return
	case conflict == files.Replace && !rt.Delete:
		reply(http.StatusForbidden, uploadReply{Error: "Substituir arquivos exige também a permissão de excluir."})
		return
	case conflict != files.Replace && conflict != files.Skip:
		conflict = files.KeepBoth
	}
	if l := loteDe(r, sess); l != "" && q.Get("check") == "1" {
		s.ativ.comeca(l)() // a conferência também mantém a lista viva
	}
	dir, name := q.Get("path"), q.Get("name")
	skip, err := files.CheckPut(root, dir, name, conflict)
	if err != nil {
		reply(http.StatusConflict, uploadReply{Error: writeErr(err)})
		return
	}
	if skip {
		reply(http.StatusOK, uploadReply{Skipped: true})
		return
	}
	size, _ := strconv.ParseUint(q.Get("size"), 10, 64)
	if r.ContentLength > 0 {
		size = max(size, uint64(r.ContentLength))
	}
	if _, free, err := s.sys.DiskUsage(sh.Path); err == nil && size > free {
		reply(http.StatusInsufficientStorage, uploadReply{Error: "Não cabe no disco do servidor (livre: " + human(free) + ")."})
		return
	}
	if q.Get("check") == "1" {
		reply(http.StatusOK, uploadReply{})
		return
	}
	lote := loteDe(r, sess)
	if q.Get("fim") == "1" { // último da lista: não há mais o que esperar depois dele
		s.ativ.fimDoLote(lote)
		lote = ""
	}
	defer s.ativ.comeca(lote)()
	res, err := files.Put(root, dir, name, conflict, modesOf(sh), liveBody{r.Body, live})
	if err != nil {
		log.Printf("envio: %s/%s de %s falhou: %v", sh.Name, path.Join(dir, name), sess.User, err)
		reply(http.StatusConflict, uploadReply{Error: writeErr(err)})
		return
	}
	s.dropIndex()
	if res.Skipped {
		reply(http.StatusOK, uploadReply{Skipped: true})
		return
	}
	verb := "enviou"
	if res.Replaced {
		verb = "substituiu"
	}
	log.Printf("envio: %s %s %s/%s (%d bytes) de %s", sess.User, verb, sh.Name, res.Rel, res.Bytes, clientIP(r))
	out := uploadReply{}
	if b := path.Base(res.Rel); b != path.Base(name) {
		out.Name = b
	}
	reply(http.StatusOK, out)
}

// maxCheck é quantos nomes cabem numa conferência; o navegador manda listas maiores em partes.
const maxCheck = 1000

// uploadConflicts recebe {"names": [...]} e responde as posições dos que já existem na pasta de destino.
// É só para a tela perguntar o que fazer: o envio confere de novo na hora de gravar.
func (s *Server) uploadConflicts(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	reply := func(code int, existing []int, msg string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(struct {
			Existing []int  `json:"existing"`
			Error    string `json:"error,omitempty"`
		}{existing, msg})
	}
	ctx, cancel := ctxFor(r)
	defer cancel()
	q := r.URL.Query()
	sh, root, msg := s.shareRoot(ctx, sess, q.Get("share"))
	if root == "" {
		reply(http.StatusNotFound, nil, msg)
		return
	}
	if !s.rightsOf(sess, sh).Upload {
		reply(http.StatusForbidden, nil, "Você não tem permissão para enviar arquivos nesta pasta.")
		return
	}
	var in struct{ Names []string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&in); err != nil || len(in.Names) > maxCheck {
		reply(http.StatusBadRequest, nil, "Lista de arquivos inválida.")
		return
	}
	existing, err := files.Existing(root, q.Get("path"), in.Names)
	if err != nil {
		reply(http.StatusConflict, nil, writeErr(err))
		return
	}
	reply(http.StatusOK, existing, "")
}

// ---------- Mover e excluir ----------

// target encontra o item pedido e confere se ele pode ser movido ou excluído por esta sessão.
type target struct {
	Share samba.Share
	Root  string
	Rel   string
	Name  string
	IsDir bool
	Can   rights
}

func (s *Server) findTarget(ctx context.Context, sess *auth.Session, share, rel string) (target, string) {
	sh, root, msg := s.shareRoot(ctx, sess, share)
	if root == "" {
		return target{}, msg
	}
	rel, err := files.CleanRel(rel)
	if err != nil || rel == "." {
		return target{}, "Caminho inválido."
	}
	isDir, err := files.Stat(root, rel)
	if err != nil {
		return target{}, writeErr(err)
	}
	if doc, err := s.loadConf(ctx); err != nil {
		return target{}, falha("Não foi possível ler a configuração do Samba", err)
	} else if x := holdsShare(samba.List(doc), sh, rel); x != "" {
		return target{}, "Essa pasta faz parte do compartilhamento “" + x + "” e não pode ser movida nem excluída por aqui."
	}
	return target{Share: sh, Root: root, Rel: rel, Name: path.Base(rel), IsDir: isDir, Can: s.rightsOf(sess, sh)}, ""
}

// done recarrega a tela em que a pessoa está, com o aviso.
func (s *Server) done(w http.ResponseWriter, kind, msg string) {
	s.setFlash(w, kind, msg)
	w.Header().Set("HX-Refresh", "true")
}

type moveData struct {
	T          target
	Err        string
	To, Dir    string // compartilhamento e pasta abertos; To "" = lista de compartilhamentos
	Shares     []string
	Crumbs     []crumb
	Folders    []files.Dir
	Same       bool // já está nesta pasta
	Fatal      bool
	OtherShare bool
}

// URL abre outra pasta dentro da janela de mover.
func (d moveData) URL(to, dir string) string {
	return "/files/move?" + url.Values{"share": {d.T.Share.Name}, "path": {d.T.Rel}, "to": {to}, "dir": {dir}}.Encode()
}

const msgNoMove = "Você não tem permissão para mover itens desta pasta."

// destRoot confere se a sessão pode mover t para o compartilhamento to.
func (s *Server) destRoot(ctx context.Context, sess *auth.Session, t target, to string) (samba.Share, string, string) {
	sh, root, msg := s.shareRoot(ctx, sess, to)
	if root == "" {
		return sh, "", msg
	}
	if !strings.EqualFold(sh.Name, t.Share.Name) && (!t.Can.Delete || !s.rightsOf(sess, sh).Upload) {
		return sh, "", "Mover para outro compartilhamento exige permissão de excluir na origem e de enviar no destino."
	}
	return sh, root, ""
}

func (s *Server) moveView(ctx context.Context, sess *auth.Session, t target, to, dir string) moveData {
	d := moveData{T: t, To: to}
	if t.Can.Delete {
		if shares, err := s.visibleShares(ctx, sess); err == nil {
			for _, sh := range shares {
				if sh.Name == t.Share.Name || s.rightsOf(sess, sh).Upload {
					d.Shares = append(d.Shares, sh.Name)
				}
			}
		}
	}
	d.OtherShare = len(d.Shares) > 1
	if to == "" {
		if !d.OtherShare {
			d.To = t.Share.Name
		} else {
			return d
		}
	}
	sh, root, msg := s.destRoot(ctx, sess, t, d.To)
	if root == "" {
		d.Err, d.To = msg, ""
		return d
	}
	d.To = sh.Name
	rel, err := files.CleanRel(dir)
	if err != nil {
		rel = "."
	}
	if rel != "." {
		d.Dir = rel
		acc := ""
		for _, p := range strings.Split(rel, "/") {
			acc = path.Join(acc, p)
			d.Crumbs = append(d.Crumbs, crumb{Name: p, Rel: acc})
		}
	}
	dirs, err := files.Dirs(root, d.Dir)
	if err != nil {
		d.Err = writeErr(err)
	}
	for _, x := range dirs {
		if sh.Name == t.Share.Name && path.Clean(x.Rel) == t.Rel {
			continue // a própria pasta que está sendo movida
		}
		d.Folders = append(d.Folders, x)
	}
	d.Same = sh.Name == t.Share.Name && path.Dir(t.Rel) == rel
	return d
}

func (s *Server) moveForm(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	q := r.URL.Query()
	t, msg := s.findTarget(ctx, sess, q.Get("share"), q.Get("path"))
	if msg == "" && !t.Can.Move {
		msg = msgNoMove
	}
	if msg != "" {
		s.renderPartial(w, "file_move", moveData{T: t, Err: msg, Fatal: true})
		return
	}
	to, dir := q.Get("to"), q.Get("dir")
	if !q.Has("to") { // primeira abertura: a pasta onde o item está
		to, dir = t.Share.Name, path.Dir(t.Rel)
	}
	if dir == "." {
		dir = ""
	}
	s.renderPartial(w, "file_move", s.moveView(ctx, sess, t, to, dir))
}

func (s *Server) moveSave(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	t, msg := s.findTarget(ctx, sess, r.PostFormValue("share"), r.PostFormValue("path"))
	if msg == "" && !t.Can.Move {
		msg = msgNoMove
	}
	if msg != "" {
		s.renderPartial(w, "file_move", moveData{T: t, Err: msg, Fatal: true})
		return
	}
	to, dir := r.PostFormValue("to"), r.PostFormValue("dir")
	dst, root, msg := s.destRoot(ctx, sess, t, to)
	if root == "" {
		d := s.moveView(ctx, sess, t, t.Share.Name, "")
		d.Err = msg
		s.renderPartial(w, "file_move", d)
		return
	}
	live := s.keepAlive(w, sess)
	live.extend()
	defer s.ativ.comeca("")()
	rel, err := files.Move(r.Context(), t.Root, t.Rel, root, dir, modesOf(dst), live.extend)
	s.dropIndex()
	if err != nil && !errors.Is(err, files.ErrLeftover) {
		log.Printf("mover: %s/%s por %s falhou: %v", t.Share.Name, t.Rel, sess.User, err)
		ctx, cancel := context.WithTimeout(context.Background(), ctxLimit)
		defer cancel()
		d := s.moveView(ctx, sess, t, to, dir)
		d.Err = writeErr(err)
		s.renderPartial(w, "file_move", d)
		return
	}
	log.Printf("mover: %s moveu %s/%s para %s/%s de %s (%v)", sess.User, t.Share.Name, t.Rel, dst.Name, rel, clientIP(r), errOK(err))
	where := dst.Name
	if p := path.Dir(rel); p != "." {
		where += "/" + p
	}
	if err != nil {
		s.done(w, "error", "“"+t.Name+"” foi copiado para "+where+", mas parte do original não pôde ser apagada e continua no lugar antigo.")
		return
	}
	s.done(w, "ok", "“"+t.Name+"” movido para "+where+".")
}

func errOK(err error) string {
	if err == nil {
		return "ok"
	}
	return err.Error()
}

type deleteData struct {
	T     target
	Err   string
	Fatal bool
	Info  string
}

func (s *Server) deleteForm(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	q := r.URL.Query()
	t, msg := s.findTarget(ctx, sess, q.Get("share"), q.Get("path"))
	if msg == "" && !t.Can.Delete {
		msg = "Você não tem permissão para excluir itens desta pasta."
	}
	d := deleteData{T: t, Err: msg, Fatal: msg != ""}
	if msg == "" && t.IsDir {
		if idx, err := s.shareIndex(t.Root); err == nil {
			var n, b int64
			for _, it := range idx.Items {
				if !it.Dir && strings.HasPrefix(it.Rel, t.Rel+"/") {
					n++
					b += it.Size
				}
			}
			d.Info = fmt.Sprintf("%s arquivo(s), %s", milhar(n), human(uint64(b)))
			if idx.Totals.Partial {
				d.Info = "pelo menos " + d.Info
			}
		}
	}
	s.renderPartial(w, "file_delete", d)
}

func (s *Server) deleteSave(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	t, msg := s.findTarget(ctx, sess, r.PostFormValue("share"), r.PostFormValue("path"))
	if msg == "" && !t.Can.Delete {
		msg = "Você não tem permissão para excluir itens desta pasta."
	}
	if msg != "" {
		s.renderPartial(w, "file_delete", deleteData{T: t, Err: msg, Fatal: true})
		return
	}
	live := s.keepAlive(w, sess)
	live.extend()
	defer s.ativ.comeca("")()
	n, err := files.Remove(r.Context(), t.Root, t.Rel, live.extend)
	s.dropIndex()
	log.Printf("excluir: %s excluiu %s/%s (%d itens) de %s (%v)", sess.User, t.Share.Name, t.Rel, n, clientIP(r), errOK(err))
	switch {
	case err != nil && n > 0:
		s.done(w, "error", "A exclusão de “"+t.Name+"” parou no meio: "+milhar(n)+" item(ns) já foram apagados. "+writeErr(err))
	case err != nil:
		s.renderPartial(w, "file_delete", deleteData{T: t, Err: writeErr(err)})
	default:
		s.done(w, "ok", "“"+t.Name+"” excluído.")
	}
}

// ---------- Permissões de cada usuário (Configurações → Usuários) ----------

type permsForm struct {
	Name string
	Perm auth.Perm
	Err  string
}

func (s *Server) userPermsForm(w http.ResponseWriter, r *http.Request, _ *auth.Session) {
	name := r.URL.Query().Get("name")
	if !samba.ReUser.MatchString(name) {
		http.Error(w, "Usuário inválido.", http.StatusBadRequest)
		return
	}
	s.renderPartial(w, "user_perms", permsForm{Name: name, Perm: s.perms.Get(name)})
}

func (s *Server) userPermsSave(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	f := permsForm{Name: r.PostFormValue("name"), Perm: auth.Perm{Upload: r.PostFormValue("upload") == "on", Delete: r.PostFormValue("delete") == "on"}}
	if !samba.ReUser.MatchString(f.Name) {
		http.Error(w, "Usuário inválido.", http.StatusBadRequest)
		return
	}
	if err := s.perms.Set(f.Name, f.Perm); err != nil {
		f.Err = falha("Não foi possível gravar", err)
		s.renderPartial(w, "user_perms", f)
		return
	}
	log.Printf("permissões: %s definiu %s enviar=%v excluir=%v", sess.User, f.Name, f.Perm.Upload, f.Perm.Delete)
	s.setFlash(w, "ok", "Permissões de “"+f.Name+"” atualizadas.")
	s.redirect(w, r, "/settings/users")
}
