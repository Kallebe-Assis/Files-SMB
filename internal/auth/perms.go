package auth

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"sync"
)

// Perm é o que um usuário comum pode fazer com arquivos pelo painel (administradores podem tudo).
type Perm struct {
	Upload bool `json:"enviar"`
	Delete bool `json:"excluir"`
}

// Perms guarda as permissões por usuário do Samba. Quem não está no arquivo não tem nenhuma.
type Perms struct {
	path string
	mu   sync.RWMutex
	set  map[string]Perm
}

// LoadPerms lê o arquivo (ausente = ninguém tem permissão).
func LoadPerms(path string) (*Perms, error) {
	p := &Perms{path: path, set: map[string]Perm{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &p.set); err != nil {
		return nil, err
	}
	if p.set == nil {
		p.set = map[string]Perm{}
	}
	return p, nil
}

// Get devolve as permissões do usuário.
func (p *Perms) Get(user string) Perm {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.set[user]
}

// Set troca as permissões do usuário e grava o arquivo.
func (p *Perms) Set(user string, v Perm) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	next := map[string]Perm{}
	for u, x := range p.set {
		next[u] = x
	}
	if v == (Perm{}) {
		delete(next, user)
	} else {
		next[user] = v
	}
	if err := writeJSON(p.path, next); err != nil {
		return err
	}
	p.set = next
	return nil
}
