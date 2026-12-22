package files

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
)

// Dir é uma subpasta, para a árvore de pastas.
type Dir struct {
	Name, Rel string
	HasSub    bool // tem subpastas (ou é grande demais para conferir)
}

// Dirs lista só as subpastas diretas de rel, em ordem alfabética (atalhos ficam fora, para não haver ciclos).
func Dirs(root, rel string) ([]Dir, error) {
	rel, err := CleanRel(rel)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	des, err := fs.ReadDir(r.FS(), rel)
	if err != nil {
		return nil, err
	}
	var out []Dir
	for _, de := range des {
		if de.IsDir() {
			out = append(out, Dir{Name: de.Name(), Rel: path.Join(rel, de.Name())})
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	if len(out) > MaxEntries {
		out = out[:MaxEntries]
	}
	for i := range out {
		out[i].HasSub = hasSub(r, out[i].Rel)
	}
	return out, nil
}

// hasSub lê a pasta aos poucos e para na primeira subpasta. Depois de 2.000 itens, assume que tem.
func hasSub(r *os.Root, rel string) bool {
	f, err := r.Open(rel)
	if err != nil {
		return false
	}
	defer f.Close()
	for n := 0; n < 2000; {
		des, err := f.ReadDir(200)
		for _, de := range des {
			if de.IsDir() {
				return true
			}
		}
		n += len(des)
		if errors.Is(err, io.EOF) || err != nil {
			return false
		}
	}
	return true
}
