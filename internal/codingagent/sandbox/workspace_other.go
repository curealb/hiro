//go:build !linux

package sandbox

import (
	"context"
	"os"
)

func checkWorkspaceTree(context.Context, *os.Root) error { return os.ErrPermission }
