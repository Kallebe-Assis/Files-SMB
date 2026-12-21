//go:build !linux

package system

import "errors"

func diskUsage(string) (uint64, uint64, error) {
	return 0, 0, errors.New("disponível apenas no Linux")
}

func onSystemDisk(string) bool { return false }
func mountPoint(string) string { return "" }
