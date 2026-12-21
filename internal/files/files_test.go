package files

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func mk(t *testing.T, root, rel string, size int) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCleanRel(t *testing.T) {
	ok := map[string]string{"": ".", "/": ".", "a": "a", "a/b/": "a/b", "/a/b": "a/b", "Relatório 2026.pdf": "Relatório 2026.pdf"}
	for in, want := range ok {
		if got, err := CleanRel(in); err != nil || got != want {
			t.Errorf("CleanRel(%q) = %q, %v; quero %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"..", "a/../../etc", "a/./b", "a//b", `a\b`, "a\x00b", "a\nb", "../x"} {
		if _, err := CleanRel(bad); err == nil {
			t.Errorf("CleanRel(%q) deveria falhar", bad)
		}
	}
}

func TestListCountOpen(t *testing.T) {
	root := t.TempDir()
	mk(t, root, "b.txt", 10)
	mk(t, root, "A.txt", 5)
	mk(t, root, "pasta/sub/c.bin", 100)
	mk(t, root, "pasta/d.bin", 7)

	l, err := List(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 3 || l.Entries[0].Name != "pasta" || !l.Entries[0].IsDir || l.Entries[1].Name != "A.txt" {
		t.Fatalf("ordem errada: %+v", l.Entries)
	}
	if l.Dirs != 1 || l.Files != 2 || l.Bytes != 15 {
		t.Fatalf("totais da pasta: %+v", l)
	}
	sub, err := List(root, "pasta")
	if err != nil || sub.Entries[0].Rel != "pasta/sub" {
		t.Fatalf("subpasta: %+v %v", sub, err)
	}

	tot, err := Count(context.Background(), root)
	if err != nil || tot.Files != 4 || tot.Dirs != 2 || tot.Bytes != 122 || tot.Partial {
		t.Fatalf("Count: %+v %v", tot, err)
	}

	f, st, err := Open(root, "pasta/d.bin")
	if err != nil || st.Size() != 7 {
		t.Fatalf("Open: %v", err)
	}
	f.Close()
	if _, _, err := Open(root, "pasta"); err == nil {
		t.Fatal("Open de pasta deveria falhar")
	}
	if _, _, err := Open(root, "../fora.txt"); err == nil {
		t.Fatal("Open fora da raiz deveria falhar")
	}
}

func TestSymlinkForaDaRaiz(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "share")
	mk(t, base, "segredo.txt", 3)
	mk(t, root, "ok.txt", 1)
	if err := os.Symlink(filepath.Join(base, "segredo.txt"), filepath.Join(root, "atalho.txt")); err != nil {
		t.Skip("symlink indisponível:", err)
	}
	if _, _, err := Open(root, "atalho.txt"); err == nil {
		t.Fatal("atalho para fora do compartilhamento não pode ser aberto")
	}
	l, err := List(root, "")
	if err != nil || len(l.Entries) != 2 {
		t.Fatalf("List com atalho: %+v %v", l, err)
	}
}
