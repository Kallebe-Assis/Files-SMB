//go:build linux

package system

import (
	"path/filepath"
	"syscall"
)

func diskUsage(path string) (total, free uint64, err error) {
	var st syscall.Statfs_t
	if err = syscall.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	bs := uint64(st.Bsize)
	return st.Blocks * bs, st.Bavail * bs, nil
}

// onSystemDisk diz se path está no mesmo sistema de arquivos da raiz (/).
// Num LXC, isso indica que o disco de dados (mp0/mp1) não está montado ali.
func onSystemDisk(path string) bool {
	var a, b syscall.Stat_t
	if syscall.Stat(path, &a) != nil || syscall.Stat("/", &b) != nil {
		return false
	}
	return a.Dev == b.Dev
}

// mountPoint sobe as pastas até achar onde o sistema de arquivos muda (o ponto de montagem).
func mountPoint(path string) string {
	var st syscall.Stat_t
	if syscall.Stat(path, &st) != nil {
		return ""
	}
	cur := filepath.Clean(path)
	for cur != "/" {
		parent := filepath.Dir(cur)
		var pst syscall.Stat_t
		if syscall.Stat(parent, &pst) != nil || pst.Dev != st.Dev {
			return cur
		}
		cur = parent
	}
	return "/"
}
