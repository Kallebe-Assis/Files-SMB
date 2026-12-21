//go:build linux

package system

import "syscall"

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
