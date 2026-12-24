// Package update consulta as versões publicadas do Files-SMB (Releases do GitHub).
//
// Só consulta: quem baixa e instala é o atualizar.sh, chamado pelo helper como root. A consulta não leva
// nenhum dado do servidor.
package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/aviso"
)

// API é a lista de Releases do repositório (público). O helper baixa sempre deste mesmo repositório.
const API = "https://api.github.com/repos/Kallebe-Assis/Files-SMB/releases?per_page=20"

// Release é uma versão publicada (Release build-<commit> com o pacote anexado).
type Release struct {
	Version   string
	Commit    string
	Title     string // primeira linha da mensagem do commit
	Published time.Time
}

// Source devolve as versões publicadas, da mais nova para a mais antiga.
type Source func(ctx context.Context) ([]Release, error)

// noVersion na mensagem do commit: ele não vira versão (a Central segue a mesma regra).
const noVersion = "[sem versao]"

var (
	reTag   = regexp.MustCompile(`^build-([0-9a-f]{7})$`)
	reAsset = regexp.MustCompile(`^quasarfiles-(\d+\.\d+\.\d+)-linux-amd64\.tar\.gz$`)
)

// GitHub consulta a API pública em url.
func GitHub(client *http.Client, url string) Source {
	return func(ctx context.Context) ([]Release, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "Files-SMB")
		res, err := client.Do(req)
		if err != nil {
			return nil, &aviso.Erro{Texto: "sem acesso ao GitHub (confira a internet e o DNS do servidor)", Causa: err}
		}
		defer res.Body.Close()
		switch res.StatusCode {
		case http.StatusOK:
		case http.StatusForbidden, http.StatusTooManyRequests:
			return nil, aviso.Novo("o GitHub limitou as consultas deste endereço; tente de novo em alguns minutos")
		case http.StatusNotFound:
			return nil, aviso.Novo("repositório não encontrado no GitHub (ele precisa ser público)")
		default:
			return nil, &aviso.Erro{Texto: "o GitHub não está respondendo agora", Causa: fmt.Errorf("resposta %s", res.Status)}
		}
		return parse(io.LimitReader(res.Body, 4<<20))
	}
}

func parse(r io.Reader) ([]Release, error) {
	var in []struct {
		Tag       string    `json:"tag_name"`
		Draft     bool      `json:"draft"`
		Body      string    `json:"body"`
		Published time.Time `json:"published_at"`
		Assets    []struct {
			Name  string `json:"name"`
			State string `json:"state"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(r).Decode(&in); err != nil {
		return nil, &aviso.Erro{Texto: "o GitHub deu uma resposta inesperada", Causa: err}
	}
	var out []Release
	for _, x := range in {
		tag := reTag.FindStringSubmatch(x.Tag)
		if tag == nil || x.Draft || strings.Contains(strings.ToLower(x.Body), noVersion) {
			continue
		}
		for _, a := range x.Assets {
			if m := reAsset.FindStringSubmatch(a.Name); m != nil && a.State == "uploaded" {
				title, _, _ := strings.Cut(strings.TrimSpace(x.Body), "\n")
				out = append(out, Release{Version: m[1], Commit: tag[1], Title: strings.TrimSpace(title), Published: x.Published})
				break
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return Newer(out[i].Version, out[j].Version) })
	return out, nil
}

// Newer diz se a versão a é maior que b. Uma versão sem número (ex.: "dev") é menor que qualquer outra.
func Newer(a, b string) bool {
	x, y := nums(a), nums(b)
	if x == nil || y == nil {
		return x != nil && y == nil
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

func nums(v string) []int {
	p := strings.Split(v, ".")
	if len(p) != 3 {
		return nil
	}
	out := make([]int, 3)
	for i, s := range p {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return nil
		}
		out[i] = n
	}
	return out
}
