package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.1.10", "0.1.9", true}, {"0.1.9", "0.1.10", false}, {"0.1.9", "0.1.9", false}, {"1.0.0", "0.9.99", true}, {"0.1.1", "dev", true}, {"dev", "0.1.1", false}, {"dev", "dev", false}} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

func TestGitHub(t *testing.T) {
	code := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(code)
		w.Write([]byte(`[
 {"tag_name":"build-aaaaaaa","body":"Nove\n\nCo-Authored-By: x","assets":[{"name":"quasarfiles-0.1.9-linux-amd64.tar.gz","state":"uploaded"}]},
 {"tag_name":"build-bbbbbbb","body":"Dez","assets":[{"name":"quasarfiles-0.1.10-linux-amd64.tar.gz","state":"uploaded"}]},
 {"tag_name":"build-eeeeeee","body":"Ajuste no README [sem versao]","assets":[{"name":"quasarfiles-0.1.11-linux-amd64.tar.gz","state":"uploaded"}]},
 {"tag_name":"build-ccccccc","body":"sem pacote","assets":[]},
 {"tag_name":"build-ddddddd","draft":true,"assets":[{"name":"quasarfiles-0.1.12-linux-amd64.tar.gz","state":"uploaded"}]},
 {"tag_name":"v9;rm","assets":[{"name":"quasarfiles-9.9.9-linux-amd64.tar.gz","state":"uploaded"}]}]`))
	}))
	defer srv.Close()
	src := GitHub(srv.Client(), srv.URL)
	got, err := src(context.Background())
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	if got[0].Version != "0.1.10" || got[0].Commit != "bbbbbbb" || got[1].Title != "Nove" {
		t.Errorf("ordem ou dados errados: %+v", got)
	}
	code = 403
	if _, err := src(context.Background()); err == nil {
		t.Error("403 deveria dar erro")
	}
}
