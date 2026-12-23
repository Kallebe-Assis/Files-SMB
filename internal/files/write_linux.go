package files

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

const canChmodDir = true

func gidOf(st fs.FileInfo) int {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return int(s.Gid)
	}
	return -1
}

func setTime(f *os.File, t time.Time) {
	tv := syscall.NsecToTimeval(t.UnixNano())
	_ = syscall.Futimes(int(f.Fd()), []syscall.Timeval{tv, tv})
}

func crossDevice(err error) bool { return errors.Is(err, syscall.EXDEV) }

// Número da chamada renameat2 (não existe no pacote syscall).
var sysRenameat2 = map[string]uintptr{"amd64": 316, "arm64": 276}[runtime.GOARCH]

// rename troca o nome entre duas pastas já abertas, então nenhum atalho desvia o caminho. Sem replace, o
// próprio kernel recusa se o destino existir (RENAME_NOREPLACE), mesmo que alguém o crie no mesmo instante.
func rename(from *os.Root, a string, to *os.Root, b string, replace bool) error {
	da, err := from.Open(path.Dir(a))
	if err != nil {
		return err
	}
	defer da.Close()
	db, err := to.Open(path.Dir(b))
	if err != nil {
		return err
	}
	defer db.Close()
	na, nb := path.Base(a), path.Base(b)
	if !replace {
		if sysRenameat2 != 0 {
			pa, err := syscall.BytePtrFromString(na)
			if err != nil {
				return err
			}
			pb, err := syscall.BytePtrFromString(nb)
			if err != nil {
				return err
			}
			_, _, e := syscall.Syscall6(sysRenameat2, da.Fd(), uintptr(unsafe.Pointer(pa)), db.Fd(), uintptr(unsafe.Pointer(pb)), 1, 0)
			if e == 0 {
				return nil
			}
			if e != syscall.ENOSYS && e != syscall.EINVAL {
				return e
			}
		}
		// Sistema de arquivos sem suporte ao NOREPLACE (ZFS antigo, alguns de rede): confere antes.
		if _, err := to.Lstat(b); err == nil {
			return fs.ErrExist
		}
	}
	return syscall.Renameat(int(da.Fd()), na, int(db.Fd()), nb)
}
