package files

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/aviso"
)

// Gravação pelo painel: enviar, mover e excluir. Como na leitura, tudo passa por os.Root e não sai da
// pasta do compartilhamento. Quem chama confere antes as permissões da pessoa.

var (
	// ErrExists: já há um item com o mesmo nome no destino.
	ErrExists = aviso.Novo("já existe um item com esse nome na pasta de destino")
	// ErrInside: tentativa de mover uma pasta para dentro dela mesma.
	ErrInside = aviso.Novo("não dá para mover uma pasta para dentro dela mesma")
	// ErrSame: o item já está na pasta escolhida.
	ErrSame = aviso.Novo("o item já está nessa pasta")
	// ErrLeftover: a cópia para outro disco ficou completa, mas sobrou algo na origem.
	ErrLeftover = aviso.Novo("o item foi copiado para o destino, mas parte do original não pôde ser apagada")
)

// O que fazer quando o nome enviado já existe.
const (
	KeepBoth = "renomear" // grava como "nome (2).ext"
	Skip     = "pular"
	Replace  = "substituir"
)

// Modes são as permissões Linux do que o painel cria, para os usuários do Samba poderem alterar depois.
type Modes struct {
	File, Dir fs.FileMode
	GID       int // -1 = grupo da pasta onde o item é criado
}

const tmpPrefix = ".quasarfiles-envio-"

func tmpName() string {
	b := make([]byte, 8)
	rand.Read(b)
	return tmpPrefix + hex.EncodeToString(b)
}

// fix acerta grupo e modo de um item recém-criado. O grupo é "se der": nem toda pasta deixa trocar.
func (m Modes) fix(r *os.Root, f *os.File, dir string, mode fs.FileMode) error {
	gid := m.GID
	if gid < 0 {
		if st, err := r.Stat(dir); err == nil {
			gid = gidOf(st)
		}
	}
	if gid >= 0 {
		_ = f.Chown(-1, gid)
	}
	if st, err := f.Stat(); err == nil {
		mode |= st.Mode() & fs.ModeSetgid
	}
	return f.Chmod(mode)
}

func (m Modes) mkdir(r *os.Root, rel string) error {
	if err := r.Mkdir(rel, 0o700); err != nil {
		return err
	}
	f, err := r.Open(rel)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := m.fix(r, f, path.Dir(rel), m.Dir); err != nil && canChmodDir {
		return err
	}
	return nil
}

// mkdirs cria as pastas que faltam entre base (que já existe) e base/sub.
func (m Modes) mkdirs(r *os.Root, base, sub string) error {
	if sub == "." {
		return nil
	}
	cur := base
	for _, part := range strings.Split(sub, "/") {
		cur = path.Join(cur, part)
		err := m.mkdir(r, cur)
		if errors.Is(err, fs.ErrExist) {
			st, serr := r.Stat(cur)
			if serr != nil {
				return serr
			}
			if !st.IsDir() {
				return ErrExists // há um arquivo com o nome da pasta
			}
			continue
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// PutResult diz como o arquivo enviado foi gravado.
type PutResult struct {
	Rel      string // caminho final no compartilhamento
	Bytes    int64
	Skipped  bool // já existia e o pedido era pular
	Replaced bool
}

func putPaths(dir, rel string) (string, string, error) {
	d, err := CleanRel(dir)
	if err != nil {
		return "", "", err
	}
	p, err := CleanRel(rel)
	if err != nil || p == "." {
		return "", "", ErrInvalidPath
	}
	return d, p, nil
}

func isDir(r *os.Root, rel string) error {
	st, err := r.Stat(rel)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fs.ErrNotExist
	}
	return nil
}

// CheckPut antecipa, sem gravar nada, se o envio seria pulado ou recusado.
func CheckPut(root, dir, rel, onConflict string) (skip bool, err error) {
	dir, rel, err = putPaths(dir, rel)
	if err != nil {
		return false, err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return false, err
	}
	defer r.Close()
	if err := isDir(r, dir); err != nil {
		return false, err
	}
	st, err := r.Lstat(path.Join(dir, rel))
	if err != nil {
		return false, nil
	}
	if onConflict == Replace && st.IsDir() {
		return false, ErrExists
	}
	return onConflict == Skip, nil
}

// Existing devolve as posições de rels cujo nome (com a extensão) já existe em dir. Não grava nada.
func Existing(root, dir string, rels []string) ([]int, error) {
	dir, err := CleanRel(dir)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if err := isDir(r, dir); err != nil {
		return nil, err
	}
	out := []int{}
	for i, rel := range rels {
		rel, err := CleanRel(rel)
		if err != nil || rel == "." {
			continue // nome inválido: o próprio envio explica o erro
		}
		if _, err := r.Lstat(path.Join(dir, rel)); err == nil {
			out = append(out, i)
		}
	}
	return out, nil
}

// Put grava src em dir/rel, criando as subpastas de rel. O conteúdo vai para um arquivo temporário na mesma
// pasta e só recebe o nome final quando chegou inteiro: um envio cortado não deixa arquivo pela metade.
func Put(root, dir, rel, onConflict string, m Modes, src io.Reader) (PutResult, error) {
	var res PutResult
	if skip, err := CheckPut(root, dir, rel, onConflict); err != nil || skip {
		res.Skipped = skip
		return res, err
	}
	dir, rel, err := putPaths(dir, rel)
	if err != nil {
		return res, err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return res, err
	}
	defer r.Close()
	if err := m.mkdirs(r, dir, path.Dir(rel)); err != nil {
		return res, err
	}
	full := path.Join(dir, rel)
	folder, name := path.Dir(full), path.Base(full)
	tmp := path.Join(folder, tmpName())
	if res.Bytes, err = m.writeFile(r, tmp, src, time.Time{}); err != nil {
		return res, err
	}
	switch onConflict {
	case Replace:
		_, lerr := r.Lstat(full)
		res.Rel, res.Replaced = full, lerr == nil
		err = rename(r, tmp, r, full, true)
	case Skip:
		res.Rel = full
		if err = rename(r, tmp, r, full, false); errors.Is(err, fs.ErrExist) {
			_ = r.Remove(tmp)
			return PutResult{Skipped: true}, nil
		}
	default:
		ext := path.Ext(name)
		if ext == name { // ".gitignore" não tem extensão
			ext = ""
		}
		stem := strings.TrimSuffix(name, ext)
		for i := 1; i < 10000; i++ {
			res.Rel = full
			if i > 1 {
				res.Rel = path.Join(folder, fmt.Sprintf("%s (%d)%s", stem, i, ext))
			}
			if err = rename(r, tmp, r, res.Rel, false); !errors.Is(err, fs.ErrExist) {
				break
			}
		}
	}
	if err != nil {
		_ = r.Remove(tmp)
	}
	return res, err
}

// writeFile cria rel (que não pode existir) com o conteúdo de src; se falhar, não deixa resto.
func (m Modes) writeFile(r *os.Root, rel string, src io.Reader, mod time.Time) (int64, error) {
	f, err := r.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, src)
	if err == nil {
		err = m.fix(r, f, path.Dir(rel), m.File)
	}
	if err == nil && !mod.IsZero() {
		setTime(f, mod)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = r.Remove(rel)
	}
	return n, err
}

// realPath resolve atalhos, para comparar pastas de compartilhamentos diferentes.
func realPath(root, rel string) string {
	p := filepath.Join(root, filepath.FromSlash(rel))
	if x, err := filepath.EvalSymlinks(p); err == nil {
		return x
	}
	return p
}

// Move leva srcRel para a pasta dstDir (do mesmo compartilhamento ou de outro), sem nunca substituir o que já
// existe. No mesmo disco é instantâneo. Entre discos, copia tudo, e só então apaga o que foi copiado.
// tick é chamado enquanto a cópia anda.
func Move(ctx context.Context, srcRoot, srcRel, dstRoot, dstDir string, m Modes, tick func()) (string, error) {
	srcRel, err := CleanRel(srcRel)
	if err != nil || srcRel == "." {
		return "", ErrInvalidPath
	}
	if dstDir, err = CleanRel(dstDir); err != nil {
		return "", err
	}
	src, err := os.OpenRoot(srcRoot)
	if err != nil {
		return "", err
	}
	defer src.Close()
	dst, err := os.OpenRoot(dstRoot)
	if err != nil {
		return "", err
	}
	defer dst.Close()
	st, err := src.Lstat(srcRel)
	if err != nil {
		return "", err
	}
	if err := isDir(dst, dstDir); err != nil {
		return "", err
	}
	to := realPath(dstRoot, dstDir)
	if to == realPath(srcRoot, path.Dir(srcRel)) {
		return "", ErrSame
	}
	if st.IsDir() {
		from := realPath(srcRoot, srcRel)
		if to == from || strings.HasPrefix(to, from+string(filepath.Separator)) {
			return "", ErrInside
		}
	}
	final := path.Join(dstDir, path.Base(srcRel))
	if _, err := dst.Lstat(final); err == nil {
		return "", ErrExists
	}
	err = rename(src, srcRel, dst, final, false)
	if errors.Is(err, fs.ErrExist) {
		return "", ErrExists
	}
	if err == nil || !crossDevice(err) {
		return final, err
	}

	tmp := path.Join(dstDir, tmpName())
	c := copier{ctx: ctx, src: src, dst: dst, m: m, tick: tick}
	if err := c.copy(srcRel, tmp); err != nil {
		_, _ = Remove(context.Background(), dstRoot, tmp, nil)
		return "", err
	}
	if err := rename(dst, tmp, dst, final, false); err != nil {
		_, _ = Remove(context.Background(), dstRoot, tmp, nil)
		if errors.Is(err, fs.ErrExist) {
			return "", ErrExists
		}
		return "", err
	}
	// Apaga só o que foi copiado e não mudou desde então: o que alguém gravou no meio tempo fica na origem.
	left := false
	for i := len(c.done) - 1; i >= 0; i-- {
		d := c.done[i]
		tick()
		if !d.dir {
			if now, err := src.Lstat(d.rel); err != nil || now.Size() != d.size || !now.ModTime().Equal(d.mod) {
				left = true
				continue
			}
		}
		if src.Remove(d.rel) != nil {
			left = true
		}
	}
	if left {
		return final, ErrLeftover
	}
	return final, nil
}

type copied struct {
	rel  string
	dir  bool
	size int64
	mod  time.Time
}

type copier struct {
	ctx      context.Context
	src, dst *os.Root
	m        Modes
	tick     func()
	done     []copied
}

type tickReader struct {
	c *copier
	f *os.File
}

func (t tickReader) Read(p []byte) (int, error) {
	if err := t.c.ctx.Err(); err != nil {
		return 0, err
	}
	t.c.tick()
	return t.f.Read(p)
}

func (c *copier) copy(from, to string) error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	st, err := c.src.Lstat(from)
	if err != nil {
		return err
	}
	switch {
	case st.IsDir():
		if err := c.m.mkdir(c.dst, to); err != nil {
			return err
		}
		c.done = append(c.done, copied{rel: from, dir: true})
		names, err := readNames(c.src, from)
		if err != nil {
			return err
		}
		for _, n := range names {
			if err := c.copy(path.Join(from, n), path.Join(to, n)); err != nil {
				return err
			}
		}
		return nil
	case st.Mode().IsRegular():
		f, err := c.src.Open(from)
		if err != nil {
			return err
		}
		defer f.Close()
		n, err := c.m.writeFile(c.dst, to, tickReader{c, f}, st.ModTime())
		if err != nil {
			return err
		}
		if n != st.Size() {
			return aviso.Novo(fmt.Sprintf("“%s” mudou durante a cópia; tente de novo", path.Base(from)))
		}
		c.done = append(c.done, copied{rel: from, size: st.Size(), mod: st.ModTime()})
		return nil
	}
	return aviso.Novo(fmt.Sprintf("“%s” é um atalho ou arquivo especial e não pode ir para outro disco", path.Base(from)))
}

func readNames(r *os.Root, rel string) ([]string, error) {
	f, err := r.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Readdirnames(-1)
}

// Remove apaga um arquivo ou uma pasta com tudo dentro e devolve quantos itens apagou. Atalhos são apagados
// sem tocar no que apontam. Para no primeiro erro.
func Remove(ctx context.Context, root, rel string, tick func()) (int64, error) {
	rel, err := CleanRel(rel)
	if err != nil || rel == "." {
		return 0, ErrInvalidPath
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return 0, err
	}
	defer r.Close()
	var n int64
	var rm func(p string) error
	rm = func(p string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if tick != nil {
			tick()
		}
		st, err := r.Lstat(p)
		if err != nil {
			return err
		}
		if st.IsDir() {
			names, err := readNames(r, p)
			if err != nil {
				return err
			}
			for _, x := range names {
				if err := rm(path.Join(p, x)); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
		}
		if err := r.Remove(p); err != nil {
			return err
		}
		n++
		return nil
	}
	err = rm(rel)
	return n, err
}

// Stat diz se o item existe e se é uma pasta (um atalho conta como arquivo: é o próprio atalho que se move ou apaga).
func Stat(root, rel string) (isDir bool, err error) {
	rel, err = CleanRel(rel)
	if err != nil {
		return false, err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return false, err
	}
	defer r.Close()
	st, err := r.Lstat(rel)
	if err != nil {
		return false, err
	}
	return st.IsDir(), nil
}
