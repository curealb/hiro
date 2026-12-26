package runner

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Pi-in-Go/PiG/internal/analysis/inspect"
)

// The command surface is an enum of existing analyzers. There is no shell,
// model-supplied executable, argv, environment, working directory or TTY.
var inspectionNames = []string{"read", "grep", "file_info", "binary_info", "hex_view", "strings_view", "log_view"}

type inspectionJob struct {
	cancel context.CancelFunc
	done   chan struct{}
	result inspect.Result
	err    error
}

// Job control tools run sequentially. Background workers only write their
// own result and publish it by closing done. They share normal analyzer slots.
func (s *Session) stopJobs() {
	for _, job := range s.jobs {
		job.cancel()
	}
	for _, job := range s.jobs {
		<-job.done
	}
	s.jobs = nil
	s.turnCtx = nil
}

func (s *Session) jobTool(ctx context.Context, name string, a arguments, local bool) (inspect.Result, error) {
	var empty inspect.Result
	wait := 1000
	if a.YieldTimeMS != nil {
		wait = *a.YieldTimeMS
	}
	if wait < 0 || wait > 60000 {
		return empty, errors.New("yieldTimeMs out of range")
	}
	id := a.ID
	if name == "exec_command" {
		enabled := slices.Contains(s.Config.Tools, a.Operation)
		if s.coding != nil && (a.Operation == "read" || a.Operation == "grep") {
			for _, active := range s.agent.Tools() {
				if active.Name() == a.Operation {
					enabled = true
				}
			}
		}
		if !slices.Contains(inspectionNames, a.Operation) || !enabled {
			return empty, errors.New("operation must be an enabled read-only analyzer")
		}
		if local {
			return s.runInspection(ctx, a.Operation, a)
		}
		if s.turnCtx == nil {
			return empty, errors.New("no active analysis turn")
		}
		if len(s.jobs) >= s.Config.Sandbox.MaxConcurrency {
			return empty, errors.New("collect outstanding job results with write_stdin first")
		}
		if s.jobs == nil {
			s.jobs = make(map[string]*inspectionJob)
		}
		taskCtx, cancel := context.WithCancel(s.turnCtx)
		job := &inspectionJob{cancel: cancel, done: make(chan struct{})}
		id = rand.Text()
		s.jobs[id] = job
		go func() {
			defer close(job.done)
			defer cancel()
			job.result, job.err = s.runInspection(taskCtx, a.Operation, a)
		}()
	}
	job := s.jobs[id]
	if job == nil {
		return empty, errors.New("unknown job for this analysis turn")
	}
	switch a.Chars {
	case "\x03":
		job.cancel()
		<-job.done
		delete(s.jobs, id)
		return inspect.Result{Text: "Job cancelled"}, nil
	case "":
	default:
		return empty, errors.New("analyzers do not accept stdin; poll with empty chars")
	}
	select {
	case <-ctx.Done():
		job.cancel()
		return empty, ctx.Err()
	case <-job.done:
		delete(s.jobs, id)
		return job.result, job.err
	case <-time.After(time.Duration(wait) * time.Millisecond):
		return inspect.Result{Text: fmt.Sprintf("Pending job id=%s; poll with write_stdin", id)}, nil
	}
}
