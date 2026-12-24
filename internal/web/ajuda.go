package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Kallebe-Assis/Files-SMB/internal/auth"
	"github.com/Kallebe-Assis/Files-SMB/internal/buildinfo"
	"github.com/Kallebe-Assis/Files-SMB/internal/support"
)

// Ajuda: chamados de suporte. Cada pessoa vê os próprios; administradores veem os de todos deste cliente. Se o
// suporte estiver fora do ar, só esta parte avisa: o resto do painel não depende dela.

const (
	maxAnexo  = 10 << 20
	maxAnexos = 5
)

var (
	reTicket   = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)
	categorias = []option{{"duvida", "Dúvida"}, {"bug", "Algo não funciona"}, {"solicitacao", "Pedido"}, {"financeiro", "Financeiro"}}
	situacoes  = map[string]string{"aberto": "Recebido", "em_atendimento": "Em atendimento", "aguardando_cliente": "Aguardando sua resposta",
		"resolvido": "Resolvido", "fechado": "Encerrado"}
)

// ticketView é um chamado na tela.
type ticketView struct {
	support.Ticket
	Mine bool
}

func (t ticketView) Situation() string {
	if s := situacoes[t.Status]; s != "" {
		return s
	}
	return "Em atendimento"
}

func (t ticketView) CategoryLabel() string {
	for _, c := range categorias {
		if c.Value == t.Category {
			return c.Label
		}
	}
	return ""
}

// Waiting: a equipe respondeu e espera a pessoa.
func (t ticketView) Waiting() bool { return t.Status == "aguardando_cliente" || t.Unread > 0 }
func (t ticketView) Closed() bool  { return t.Status == "fechado" }

// Scores são as notas possíveis.
func (t ticketView) Scores() []int { return []int{1, 2, 3, 4, 5} }

func (t ticketView) CanRate() bool {
	return t.Mine && t.Rating == nil && (t.Status == "resolvido" || t.Status == "fechado")
}

// supportUser identifica a pessoa. A conta do painel e a do Samba podem ter o mesmo nome, por isso o prefixo.
func supportUser(sess *auth.Session) support.User {
	id := "smb-" + sess.User
	if sess.Local {
		id = "painel-" + sess.User
	}
	return support.User{ID: id, Name: sess.User}
}

const msgSemSuporte = "O suporte está indisponível agora. O resto do painel continua funcionando; tente de novo mais tarde."

func msgSuporte(oque string, err error) string {
	switch {
	case errors.Is(err, support.ErrNotFound):
		return "Chamado não encontrado."
	case errors.Is(err, support.ErrUnavailable):
		log.Printf("suporte: %s: %v", oque, err)
		return msgSemSuporte
	}
	return falha(oque, err)
}

// ---------- Lista e contador ----------

type listaCache struct {
	mu   sync.Mutex
	at   time.Time
	list []support.Ticket
	err  error
}

// chamados devolve os chamados que a sessão pode ver. A lista é a mesma para todos e vale 30 s, para muitas telas
// abertas não virarem muitos pedidos à Central.
func (s *Server) chamados(ctx context.Context, sess *auth.Session, novo bool) ([]ticketView, error) {
	if s.cfg.Support == nil {
		return nil, support.ErrUnavailable
	}
	u := supportUser(sess)
	s.tickets.mu.Lock()
	if novo || time.Since(s.tickets.at) > 30*time.Second {
		s.tickets.list, s.tickets.err = s.cfg.Support.List(ctx, u)
		s.tickets.at = time.Now()
	}
	list, err := s.tickets.list, s.tickets.err
	s.tickets.mu.Unlock()
	if err != nil {
		return nil, err
	}
	var out []ticketView
	for _, t := range list {
		if v := (ticketView{t, t.OwnedBy(u.ID)}); v.Mine || s.isAdmin(sess) {
			out = append(out, v)
		}
	}
	slices.SortStableFunc(out, func(a, b ticketView) int { return b.Updated.Compare(a.Updated) })
	return out, nil
}

func (s *Server) esqueceLista() {
	s.tickets.mu.Lock()
	s.tickets.at = time.Time{}
	s.tickets.mu.Unlock()
}

// chamado busca um chamado e confere de quem ele é.
func (s *Server) chamado(ctx context.Context, sess *auth.Session, id string) (ticketView, error) {
	if s.cfg.Support == nil {
		return ticketView{}, support.ErrUnavailable
	}
	if !reTicket.MatchString(id) {
		return ticketView{}, support.ErrNotFound
	}
	u := supportUser(sess)
	// Antes de abrir (o que marca como lido), confere na lista se a pessoa pode ver este chamado.
	list, err := s.chamados(ctx, sess, false)
	if err != nil {
		return ticketView{}, err
	}
	if !slices.ContainsFunc(list, func(t ticketView) bool { return t.ID == id }) {
		if list, err = s.chamados(ctx, sess, true); err != nil {
			return ticketView{}, err
		}
		if !slices.ContainsFunc(list, func(t ticketView) bool { return t.ID == id }) {
			return ticketView{}, support.ErrNotFound
		}
	}
	t, err := s.cfg.Support.Get(ctx, u, id)
	if err != nil {
		return ticketView{}, err
	}
	for _, x := range list {
		if x.ID == id {
			return ticketView{t, x.Mine}, nil
		}
	}
	return ticketView{}, support.ErrNotFound
}

type ajudaData struct {
	List       []ticketView
	All        bool // administrador: mostra quem abriu
	Err        string
	T          *ticketView
	Off        bool
	Categories []option
}

func (s *Server) ajudaPage(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	s.render(w, r, "ajuda", s.page(sess, "Ajuda", "ajuda", ajudaData{Off: s.cfg.Support == nil}))
}

func (s *Server) ajudaLista(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	d := ajudaData{All: s.isAdmin(sess)}
	var err error
	if d.List, err = s.chamados(ctx, sess, false); err != nil {
		d.Err = msgSuporte("Não foi possível listar os chamados", err)
	}
	s.renderPartial(w, "ticket_list", d)
}

// ajudaContador alimenta o número no botão flutuante.
func (s *Server) ajudaContador(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	n := 0
	list, _ := s.chamados(ctx, sess, false) // sem suporte, o botão só fica sem número
	for _, t := range list {
		if t.Mine && t.Waiting() && !t.Closed() {
			n++
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]int{"n": n})
}

// ---------- Abrir ----------

type ticketForm struct {
	Subject, Category, Message string
	Categories                 []option
	Errors                     map[string]string
	Err                        string
}

func (s *Server) chamadoNovo(w http.ResponseWriter, _ *http.Request, _ *auth.Session) {
	f := ticketForm{Categories: categorias, Category: "duvida", Errors: map[string]string{}}
	if s.cfg.Support == nil {
		f.Err = msgSemSuporte
	}
	s.renderPartial(w, "ticket_form", f)
}

func (s *Server) chamadoAbrir(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	msg := s.lerFormulario(w, r, sess)
	f := ticketForm{Categories: categorias, Errors: map[string]string{}, Err: msg, Subject: strings.TrimSpace(r.PostFormValue("subject")),
		Category: r.PostFormValue("category"), Message: strings.TrimSpace(r.PostFormValue("message"))}
	if n := utf8.RuneCountInString(f.Subject); msg == "" && (n < 3 || n > 160) {
		f.Errors["subject"] = "Escreva um assunto de 3 a 160 caracteres."
	}
	if !slices.ContainsFunc(categorias, func(o option) bool { return o.Value == f.Category }) {
		f.Category = "duvida"
	}
	if n := utf8.RuneCountInString(f.Message); msg == "" && (n < 5 || n > 10000) {
		f.Errors["message"] = "Conte o que aconteceu, com até 10 mil caracteres."
	}
	if s.cfg.Support == nil {
		f.Err = msgSemSuporte
	}
	if f.Err == "" && len(f.Errors) == 0 {
		u := supportUser(sess)
		ids, msg := s.anexar(ctx, r, u)
		if f.Err = msg; msg == "" {
			id, err := s.cfg.Support.Open(ctx, u, support.NewTicket{Subject: f.Subject, Category: f.Category, Message: f.Message, Files: ids,
				Context: map[string]any{"sistema": "Files-SMB", "versao": buildinfo.Version, "perfil": map[bool]string{true: "administrador", false: "usuário"}[s.isAdmin(sess)]}})
			if err == nil {
				s.esqueceLista()
				log.Printf("suporte: %s abriu um chamado", sess.User)
				s.setFlash(w, "ok", "Chamado aberto. A resposta aparece aqui, em Ajuda.")
				if reTicket.MatchString(id) {
					s.redirect(w, r, "/ajuda/chamado?id="+id)
				} else {
					s.redirect(w, r, "/ajuda")
				}
				return
			}
			f.Err = msgSuporte("O chamado não foi aberto", err)
		}
	}
	s.renderPartial(w, "ticket_form", f)
}

// lerFormulario lê o formulário com anexos sem cortar envios demorados. Devolve a mensagem de erro ("" = ok).
func (s *Server) lerFormulario(w http.ResponseWriter, r *http.Request, sess *auth.Session) string {
	live := s.keepAlive(w, sess)
	live.extend()
	r.Body = http.MaxBytesReader(w, struct {
		io.Reader
		io.Closer
	}{liveBody{r.Body, live}, r.Body}, maxAnexos*maxAnexo+1<<20)
	if err := r.ParseMultipartForm(1 << 20); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		log.Printf("suporte: formulário de %s: %v", sess.User, err)
		return "Os anexos passam do limite: até 5 arquivos de 10 MB."
	}
	return ""
}

// anexar envia os arquivos do formulário e devolve as identificações deles.
func (s *Server) anexar(ctx context.Context, r *http.Request, u support.User) (ids []string, msg string) {
	if r.MultipartForm == nil {
		return nil, ""
	}
	defer r.MultipartForm.RemoveAll()
	files := r.MultipartForm.File["files"]
	if len(files) > maxAnexos {
		return nil, "Envie até 5 anexos por mensagem."
	}
	for _, h := range files {
		if h.Size > maxAnexo {
			return nil, "“" + h.Filename + "” passa de 10 MB."
		}
		if h.Size == 0 {
			return nil, "“" + h.Filename + "” está vazio."
		}
	}
	for _, h := range files {
		f, err := h.Open()
		if err != nil {
			return nil, falha("Não foi possível ler “"+h.Filename+"”", err)
		}
		kind, _, _ := mime.ParseMediaType(h.Header.Get("Content-Type"))
		if kind == "" {
			kind = "application/octet-stream"
		}
		id, err := s.cfg.Support.Upload(ctx, u, path.Base(h.Filename), kind, h.Size, f)
		f.Close()
		if err != nil {
			return nil, msgSuporte("“"+h.Filename+"” não foi enviado", err)
		}
		ids = append(ids, id)
	}
	return ids, ""
}

// ---------- Conversa ----------

func (s *Server) chamadoPage(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	d := ajudaData{All: s.isAdmin(sess)}
	t, err := s.chamado(ctx, sess, r.URL.Query().Get("id"))
	if err != nil {
		d.Err = msgSuporte("Não foi possível abrir o chamado", err)
	} else {
		d.T = &t
		s.esqueceLista() // abrir marca como lido: o contador precisa saber
	}
	s.render(w, r, "ajuda", s.page(sess, "Chamado", "ajuda", d))
}

// chamadoMensagens devolve só a conversa, para a tela aberta se renovar sozinha (no máximo a cada 30 s).
func (s *Server) chamadoMensagens(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	t, err := s.chamado(ctx, sess, r.URL.Query().Get("id"))
	if err != nil {
		w.WriteHeader(http.StatusNoContent) // fica o que já está na tela
		return
	}
	s.renderPartial(w, "ticket_messages", t)
}

func (s *Server) chamadoResponder(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	msg := s.lerFormulario(w, r, sess)
	id, body := r.PostFormValue("id"), strings.TrimSpace(r.PostFormValue("body"))
	t, err := s.chamado(ctx, sess, id)
	switch {
	case msg != "":
	case err != nil:
		msg = msgSuporte("A resposta não foi enviada", err)
	case t.Closed():
		msg = "Este chamado está encerrado. Abra um novo se precisar."
	case body == "":
		msg = "Escreva a mensagem."
	case utf8.RuneCountInString(body) > 10000:
		msg = "A mensagem passa de 10 mil caracteres."
	}
	if msg == "" {
		u := supportUser(sess)
		var ids []string
		if ids, msg = s.anexar(ctx, r, u); msg == "" {
			if err := s.cfg.Support.Reply(ctx, u, id, body, ids); err != nil {
				msg = msgSuporte("A resposta não foi enviada", err)
			}
		}
	}
	if msg != "" {
		s.renderPartial(w, "ticket_reply", map[string]string{"ID": id, "Body": body, "Err": msg})
		return
	}
	s.esqueceLista()
	s.redirect(w, r, "/ajuda/chamado?id="+id)
}

// chamadoAvaliar encerra o chamado (resolvido) ou só registra a nota (já encerrado).
func (s *Server) chamadoAvaliar(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	id, comment := r.PostFormValue("id"), strings.TrimSpace(r.PostFormValue("comment"))
	score, _ := strconv.Atoi(r.PostFormValue("score"))
	t, err := s.chamado(ctx, sess, id)
	switch {
	case err != nil:
		s.setFlash(w, "error", msgSuporte("A avaliação não foi enviada", err))
	case !t.Mine:
		s.setFlash(w, "error", "Só quem abriu o chamado pode encerrar e avaliar.")
	case utf8.RuneCountInString(comment) > 2000 || score < 0 || score > 5 || (score == 0 && t.Closed()):
		s.setFlash(w, "error", "Escolha uma nota de 1 a 5; o comentário vai até 2 mil caracteres.")
	default:
		if t.Closed() {
			err = s.cfg.Support.Rate(ctx, supportUser(sess), id, score, comment)
		} else {
			err = s.cfg.Support.Close(ctx, supportUser(sess), id, score, comment)
		}
		if err != nil {
			s.setFlash(w, "error", msgSuporte("A avaliação não foi enviada", err))
		} else {
			s.esqueceLista()
			s.setFlash(w, "ok", "Obrigado! O chamado foi encerrado.")
		}
	}
	s.redirect(w, r, "/ajuda/chamado?id="+idSeguro(id))
}

// idSeguro limpa o id antes de ele voltar num endereço.
func idSeguro(id string) string {
	if reTicket.MatchString(id) {
		return id
	}
	return ""
}
