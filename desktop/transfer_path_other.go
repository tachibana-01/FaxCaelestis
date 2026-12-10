//go:build !windows

package desktop

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

func transferLink(fi os.FileInfo) bool { return fi.Mode()&os.ModeSymlink != 0 }
func transferFileStamp(path string) (*transferTarget, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	id := info.Sys().(*syscall.Stat_t)
	return &transferTarget{info.Size(), info.ModTime(), fmt.Sprintf("%x:%x", id.Dev, id.Ino)}, nil
}
