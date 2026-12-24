package support

import (
	"context"
	"io"
	"strconv"
	"sync"
	"time"
)

// Demo guarda os chamados em memória (modo demonstração e testes): nada sai do computador.
type Demo struct {
	mu      sync.Mutex
	tickets []*Ticket
	files   map[string]Attachment
	Down    bool // simula o suporte fora do ar
}

// NewDemo começa com um chamado respondido, do usuário owner.
func NewDemo(owner User) *Demo {
	d := &Demo{files: map[string]Attachment{}}
	now := time.Now()
	t := d.add(owner, "A pasta de rede ficou lenta à tarde", "duvida", "Por volta das 15h, abrir a pasta Projetos levou quase um minuto. Hoje já voltou ao normal.", now.Add(-26*time.Hour), nil)
	t.Messages = append(t.Messages, Message{From: "equipe", Author: "Suporte", Created: now.Add(-2 * time.Hour),
		Body: "Olá! Verificamos e o disco estava ocupado com um backup nesse horário.\nMudamos o backup para a madrugada. Pode confirmar se hoje à tarde ficou normal?"})
	t.Status, t.Unread, t.Updated = "aguardando_cliente", 1, now.Add(-2*time.Hour)
	r := d.add(owner, "Criar uma pasta para o financeiro", "solicitacao", "Precisamos de uma pasta só para duas pessoas.", now.Add(-9*24*time.Hour), nil)
	r.Messages = append(r.Messages, Message{From: "equipe", Author: "Suporte", Body: "Pasta criada e testada com os dois usuários.", Created: now.Add(-8 * 24 * time.Hour)})
	r.Status, r.Updated = "resolvido", now.Add(-8*24*time.Hour)
	return d
}

func (d *Demo) add(u User, subject, cat, body string, at time.Time, files []string) *Ticket {
	t := &Ticket{ID: "00000000-0000-4000-8000-" + strconv.Itoa(100000000000+len(d.tickets)), Number: 101 + len(d.tickets), Subject: subject,
		Category: cat, Status: "aberto", Created: at, Updated: at}
	t.Requester.ID, t.Requester.Name = "nq:demo:"+u.ID, u.Name
	t.Messages = []Message{{From: "cliente", Author: u.Name, Body: body, Created: at, Attachments: d.attach(files)}}
	d.tickets = append(d.tickets, t)
	return t
}

func (d *Demo) attach(ids []string) (out []Attachment) {
	for _, id := range ids {
		out = append(out, d.files[id])
	}
	return
}

func (d *Demo) find(id string) (*Ticket, error) {
	if d.Down {
		return nil, ErrUnavailable
	}
	for _, t := range d.tickets {
		if t.ID == id {
			return t, nil
		}
	}
	return nil, ErrNotFound
}

func (d *Demo) List(context.Context, User) ([]Ticket, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.Down {
		return nil, ErrUnavailable
	}
	var out []Ticket
	for _, t := range d.tickets {
		out = append(out, *t)
	}
	return out, nil
}

func (d *Demo) Get(_ context.Context, _ User, id string) (Ticket, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, err := d.find(id)
	if err != nil {
		return Ticket{}, err
	}
	t.Unread = 0
	return *t, nil
}

func (d *Demo) Open(_ context.Context, u User, n NewTicket) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.Down {
		return "", ErrUnavailable
	}
	return d.add(u, n.Subject, n.Category, n.Message, time.Now(), n.Files).ID, nil
}

func (d *Demo) Reply(_ context.Context, u User, id, body string, files []string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, err := d.find(id)
	if err != nil {
		return err
	}
	t.Messages = append(t.Messages, Message{From: "cliente", Author: u.Name, Body: body, Created: time.Now(), Attachments: d.attach(files)})
	t.Status, t.Updated = "em_atendimento", time.Now()
	return nil
}

func (d *Demo) Close(ctx context.Context, u User, id string, score int, comment string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, err := d.find(id)
	if err != nil {
		return err
	}
	t.Status, t.Updated = "fechado", time.Now()
	d.rate(t, score, comment)
	return nil
}

func (d *Demo) rate(t *Ticket, score int, comment string) {
	if score > 0 {
		t.Rating = &struct {
			Score   int    `json:"nota"`
			Comment string `json:"comentario"`
		}{score, comment}
	}
}

func (d *Demo) Rate(_ context.Context, _ User, id string, score int, comment string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, err := d.find(id)
	if err == nil {
		d.rate(t, score, comment)
	}
	return err
}

func (d *Demo) Upload(_ context.Context, _ User, name, _ string, _ int64, r io.Reader) (string, error) {
	n, err := io.Copy(io.Discard, r)
	if err != nil {
		return "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.Down {
		return "", ErrUnavailable
	}
	id := "anexo-" + strconv.Itoa(len(d.files)+1)
	d.files[id] = Attachment{Name: name, Size: n}
	return id, nil
}
