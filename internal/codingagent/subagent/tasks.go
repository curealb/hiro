package subagent

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// TaskStatus describes the lifecycle state of a background subagent task.
type TaskStatus string

const (
	TaskRunning   TaskStatus = "running"
	TaskCompleted TaskStatus = "completed"
	TaskFailed    TaskStatus = "failed"
	TaskCancelled TaskStatus = "cancelled"
)

// TaskSnapshot is an immutable point-in-time view of a background subagent task.
type TaskSnapshot struct {
	ID           string
	AgentName    string
	Description  string
	Status       TaskStatus
	Result       Result
	Error        string
	StartedAt    time.Time
	EndedAt      time.Time
	Turns        int
	ToolUseCount int
}

type managedTask struct {
	mu       sync.Mutex
	snapshot TaskSnapshot
	cancel   context.CancelFunc
	done     chan struct{}
	notified atomic.Bool
}

func (t *managedTask) copySnapshot() TaskSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.snapshot
}

// TaskManager tracks background subagent runs with independent cancellation
// contexts and at-most-once completion notifications.
// Mirrors Claude Code's LocalAgentTask lifecycle in src/tasks/LocalAgentTask/LocalAgentTask.tsx.
type TaskManager struct {
	mu         sync.RWMutex
	seq        atomic.Uint64
	tasks      map[string]*managedTask
	onComplete func(TaskSnapshot)
}

// NewTaskManager creates a TaskManager. onComplete, if non-nil, is invoked
// exactly once per task when it transitions to a terminal state.
func NewTaskManager(onComplete func(TaskSnapshot)) *TaskManager {
	return &TaskManager{
		tasks:      make(map[string]*managedTask),
		onComplete: onComplete,
	}
}

// Launch starts a subagent in a background goroutine with its own independent
// context.WithCancel (decoupled from the parent turn's context so parent aborts
// do not silently kill background work).
func (m *TaskManager) Launch(req RunRequest) (TaskSnapshot, error) {
	if strings.TrimSpace(req.Prompt) == "" {
		return TaskSnapshot{}, errors.New("subagent: prompt is required")
	}

	id := fmt.Sprintf("agent-%d", m.seq.Add(1))
	taskCtx, cancel := context.WithCancel(context.Background())

	task := &managedTask{
		snapshot: TaskSnapshot{
			ID:          id,
			AgentName:   req.Definition.Name,
			Description: strings.TrimSpace(req.Description),
			Status:      TaskRunning,
			StartedAt:   time.Now(),
		},
		cancel: cancel,
		done:   make(chan struct{}),
	}

	m.mu.Lock()
	if m.tasks == nil {
		m.tasks = make(map[string]*managedTask)
	}
	m.tasks[id] = task
	m.mu.Unlock()

	userProgress := req.OnProgress
	req.OnProgress = func(p Progress) {
		task.mu.Lock()
		task.snapshot.Turns = p.Turns
		task.snapshot.ToolUseCount = p.ToolUseCount
		task.mu.Unlock()
		if userProgress != nil {
			userProgress(p)
		}
	}

	initial := task.copySnapshot()

	go func() {
		defer cancel()
		defer close(task.done)

		res, err := Run(taskCtx, req)

		task.mu.Lock()
		task.snapshot.Result = res
		task.snapshot.Turns = res.Turns
		task.snapshot.ToolUseCount = res.ToolUseCount
		task.snapshot.EndedAt = time.Now()
		switch {
		case errors.Is(err, context.Canceled) || taskCtx.Err() != nil:
			task.snapshot.Status = TaskCancelled
			if err != nil {
				task.snapshot.Error = err.Error()
			}
		case err != nil:
			task.snapshot.Status = TaskFailed
			task.snapshot.Error = err.Error()
		default:
			task.snapshot.Status = TaskCompleted
		}
		finalSnap := task.snapshot
		task.mu.Unlock()

		if m.onComplete != nil && task.notified.CompareAndSwap(false, true) {
			m.onComplete(finalSnap)
		}
	}()

	return initial, nil
}

// Get returns a snapshot of the task with id, if known.
func (m *TaskManager) Get(id string) (TaskSnapshot, bool) {
	if m == nil {
		return TaskSnapshot{}, false
	}
	m.mu.RLock()
	task, ok := m.tasks[id]
	m.mu.RUnlock()
	if !ok {
		return TaskSnapshot{}, false
	}
	return task.copySnapshot(), true
}

// List returns snapshots of all tracked tasks ordered by StartedAt.
func (m *TaskManager) List() []TaskSnapshot {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	out := make([]TaskSnapshot, 0, len(m.tasks))
	for _, task := range m.tasks {
		out = append(out, task.copySnapshot())
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].StartedAt.Before(out[j].StartedAt)
	})
	return out
}

// Cancel cancels a running background task by ID. Returns true if the task
// existed and was still running.
func (m *TaskManager) Cancel(id string) bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	task, ok := m.tasks[id]
	m.mu.RUnlock()
	if !ok {
		return false
	}
	task.mu.Lock()
	running := task.snapshot.Status == TaskRunning
	task.mu.Unlock()
	if !running {
		return false
	}
	task.cancel()
	return true
}

// CancelAll cancels every tracked background task.
func (m *TaskManager) CancelAll() {
	if m == nil {
		return
	}
	m.mu.RLock()
	tasks := make([]*managedTask, 0, len(m.tasks))
	for _, task := range m.tasks {
		tasks = append(tasks, task)
	}
	m.mu.RUnlock()
	for _, task := range tasks {
		task.cancel()
	}
}

// Wait blocks until task id finishes or ctx is cancelled.
func (m *TaskManager) Wait(ctx context.Context, id string) (TaskSnapshot, error) {
	if m == nil {
		return TaskSnapshot{}, fmt.Errorf("subagent: task manager is nil")
	}
	m.mu.RLock()
	task, ok := m.tasks[id]
	m.mu.RUnlock()
	if !ok {
		return TaskSnapshot{}, fmt.Errorf("subagent: unknown task %q", id)
	}
	select {
	case <-task.done:
		return task.copySnapshot(), nil
	case <-ctx.Done():
		return task.copySnapshot(), ctx.Err()
	}
}

// FormatNotification renders a completed/failed/cancelled background task as a
// `<task-notification>` block for delivery to the parent agent queue.
// Mirrors Claude Code's enqueueAgentNotification() XML envelope.
func FormatNotification(snap TaskSnapshot) string {
	var b strings.Builder
	b.WriteString("<task-notification>\n")
	fmt.Fprintf(&b, "<task-id>%s</task-id>\n", snap.ID)
	if snap.AgentName != "" {
		fmt.Fprintf(&b, "<agent>%s</agent>\n", snap.AgentName)
	}
	fmt.Fprintf(&b, "<status>%s</status>\n", snap.Status)
	if snap.Description != "" {
		fmt.Fprintf(&b, "<description>%s</description>\n", snap.Description)
	}
	if snap.Error != "" {
		fmt.Fprintf(&b, "<error>%s</error>\n", snap.Error)
	}
	if content := strings.TrimSpace(snap.Result.Content); content != "" {
		fmt.Fprintf(&b, "<result>\n%s\n</result>\n", content)
	}
	fmt.Fprintf(&b, "<usage>turns=%d tool_uses=%d total_tokens=%d duration_ms=%d</usage>\n",
		snap.Result.Turns, snap.Result.ToolUseCount, snap.Result.Usage.TotalTokens, snap.Result.Duration.Milliseconds())
	b.WriteString("</task-notification>")
	return b.String()
}
