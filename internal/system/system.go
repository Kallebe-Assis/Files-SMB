// Package system executa as ações no Linux. O painel roda sem privilégios e
// tudo que precisa de root passa pelo helper, chamado via sudo.
package system

import (
	"context"
	"strings"
)

// ServiceState guarda o estado dos serviços (saída do systemctl is-active).
type ServiceState struct {
	Smbd string
	Nmbd string
}

// User é um usuário da base do Samba.
type User struct {
	Name     string
	Disabled bool
}

// System é tudo que o painel faz fora do próprio processo.
type System interface {
	ServiceStatus(ctx context.Context) ServiceState
	ServiceAction(ctx context.Context, action string) error
	ReadConfig(ctx context.Context) ([]byte, error)
	ValidateConfig(ctx context.Context, content []byte) (string, error)
	ApplyConfig(ctx context.Context, content []byte) (string, error)
	ListUsers(ctx context.Context) ([]User, error)
	AddUser(ctx context.Context, name, password string) error
	SetPassword(ctx context.Context, name, password string) error
	SetUserEnabled(ctx context.Context, name string, enabled bool) error
	DeleteUser(ctx context.Context, name string) error
	MakeDir(ctx context.Context, path string) error
	PathExists(path string) (exists, isDir bool)
	DiskUsage(path string) (total, free uint64, err error)
}

// CommandError carrega a saída do comando que falhou.
type CommandError struct {
	Output string
	Err    error
}

func (e *CommandError) Error() string {
	if e.Output != "" {
		return e.Output
	}
	return e.Err.Error()
}

// ParsePdbedit lê a saída de "pdbedit -L -v".
func ParsePdbedit(out string) []User {
	var users []User
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "Unix username":
			users = append(users, User{Name: v})
		case "Account Flags":
			if n := len(users); n > 0 {
				users[n-1].Disabled = strings.Contains(v, "D")
			}
		}
	}
	return users
}
