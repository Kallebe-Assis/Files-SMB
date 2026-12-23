package web

import (
	"errors"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"path"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/files"
)

// Downloads podem demorar mais que o tempo limite das páginas (WriteTimeout). Enquanto os dados andam, o
// prazo é renovado; se a conexão ficar parada por stallTimeout, ela cai.
const stallTimeout = 2 * time.Minute

type deadline struct {
	rc      *http.ResponseController
	last    time.Time
	reading bool   // renova também o prazo de leitura (envio de arquivos)
	touch   func() // chamado a cada renovação
}

func (d *deadline) extend() {
	if now := time.Now(); now.Sub(d.last) > 5*time.Second {
		d.last = now
		_ = d.rc.SetWriteDeadline(now.Add(stallTimeout))
		if d.reading {
			_ = d.rc.SetReadDeadline(now.Add(stallTimeout))
		}
		if d.touch != nil {
			d.touch()
		}
	}
}

type liveReader struct {
	io.ReadSeeker
	d *deadline
}

func (l liveReader) Read(p []byte) (int, error) { l.d.extend(); return l.ReadSeeker.Read(p) }

type liveWriter struct {
	io.Writer
	d *deadline
}

func (l liveWriter) Write(p []byte) (int, error) { l.d.extend(); return l.Writer.Write(p) }

func attachment(w http.ResponseWriter, kind, name string) {
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Cache-Control", "private, no-store")
}

func (s *Server) fileDownload(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	q := r.URL.Query()
	sh, root, msg := s.shareRoot(ctx, sess, q.Get("share"))
	if root == "" {
		http.Error(w, msg, http.StatusNotFound)
		return
	}
	f, st, err := files.Open(root, q.Get("path"))
	if err != nil {
		code := http.StatusNotFound
		if errors.Is(err, fs.ErrPermission) {
			code = http.StatusForbidden
		}
		http.Error(w, "Não foi possível abrir o arquivo.", code)
		return
	}
	defer f.Close()
	log.Printf("download: %s baixou %s/%s (%d bytes) de %s", sess.User, sh.Name, q.Get("path"), st.Size(), clientIP(r))
	attachment(w, "application/octet-stream", st.Name())
	http.ServeContent(w, r, st.Name(), st.ModTime(), liveReader{f, &deadline{rc: http.NewResponseController(w)}})
}

// maxZips limita os zips simultâneos (cada um ocupa disco e processador do servidor).
const maxZips = 3

// folderZip baixa uma pasta inteira (ou o compartilhamento) como .zip, montado durante o envio.
func (s *Server) folderZip(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	q := r.URL.Query()
	fail := func(msg string) {
		s.setFlash(w, "error", msg)
		http.Redirect(w, r, "/files", http.StatusSeeOther)
	}
	sh, root, msg := s.shareRoot(ctx, sess, q.Get("share"))
	if root == "" {
		fail(msg)
		return
	}
	// Lista antes de começar: depois do primeiro byte não dá mais para mostrar um erro.
	l, err := files.List(root, q.Get("path"))
	if err != nil {
		fail("Não foi possível ler a pasta para baixar.")
		return
	}
	select {
	case s.zips <- struct{}{}:
		defer func() { <-s.zips }()
	default:
		fail("Já há downloads de pasta demais em andamento. Tente de novo em instantes.")
		return
	}
	name := sh.Name
	if l.Rel != "" {
		name = path.Base(l.Rel)
	}
	attachment(w, "application/zip", name+".zip")
	start := time.Now()
	res, err := files.Zip(r.Context(), liveWriter{w, &deadline{rc: http.NewResponseController(w)}}, root, l.Rel)
	if err != nil {
		log.Printf("download: zip de %s/%s para %s interrompido: %v", sh.Name, l.Rel, sess.User, err)
		panic(http.ErrAbortHandler) // corta a conexão: o navegador marca o download como falho, não como completo
	}
	log.Printf("download: %s baixou a pasta %s/%s em zip (%d arquivos, %d bytes, %d fora, %s) de %s",
		sess.User, sh.Name, l.Rel, res.Files, res.Bytes, len(res.Skipped), time.Since(start).Round(time.Second), clientIP(r))
}
