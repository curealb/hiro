package tools

import (
	"context"
	"os"

	"github.com/Pi-in-Go/PiG/internal/codingagent/editguard"
	"github.com/Pi-in-Go/PiG/internal/nodefs"
)

// Guard just the concrete local operation, including its sandboxed variant.
// A custom implementation named "read" cannot seed the local freshness cache.
type fileGuard struct {
	cache   *editguard.FileStateCache
	history *editguard.FileHistory
}
type guardKey struct{}

func WithFileGuard(ctx context.Context, cache *editguard.FileStateCache, history *editguard.FileHistory) context.Context {
	return context.WithValue(ctx, guardKey{}, &fileGuard{cache, history})
}

func guardFrom(ctx context.Context) *fileGuard { g, _ := ctx.Value(guardKey{}).(*fileGuard); return g }

func openLocalGuarded(path string, create bool) (*os.File, error) {
	flags := os.O_RDWR
	if create {
		flags |= os.O_CREATE | os.O_EXCL
	}
	return nodefs.OpenFile(path, flags, 0644)
}

func writeGuarded(ctx context.Context, path, content string, create bool, original []byte, write func(string, string) error, open editguard.OpenGuarded) error {
	if g := guardFrom(ctx); g != nil {
		return g.history.Apply(ctx, g.cache, path, content, create, original, open)
	}
	return write(path, content)
}
