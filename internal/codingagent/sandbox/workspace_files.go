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

func NewWorkspaceFile(root *os.Root, absolute string) (*WorkspaceFileOps, error) {
	if root == nil || !filepath.IsAbs(absolute) || absolute != filepath.Clean(absolute) {
		return nil, os.ErrPermission
	}
	rel, err := filepath.Rel(root.Name(), absolute)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return nil, os.ErrPermission
	}
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		if slices.Contains(protectedNames, part) {
			return nil, os.ErrPermission
		}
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
