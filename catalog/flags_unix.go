//go:build unix

package catalog

import "syscall"

const readFlags = syscall.O_NONBLOCK | syscall.O_NOCTTY | syscall.O_NOFOLLOW
