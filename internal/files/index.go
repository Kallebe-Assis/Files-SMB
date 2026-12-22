package files

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"time"
	"unicode"
)

// Item é um arquivo ou pasta do índice de um compartilhamento.
type Item struct {
	Rel  string // caminho relativo à pasta do compartilhamento ("a/b/c.txt")
	Size int64
	Mod  time.Time
	Dir  bool
	key  string // nome sem acento e em minúsculas, para a pesquisa
}

// Name é o último pedaço do caminho.
func (it Item) Name() string { return path.Base(it.Rel) }

// Key é o nome sem acento e em minúsculas (pesquisa e ordem alfabética).
func (it Item) Key() string { return it.key }

// Folder é a pasta onde o item está ("" = raiz do compartilhamento).
func (it Item) Folder() string {
	if d := path.Dir(it.Rel); d != "." {
		return d
	}
	return ""
}

// Kind é a categoria do item (ver Kinds).
func (it Item) Kind() string {
	if it.Dir {
		return "pasta"
	}
	return KindOf(it.Rel)
}

// Index é a lista de tudo que existe num compartilhamento, montada de uma vez.
type Index struct {
	Items  []Item
	Totals Totals
}

// MaxIndex limita o índice em memória (cerca de 150 bytes por item).
const MaxIndex = 300_000

// Build percorre o compartilhamento inteiro (sem seguir atalhos), até ctx expirar ou MaxIndex itens.
func Build(ctx context.Context, root string) (*Index, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	idx := &Index{}
	t := &idx.Totals
	stop := errors.New("stop")
	var seen int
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
		if (seen%512 == 0 && ctx.Err() != nil) || len(idx.Items) >= MaxIndex {
			t.Partial = true
			return stop
		}
		if p == "." {
			return nil
		}
		it := Item{Rel: p, Dir: de.IsDir(), key: Fold(path.Base(p))}
		switch {
		case de.IsDir():
			t.Dirs++
		case de.Type().IsRegular():
			t.Files++
		default:
			return nil // atalhos, sockets etc. ficam fora
		}
		if info, err := de.Info(); err == nil {
			it.Mod = info.ModTime()
			if !it.Dir {
				it.Size = info.Size()
				t.Bytes += it.Size
			}
		}
		idx.Items = append(idx.Items, it)
		return nil
	})
	if err != nil && !errors.Is(err, stop) {
		return nil, err
	}
	t.At = time.Now()
	return idx, nil
}

// Fold tira acentos e passa para minúsculas ("Relatório" -> "relatorio").
func Fold(s string) string {
	var b strings.Builder
	for _, r := range s {
		r = unicode.ToLower(r)
		if a, ok := semAcento[r]; ok {
			r = a
		}
		if unicode.Is(unicode.Mn, r) {
			continue // acento separado (nomes vindos do macOS)
		}
		b.WriteRune(r)
	}
	return b.String()
}

var semAcento = map[rune]rune{}

func init() {
	for _, p := range []string{"aáàâãäå", "eéèêë", "iíìîï", "oóòôõö", "uúùûü", "cç", "nñ", "yýÿ"} {
		r := []rune(p)
		for _, x := range r[1:] {
			semAcento[x] = r[0]
		}
	}
}

// Kinds são as categorias de arquivo, na ordem em que aparecem nos filtros.
var Kinds = []struct{ ID, Label string }{
	{"documento", "Documentos"},
	{"planilha", "Planilhas"},
	{"apresentacao", "Apresentações"},
	{"pdf", "PDF"},
	{"imagem", "Imagens"},
	{"video", "Vídeos"},
	{"audio", "Áudio"},
	{"compactado", "Compactados"},
	{"codigo", "Código e configuração"},
	{"executavel", "Programas e instaladores"},
	{"outro", "Outros"},
}

var kindByExt = map[string]string{}

func init() {
	add := func(kind string, exts ...string) {
		for _, e := range exts {
			kindByExt[e] = kind
		}
	}
	add("documento", "doc", "docx", "odt", "rtf", "txt", "md", "pages")
	add("planilha", "xls", "xlsx", "xlsm", "ods", "csv", "numbers")
	add("apresentacao", "ppt", "pptx", "odp", "key")
	add("pdf", "pdf")
	add("imagem", "jpg", "jpeg", "png", "gif", "bmp", "tif", "tiff", "webp", "heic", "svg", "raw", "cr2", "nef", "psd", "ai", "dwg", "dxf")
	add("video", "mp4", "mkv", "avi", "mov", "wmv", "flv", "webm", "m4v", "mpg", "mpeg")
	add("audio", "mp3", "wav", "flac", "aac", "ogg", "m4a", "wma", "opus")
	add("compactado", "zip", "rar", "7z", "tar", "gz", "tgz", "bz2", "xz", "zst", "iso")
	add("codigo", "rsc", "conf", "cfg", "ini", "json", "xml", "yaml", "yml", "sql", "sh", "ps1", "bat", "py", "js", "html", "css", "go", "log", "backup")
	add("executavel", "exe", "msi", "deb", "rpm", "apk", "dmg", "appimage", "bin")
}

// KindOf diz a categoria pela extensão.
func KindOf(name string) string {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	if k, ok := kindByExt[ext]; ok {
		return k
	}
	return "outro"
}

// KindLabel devolve o nome da categoria para a tela.
func KindLabel(id string) string {
	if id == "pasta" {
		return "Pasta"
	}
	for _, k := range Kinds {
		if k.ID == id {
			return k.Label
		}
	}
	return id
}

// Query são os filtros da pesquisa.
type Query struct {
	Text     string    // parte do nome (sem diferença de acento e maiúsculas)
	Folder   string    // só dentro desta pasta (relativa ao compartilhamento)
	What     string    // "" (tudo) | "arquivos" | "pastas"
	Kind     string    // categoria (ver Kinds)
	MinSize  int64     // bytes; 0 = sem mínimo
	MaxSize  int64     // bytes; 0 = sem máximo
	From, To time.Time // data de modificação; zero = sem limite
}

// Match diz se o item passa nos filtros.
func (q Query) Match(it Item) bool {
	if q.Folder != "" && it.Rel != q.Folder && !strings.HasPrefix(it.Rel, q.Folder+"/") {
		return false
	}
	if q.Folder != "" && it.Rel == q.Folder {
		return false
	}
	switch q.What {
	case "arquivos":
		if it.Dir {
			return false
		}
	case "pastas":
		if !it.Dir {
			return false
		}
	}
	if q.Kind != "" && it.Kind() != q.Kind {
		return false
	}
	if (q.MinSize > 0 || q.MaxSize > 0) && it.Dir {
		return false
	}
	if q.MinSize > 0 && it.Size < q.MinSize {
		return false
	}
	if q.MaxSize > 0 && it.Size > q.MaxSize {
		return false
	}
	if !q.From.IsZero() && it.Mod.Before(q.From) {
		return false
	}
	if !q.To.IsZero() && !it.Mod.Before(q.To) {
		return false
	}
	if q.Text != "" {
		for _, word := range strings.Fields(Fold(q.Text)) {
			if !strings.Contains(it.key, word) {
				return false
			}
		}
	}
	return true
}

// Active diz se algum filtro foi preenchido.
func (q Query) Active() bool {
	return q.Text != "" || q.Folder != "" || q.What != "" || q.Kind != "" ||
		q.MinSize > 0 || q.MaxSize > 0 || !q.From.IsZero() || !q.To.IsZero()
}

// SortItems ordena por "nome", "tamanho" (maior primeiro) ou "data" (mais recente primeiro).
func SortItems(items []Item, by string) {
	sort.SliceStable(items, func(i, j int) bool { return Less(items[i], items[j], by) })
}

// KindTotal é o espaço ocupado por uma categoria.
type KindTotal struct {
	ID, Label string
	Files     int64
	Bytes     int64
}

// ByKind soma arquivos e bytes por categoria, da maior para a menor.
func (idx *Index) ByKind() []KindTotal {
	m := map[string]*KindTotal{}
	for _, it := range idx.Items {
		if it.Dir {
			continue
		}
		k := it.Kind()
		if m[k] == nil {
			m[k] = &KindTotal{ID: k, Label: KindLabel(k)}
		}
		m[k].Files++
		m[k].Bytes += it.Size
	}
	out := make([]KindTotal, 0, len(m))
	for _, v := range m {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Bytes > out[j].Bytes })
	return out
}

// Less compara dois itens na ordem pedida (ver SortItems).
func Less(a, b Item, by string) bool {
	switch by {
	case "tamanho":
		return a.Size > b.Size
	case "data":
		return a.Mod.After(b.Mod)
	}
	if a.key != b.key {
		return a.key < b.key
	}
	return a.Rel < b.Rel
}
