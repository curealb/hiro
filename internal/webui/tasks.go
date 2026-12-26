package webui

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/filelock"
)

type taskSpec struct {
	Name      string `json:"name"`
	Prompt    string `json:"prompt"`
	Workspace string `json:"workspace"`
	Model     string `json:"model"`
	Schedule  string `json:"schedule"`
	Minutes   int    `json:"minutes,omitempty"`
	Start     int64  `json:"start"`
	Zone      string `json:"zone,omitempty"`
}

func (s taskSpec) validate(now time.Time) error {
	if strings.TrimSpace(s.Name) == "" || utf8.RuneCountInString(s.Name) > 80 || strings.TrimSpace(s.Prompt) == "" || len(s.Prompt) > 32768 {
		return errors.New("请填写任务名称和提示词，提示词最多 32 KiB")
	}
	if s.Start <= 0 || time.UnixMilli(s.Start).Year() > 9999 {
		return errors.New("请选择有效的开始时间")
	}
	switch s.Schedule {
	case "interval":
		if s.Minutes < 1 || s.Minutes > 10080 {
			return errors.New("间隔应为 1 至 10080 分钟")
		}
	case "daily":
		if _, err := time.LoadLocation(s.Zone); s.Zone == "" || err != nil {
			return errors.New("无效的时区")
		}
	case "once":
		if s.Start <= now.UnixMilli() {
			return errors.New("请选择未来的运行时间")
		}
	default:
		return errors.New("请选择运行频率")
	}
	return nil
}

// Use the original wall-clock time for daily jobs, even over a DST change.
// Coalesce missed runs rather than replaying a backlog at startup.
func (s taskSpec) nextAfter(now time.Time) int64 {
	if s.Start > now.UnixMilli() {
		return s.Start
	}
	switch s.Schedule {
	case "interval":
		step := int64(s.Minutes) * 60_000
		if step <= 0 {
			return 0
		}
		return s.Start + ((now.UnixMilli()-s.Start)/step+1)*step
	case "daily":
		zone, err := time.LoadLocation(s.Zone)
		if err != nil {
			return 0
		}
		at := time.UnixMilli(s.Start).In(zone)
		today := now.In(zone)
		next := time.Date(today.Year(), today.Month(), today.Day(), at.Hour(), at.Minute(), at.Second(), 0, zone)
		if !next.After(now) {
			next = next.AddDate(0, 0, 1)
		}
		return next.UnixMilli()
	}
	return 0
}

type task struct {
	taskSpec
	ID            string `json:"id"`
	Enabled       bool   `json:"enabled"`
	Next          int64  `json:"next"`
	State         string `json:"state"`
	Last          int64  `json:"last,omitempty"`
	SessionID     string `json:"sessionId,omitempty"`
	LastWorkspace string `json:"lastWorkspace,omitempty"`
	Error         string `json:"error,omitempty"`
}

// Task state is guarded by app.mu. Only one web server at a time owns the
// schedule for a given agent directory. No system service is installed.
type taskQueue struct {
	jobs   []task
	lock   filelock.Lock
	wake   chan struct{}
	cancel context.CancelFunc
	err    error
}

func (a *app) initTasks() error {
	dir := filepath.Join(a.agentDir, "web")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock := filelock.New(filepath.Join(dir, "tasks.lock"))
	ok, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("另一个 Hiro 服务正在管理自动化任务")
	}
	q := &a.queue
	q.lock = lock
	q.jobs = []task{}
	data, err := os.ReadFile(filepath.Join(dir, "tasks.json"))
	if err == nil {
		if err := json.Unmarshal(data, &q.jobs); err != nil {
			return errors.New("无法读取自动化任务配置")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for i := range q.jobs {
		job := &q.jobs[i]
		if job.State == "running" || job.State == "queued" {
			job.State = "cancelled"
		}
	}
	q.wake = make(chan struct{}, 1)
	return nil
}

func (a *app) listTasks(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	jobs := slices.Clone(a.queue.jobs)
	err := a.queue.err
	a.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, jobs)
}

type taskChange struct {
	Action string   `json:"action"`
	ID     string   `json:"id"`
	Spec   taskSpec `json:"spec"`
}

func (a *app) changeTask(w http.ResponseWriter, r *http.Request) {
	var in taskChange
	if !decode(w, r, &in) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.queue.err != nil {
		http.Error(w, a.queue.err.Error(), http.StatusServiceUnavailable)
		return
	}
	if id := r.Header.Get("X-Hiro-Session"); id != "" && id != a.SessionID {
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	if err := a.applyTask(in, time.Now()); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *app) applyTask(in taskChange, now time.Time) error {
	q := &a.queue
	jobs := slices.Clone(q.jobs)
	i := slices.IndexFunc(jobs, func(t task) bool { return t.ID == in.ID })
	if in.Action == "save" && in.ID == "" {
		i = len(jobs)
		jobs = append(jobs, task{ID: rand.Text(), Enabled: true, State: "idle"})
	}
	if i < 0 {
		return errors.New("任务不存在")
	}
	job := &jobs[i]
	if job.State == "running" {
		if in.Action == "cancel" && q.cancel != nil {
			q.cancel()
			return nil
		}
		return errors.New("请先停止正在运行的任务")
	}
	switch in.Action {
	case "save":
		spec := in.Spec
		spec.Name = strings.TrimSpace(spec.Name)
		if err := spec.validate(now); err != nil {
			return err
		}
		if !hasWorkspace(a.Workspaces, spec.Workspace) {
			return errors.New("请选择已添加的工作区")
		}
		if !slices.ContainsFunc(a.models, func(m model) bool { return m.Provider+"/"+m.ID == spec.Model }) {
			return errors.New("请选择可用的模型")
		}
		job.taskSpec = spec
		job.Enabled = true
		job.Next = spec.nextAfter(now)
	case "pause":
		job.Enabled = false
		job.Next = 0
	case "resume":
		if err := job.validate(now); err != nil {
			return err
		}
		job.Enabled = true
		job.Next = job.nextAfter(now)
	case "run":
		job.State = "queued"
	case "cancel":
		if job.State != "queued" {
			return errors.New("任务未在等待运行")
		}
		job.State = "cancelled"
	case "remove":
		jobs = slices.Delete(jobs, i, i+1)
	default:
		return errors.New("unknown task action")
	}
	if err := a.saveWebData("tasks.json", jobs); err != nil {
		return err
	}
	q.jobs = jobs
	a.TaskRevision++
	a.signal()
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return nil
}

// The worker starts at most one job, never changes the active browser
// Session and wakes immediately for edits, cancellation or server shutdown.
func (a *app) schedule() {
	for a.ctx.Err() == nil {
		a.mu.Lock()
		now := time.Now()
		var next int64
		due := -1
		for i, job := range a.queue.jobs {
			if job.State == "queued" || job.Enabled && job.Next > 0 && job.Next <= now.UnixMilli() {
				due = i
				break
			}
			if job.Enabled && job.Next > 0 && (next == 0 || job.Next < next) {
				next = job.Next
			}
		}
		if due >= 0 {
			err := a.runTask(due, now)
			if err != nil {
				a.queue.err = err
				a.TaskRevision++
				a.signal()
			}
			a.mu.Unlock()
			if err != nil {
				return
			}
			continue
		}
		a.mu.Unlock()
		var timer <-chan time.Time
		if next > 0 {
			timer = time.After(time.Until(time.UnixMilli(next)))
		}
		select {
		case <-timer:
		case <-a.queue.wake:
		case <-a.ctx.Done():
			return
		}
	}
}

// runTask enters and returns with mu held. Record the next occurrence before
// starting the child so a crash cannot repeat the same invocation.
func (a *app) runTask(index int, now time.Time) error {
	q := &a.queue
	job := &q.jobs[index]
	if job.State != "queued" {
		job.Next = job.nextAfter(now)
		job.Enabled = job.Next > 0
	}
	id, err := codingagent.GenerateSessionID()
	if err != nil {
		return err
	}
	job.Last, job.State, job.Error = now.UnixMilli(), "running", ""
	job.SessionID, job.LastWorkspace = id, job.Workspace
	if err := a.saveWebData("tasks.json", q.jobs); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Minute)
	q.cancel = cancel
	snapshot := *job
	a.TaskRevision++
	a.signal()
	a.mu.Unlock()

	err = a.executeTask(ctx, snapshot)
	cause := ctx.Err()
	cancel()

	a.mu.Lock()
	q.cancel = nil
	// Other tasks can be edited or removed while a child is running.
	index = slices.IndexFunc(q.jobs, func(t task) bool { return t.ID == snapshot.ID })
	job = &q.jobs[index]
	switch {
	case cause == context.Canceled:
		job.State = "cancelled"
	case cause == context.DeadlineExceeded:
		job.State, job.Error = "failed", "任务运行超过 30 分钟"
	case err != nil:
		job.State, job.Error = "failed", err.Error()
	default:
		job.State = "done"
	}
	if job.Enabled && job.Next <= time.Now().UnixMilli() {
		job.Next = job.nextAfter(time.Now())
		job.Enabled = job.Next > 0
	}
	a.TaskRevision++
	a.HistoryRevision++
	a.signal()
	return a.saveWebData("tasks.json", q.jobs)
}

// A separate print-mode process isolates the job's cwd, log, model and
// cancellation from the interactive runtime. No shell or prompt arguments.
func (a *app) executeTask(ctx context.Context, job task) error {
	cwd, err := workspacePath(job.Workspace)
	if err != nil {
		return err
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{"--print", "--offline", "--no-approve", "--no-extensions", "--no-mcp",
		"--no-skills", "--no-context-files", "--no-prompt-templates", "--tools", "read,grep,find,ls",
		"--session-id", job.SessionID, "--name", "自动化 · " + job.Name, "--model", job.Model}
	if a.sessionDir != "" {
		args = append(args, "--session-dir", a.sessionDir)
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = cwd
	cmd.Stdin = strings.NewReader(job.Prompt)
	if err := cmd.Run(); err != nil {
		return errors.New("运行失败，请检查模型配置或查看会话记录")
	}
	return nil
}
