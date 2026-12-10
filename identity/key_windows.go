//go:build windows

package identity

import (
	"errors"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DPAPI binds the encrypted seed to the current Windows user.
func privateKeyFile(_ *os.File) error { return nil }

// Windows can briefly deny reads while another process atomically publishes the key.
func openKey(name string) (*os.File, error) {
	for delay := time.Millisecond; ; delay *= 2 {
		f, err := os.Open(name)
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) || delay > 128*time.Millisecond {
			return f, err
		}
		time.Sleep(delay)
	}
}

func protect(data []byte) ([]byte, error)   { return crypt(data, true) }
func unprotect(data []byte) ([]byte, error) { return crypt(data, false) }

func crypt(data []byte, encrypt bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("empty key material")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	if out.Size == 0 || out.Size > 8192 {
		return nil, errors.New("invalid DPAPI output")
	}
	src := unsafe.Slice(out.Data, out.Size)
	result := append([]byte(nil), src...)
	clear(src)
	return result, nil
}
