package system

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Kallebe-Assis/Files-SMB/internal/aviso"
)

// Real executa os comandos de verdade num Debian com Samba.
type Real struct {
	HelperPath  string // /opt/quasarfiles/bin/qf-helper
	StagingPath string // /var/lib/quasarfiles/staging/smb.conf.new
	ConfPath    string // /etc/samba/smb.conf

	mu sync.Mutex // um smb.conf em preparo por vez
}

func run(ctx context.Context, stdin string, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	text := strings.TrimSpace(out.String())
	if err != nil {
		cmdErr := &CommandError{Output: text, Err: err}
		// O helper marca com "::msg::" o que foi escrito para a pessoa ler; o resto é detalhe técnico.
		for _, l := range strings.Split(text, "\n") {
			if msg, ok := strings.CutPrefix(l, "::msg:: "); ok {
				return text, &aviso.Erro{Texto: msg, Causa: cmdErr}
			}
		}
		return text, cmdErr
	}
	return text, nil
}

func (r *Real) helper(ctx context.Context, stdin string, args ...string) (string, error) {
	return run(ctx, stdin, "sudo", append([]string{"-n", r.HelperPath}, args...)...)
}

func isActive(ctx context.Context, unit string) string {
	out, _ := run(ctx, "", "systemctl", "is-active", unit)
	if out == "" {
		return "desconhecido"
	}
	return strings.Fields(out)[0]
}

func (r *Real) ServiceStatus(ctx context.Context) ServiceState {
	return ServiceState{Smbd: isActive(ctx, "smbd"), Nmbd: isActive(ctx, "nmbd")}
}

func (r *Real) ServiceAction(ctx context.Context, action string) error {
	switch action {
	case "start", "stop", "restart", "reload":
	default:
		return fmt.Errorf("ação inválida: %s", action)
	}
	_, err := r.helper(ctx, "", "service", action)
	return err
}

func (r *Real) ReadConfig(ctx context.Context) ([]byte, error) { return os.ReadFile(r.ConfPath) }

// stage grava o novo conteúdo na área de preparo (criando o arquivo do zero,
// para nunca seguir um link simbólico).
func (r *Real) stage(content []byte) error {
	_ = os.Remove(r.StagingPath)
	f, err := os.OpenFile(r.StagingPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(content); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func (r *Real) ValidateConfig(ctx context.Context, content []byte) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.stage(content); err != nil {
		return "", err
	}
	return r.helper(ctx, "", "validate")
}

func (r *Real) ApplyConfig(ctx context.Context, content []byte) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.stage(content); err != nil {
		return "", err
	}
	return r.helper(ctx, "", "apply")
}

func (r *Real) ListUsers(ctx context.Context) ([]User, error) {
	out, err := r.helper(ctx, "", "listusers")
	if err != nil {
		return nil, err
	}
	users := ParsePdbedit(out)
	sort.Slice(users, func(i, j int) bool { return users[i].Name < users[j].Name })
	return users, nil
}

func (r *Real) AddUser(ctx context.Context, name, password string) error {
	_, err := r.helper(ctx, password+"\n", "adduser", name)
	return err
}

func (r *Real) SetPassword(ctx context.Context, name, password string) error {
	_, err := r.helper(ctx, password+"\n", "passwd", name)
	return err
}

func (r *Real) SetUserEnabled(ctx context.Context, name string, enabled bool) error {
	action := "disable"
	if enabled {
		action = "enable"
	}
	_, err := r.helper(ctx, "", action, name)
	return err
}

func (r *Real) DeleteUser(ctx context.Context, name string) error {
	_, err := r.helper(ctx, "", "deluser", name)
	return err
}

func (r *Real) MakeDir(ctx context.Context, path string) error {
	_, err := r.helper(ctx, "", "mkdir", path)
	return err
}

func (r *Real) PathState(path string) PathInfo {
	st, err := os.Stat(path)
	info := PathInfo{State: statePath(st, err)}
	if info.State == PathOK {
		info.SystemDisk = onSystemDisk(path)
	}
	return info
}

func (r *Real) FSRoot(path string) string { return path }

func (r *Real) DiskUsage(path string) (uint64, uint64, error) { return diskUsage(path) }

func (r *Real) CheckPassword(ctx context.Context, name, password string) error {
	_, err := r.helper(ctx, password+"\n", "auth", name)
	return err
}

func (r *Real) InGroup(name, group string) bool {
	u, err := user.Lookup(name)
	if err != nil {
		return false
	}
	g, err := user.LookupGroup(group)
	if err != nil {
		return false
	}
	ids, err := u.GroupIds()
	return err == nil && slices.Contains(ids, g.Gid)
}

func (r *Real) MountPoint(path string) string { return mountPoint(path) }

func (r *Real) StartUpdate(ctx context.Context, version, commit string) error {
	_, err := r.helper(ctx, "", "update-start", version, commit)
	return err
}

// maintenanceFile é criado pelo atualizar.sh. Um arquivo esquecido (servidor desligado no meio) deixa de valer sozinho.
const maintenanceFile = "/run/quasarfiles-manutencao"

func (r *Real) Maintenance() (string, bool) {
	st, err := os.Stat(maintenanceFile)
	if err != nil || time.Since(st.ModTime()) > 5*time.Minute {
		return "", false
	}
	b, _ := os.ReadFile(maintenanceFile)
	return strings.TrimSpace(string(b)), true
}

func (r *Real) StartBackup(ctx context.Context, withFiles bool, dest string) error {
	args := []string{"backup-start", "config"}
	if withFiles {
		args[1] = "arquivos"
	}
	if dest != "" {
		args = append(args, dest)
	}
	_, err := r.helper(ctx, "", args...)
	return err
}

func (r *Real) StartUninstall(ctx context.Context, mode, phrase string) error {
	_, err := r.helper(ctx, "", "uninstall-start", mode, phrase)
	return err
}

func (r *Real) JobLog(ctx context.Context, job string) (bool, string, error) {
	out, err := r.helper(ctx, "", job+"-status")
	if err != nil {
		return false, "", err
	}
	state, log, _ := strings.Cut(out, "\n")
	return state == "estado=rodando", log, nil
}
