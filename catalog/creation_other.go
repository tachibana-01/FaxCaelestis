//go:build !windows

package catalog

import "os"

func creationTime(os.FileInfo) int64 { return 0 }
