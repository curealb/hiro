//go:build unix

package analysis

import "syscall"

const readFlags = syscall.O_NONBLOCK | syscall.O_NOFOLLOW
