//go:build linux

package exchange

import (
	"os"
	"syscall"
)

func lockState(f *os.File) error                 { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }
func singleLink(_ *os.File, st os.FileInfo) bool { return st.Sys().(*syscall.Stat_t).Nlink == 1 }
