//go:build !linux

package codingagent

import "os"

// Without a reliable change stamp, compare the log digest before reuse.
func historyChangeStamp(os.FileInfo) string { return "" }
