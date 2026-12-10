package publish

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
)

func Rename(src, dst string) error {
	err := unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
	if err == nil {
		return nil
	}
	if !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.EOPNOTSUPP) {
		return err
	}
	fi, statErr := os.Lstat(src)
	if statErr != nil {
		return statErr
	}
	if !fi.Mode().IsRegular() {
		return err
	}
	if linkErr := os.Link(src, dst); linkErr != nil {
		return linkErr
	}
	// Publication succeeded. The caller also cleans its private staging area.
	_ = os.Remove(src)
	return nil
}
