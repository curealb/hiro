package inspect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// runNative never retries outside bubblewrap. The sandbox has no host working
// directory, home, network, procfs or writable mounts. Only the selected tool,
// system libraries and an already-open sample descriptor are exposed.
func runNative(ctx context.Context, file *os.File, format string, limits Limits) (string, error) {
	if runtime.GOOS != "linux" {
		return "", errors.New("native inspection requires Linux bubblewrap")
	}
	if limits.MaxMemoryMiB < 1 || limits.MaxMemoryMiB > 4096 || limits.TempSpaceMiB < 1 || limits.TempSpaceMiB > 1024 {
		return "", errors.New("invalid native resource limits")
	}
	command := "/usr/bin/readelf"
	options := []string{"--file-header", "--program-headers", "--section-headers", "--wide"}
	if format == "PE" {
		command = "/usr/bin/objdump"
		options = []string{"--file-headers", "--section-headers"}
	}
	// prlimit applies hard and soft limits before the sandbox starts. Even
	// without a deadline from the caller, a child may run for at most 120s.
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	args := []string{
		fmt.Sprintf("--as=%d", int64(limits.MaxMemoryMiB)<<20),
		fmt.Sprintf("--fsize=%d", int64(limits.TempSpaceMiB)<<20),
		"--core=0", "--cpu=120", "--nofile=64", "--", "/usr/bin/bwrap",
		"--die-with-parent", "--new-session", "--unshare-all", "--unshare-net",
		"--cap-drop", "ALL", "--clearenv", "--setenv", "LC_ALL", "C",
		"--ro-bind", "/lib", "/lib", "--ro-bind-try", "/lib64", "/lib64",
		"--ro-bind", "/usr/lib", "/usr/lib", "--ro-bind-try", "/usr/lib64", "/usr/lib64",
		"--ro-bind", command, "/analyzer", "--ro-bind-fd", "3", "/sample",
		"--remount-ro", "/", "--chdir", "/", "--", "/analyzer",
	}
	args = append(args, options...)
	args = append(args, "/sample")
	cmd := exec.CommandContext(ctx, "/usr/bin/prlimit", args...)
	cmd.ExtraFiles = []*os.File{file}
	cmd.Dir = "/"
	cmd.Env = []string{"LC_ALL=C"}
	cmd.WaitDelay = time.Second
	stdout := &cappedBuffer{limit: limits.MaxBytes + 1}
	stderr := &cappedBuffer{limit: 1024}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("sandboxed %s inspection failed: %w (%q)", format, err, stderr.data.String())
	}
	return stdout.data.String(), nil
}

// Continue draining the pipe without buffering excess output.
type cappedBuffer struct {
	limit int
	data  bytes.Buffer
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.data.Write(p[:min(len(p), b.limit-b.data.Len())])
	return len(p), nil
}
