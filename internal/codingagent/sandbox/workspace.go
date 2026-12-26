package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Workspace is the Web coding session's writable project and private /tmp.
// It deliberately has no host-shell fallback, proxy or command exemptions.
type Workspace struct {
	Root *os.Root
	tmp  *os.Root
}

const WorkspaceBwrap = "/usr/bin/bwrap"

// OpenWorkspace verifies the actual mount layout and namespace support before
// the UI claims the mode is active. A failed probe never runs a user command.
func OpenWorkspace(ctx context.Context, cwd, agentDir string) (*Workspace, error) {
	if runtime.GOOS != "linux" {
		return nil, errors.New("工作区沙箱需要 Linux 或 WSL2 和 bubblewrap")
	}
	if !filepath.IsAbs(cwd) || cwd != filepath.Clean(cwd) {
		return nil, errors.New("工作区沙箱需要绝对目录")
	}
	real, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil, err
	}
	if real != cwd {
		return nil, errors.New("请用工作区的真实路径启用沙箱")
	}
	for part := range strings.SplitSeq(cwd, "/") {
		if slices.Contains(protectedNames, part) {
			return nil, errors.New("无法将受保护的项目元数据目录作为工作区")
		}
	}
	home, _ := os.UserHomeDir()
	if resolved, err := filepath.EvalSymlinks(agentDir); err == nil {
		agentDir = resolved
	}
	if isSameOrAncestor(cwd, "/tmp") || isSameOrAncestor(cwd, home) ||
		isSameOrAncestor(cwd, agentDir) || isSameOrAncestor(agentDir, cwd) {
		return nil, errors.New("请选用独立项目目录，工作区不能覆盖主目录、临时目录或 hiro 配置")
	}
	for _, dir := range []string{"/usr", "/bin", "/sbin", "/lib", "/lib64", "/dev", "/proc", "/sys", "/etc", "/run"} {
		if isSameOrAncestor(dir, cwd) {
			return nil, errors.New("无法将系统目录作为可写工作区")
		}
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("/tmp", "hiro-workspace-")
	if err != nil {
		root.Close()
		return nil, err
	}
	scratch, err := os.OpenRoot(tmp)
	if err != nil {
		root.Close()
		os.Remove(tmp)
		return nil, err
	}
	w := &Workspace{Root: root, tmp: scratch}
	if err := scratch.Mkdir("home", 0700); err != nil {
		w.Close()
		return nil, err
	}
	if err := w.probe(ctx); err != nil {
		w.Close()
		return nil, fmt.Errorf("无法启用工作区沙箱，请检查 /usr/bin/bwrap 和用户命名空间：%w", err)
	}
	return w, nil
}

func (w *Workspace) Close() {
	if w != nil {
		w.Root.Close()
		if w.tmp.Close() == nil {
			os.RemoveAll(w.tmp.Name())
		}
	}
}

func (w *Workspace) probe(ctx context.Context) error {
	launch, err := w.Prepare(ctx)
	if err != nil {
		return err
	}
	defer launch.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, WorkspaceBwrap, append(launch.Args, "true")...)
	cmd.Dir, cmd.Env, cmd.ExtraFiles = "/", []string{}, launch.Files
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

// WorkspaceLaunch is for exactly one exec. bwrap consumes the descriptors
// before entering Bash. No path in a user command is interpreted by a host shell.
type WorkspaceLaunch struct {
	Args  []string
	Files []*os.File
}

func (l *WorkspaceLaunch) Close() {
	for _, f := range l.Files {
		f.Close()
	}
}

func (l *WorkspaceLaunch) mount(root *os.Root, name, target string, readonly bool) error {
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	flag := "--bind-fd"
	if readonly {
		flag = "--ro-bind-fd"
	}
	l.Args = append(l.Args, flag, strconv.Itoa(3+len(l.Files)), target)
	l.Files = append(l.Files, f)
	return nil
}

// Prepare constructs a minimal filesystem. In particular, binding the host
// root read-only would still expose the user's credentials and host sockets.
func (w *Workspace) Prepare(ctx context.Context) (*WorkspaceLaunch, error) {
	if err := checkWorkspaceTree(ctx, w.Root); err != nil {
		return nil, err
	}
	l := &WorkspaceLaunch{Args: []string{
		"--die-with-parent", "--new-session", "--unshare-all", "--unshare-net",
		"--cap-drop", "ALL", "--clearenv", "--proc", "/proc", "--dev", "/dev",
		"--ro-bind", "/usr", "/usr", "--ro-bind", "/bin", "/bin",
		"--ro-bind", "/lib", "/lib", "--ro-bind-try", "/lib64", "/lib64",
		"--ro-bind-try", "/sbin", "/sbin",
		"--ro-bind-try", "/etc/alternatives", "/etc/alternatives",
		"--ro-bind-try", "/etc/ld.so.cache", "/etc/ld.so.cache",
		"--setenv", "PATH", "/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin",
		"--setenv", "LANG", "C.UTF-8", "--setenv", "HOME", "/tmp/home",
		"--setenv", "TMPDIR", "/tmp", "--setenv", "GIT_OPTIONAL_LOCKS", "0",
		"--setenv", "GOPROXY", "off", "--setenv", "GOTOOLCHAIN", "local",
	}}
	// Keep downloads disabled. Reuse the user's module sources read-only;
	// build caches and test outputs live in the session's temporary directory.
	mod := os.Getenv("GOMODCACHE")
	if mod == "" {
		gopath := strings.Split(os.Getenv("GOPATH"), ":")[0]
		if gopath == "" {
			if home, err := os.UserHomeDir(); err == nil {
				gopath = filepath.Join(home, "go")
			}
		}
		mod = filepath.Join(gopath, "pkg", "mod")
	}
	if filepath.IsAbs(mod) && filepath.Clean(mod) == mod && mod != "/" {
		l.Args = append(l.Args, "--ro-bind-try", mod, "/go-mod", "--setenv", "GOMODCACHE", "/go-mod")
	}
	cwd := w.Root.Name()
	if err := l.mount(w.tmp, ".", "/tmp", false); err != nil {
		return nil, err
	}
	if err := l.mount(w.Root, ".", cwd, false); err != nil {
		l.Close()
		return nil, err
	}
	for _, name := range protectedNames {
		info, err := w.Root.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !(info.IsDir() || info.Mode().IsRegular()) {
			l.Close()
			return nil, fmt.Errorf("invalid protected workspace path %s", name)
		}
		if err := l.mount(w.Root, name, filepath.Join(cwd, name), true); err != nil {
			l.Close()
			return nil, err
		}
	}
	l.Args = append(l.Args, "--remount-ro", "/", "--chdir", cwd, "--", "/bin/bash", "--noprofile", "--norc", "-c")
	return l, nil
}
