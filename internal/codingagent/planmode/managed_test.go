package planmode

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
)

func TestManagedPlanLifecycle(t *testing.T) {
	path := PlanFilePath(t.TempDir(), "s1")
	p := permissions.NewEngine(permissions.Policy{Mode: permissions.ModePlan})
	var calls int
	c := NewManagedController(p, path, PlanApproverFunc(func(_ context.Context, name, text string) (ExitDecision, error) {
		calls++
		body, err := os.ReadFile(name)
		if err != nil || name != path || string(body) != text || text != "# Complete plan\n" {
			t.Errorf("review got a different plan: %q, %v", text, err)
		}
		return ExitDecision{Approved: true, NextMode: permissions.ModeBypassPermissions}, nil
	}))
	if _, err := c.Enter(); err == nil || c.Status().Active {
		t.Fatal("took over an existing read-only policy")
	}
	if err := c.SavePlan("new"); err == nil {
		t.Fatal("saved without entering")
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("rejected enter created files")
	}
	p.SetMode(permissions.ModeAcceptEdits)
	for range 2 {
		if _, err := c.Enter(); err != nil {
			t.Fatal(err)
		}
		if decision, _, err := c.Exit(t.Context()); err == nil || decision.Approved {
			t.Fatal("approved without a fresh draft")
		}
		for _, name := range []string{"write", "edit", "bash"} {
			if dec := p.Evaluate(permissions.Request{ToolName: name, Subject: path}); dec.Behavior != permissions.BehaviorDeny {
				t.Fatalf("plan-mode %s: %+v", name, dec)
			}
		}
		if dec := p.Evaluate(permissions.Request{ToolName: "read", Subject: path}); dec.Behavior != permissions.BehaviorAllow {
			t.Fatal(dec)
		}
		if err := c.SavePlan("# Complete plan\n"); err != nil {
			t.Fatal(err)
		}
		if decision, _, err := c.Exit(t.Context()); err != nil || !decision.Approved || p.Mode() != permissions.ModeAcceptEdits {
			t.Fatalf("wrong approval: %+v, %v, mode %s", decision, err, p.Mode())
		}
	}
	if calls != 2 {
		t.Fatal(calls)
	}
}

func TestManagedPlanRejectsStaleApproval(t *testing.T) {
	for _, change := range []string{"replace", "rewrite", "cancel", "restart", "deadline", "resubmit"} {
		t.Run(change, func(t *testing.T) {
			path := PlanFilePath(t.TempDir(), "s1")
			p := permissions.NewEngine(permissions.Policy{Mode: permissions.ModeDefault})
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			ready, release := make(chan struct{}), make(chan struct{})
			c := NewManagedController(p, path, PlanApproverFunc(func(ctx context.Context, _, _ string) (ExitDecision, error) {
				close(ready)
				select {
				case <-release:
				case <-ctx.Done():
				}
				return ExitDecision{Approved: true}, nil
			}))
			if _, err := c.Enter(); err != nil {
				t.Fatal(err)
			}
			result := make(chan error, 1)
			go func() {
				d, _, err := c.SubmitPlan(ctx, "draft")
				if d.Approved {
					t.Error("approval accepted for an expired request")
				}
				result <- err
			}()
			select {
			case <-ready:
			case <-ctx.Done():
				t.Fatal("approval did not start")
			}
			if _, _, err := c.SubmitPlan(ctx, "second review"); err == nil {
				t.Fatal("duplicate review admitted")
			}
			switch change {
			case "replace":
				tmp := path + ".new"
				if err := os.WriteFile(tmp, []byte("draft"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(tmp, path); err != nil {
					t.Fatal(err)
				}
			case "rewrite":
				if err := os.WriteFile(path, []byte("wrong"), 0600); err != nil {
					t.Fatal(err)
				}
			case "cancel", "restart":
				c.Cancel()
				if p.Mode() != permissions.ModeDefault || c.Status().Active {
					t.Fatal("manual cancellation did not restore the previous mode")
				}
				if change == "restart" {
					if _, err := c.Enter(); err != nil {
						t.Fatal(err)
					}
					if err := c.SavePlan("draft"); err != nil {
						t.Fatal(err)
					}
				}
			case "deadline":
				cancel()
			case "resubmit":
				if err := c.SavePlan("revision"); err != nil {
					t.Fatal(err)
				}
			}
			close(release)
			if err := <-result; err == nil {
				t.Fatal("expected a stale review error")
			}
			if change != "cancel" && (!c.Status().Active || p.Mode() != permissions.ModePlan) {
				t.Fatal("late approval changed permissions")
			}
		})
	}
}

func TestManagedPlanRejectsLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix link protections")
	}
	for _, kind := range []string{"symlink", "directory", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			path := PlanFilePath(dir, "s1")
			other := filepath.Join(dir, "untouched.md")
			if err := os.WriteFile(other, []byte("private"), 0600); err != nil {
				t.Fatal(err)
			}
			p := permissions.NewEngine(permissions.Policy{})
			c := NewManagedController(p, path, nil)
			if _, err := c.Enter(); err != nil {
				t.Fatal(err)
			}
			var err error
			switch kind {
			case "symlink":
				err = os.Symlink(other, path)
			case "directory":
				if err := os.Remove(filepath.Dir(path)); err != nil {
					t.Fatal(err)
				}
				err = os.Symlink(dir, filepath.Dir(path))
			case "hardlink":
				err = os.Link(other, path)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := c.SavePlan("overwrite"); err == nil {
				t.Fatal("unsafe plan path accepted")
			}
			if contents, err := os.ReadFile(other); err != nil || string(contents) != "private" {
				t.Fatalf("changed private file, %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "s1.md")); !os.IsNotExist(err) {
				t.Fatal("wrote through symlinked directory")
			}
		})
	}
}
