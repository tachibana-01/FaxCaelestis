//go:build !windows && !linux

package catalog

import (
	"errors"
	"os"
)

func positionSpelling(path string) (string, error) { return path, nil }

func positionLink(info os.FileInfo) bool            { return info.Mode()&os.ModeSymlink != 0 }
func positionSingleLink(*os.File, os.FileInfo) bool { return false }
func lockPositions(*os.File) error {
	return errors.New("position storage is not supported on this platform")
}
