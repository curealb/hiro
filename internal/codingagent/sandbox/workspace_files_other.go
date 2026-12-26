//go:build !linux

package sandbox

import (
	"os"
	"path/filepath"
	"strings"
)

func (*WorkspaceFileOps) check() error                       { return os.ErrPermission }
func (*WorkspaceFileOps) open(string, int) (*os.File, error) { return nil, os.ErrPermission }
func (*WorkspaceFileOps) Mkdir(string) error                 { return os.ErrPermission }

// Outside Linux the ordinary local tools still support rewind. Use os.Root
// confinement and reject linked components; never enable workspace auto-allow.
func OpenRewindParent(root *os.Root, absolute string) (*os.Root, error) {
	rel, err := workspacePath(root, absolute)
	if err != nil {
		return nil, err
	}
	cur := "."
	for part := range strings.SplitSeq(filepath.Dir(rel), string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		fi, err := root.Lstat(cur)
		if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			return nil, os.ErrPermission
		}
	}
	return root.OpenRoot(cur)
}

func readRewindTarget(parent *os.Root, absolute string) ([]byte, error) {
	name := filepath.Base(absolute)
	info, err := parent.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, os.ErrPermission
	}
	return parent.ReadFile(name)
}
