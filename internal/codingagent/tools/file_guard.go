package tools

import (
	"context"

	"github.com/Pi-in-Go/PiG/internal/codingagent/editguard"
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
func writeGuarded(ctx context.Context, path, content string, create bool, write func(string, string) error) error {
	if g := guardFrom(ctx); g != nil {
		return g.history.Apply(g.cache, path, content, create, write)
	}
	return write(path, content)
}
