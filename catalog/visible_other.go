//go:build !windows

package catalog

import "os"

// Directory walks on these platforms use the requested component names.
func visibleHandle(*os.File) error { return nil }
