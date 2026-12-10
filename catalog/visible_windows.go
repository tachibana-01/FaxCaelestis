package catalog

import (
	"io/fs"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

var finalName = syscall.NewLazyDLL("kernel32.dll").NewProc("GetFinalPathNameByHandleW")

// Windows can resolve an 8.3 alias to a reserved staging file or directory.
// Check the normalized name of the actual handle, including its ancestors.
func visibleHandle(f *os.File) error {
	const volumeNameNone = 4
	buf := make([]uint16, 512)
	for {
		n, _, _ := finalName.Call(f.Fd(), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), volumeNameNone)
		runtime.KeepAlive(f)
		if n == 0 || n > 32768 {
			return ErrUnavailable
		}
		if int(n) < len(buf) {
			if reservedPath(syscall.UTF16ToString(buf[:n])) {
				return fs.ErrNotExist
			}
			return nil
		}
		buf = make([]uint16, n)
	}
}
