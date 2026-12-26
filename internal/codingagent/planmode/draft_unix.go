//go:build unix

package planmode

import (
	"os"
	"syscall"
)

const planReadFlags = syscall.O_NONBLOCK | syscall.O_NOFOLLOW

func privatePlanPath(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Getuid() && info.Mode().Perm()&0077 == 0 && (info.IsDir() || stat.Nlink == 1)
}
