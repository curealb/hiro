//go:build !linux

package sandbox

import "os"

func (*WorkspaceFileOps) check() error                       { return os.ErrPermission }
func (*WorkspaceFileOps) open(string, int) (*os.File, error) { return nil, os.ErrPermission }
func (*WorkspaceFileOps) Mkdir(string) error                 { return os.ErrPermission }
