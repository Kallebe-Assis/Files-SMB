package files

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

var modes = Modes{File: 0o664, Dir: 0o775, GID: -1}

func nop() {}

func ls(t *testing.T, root string) string {
	t.Helper()
	var out []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		if p != root {
			rel, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return strings.Join(out, "|")
}

func TestPut(t *testing.T) {
	root := t.TempDir()
	mk(t, root, "a.txt", 3)
	put := func(rel, conflict, body string) PutResult {
		t.Helper()
		res, err := Put(root, "", rel, conflict, modes, strings.NewReader(body))
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		return res
	}
	if r := put("a.txt", KeepBoth, "novo"); r.Rel != "a (2).txt" {
		t.Errorf("%+v", r)
	}
	if r := put("a.txt", KeepBoth, "novo"); r.Rel != "a (3).txt" {
		t.Errorf("%+v", r)
	}
	if r := put("a.txt", Skip, "novo"); !r.Skipped {
		t.Errorf("%+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); len(b) != 3 {
		t.Error("o original foi alterado sem pedir")
	}
	if r := put("a.txt", Replace, "novo"); !r.Replaced || r.Rel != "a.txt" {
		t.Errorf("%+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "novo" {
		t.Error("não substituiu")
	}
	put("fotos/2026/x.jpg", KeepBoth, "x")
	put(".gitignore", KeepBoth, "x")
	put(".gitignore", KeepBoth, "x")
	if got := ls(t, root); got != ".gitignore|.gitignore (2)|a (2).txt|a (3).txt|a.txt|fotos|fotos/2026|fotos/2026/x.jpg" {
		t.Error(got)
	}
	if runtime.GOOS == "linux" {
		for p, want := range map[string]os.FileMode{"fotos": 0o775, "fotos/2026/x.jpg": 0o664} {
			if st, _ := os.Stat(filepath.Join(root, p)); st.Mode().Perm() != want {
				t.Errorf("%s: modo %v", p, st.Mode())
			}
		}
	}
	// Envio cortado: nem arquivo pela metade nem temporário.
	antes := ls(t, root)
	if _, err := Put(root, "", "a.txt", Replace, modes, io.MultiReader(strings.NewReader("meio"), iotest.ErrReader(io.ErrUnexpectedEOF))); err == nil {
		t.Error("deveria falhar")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "novo" || ls(t, root) != antes {
		t.Error("envio cortado deixou resto:", ls(t, root))
	}
	for _, bad := range [][2]string{{"", "../x"}, {"..", "x"}, {"", ""}, {"nada", "x"}, {"", "a.txt/x"}, {"a.txt", "x"}} {
		if _, err := Put(root, bad[0], bad[1], KeepBoth, modes, strings.NewReader("x")); err == nil {
			t.Errorf("%v deveria falhar", bad)
		}
	}
	if _, err := Put(root, "", "fotos", Replace, modes, strings.NewReader("x")); !errors.Is(err, ErrExists) {
		t.Error("arquivo não pode substituir pasta:", err)
	}
}

func TestMove(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	mk(t, a, "p/q/x.txt", 5)
	mk(t, a, "y.txt", 5)
	mk(t, b, "y.txt", 1)
	mk(t, b, "d/z", 1)
	mv := func(src, dstRoot, dir string) error {
		_, err := Move(context.Background(), a, src, dstRoot, dir, modes, nop)
		return err
	}
	for _, c := range []struct {
		src, root, dir string
		want           error
	}{{"y.txt", b, "", ErrExists}, {"p", a, "p/q", ErrInside}, {"p", a, "p", ErrInside}, {"p/q", a, "p", ErrSame}, {"", b, "", ErrInvalidPath}, {"../x", b, "", ErrInvalidPath}, {"p", b, "../..", ErrInvalidPath}, {"nada", b, "", os.ErrNotExist}, {"p", b, "y.txt", os.ErrNotExist}} {
		if err := mv(c.src, c.root, c.dir); !errors.Is(err, c.want) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	if err := mv("y.txt", a, "p/q"); err != nil {
		t.Error(err)
	}
	if err := mv("p", b, "d"); err != nil {
		t.Error(err)
	}
	if x, y := ls(t, a), ls(t, b); x != "" || y != "d|d/p|d/p/q|d/p/q/x.txt|d/p/q/y.txt|d/z|y.txt" {
		t.Error(x, y)
	}
}

// Entre discos: copia, confere e só apaga o que copiou.
func TestMoveEntreDiscos(t *testing.T) {
	b, err := os.MkdirTemp("/dev/shm", "qf")
	if err != nil {
		t.Skip("sem /dev/shm")
	}
	defer os.RemoveAll(b)
	a := t.TempDir()
	mk(t, a, "p/q/x.txt", 5000)
	mk(t, a, "p/y.txt", 7)
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	os.Chtimes(filepath.Join(a, "p/y.txt"), old, old)
	if err := os.Rename(filepath.Join(a, "p"), filepath.Join(b, "p")); err == nil {
		t.Skip("mesmo disco")
	}
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	if _, err := Move(ctx, a, "p", b, "", modes, func() {
		if n++; n == 2 {
			cancel()
		}
	}); err == nil {
		t.Error("cancelado deveria falhar")
	}
	if x, y := ls(t, a), ls(t, b); x != "p|p/q|p/q/x.txt|p/y.txt" || y != "" {
		t.Fatal("cancelar não pode perder nem deixar nada:", x, y)
	}
	if _, err := Move(context.Background(), a, "p", b, "", modes, nop); err != nil {
		t.Fatal(err)
	}
	if x, y := ls(t, a), ls(t, b); x != "" || y != "p|p/q|p/q/x.txt|p/y.txt" {
		t.Error(x, y)
	}
	if st, _ := os.Stat(filepath.Join(b, "p/y.txt")); !st.ModTime().Equal(old) || st.Size() != 7 {
		t.Error("data ou tamanho perdido", st.ModTime())
	}
	// Alguém grava na pasta durante a cópia: o arquivo novo não some.
	mk(t, a, "w/1.txt", 5)
	once := false
	_, err = Move(context.Background(), a, "w", b, "", modes, func() {
		if _, e := os.Stat(filepath.Join(b, "w")); e == nil && !once {
			once = true
			mk(t, a, "w/novo.txt", 9)
		}
	})
	if !errors.Is(err, ErrLeftover) || ls(t, a) != "w|w/novo.txt" {
		t.Error(err, ls(t, a))
	}
}

func TestRemove(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "share")
	mk(t, base, "fora/segredo.txt", 3)
	mk(t, root, "p/q/x.txt", 1)
	mk(t, root, "alvo/k.txt", 1)
	mk(t, root, "y.txt", 1)
	_ = os.Symlink(filepath.Join(base, "fora"), filepath.Join(root, "p/fuga"))
	_ = os.Symlink("../alvo", filepath.Join(root, "p/dentro"))
	for _, bad := range []string{"", "/", "..", "../fora", "nada", "p/fuga/segredo.txt"} {
		if _, err := Remove(context.Background(), root, bad, nop); err == nil {
			t.Errorf("%q deveria falhar", bad)
		}
	}
	if _, err := Remove(context.Background(), root, "p", nop); err != nil {
		t.Fatal(err)
	}
	if got := ls(t, base); got != "fora|fora/segredo.txt|share|share/alvo|share/alvo/k.txt|share/y.txt" {
		t.Error(got)
	}
}
