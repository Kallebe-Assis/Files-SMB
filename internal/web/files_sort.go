package web

import (
	"cmp"
	"net/url"
	"path"
	"sort"

	"github.com/Kallebe-Assis/Files-SMB/internal/files"
)

// Ordenação das tabelas da aba Arquivos: clicar no nome da coluna ordena; clicar de novo inverte.
// É feita no servidor, então vale para todos os itens, não só para os que estão na tela.

// sortCol é o cabeçalho clicável de uma coluna.
type sortCol struct {
	Key, Label, Class string
	URL, Aria         string // Aria: "ascending", "descending" ou "" (não é a coluna em uso)
	Target            string // id do trecho da tela que é trocado
	Push              bool   // grava a ordem no endereço da página
}

// descFirst: no primeiro clique, tamanhos e datas mostram o maior/mais recente primeiro.
func descFirst(key string) bool {
	return key == "tamanho" || key == "data" || key == "arquivos" || key == "pastas"
}

// sortBy lê ?ordem= e ?dir=; só aceita as colunas da tabela (a primeira é a padrão).
func sortBy(v url.Values, cols []sortCol) (key string, desc bool) {
	key = cols[0].Key
	for _, c := range cols {
		if c.Key == v.Get("ordem") {
			key = c.Key
		}
	}
	switch v.Get("dir") {
	case "asc":
		return key, false
	case "desc":
		return key, true
	}
	return key, descFirst(key)
}

// sortHeads completa os cabeçalhos com o endereço de cada clique.
func sortHeads(base string, v url.Values, cols []sortCol, key string, desc bool, target string, push bool) []sortCol {
	out := make([]sortCol, len(cols))
	for i, c := range cols {
		next := descFirst(c.Key)
		if c.Key == key {
			next = !desc
			c.Aria = "ascending"
			if desc {
				c.Aria = "descending"
			}
		}
		q := url.Values{}
		for k, vals := range v {
			q[k] = vals
		}
		q.Set("ordem", c.Key)
		q.Set("dir", map[bool]string{true: "desc", false: "asc"}[next])
		c.URL, c.Target, c.Push = base+"?"+q.Encode(), target, push
		out[i] = c
	}
	return out
}

var hitCols = []sortCol{{Key: "nome", Label: "Nome", Class: "name"}, {Key: "local", Label: "Local", Class: "opt"}, {Key: "tipo", Label: "Tipo", Class: "opt"},
	{Key: "tamanho", Label: "Tamanho", Class: "num"}, {Key: "data", Label: "Modificado"}}

var entryCols = []sortCol{hitCols[0], hitCols[2], hitCols[3], hitCols[4]}

var shareCols = []sortCol{hitCols[0], hitCols[3], {Key: "arquivos", Label: "Arquivos", Class: "num opt"}, {Key: "pastas", Label: "Pastas", Class: "num opt"},
	{Key: "data", Label: "Última alteração"}}

// sortHits ordena os resultados; empates ficam em ordem alfabética.
func sortHits(h []hit, key string, desc bool) {
	type row struct {
		h hit
		k string
	}
	rows := make([]row, len(h))
	for i, x := range h {
		rows[i].h = x
		switch key {
		case "local":
			rows[i].k = files.Fold(x.Share + "/" + x.Folder())
		case "tipo":
			rows[i].k = files.Fold(files.KindLabel(x.Kind()))
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		c := 0
		switch key {
		case "local", "tipo":
			c = cmp.Compare(a.k, b.k)
		case "tamanho":
			c = cmp.Compare(a.h.Size, b.h.Size)
		case "data":
			c = a.h.Mod.Compare(b.h.Mod)
		default:
			c = cmp.Compare(a.h.Key(), b.h.Key())
		}
		if desc {
			c = -c
		}
		if c == 0 {
			return files.Less(a.h.Item, b.h.Item, "nome")
		}
		return c < 0
	})
	for i := range rows {
		h[i] = rows[i].h
	}
}

func sortShares(s []shareSummary, key string, desc bool) {
	sort.SliceStable(s, func(i, j int) bool {
		a, b := s[i], s[j]
		if (a.Err == "") != (b.Err == "") {
			return a.Err == "" // com problema, sempre no fim
		}
		c := 0
		switch key {
		case "tamanho":
			c = cmp.Compare(a.Totals.Bytes, b.Totals.Bytes)
		case "arquivos":
			c = cmp.Compare(a.Totals.Files, b.Totals.Files)
		case "pastas":
			c = cmp.Compare(a.Totals.Dirs, b.Totals.Dirs)
		case "data":
			c = a.Last.Compare(b.Last)
		default:
			c = cmp.Compare(files.Fold(a.Name), files.Fold(b.Name))
		}
		if desc {
			return c > 0
		}
		return c < 0
	})
}

// folderRef gera os endereços do menu de uma pasta (Rel "" = o compartilhamento).
type folderRef struct{ Share, Rel string }

func (f folderRef) url(base, relKey string) string {
	v := url.Values{"share": {f.Share}}
	if f.Rel != "" {
		v.Set(relKey, f.Rel)
	}
	return base + "?" + v.Encode()
}
func (f folderRef) Open() string   { return f.url("/files/browse", "path") }
func (f folderRef) Search() string { return f.url("/files", "pasta") }
func (f folderRef) Zip() string    { return f.url("/files/zip", "path") }

// itemRef é uma linha da tabela, com o que a pessoa pode fazer nela.
type itemRef struct {
	folderRef
	Dir bool
	Can rights
}

func (i itemRef) Name() string   { return path.Base(i.Rel) }
func (i itemRef) File() string   { return i.url("/files/download", "path") }
func (i itemRef) Move() string   { return i.url("/files/move", "path") }
func (i itemRef) Delete() string { return i.url("/files/delete", "path") }
