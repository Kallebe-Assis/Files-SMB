// Package system executa as ações no Linux. O painel roda sem privilégios e
// tudo que precisa de root passa pelo helper, chamado via sudo.
package system

import (
	"context"
	"errors"
	"io/fs"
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
	// CheckPassword confere usuário e senha do Samba (login no painel). nil = senha certa.
	CheckPassword(ctx context.Context, name, password string) error
	// InGroup diz se o usuário faz parte do grupo Linux (entradas "@grupo" do smb.conf).
	InGroup(user, group string) bool
	SetUserEnabled(ctx context.Context, name string, enabled bool) error
	DeleteUser(ctx context.Context, name string) error
	MakeDir(ctx context.Context, path string) error
	// PathState diz se a pasta do compartilhamento existe e se o painel consegue lê-la.
	PathState(path string) PathInfo
	// FSRoot é a pasta real no disco que corresponde ao caminho do compartilhamento
	// (no modo demonstração aponta para demo-data/fs).
	FSRoot(path string) string
	DiskUsage(path string) (total, free uint64, err error)
	// MountPoint é onde o disco que contém path está montado ("/" = disco do sistema; "" = desconhecido).
	MountPoint(path string) string
	// StartUpdate dispara o atualizar.sh (como root, fora do serviço do painel) para a versão publicada.
	StartUpdate(ctx context.Context, version, commit string) error
	// Maintenance diz se o atualizar.sh está trocando a versão agora (e para qual).
	Maintenance() (version string, on bool)
	// StartBackup gera o backup no servidor, com ou sem os arquivos compartilhados. dest vazio = pasta padrão.
	StartBackup(ctx context.Context, withFiles bool, dest string) error
	// StartUninstall remove o painel. mode: "simples", "completa" ou "arquivos" (esvazia também as pastas
	// compartilhadas); phrase é a frase digitada, conferida de novo pelo helper.
	StartUninstall(ctx context.Context, mode, phrase string) error
	// JobLog devolve se o trabalho está rodando e a saída da última vez ("" = nunca rodou).
	JobLog(ctx context.Context, job string) (running bool, log string, err error)
}

// Trabalhos que rodam como root, fora do serviço do painel.
const (
	JobUpdate    = "update"
	JobBackup    = "backup"
	JobUninstall = "uninstall"
)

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

// Estados de uma pasta de compartilhamento.
const (
	PathOK      = "ok"
	PathMissing = "missing"
	PathNotDir  = "notdir"
	PathDenied  = "denied"
)

// PathInfo descreve a pasta de um compartilhamento.
type PathInfo struct {
	State string
	// SystemDisk: a pasta está no mesmo disco do sistema (/), não num disco montado.
	SystemDisk bool
}

// statePath traduz o resultado de os.Stat; usado pelas implementações Real e Fake.
func statePath(st interface{ IsDir() bool }, err error) string {
	switch {
	case err == nil && st.IsDir():
		return PathOK
	case err == nil:
		return PathNotDir
	case isPermission(err):
		return PathDenied
	default:
		return PathMissing
	}
}

func isPermission(err error) bool { return errors.Is(err, fs.ErrPermission) }
