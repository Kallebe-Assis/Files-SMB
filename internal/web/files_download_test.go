package web

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/system"
)

func TestBaixarPasta(t *testing.T) {
	s, h := newTestServer(t)
	admin, maria := s.sessions.Create("admin", true).ID, s.sessions.Create("maria", false).ID
	names := func(u string) string {
		w := get(h, admin, u)
		b := w.Body.Bytes()
		zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatalf("%s: %d %v", u, w.Code, err)
		}
		var out []string
		for _, f := range zr.File {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.Copy(io.Discard, rc); err != nil { // confere o CRC
				t.Fatal(err)
			}
			rc.Close()
			out = append(out, f.Name)
		}
		return strings.Join(out, "|")
	}
	if got := names("/files/zip?share=rede"); got != "Relatório final.txt|switches/|switches/core/|switches/core.cfg" {
		t.Errorf("compartilhamento: %s", got)
	}
	if got := names("/files/zip?share=rede&path=switches"); got != "core/|core.cfg" {
		t.Errorf("subpasta: %s", got)
	}
	if w := get(h, admin, "/files/zip?share=rede&path=switches"); !strings.Contains(w.Header().Get("Content-Disposition"), "switches.zip") {
		t.Error(w.Header())
	}
	for _, x := range [][2]string{{maria, "/files/zip?share=rede"}, {admin, "/files/zip?share=rede&path=../aberta"}, {admin, "/files/zip?share=rede&path=nada"}, {admin, "/files/zip?share=sumiu"}} {
		if w := get(h, x[0], x[1]); w.Code != http.StatusSeeOther || w.Header().Get("Content-Disposition") != "" {
			t.Errorf("%s deveria ser recusado: %d", x[1], w.Code)
		}
	}
	for i := 0; i < maxZips; i++ {
		s.zips <- struct{}{}
	}
	if w := get(h, admin, "/files/zip?share=rede"); w.Code != http.StatusSeeOther {
		t.Errorf("sem vaga: %d", w.Code)
	}
}

func TestOrdenar(t *testing.T) {
	s, h := newTestServer(t)
	admin := s.sessions.Create("admin", true).ID
	root := s.sys.(*system.Fake).FSRoot("/mnt/storage/aberta")
	for n, size := range map[string]int{"b.txt": 30, "Á.pdf": 10, "c.zip": 20} {
		if err := os.WriteFile(filepath.Join(root, n), make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	re := regexp.MustCompile(`<td class="name" title="([^"]+)"`)
	order := func(u string) string {
		var out []string
		for _, m := range re.FindAllStringSubmatch(get(h, admin, u).Body.String(), -1) {
			out = append(out, m[1])
		}
		return strings.Join(out, " ")
	}
	for _, base := range []string{"/files/browse?share=aberta", "/files?share=aberta"} {
		for q, want := range map[string]string{
			"": "Á.pdf b.txt c.zip", "&ordem=nome&dir=desc": "c.zip b.txt Á.pdf", "&ordem=tamanho": "b.txt c.zip Á.pdf",
			"&ordem=tamanho&dir=asc": "Á.pdf c.zip b.txt", "&ordem=tipo": "c.zip b.txt Á.pdf", "&ordem=x;y&dir=z": "Á.pdf b.txt c.zip",
		} {
			if got := order(base + q); got != want {
				t.Errorf("%s%s: %q, esperado %q", base, q, got, want)
			}
		}
	}
	b := get(h, admin, "/files?share=aberta&ordem=tamanho&dir=desc").Body.String()
	if !strings.Contains(b, `aria-sort="descending"`) || !strings.Contains(b, "dir=asc&amp;ordem=tamanho&amp;share=aberta") {
		t.Error("o cabeçalho deveria inverter a ordem no próximo clique")
	}
}

// Download mais lento que o WriteTimeout do servidor precisa chegar inteiro.
func TestDownloadLento(t *testing.T) {
	s, h := newTestServer(t)
	const size = 24 << 20
	if err := os.WriteFile(filepath.Join(s.sys.(*system.Fake).FSRoot("/mnt/storage/aberta"), "grande.zip"), make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Config.WriteTimeout = 700 * time.Millisecond
	srv.Start()
	defer srv.Close()
	for _, u := range []string{"/files/download?share=aberta&path=grande.zip", "/files/zip?share=aberta"} {
		r, _ := http.NewRequest("GET", srv.URL+u, nil)
		r.AddCookie(&http.Cookie{Name: cookieSession, Value: s.sessions.Create("admin", true).ID})
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		var n int64
		for {
			m, err := io.CopyN(io.Discard, res.Body, 2<<20)
			n += m
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("%s: cortado em %d bytes: %v", u, n, err)
			}
			time.Sleep(120 * time.Millisecond)
		}
		res.Body.Close()
		if n < size {
			t.Errorf("%s: %d bytes", u, n)
		}
	}
}
