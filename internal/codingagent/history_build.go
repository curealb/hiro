package codingagent

import (
	"context"
	"sync"
)

// Tools create a new service for each invocation. Deduplicate builds and upgrades
// by database across sessions, including cloned sessions and parallel calls.
// SQLite's immediate transaction and version check arbitrate across processes.
var historyBuilds sync.Map // index path -> struct{}

// HistoryIndexBuilder owns the background work of one agent session. Its
// zero value is ready for use. A tool request can end before the work does.
type HistoryIndexBuilder struct {
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	closed bool
}

func (b *HistoryIndexBuilder) NewService(current *Session, cwd string) *HistoryService {
	return &HistoryService{current: current, cwd: cwd, builder: b}
}

// Only schedule from a live request. Once started, the session owns the job.
// A failed transaction leaves the old version available for the next retry.
func (h *HistoryService) startIndexBuild(ctx context.Context) {
	if ctx.Err() == nil {
		h.builder.start(h.indexPath(), func(ctx context.Context) {
			_ = h.refreshHistoryIndex(ctx)
		})
	}
}

func (b *HistoryIndexBuilder) start(path string, build func(context.Context)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	if _, loaded := historyBuilds.LoadOrStore(path, struct{}{}); loaded {
		return
	}
	if b.ctx == nil {
		b.ctx, b.cancel = context.WithCancel(context.Background())
	}
	b.wg.Go(func() {
		defer historyBuilds.Delete(path)
		build(b.ctx)
	})
}

// Wait drains outstanding work once the caller has stopped issuing searches.
func (b *HistoryIndexBuilder) Wait() { b.wg.Wait() }

// Close prevents new work and waits for any in-flight transaction to roll back.
func (b *HistoryIndexBuilder) Close() {
	b.mu.Lock()
	b.closed = true
	if b.cancel != nil {
		b.cancel()
	}
	b.mu.Unlock()
	b.wg.Wait()
}
