package web

import "testing"

func TestDomainName(t *testing.T) {
	for _, ok := range []string{"arquivos", "arquivos.empresa.local", "a-b.c1.lan"} {
		if !reDomain.MatchString(ok) {
			t.Errorf("%q deveria ser aceito", ok)
		}
	}
	for _, bad := range []string{"nome inválido!", "-x.local", "a..b", "a b", "http://x", "x/y"} {
		if reDomain.MatchString(bad) {
			t.Errorf("%q deveria ser recusado", bad)
		}
	}
}
