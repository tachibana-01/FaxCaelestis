package desktop

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

func transferLink(fi os.FileInfo) bool {
	a, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	return !ok || a.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func transferFileStamp(path string) (*transferTarget, error) {
	b, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !b.Mode().IsRegular() || transferLink(b) {
		return nil, fs.ErrInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(b, info) {
		return nil, fs.ErrInvalid
	}
	var id windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &id); err != nil {
		return nil, err
	}
	return &transferTarget{info.Size(), info.ModTime(), fmt.Sprintf("%x:%x:%x", id.VolumeSerialNumber, id.FileIndexHigh, id.FileIndexLow)}, nil
}
