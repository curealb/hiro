package analysis

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func agentMemoryBytes() uint64 {
	var info unix.Sysinfo_t
	if unix.Sysinfo(&info) != nil {
		return 0
	}
	total := uint64(info.Totalram) * uint64(info.Unit)
	// A container may see the host's RAM. Each ancestor can impose a
	// tighter limit, even when the process's own cgroup says "max".
	groups, _ := os.ReadFile("/proc/self/cgroup")
	for line := range strings.Lines(string(groups)) {
		parts := strings.SplitN(strings.TrimSpace(line), ":", 3)
		if len(parts) != 3 {
			continue
		}
		root, file := "/sys/fs/cgroup", "memory.max"
		if parts[1] != "" {
			if !strings.Contains(","+parts[1]+",", ",memory,") {
				continue
			}
			root, file = root+"/memory", "memory.limit_in_bytes"
		}
		total = cgroupMemory(root, parts[2], file, total)
	}
	return total
}

func cgroupMemory(root, group, file string, total uint64) uint64 {
	for group = filepath.Clean("/" + group); ; group = filepath.Dir(group) {
		data, _ := os.ReadFile(filepath.Join(root, group, file))
		if limit, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64); err == nil {
			total = min(total, limit)
		}
		if group == "/" {
			return total
		}
	}
}
