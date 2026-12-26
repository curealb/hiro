package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// Unlike os.Root alone, refuse symlinks even within the workspace (including
// links into protected directories) and nested mounts. No fallback on ENOSYS.
func openWorkspaceAt(parent *os.File, name string, flags int) (*os.File, error) {
	how := unix.OpenHow{
		Flags:   uint64(flags | unix.O_CLOEXEC),
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV,
	}
	if flags&unix.O_PATH == 0 {
		how.Flags |= unix.O_NONBLOCK | unix.O_NOCTTY
	}
	if flags&unix.O_CREAT != 0 {
		how.Mode = 0644
	}
	fd, err := unix.Openat2(int(parent.Fd()), name, &how)
	if err != nil {
		return nil, &os.PathError{Op: "openat2", Path: name, Err: err}
	}
	return os.NewFile(uintptr(fd), name), nil
}

func (w *WorkspaceFileOps) check() error {
	f, err := w.open(w.path, unix.O_PATH)
	if err != nil {
		return err
	}
	return f.Close()
}

func (w *WorkspaceFileOps) open(path string, flags int) (*os.File, error) {
	if path != w.path {
		return nil, os.ErrPermission
	}
	dir, err := w.root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	before, err := w.root.Lstat(w.rel)
	switch {
	case err == nil:
		if !before.Mode().IsRegular() {
			return nil, os.ErrPermission
		}
		if flags&os.O_EXCL != 0 {
			return nil, os.ErrExist
		}
		flags &^= os.O_CREATE
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	case flags&os.O_CREATE != 0:
		flags |= os.O_EXCL
	}
	f, err := openWorkspaceAt(dir, w.rel, flags)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 ||
		(before != nil && !os.SameFile(before, info)) {
		f.Close()
		return nil, os.ErrPermission
	}
	return f, nil
}

func (w *WorkspaceFileOps) Mkdir(path string) error {
	if path != filepath.Dir(w.path) {
		return os.ErrPermission
	}
	dir, err := w.root.Open(".")
	if err != nil {
		return err
	}
	defer func() { dir.Close() }()
	// Pin every parent before creating a child. MkdirAll would follow a
	// concurrently introduced link into a protected subtree.
	for part := range strings.SplitSeq(filepath.Dir(w.rel), "/") {
		next, err := openWorkspaceAt(dir, part, unix.O_DIRECTORY|unix.O_RDONLY)
		if errors.Is(err, os.ErrNotExist) {
			if err := unix.Mkdirat(int(dir.Fd()), part, 0755); err != nil && !errors.Is(err, unix.EEXIST) {
				return err
			}
			next, err = openWorkspaceAt(dir, part, unix.O_DIRECTORY|unix.O_RDONLY)
		}
		if err != nil {
			return err
		}
		dir.Close()
		dir = next
	}
	return nil
}

// OpenRewindParent pins a directory for staging a replacement and renaming
// or deleting a single leaf. Check the pinned directory by identity against
// the same no-symlink, no-mount resolver used for normal workspace writes.
func OpenRewindParent(root *os.Root, absolute string) (*os.Root, error) {
	w, err := NewWorkspaceFile(root, absolute)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(w.rel)
	base, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer base.Close()
	pinned, err := openWorkspaceAt(base, dir, unix.O_PATH|unix.O_DIRECTORY)
	if err != nil {
		return nil, err
	}
	defer pinned.Close()
	expected, err := pinned.Stat()
	if err != nil {
		return nil, err
	}
	parent, err := root.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	actual, err := parent.Stat(".")
	if err != nil || !os.SameFile(expected, actual) {
		parent.Close()
		return nil, os.ErrPermission
	}
	return parent, nil
}

// readRewindTarget enforces the link count and type on the actual descriptor.
func readRewindTarget(parent *os.Root, absolute string) ([]byte, error) {
	w, err := NewWorkspaceFile(parent, absolute)
	if err != nil || filepath.Base(w.rel) != w.rel {
		return nil, os.ErrPermission
	}
	return w.ReadFile(absolute)
}
