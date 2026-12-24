package codingagent

import (
	"fmt"
	"os"
	"syscall"
)

// ctime catches same-size rewrites even if a caller restores mtime.
func historyChangeStamp(info os.FileInfo) string {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return fmt.Sprintf("%d:%d:%d:%d", st.Dev, st.Ino, st.Ctim.Sec, st.Ctim.Nsec)
	}
	return ""
}
