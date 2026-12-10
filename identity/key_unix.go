//go:build !windows

package identity

import (
	"errors"
	"os"
)

func openKey(name string) (*os.File, error) { return os.Open(name) }

func privateKeyFile(f *os.File) error {
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if fi.Mode().Perm()&0077 != 0 {
		return errors.New("identity requires private owner-only storage")
	}
	return nil
}

func protect(data []byte) ([]byte, error)   { return data, nil }
func unprotect(data []byte) ([]byte, error) { return data, nil }
