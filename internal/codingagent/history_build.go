package codingagent

import (
	"context"
	"sync"
)

// Tools create a new service on every invocation. Share one writer per
// database across sessions, with at most one follow-up for newer changes.
// The lock guards scheduling and cancellation only, never SQLite or log I/O.
var historyBuilds = struct {
	sync.Mutex
	active map[string]*historyJob
}{active: make(map[string]*historyJob)}

type historyJob struct {
	owner *HistoryIndexBuilder
	run   func(context.Context)
	next  *historyJob
}

// HistoryIndexBuilder owns the background work of one agent session. Its
// zero value is ready for use. A tool request can end before the work does.
type HistoryIndexBuilder struct {
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	closed bool
}

func (b *HistoryIndexBuilder) NewService(current *Session, cwd string) *HistoryService {
	return &HistoryService{current: current, cwd: cwd, builder: b}
}

func (h *HistoryService) scheduleHistory(ctx context.Context, changed bool) {
	if ctx.Err() == nil {
		h.builder.start(h.indexPath(), changed, func(ctx context.Context) {
			_ = h.refreshHistoryIndex(ctx)
		})
	}
}

func (b *HistoryIndexBuilder) start(path string, changed bool, build func(context.Context)) {
	historyBuilds.Lock()
	defer historyBuilds.Unlock()
	current := historyBuilds.active[path]
	if b.closed || current != nil && !changed {
		return
	}
	if b.ctx == nil {
		b.ctx, b.cancel = context.WithCancel(context.Background())
	}
	job := &historyJob{owner: b, run: build}
	b.wg.Add(1)
	if current != nil {
		// A change observed after the writer's last validation must not get
		// lost. The latest request will rediscover all logs under the lock.
		if current.next != nil {
			current.next.owner.wg.Done()
		}
		current.next = job
		return
	}
	historyBuilds.active[path] = job
	go runHistoryJobs(path, job)
}

func runHistoryJobs(path string, job *historyJob) {
	for job != nil {
		job.run(job.owner.ctx)
		historyBuilds.Lock()
		if job.next == nil {
			delete(historyBuilds.active, path)
		} else {
			historyBuilds.active[path] = job.next
		}
		job.owner.wg.Done()
		job = job.next
		historyBuilds.Unlock()
	}
}

// Wait drains outstanding work once the caller has stopped issuing searches.
func (b *HistoryIndexBuilder) Wait() { b.wg.Wait() }

// Close drops queued work without waiting on another session's active job.
func (b *HistoryIndexBuilder) Close() {
	historyBuilds.Lock()
	b.closed = true
	if b.cancel != nil {
		b.cancel()
	}
	for _, job := range historyBuilds.active {
		if job.next != nil && job.next.owner == b {
			job.next = nil
			b.wg.Done()
		}
	}
	historyBuilds.Unlock()
	b.Wait()
}
