package samba

import (
	"strings"
	"testing"

	"github.com/Kallebe-Assis/QuasarFiles/internal/smbconf"
)

func TestFromSectionComSinonimos(t *testing.T) {
	d, _ := smbconf.Parse(strings.NewReader("[x]\n directory = /mnt/x\n writable = yes\n public = yes\n browsable = no\n"))
	sh := FromSection(d.Section("x"))
	if sh.Path != "/mnt/x" || sh.ReadOnly || !sh.GuestOK || sh.Browseable {
		t.Fatalf("leitura errada: %+v", sh)
	}
}

func TestApplyToTrocaSinonimos(t *testing.T) {
	d, _ := smbconf.Parse(strings.NewReader("[x]\n directory = /mnt/x\n writable = yes\n public = no\n"))
	sh := FromSection(d.Section("x"))
	sh.ValidUsers = []string{"joao", "maria"}
	sh.ApplyTo(d.Section("x"))
	out := d.String()
	for _, bad := range []string{"directory", "writable", "public"} {
		if strings.Contains(out, bad) {
			t.Fatalf("sinônimo %q ficou no arquivo:\n%s", bad, out)
		}
	}
	back := FromSection(d.Section("x"))
	if back.Path != "/mnt/x" || back.ReadOnly || strings.Join(back.ValidUsers, ",") != "joao,maria" {
		t.Fatalf("ida e volta errada: %+v\n%s", back, out)
	}
}

func TestValidate(t *testing.T) {
	roots := []string{"/mnt", "/srv"}
	users := map[string]bool{"joao": true}
	ok := Share{Name: "Backups", Path: "/mnt/storage/backups", ValidUsers: []string{"joao"}}
	if errs := Validate(ok, "", []string{"Projetos"}, users, roots); len(errs) != 0 {
		t.Fatalf("válido foi recusado: %v", errs)
	}
	casos := map[string]Share{
		"name":    {Name: "com espaço", Path: "/mnt/a"},
		"path":    {Name: "a", Path: "/etc"},
		"comment": {Name: "a", Path: "/mnt/a", Comment: "linha\n[global]"},
		"users":   {Name: "a", Path: "/mnt/a", ValidUsers: []string{"root"}},
	}
	for campo, sh := range casos {
		if errs := Validate(sh, "", nil, users, roots); errs[campo] == "" {
			t.Errorf("campo %s deveria dar erro: %v", campo, errs)
		}
	}
	if errs := Validate(Share{Name: "projetos", Path: "/mnt/a"}, "", []string{"Projetos"}, users, roots); errs["name"] == "" {
		t.Error("nome duplicado aceito")
	}
	if errs := Validate(Share{Name: "a", Path: "/mnt/../etc"}, "", nil, users, roots); errs["path"] == "" {
		t.Error("caminho com .. aceito")
	}
}
