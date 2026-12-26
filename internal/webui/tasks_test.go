package webui

import (
	"testing"
	"time"
)

func TestWebTaskNextRun(t *testing.T) {
	base := time.Date(2026, 2, 10, 9, 30, 0, 0, time.UTC)
	spec := taskSpec{Schedule: "interval", Minutes: 30, Start: base.UnixMilli()}
	if got := spec.nextAfter(base.Add(-time.Second)); got != spec.Start {
		t.Fatalf("first run = %v", got)
	}
	// A long-running job does not enqueue all missed intervals.
	if got := spec.nextAfter(base.Add(2 * time.Hour)); got != base.Add(150*time.Minute).UnixMilli() {
		t.Fatalf("interval = %v", got)
	}
	spec.Schedule = "once"
	if got := spec.nextAfter(base); got != 0 {
		t.Fatalf("one-shot repeated: %v", got)
	}
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no IANA time zones")
	}
	spec.Schedule, spec.Zone = "daily", loc.String()
	wall := time.Date(2026, 3, 7, 9, 30, 0, 0, loc)
	spec.Start = wall.UnixMilli()
	next := time.UnixMilli(spec.nextAfter(wall)).In(loc)
	if next.Hour() != 9 || next.Minute() != 30 || next.Sub(wall) != 23*time.Hour {
		t.Fatalf("daily run drifted across DST: %v", next)
	}
}

func TestWebTaskValidation(t *testing.T) {
	now := time.Now()
	s := taskSpec{Name: "name", Prompt: "prompt", Workspace: t.TempDir(), Model: "test/faux", Schedule: "once", Start: now.Add(time.Minute).UnixMilli()}
	if err := s.validate(now); err != nil {
		t.Fatal(err)
	}
	s.Start = now.Add(-time.Minute).UnixMilli()
	if s.validate(now) == nil {
		t.Fatal("accepted past one-shot")
	}
	s.Schedule = "interval"
	if s.validate(now) == nil {
		t.Fatal("accepted zero duration")
	}
	s.Schedule, s.Zone = "daily", "invalid/zone"
	if s.validate(now) == nil {
		t.Fatal("accepted invalid zone")
	}
}

func TestWebTaskLockAndRecovery(t *testing.T) {
	dir := t.TempDir()
	first := app{agentDir: dir}
	if err := first.initTasks(); err != nil {
		t.Fatal(err)
	}
	second := app{agentDir: dir}
	if err := second.initTasks(); err == nil {
		t.Fatal("two servers acquired the same schedule")
	}
	saved := []task{{ID: "test", State: "running", taskSpec: taskSpec{
		Name: "test", Workspace: dir, Model: "test/faux", Prompt: "check", Schedule: "once", Start: time.Now().UnixMilli(),
	}}}
	if err := first.saveWebData("tasks.json", saved); err != nil {
		t.Fatal(err)
	}
	if err := first.queue.lock.Unlock(); err != nil {
		t.Fatal(err)
	}
	if err := second.initTasks(); err != nil {
		t.Fatal(err)
	}
	defer second.queue.lock.Unlock()
	if len(second.queue.jobs) != 1 || second.queue.jobs[0].State != "cancelled" || second.queue.jobs[0].Enabled {
		t.Fatalf("unexpected task recovery: %#v", second.queue.jobs)
	}
}
