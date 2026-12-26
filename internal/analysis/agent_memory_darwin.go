package analysis

import "golang.org/x/sys/unix"

func agentMemoryBytes() uint64 {
	total, _ := unix.SysctlUint64("hw.memsize")
	return total
}
