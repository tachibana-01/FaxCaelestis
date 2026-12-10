package catalog

import (
	"golang.org/x/sys/windows"
	"os"
	"syscall"
)

func positionLink(info os.FileInfo) bool {
	attrs, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || attrs.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
func creationTime(info os.FileInfo) int64 {
	if attrs, ok := info.Sys().(*syscall.Win32FileAttributeData); ok && attrs.CreationTime != (syscall.Filetime{}) {
		return attrs.CreationTime.Nanoseconds() / 1_000_000
	}
	return 0
}
func positionSingleLink(f *os.File, _ os.FileInfo) bool {
	var info windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) == nil && info.NumberOfLinks == 1
}

// Use the long spelling for overlap comparisons. Explorer and other callers
// may select the same directory through either its long or its 8.3 name.
func positionSpelling(path string) (string, error) {
	ptr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, 260)
	for {
		n, err := syscall.GetLongPathName(ptr, &buf[0], uint32(len(buf)))
		if err != nil {
			return "", err
		}
		if n < uint32(len(buf)) {
			return syscall.UTF16ToString(buf[:n]), nil
		}
		buf = make([]uint16, n+1)
	}
}
func lockPositions(f *os.File) error {
	var ov windows.Overlapped
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ov)
}
