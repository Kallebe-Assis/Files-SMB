package smbconf

import (
	"strings"
	"testing"
)

const sample = `# Arquivo de exemplo
[global]
   workgroup = WORKGROUP
   server min protocol = SMB3
;  comentário com ponto e vírgula

[Projetos]
   comment = Arquivos dos projetos
   path = /mnt/storage/projetos
   Read Only = no
   valid users = joao \
                 maria
`

func parse(t *testing.T, s string) *Document {
	t.Helper()
	d, err := Parse(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestRoundTripSemAlteracao(t *testing.T) {
	if got := parse(t, sample).String(); got != sample {
		t.Fatalf("arquivo mudou sem edição:\n%s", got)
	}
}

func TestGetComSinonimosEContinuacao(t *testing.T) {
	d := parse(t, sample)
	s := d.Section("projetos")
	if s == nil {
		t.Fatal("seção não encontrada")
	}
	if v, _ := s.Get("readonly"); v != "no" {
		t.Fatalf("read only = %q", v)
	}
	if v, _ := s.Get("valid users"); v != "joao maria" {
		t.Fatalf("valid users = %q", v)
	}
}

func TestSetDelAddRemove(t *testing.T) {
	d := parse(t, sample)
	s := d.Section("Projetos")
	s.Set("read only", "yes")
	s.Set("browseable", "no")
	s.Del("comment")
	n := d.AddSection("Backups")
	n.Set("path", "/mnt/storage/backups")
	out := d.String()

	for _, want := range []string{"   Read Only = yes\n", "   browseable = no\n", "\n[Backups]\n   path = /mnt/storage/backups\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("faltou %q em:\n%s", want, out)
		}
	}
	if strings.Contains(out, "comment =") {
		t.Fatal("comment não foi removido")
	}
	if !strings.Contains(out, ";  comentário com ponto e vírgula") {
		t.Fatal("comentário perdido")
	}

	if !d.RemoveSection("projetos") || d.Section("Projetos") != nil {
		t.Fatal("remoção falhou")
	}
	again := parse(t, d.String())
	if again.Section("Backups") == nil || again.Section("global") == nil {
		t.Fatal("documento reescrito ficou inválido")
	}
}

func TestSetRemoveDuplicadas(t *testing.T) {
	d := parse(t, "[a]\n path = /x\n path = /y\n")
	d.Section("a").Set("path", "/z")
	if got := d.String(); strings.Count(got, "path") != 1 || !strings.Contains(got, "/z") {
		t.Fatalf("duplicadas não tratadas:\n%s", got)
	}
}

func TestEnsureFirst(t *testing.T) {
	d := parse(t, "[a]\n path = /x\n")
	d.EnsureFirst("global").Set("map to guest", "bad user")
	if !strings.HasPrefix(d.String(), "[global]\n   map to guest = bad user\n") {
		t.Fatalf("global não ficou no início:\n%s", d.String())
	}
}
