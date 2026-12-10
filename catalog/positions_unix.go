//go:build linux

package catalog

import (
	"os"
	"syscall"
)

func positionSpelling(path string) (string, error) { return path, nil }

func positionLink(info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }
func positionSingleLink(_ *os.File, info os.FileInfo) bool {
	return info.Sys().(*syscall.Stat_t).Nlink == 1
}
func lockPositions(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
