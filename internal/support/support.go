// Package support abre e acompanha chamados no Painel Origem, sempre através da Central NQ
// (POST /agent/v1/support/{ação}, assinado com a chave de licença do servidor).
package support

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/aviso"
)

// ErrUnavailable: sem Central configurada, sem resposta, ou o suporte está fora do ar.
var ErrUnavailable = errors.New("suporte indisponível")

// ErrNotFound: o chamado não existe ou não é deste cliente.
var ErrNotFound = errors.New("chamado não encontrado")

// User é quem abre o chamado.
type User struct {
	ID    string `json:"id"`
	Name  string `json:"nome"`
	Email string `json:"email"`
}

// Ticket é um chamado; Messages só vem na consulta de um chamado.
type Ticket struct {
	ID        string    `json:"id"`
	Number    int       `json:"numero"`
	Subject   string    `json:"assunto"`
	Category  string    `json:"categoria"`
	Status    string    `json:"status"`
	Created   time.Time `json:"criado_em"`
	Updated   time.Time `json:"atualizado_em"`
	Unread    int       `json:"nao_lidas"`
	Requester struct {
		ID   string `json:"id_externo"`
		Name string `json:"nome"`
	} `json:"solicitante"`
	Messages []Message `json:"mensagens"`
	Rating   *struct {
		Score   int    `json:"nota"`
		Comment string `json:"comentario"`
	} `json:"avaliacao"`
}

// OwnedBy diz se o chamado foi aberto por este usuário (a Central grava "nq:<servidor>:<usuário>").
func (t Ticket) OwnedBy(id string) bool {
	return id != "" && strings.HasPrefix(t.Requester.ID, "nq:") && strings.HasSuffix(t.Requester.ID, ":"+id)
}

// Message é uma mensagem da conversa.
type Message struct {
	From        string       `json:"autor_tipo"` // cliente | equipe
	Author      string       `json:"autor_nome"`
	Body        string       `json:"corpo"`
	Created     time.Time    `json:"criado_em"`
	Attachments []Attachment `json:"anexos"`
}

// Attachment é um arquivo anexado.
type Attachment struct {
	Name string `json:"nome"`
	Size int64  `json:"tamanho"`
	URL  string `json:"download_url"`
}

// NewTicket são os dados de abertura.
type NewTicket struct {
	Subject, Category, Message string
	Files                      []string // ids devolvidos por Upload
	Context                    map[string]any
}

// Desk é o atendimento: a Central de verdade ou a simulação do modo demonstração.
type Desk interface {
	List(ctx context.Context, u User) ([]Ticket, error)
	Get(ctx context.Context, u User, id string) (Ticket, error)
	Open(ctx context.Context, u User, t NewTicket) (id string, err error)
	Reply(ctx context.Context, u User, id, body string, files []string) error
	Close(ctx context.Context, u User, id string, score int, comment string) error
	Rate(ctx context.Context, u User, id string, score int, comment string) error
	Upload(ctx context.Context, u User, name, mime string, size int64, r io.Reader) (string, error)
}

// priorities: a prioridade sai do assunto, não da pressa de quem abre.
var priorities = map[string]string{"duvida": "baixa", "solicitacao": "media", "financeiro": "media", "bug": "alta"}

// Central é o atendimento de verdade.
type Central struct {
	URL, Key  string
	IDFile    string // identificação desta instalação, criada no primeiro uso
	Client    *http.Client
	Transfers *http.Client // envio dos anexos (prazo maior)

	mu sync.Mutex
	id string
}

// NewCentral devolve nil quando falta o endereço ou a chave (suporte desligado).
func NewCentral(url, key, idFile string) Desk {
	if url == "" || key == "" {
		return nil
	}
	return &Central{URL: strings.TrimRight(url, "/"), Key: key, IDFile: idFile,
		Client: &http.Client{Timeout: 20 * time.Second}, Transfers: &http.Client{Timeout: 5 * time.Minute}}
}

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (c *Central) installID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.id == "" {
		if b, err := os.ReadFile(c.IDFile); err == nil {
			c.id = strings.TrimSpace(string(b))
		}
	}
	if c.id == "" {
		c.id = random(16)
		_ = os.WriteFile(c.IDFile, []byte(c.id+"\n"), 0o600)
	}
	return c.id
}

func hash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func (c *Central) call(ctx context.Context, action string, u User, in map[string]any, out any) error {
	if in == nil {
		in = map[string]any{}
	}
	in["install_id"], in["usuario"] = c.installID(), u
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	path := "/agent/v1/support/" + action
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	ts, nonce := strconv.FormatInt(time.Now().Unix(), 10), random(16)
	mac := hmac.New(sha256.New, []byte(c.Key))
	fmt.Fprintf(mac, "POST\n%s\n%s\n%s\n%s", path, ts, nonce, hash(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-NQ-Key-Id", hash([]byte(c.Key))[:16])
	req.Header.Set("X-NQ-Timestamp", ts)
	req.Header.Set("X-NQ-Nonce", nonce)
	req.Header.Set("X-NQ-Signature", hex.EncodeToString(mac.Sum(nil)))
	res, err := c.Client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if res.StatusCode/100 == 2 {
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("%w: resposta inesperada: %v", ErrUnavailable, err)
		}
		return nil
	}
	return replyError(res.StatusCode, raw)
}

// replyError traduz a recusa: só as mensagens escritas para o cliente (400, 409, 413, 422) vão para a tela.
func replyError(code int, raw []byte) error {
	var e struct {
		Erro struct {
			Mensagem string `json:"mensagem"`
		} `json:"erro"`
	}
	_ = json.Unmarshal(raw, &e)
	detail := fmt.Errorf("a Central respondeu %d: %.300s", code, raw)
	switch code {
	case http.StatusNotFound:
		return fmt.Errorf("%w: %v", ErrNotFound, detail)
	case http.StatusTooManyRequests:
		return &aviso.Erro{Texto: "muitos pedidos ao suporte em pouco tempo; aguarde um minuto", Causa: detail}
	case http.StatusBadRequest, http.StatusConflict, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		if e.Erro.Mensagem != "" {
			return &aviso.Erro{Texto: e.Erro.Mensagem, Causa: detail}
		}
	}
	return fmt.Errorf("%w: %v", ErrUnavailable, detail)
}

// maxPages limita a leitura da lista (100 chamados por página).
const maxPages = 5

func (c *Central) List(ctx context.Context, u User) ([]Ticket, error) {
	var all []Ticket
	cursor := ""
	for range maxPages {
		in := map[string]any{"limite": 100}
		if cursor != "" {
			in["cursor"] = cursor
		}
		var out struct {
			Data []Ticket `json:"dados"`
			Next *string  `json:"proximo_cursor"`
		}
		if err := c.call(ctx, "listar", u, in, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Data...)
		if out.Next == nil || *out.Next == "" {
			break
		}
		cursor = *out.Next
	}
	return all, nil
}

func (c *Central) Get(ctx context.Context, u User, id string) (t Ticket, err error) {
	err = c.call(ctx, "ver", u, map[string]any{"id": id}, &t)
	return t, err
}

func (c *Central) Open(ctx context.Context, u User, t NewTicket) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	err := c.call(ctx, "abrir", u, map[string]any{"assunto": t.Subject, "categoria": t.Category, "prioridade": priorities[t.Category],
		"mensagem": t.Message, "anexos": ids(t.Files), "contexto": t.Context}, &out)
	return out.ID, err
}

func (c *Central) Reply(ctx context.Context, u User, id, body string, files []string) error {
	return c.call(ctx, "responder", u, map[string]any{"id": id, "corpo": body, "anexos": ids(files)}, nil)
}

func (c *Central) Close(ctx context.Context, u User, id string, score int, comment string) error {
	return c.call(ctx, "finalizar", u, map[string]any{"id": id, "nota": score, "comentario": comment}, nil)
}

func (c *Central) Rate(ctx context.Context, u User, id string, score int, comment string) error {
	return c.call(ctx, "avaliar", u, map[string]any{"id": id, "nota": score, "comentario": comment}, nil)
}

func ids(f []string) []string {
	if f == nil {
		return []string{}
	}
	return f
}

// Upload pede um endereço de envio e manda o arquivo direto para ele.
func (c *Central) Upload(ctx context.Context, u User, name, mime string, size int64, r io.Reader) (string, error) {
	var out struct {
		ID      string            `json:"anexo_id"`
		URL     string            `json:"upload_url"`
		Method  string            `json:"metodo"`
		Headers map[string]string `json:"cabecalhos"`
	}
	if err := c.call(ctx, "anexo", u, map[string]any{"nome": name, "mime": mime, "tamanho": size}, &out); err != nil {
		return "", err
	}
	if p, err := url.Parse(out.URL); err != nil || p.Host == "" || (p.Scheme != "https" && p.Scheme != "http") {
		return "", fmt.Errorf("%w: endereço de anexo inválido", ErrUnavailable)
	}
	if out.Method == "" {
		out.Method = http.MethodPut
	}
	req, err := http.NewRequestWithContext(ctx, out.Method, out.URL, r)
	if err != nil {
		return "", err
	}
	req.ContentLength = size
	for k, v := range out.Headers {
		req.Header.Set(k, v)
	}
	res, err := c.Transfers.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: anexo: %v", ErrUnavailable, err)
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return "", fmt.Errorf("%w: o anexo não foi aceito (%d): %s", ErrUnavailable, res.StatusCode, b)
	}
	return out.ID, nil
}
