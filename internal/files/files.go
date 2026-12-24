// Package files lê o conteúdo das pastas dos compartilhamentos: lista, totais e download.
//
// Todo acesso passa por os.Root, que recusa qualquer caminho que saia da pasta do
// compartilhamento — por "..", caminho absoluto ou atalho (symlink) apontando para fora.
// O painel só lê: nada aqui grava, renomeia ou apaga.
package files

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/aviso"
)

// ErrInvalidPath: caminho relativo malformado (absoluto, com "..", barra invertida ou controle).
var ErrInvalidPath = aviso.Novo("caminho inválido")

// MaxEntries é o máximo de itens mostrados numa pasta.
const MaxEntries = 2000

// CleanRel valida e normaliza um caminho relativo vindo da URL ("" = a própria pasta).
func CleanRel(rel string) (string, error) {
	rel = strings.Trim(rel, "/")
	if rel == "" {
		return ".", nil
	}
	if strings.ContainsAny(rel, "\\\x00") || strings.ContainsFunc(rel, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", ErrInvalidPath
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." || part == ".." {
			return "", ErrInvalidPath
		}
	}
	return path.Clean(rel), nil
}

// Entry é um item de uma pasta.
type Entry struct {
	Name     string
	Rel      string // caminho relativo à raiz do compartilhamento
	IsDir    bool
	Symlink  bool
	Size     int64
	Modified time.Time
}

// Listing é o conteúdo de uma pasta.
type Listing struct {
	Rel       string
	Entries   []Entry
	Dirs      int
	Files     int
	Bytes     int64 // soma dos arquivos diretos (sem subpastas)
	Truncated bool
}

// List lê uma pasta do compartilhamento. Pastas primeiro, depois arquivos, em ordem alfabética.
func List(root, rel string) (Listing, error) { return ListSorted(root, rel, "nome", false) }

// ListSorted é List ordenada por "nome", "tipo", "tamanho" ou "data" (as pastas continuam primeiro).
func ListSorted(root, rel, by string, desc bool) (Listing, error) {
	rel, err := CleanRel(rel)
	if err != nil {
		return Listing{}, err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return Listing{}, err
	}
	defer r.Close()
	des, err := fs.ReadDir(r.FS(), rel)
	if err != nil {
		return Listing{}, err
	}
	l := Listing{Rel: rel}
	if rel == "." {
		l.Rel = ""
	}
	for _, de := range des {
		info, err := de.Info()
		if err != nil {
			continue // sumiu entre a leitura e o stat
		}
		e := Entry{Name: de.Name(), Rel: path.Join(l.Rel, de.Name()), Modified: info.ModTime()}
		if de.Type()&fs.ModeSymlink != 0 {
			e.Symlink = true
			if st, err := fs.Stat(r.FS(), e.Rel); err == nil { // segue o atalho, sem sair da raiz
				e.IsDir, e.Size = st.IsDir(), st.Size()
			}
		} else {
			e.IsDir, e.Size = de.IsDir(), info.Size()
		}
		if e.IsDir {
			l.Dirs++
			e.Size = 0
		} else {
			l.Files++
			l.Bytes += e.Size
		}
		l.Entries = append(l.Entries, e)
	}
	sortEntries(l.Entries, by, desc)
	if len(l.Entries) > MaxEntries {
		l.Entries, l.Truncated = l.Entries[:MaxEntries], true
	}
	return l, nil
}

func sortEntries(es []Entry, by string, desc bool) {
	keys := make(map[string]string, len(es))
	for _, e := range es {
		keys[e.Name] = Fold(e.Name)
	}
	sort.SliceStable(es, func(i, j int) bool {
		a, b := es[i], es[j]
		if a.IsDir != b.IsDir {
			return a.IsDir
		}
		c := 0
		switch by {
		case "tipo":
			if !a.IsDir {
				c = strings.Compare(Fold(KindLabel(KindOf(a.Name))), Fold(KindLabel(KindOf(b.Name))))
			}
		case "tamanho":
			c = cmp.Compare(a.Size, b.Size)
		case "data":
			c = a.Modified.Compare(b.Modified)
		default:
			c = strings.Compare(keys[a.Name], keys[b.Name])
		}
		if desc {
			c = -c
		}
		if c == 0 {
			return keys[a.Name] < keys[b.Name]
		}
		return c < 0
	})
}

// Kind é a categoria do item (ver Kinds).
func (e Entry) Kind() string {
	if e.IsDir {
		return "pasta"
	}
	return KindOf(e.Name)
}

// Open abre um arquivo do compartilhamento para download (pastas são recusadas).
// Quem chama fecha o *os.File.
func Open(root, rel string) (*os.File, fs.FileInfo, error) {
	rel, err := CleanRel(rel)
	if err != nil || rel == "." {
		return nil, nil, ErrInvalidPath
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, nil, err
	}
	defer r.Close()
	f, err := r.Open(rel)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	if !st.Mode().IsRegular() {
		f.Close()
		return nil, nil, aviso.Novo("não é um arquivo")
	}
	return f, st, nil
}

// Totals é o resumo de um compartilhamento inteiro.
type Totals struct {
	Files, Dirs int64
	Bytes       int64
	Denied      int64 // pastas que o painel não conseguiu ler
	Partial     bool  // a contagem parou no tempo/limite: os números são "pelo menos"
	At          time.Time
}

// MaxWalk limita quantos itens a contagem percorre (pastas gigantes não travam o painel).
const MaxWalk = 500_000

// Count soma tamanho e quantidade de tudo dentro do compartilhamento, até ctx expirar ou MaxWalk itens.
// Atalhos (symlinks) não são seguidos.
func Count(ctx context.Context, root string) (Totals, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return Totals{}, err
	}
	defer r.Close()
	t := Totals{}
	var seen int64
	stop := errors.New("stop")
	err = fs.WalkDir(r.FS(), ".", func(p string, de fs.DirEntry, err error) error {
		if err != nil {
			if p == "." {
				return err
			}
			if errors.Is(err, fs.ErrPermission) {
				t.Denied++
			}
			if de != nil && de.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		seen++
		if seen%512 == 0 && ctx.Err() != nil || seen > MaxWalk {
			t.Partial = true
			return stop
		}
		if p == "." {
			return nil
		}
		switch {
		case de.IsDir():
			t.Dirs++
		case de.Type().IsRegular():
			t.Files++
			if info, err := de.Info(); err == nil {
				t.Bytes += info.Size()
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, stop) {
		return t, err
	}
	t.At = time.Now()
	return t, nil
}
