package auth

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// Admins guarda quais usuários do Samba também são administradores do painel.
// O administrador do 1º acesso (admin.json) é sempre administrador e não entra nesta lista.
type Admins struct {
	path string
	mu   sync.RWMutex
	set  map[string]bool
}

type adminsFile struct {
	Admins []string `json:"admins"`
}

// LoadAdmins lê o arquivo (ausente = nenhum usuário do Samba é administrador).
func LoadAdmins(path string) (*Admins, error) {
	a := &Admins{path: path, set: map[string]bool{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return a, nil
	}
	if err != nil {
		return nil, err
	}
	var f adminsFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	for _, u := range f.Admins {
		a.set[u] = true
	}
	return a, nil
}

// Is diz se o usuário do Samba é administrador.
func (a *Admins) Is(user string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.set[user]
}

// List devolve os administradores em ordem.
func (a *Admins) List() []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var out []string
	for u := range a.set {
		out = append(out, u)
	}
	sort.Strings(out)
	return out
}

// Set marca ou desmarca e grava o arquivo (troca atômica, 0600).
func (a *Admins) Set(user string, admin bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	old := a.set[user]
	if admin {
		a.set[user] = true
	} else {
		delete(a.set, user)
	}
	if err := a.save(); err != nil {
		if old {
			a.set[user] = true
		} else {
			delete(a.set, user)
		}
		return err
	}
	return nil
}

func (a *Admins) save() error {
	f := adminsFile{Admins: []string{}}
	for u := range a.set {
		f.Admins = append(f.Admins, u)
	}
	sort.Strings(f.Admins)
	return writeJSON(a.path, f)
}

// writeJSON grava v em path com troca atômica e permissão 0600.
func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*.json") // CreateTemp já cria com 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
