package files

import (
	"archive/zip"
	"compress/flate"
	"context"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

// ZipResult resume o que entrou no zip.
type ZipResult struct {
	Files   int64
	Bytes   int64
	Skipped []string // o que ficou de fora (sem permissão, atalhos), até 1.000 nomes
}

// Zip grava em w a pasta rel inteira ("" = o compartilhamento todo), lendo do disco aos poucos: nada vai
// para a memória nem para arquivos temporários. O que não puder ser lido fica de fora e entra na lista
// "_NAO INCLUIDOS.txt". Atalhos não são seguidos. Erro = o zip ficou incompleto e não deve ser usado.
func Zip(ctx context.Context, w io.Writer, root, rel string) (ZipResult, error) {
	var res ZipResult
	rel, err := CleanRel(rel)
	if err != nil {
		return res, err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return res, err
	}
	defer r.Close()
	zw := zip.NewWriter(w)
	zw.RegisterCompressor(zip.Deflate, func(o io.Writer) (io.WriteCloser, error) { return flate.NewWriter(o, flate.BestSpeed) })
	skip := func(p, why string) {
		if len(res.Skipped) < 1000 {
			res.Skipped = append(res.Skipped, p+" ("+why+")")
		}
	}
	err = fs.WalkDir(r.FS(), rel, func(p string, de fs.DirEntry, werr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if p == rel {
			return werr
		}
		name := p
		if rel != "." {
			name = strings.TrimPrefix(p, rel+"/")
		}
		if werr != nil {
			skip(name, "sem permissão")
			if de != nil && de.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !de.IsDir() && !de.Type().IsRegular() {
			skip(name, "atalho ou arquivo especial")
			return nil
		}
		info, err := de.Info()
		if err != nil {
			return nil // sumiu durante a leitura
		}
		h := &zip.FileHeader{Name: strings.ReplaceAll(name, `\`, "_"), Modified: info.ModTime(), Method: zip.Deflate}
		if de.IsDir() {
			h.Name += "/"
			h.Method = zip.Store
			_, err := zw.CreateHeader(h)
			return err
		}
		f, err := r.Open(p)
		if err != nil {
			skip(name, "sem permissão")
			return nil
		}
		defer f.Close()
		if k := KindOf(path.Base(p)); k == "compactado" || k == "video" || k == "audio" || k == "imagem" {
			h.Method = zip.Store // já vem compactado: não gasta CPU à toa
		}
		out, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		n, err := io.Copy(out, f)
		res.Files++
		res.Bytes += n
		return err
	})
	if err != nil {
		return res, err
	}
	if len(res.Skipped) > 0 {
		out, err := zw.Create("_NAO INCLUIDOS.txt")
		if err != nil {
			return res, err
		}
		if _, err := io.WriteString(out, "Itens que ficaram de fora deste zip:\r\n\r\n"+strings.Join(res.Skipped, "\r\n")+"\r\n"); err != nil {
			return res, err
		}
	}
	return res, zw.Close()
}
