package analysis

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAgentCgroupMemory(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "family", "child"), 0700); err != nil {
		t.Fatal(err)
	}
	for dir, value := range map[string]string{"/": "8589934592", "/family": "2147483648\n", "/family/child": "max"} {
		if err := os.WriteFile(filepath.Join(root, dir, "memory.max"), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got := cgroupMemory(root, "/family/child", "memory.max", 16<<30); got != 2<<30 {
		t.Fatalf("ignored ancestor cgroup limit: %d", got)
	}
	if got := cgroupMemory(root, "/family", "memory.max", 1<<30); got != 1<<30 {
		t.Fatalf("ignored physical memory: %d", got)
	}
}
