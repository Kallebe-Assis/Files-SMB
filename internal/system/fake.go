package system

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/smbconf"
)

// Fake simula o servidor para o modo demonstração (roda até no Windows).
// O smb.conf é um arquivo local; usuários, pastas e serviço ficam em memória.
type Fake struct {
	ConfPath string

	mu    sync.Mutex
	users map[string]bool // nome -> bloqueado
	pw    map[string]string
	FSDir string // pastas simuladas dos compartilhamentos
	smbd  string
	upd   time.Time // início da atualização simulada
	updV  string

	Groups map[string][]string // grupo -> usuários (testes)
}

// NewFake cria a simulação com alguns usuários; os arquivos dos compartilhamentos ficam em fsDir.
func NewFake(confPath, fsDir string) *Fake {
	return &Fake{ConfPath: confPath, FSDir: fsDir, users: map[string]bool{"joao": false, "maria": false, "estagiario": true}, pw: map[string]string{}, smbd: "active"}
}

func (f *Fake) ServiceStatus(context.Context) ServiceState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return ServiceState{Smbd: f.smbd, Nmbd: "inactive"}
}

func (f *Fake) ServiceAction(_ context.Context, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch action {
	case "start", "restart", "reload":
		f.smbd = "active"
	case "stop":
		f.smbd = "inactive"
	default:
		return fmt.Errorf("ação inválida: %s", action)
	}
	return nil
}

func (f *Fake) ReadConfig(context.Context) ([]byte, error) { return os.ReadFile(f.ConfPath) }

// ValidateConfig imita o testparm: confere se cada compartilhamento tem path.
func (f *Fake) ValidateConfig(_ context.Context, content []byte) (string, error) {
	d, err := smbconf.Parse(bytes.NewReader(content))
	if err != nil {
		return "", err
	}
	for _, s := range d.Sections() {
		switch strings.ToLower(s.Name()) {
		case "global", "homes", "printers", "print$":
			continue
		}
		if _, ok := s.Get("path", "directory"); !ok {
			msg := fmt.Sprintf("testparm (demo): o compartilhamento [%s] não tem path", s.Name())
			return msg, &CommandError{Output: msg}
		}
	}
	return "Load smb config files from smb.conf.new\nLoaded services file OK. (demo)", nil
}

func (f *Fake) ApplyConfig(ctx context.Context, content []byte) (string, error) {
	out, err := f.ValidateConfig(ctx, content)
	if err != nil {
		return out, err
	}
	if old, err := os.ReadFile(f.ConfPath); err == nil {
		_ = os.WriteFile(f.ConfPath+".bak", old, 0o644)
	}
	return out, os.WriteFile(f.ConfPath, content, 0o644)
}

func (f *Fake) ListUsers(context.Context) ([]User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []User
	for n, d := range f.users {
		out = append(out, User{Name: n, Disabled: d})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (f *Fake) AddUser(_ context.Context, name, pw string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.users[name]; ok {
		return &CommandError{Output: "usuário já existe"}
	}
	f.users[name] = false
	f.pw[name] = pw
	return nil
}

func (f *Fake) SetPassword(_ context.Context, name, pw string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.users[name]; !ok {
		return &CommandError{Output: "usuário não encontrado"}
	}
	f.pw[name] = pw
	return nil
}

// CheckPassword do demo: os usuários de exemplo usam a senha "demo1234".
func (f *Fake) CheckPassword(_ context.Context, name, pw string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	disabled, ok := f.users[name]
	want, has := f.pw[name]
	if !has {
		want = "demo1234"
	}
	if !ok || disabled || pw != want {
		return &CommandError{Output: "Usuário ou senha incorretos."}
	}
	return nil
}

func (f *Fake) InGroup(user, group string) bool { return slices.Contains(f.Groups[group], user) }

func (f *Fake) SetUserEnabled(_ context.Context, name string, enabled bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.users[name] = !enabled
	return nil
}

func (f *Fake) DeleteUser(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.users, name)
	return nil
}

func (f *Fake) MakeDir(_ context.Context, path string) error {
	return os.MkdirAll(f.FSRoot(path), 0o755)
}

func (f *Fake) PathState(path string) PathInfo {
	st, err := os.Stat(f.FSRoot(path))
	return PathInfo{State: statePath(st, err)}
}

// FSRoot: no demo, /mnt/storage/x vira demo-data/fs/mnt/storage/x.
func (f *Fake) FSRoot(path string) string {
	return filepath.Join(f.FSDir, filepath.FromSlash(strings.TrimPrefix(path, "/")))
}

func (f *Fake) DiskUsage(path string) (uint64, uint64, error) {
	if f.MountPoint(path) == "/" {
		return 32 << 30, 19 << 30, nil
	}
	return 2 << 40, 1240 << 30, nil
}

// MountPoint do demo: /mnt/storage é um disco de dados; o resto fica no disco do sistema.
func (f *Fake) MountPoint(path string) string {
	if path == "/mnt/storage" || strings.HasPrefix(path, "/mnt/storage/") {
		return "/mnt/storage"
	}
	return "/"
}

// StartUpdate do demo só simula o andamento (nada é baixado nem instalado).
func (f *Fake) StartUpdate(_ context.Context, version, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.upd, f.updV = time.Now(), version
	return nil
}

func (f *Fake) UpdateLog(context.Context) (bool, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.upd.IsZero() {
		return false, "", nil
	}
	lines := []string{"::alvo:: " + f.updV, "::step:: Obtendo o pacote", "::ok:: pacote íntegro (gzip -t)", "::step:: Cópia de segurança",
		"::ok:: versão atual salva", "::step:: Trocando os arquivos (simulado)", "::ok:: painel iniciado", "::fim:: 0"}
	n := int(time.Since(f.upd)/time.Second) + 1
	if n >= len(lines) {
		return false, strings.Join(lines, "\n"), nil
	}
	return true, strings.Join(lines[:n], "\n"), nil
}
