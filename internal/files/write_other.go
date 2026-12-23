//go:build !linux

package files

import (
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Fora do Linux o painel só roda no modo demonstração.

const canChmodDir = false

func gidOf(fs.FileInfo) int       { return -1 }
func setTime(*os.File, time.Time) {}
func crossDevice(error) bool      { return false }

func rename(from *os.Root, a string, to *os.Root, b string, replace bool) error {
	if !replace {
		if _, err := to.Lstat(b); err == nil {
			return fs.ErrExist
		}
	}
	return os.Rename(filepath.Join(from.Name(), filepath.FromSlash(a)), filepath.Join(to.Name(), filepath.FromSlash(b)))
}
