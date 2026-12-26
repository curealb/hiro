package sandbox

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var protectedNames = []string{".git", ".hiro", ".agents", ".codex"}

// WorkspaceFileOps binds a write or edit to one authorized path. The caller
// owns the pinned workspace root for the duration of the tool call.
type WorkspaceFileOps struct {
	root *os.Root
	path string
	rel  string
}

// WorkspaceFile reports whether the file qualifies for an automatic edit.
func WorkspaceFile(root *os.Root, absolute string) bool {
	_, err := NewWorkspaceFile(root, absolute)
	return err == nil
}

func workspacePath(root *os.Root, absolute string) (string, error) {
	if root == nil || !filepath.IsAbs(absolute) || absolute != filepath.Clean(absolute) {
		return "", os.ErrPermission
	}
	rel, err := filepath.Rel(root.Name(), absolute)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", os.ErrPermission
	}
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		if slices.Contains(protectedNames, part) {
			return "", os.ErrPermission
		}
	}
	return rel, nil
}

func NewWorkspaceFile(root *os.Root, absolute string) (*WorkspaceFileOps, error) {
	rel, err := workspacePath(root, absolute)
	if err != nil {
		return nil, err
	}
	ops := &WorkspaceFileOps{root: root, path: absolute, rel: rel}
	if err := ops.check(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return ops, nil
}

func (w *WorkspaceFileOps) Access(path string) error {
	f, err := w.open(path, os.O_RDWR)
	if err != nil {
		return err
	}
	return f.Close()
}

func (w *WorkspaceFileOps) ReadFile(path string) ([]byte, error) {
	f, err := w.open(path, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// OpenGuarded keeps the authorized descriptor open across validation and write.
func (w *WorkspaceFileOps) OpenGuarded(path string, create bool) (*os.File, error) {
	flags := os.O_RDWR
	if create {
		flags |= os.O_CREATE | os.O_EXCL
	}
	return w.open(path, flags)
}

func (w *WorkspaceFileOps) WriteFile(path, content string) error {
	f, err := w.open(path, os.O_WRONLY|os.O_CREATE)
	if err != nil {
		return err
	}
	// Only truncate after the actual descriptor passed the link and type checks.
	if err = f.Truncate(0); err == nil {
		_, err = f.WriteString(content)
	}
	return errors.Join(err, f.Close())
}

// ReadRewindTarget also rejects a parent directory moved away while a
// replacement was staged. Only the pinned parent can perform the mutation.
func ReadRewindTarget(root, parent *os.Root, absolute string) ([]byte, error) {
	now, err := OpenRewindParent(root, absolute)
	if err != nil {
		return nil, err
	}
	defer now.Close()
	current, err := now.Stat(".")
	if err != nil {
		return nil, err
	}
	pinned, err := parent.Stat(".")
	if err != nil || !os.SameFile(current, pinned) {
		return nil, os.ErrPermission
	}
	return readRewindTarget(parent, absolute)
}
