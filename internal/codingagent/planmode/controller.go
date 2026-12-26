package planmode

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
)

// ExitDecision is the user/host decision when the model calls exit_plan_mode.
type ExitDecision struct {
	Approved bool
	Feedback string // optional revision guidance when Approved == false
	NextMode permissions.Mode
}

// PlanApprover asks the user or host to review the written plan before leaving
// Plan Mode and restoring write permissions.
type PlanApprover interface {
	ApprovePlan(ctx context.Context, planFile, planContent string) (ExitDecision, error)
}

// PlanApproverFunc adapts a plain function to PlanApprover.
type PlanApproverFunc func(ctx context.Context, planFile, planContent string) (ExitDecision, error)

func (f PlanApproverFunc) ApprovePlan(ctx context.Context, planFile, planContent string) (ExitDecision, error) {
	return f(ctx, planFile, planContent)
}

// PlanFilePath returns the dedicated markdown plan file for a session:
// <agentDir>/plans/<safeSessionID>.md.
func PlanFilePath(agentDir, sessionID string) string {
	safeID := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		default:
			return '_'
		}
	}, strings.TrimSpace(sessionID))
	if safeID == "" {
		safeID = "default"
	}
	return filepath.Join(agentDir, "plans", safeID+".md")
}

// Status is an immutable snapshot of the Plan Mode state machine.
type Status struct {
	Active       bool
	PlanFile     string
	PreviousMode permissions.Mode
}

// Controller manages the Plan Mode lifecycle, dedicated plan file path, and
// transitions on the underlying permissions.Engine.
// Mirrors Claude Code's EnterPlanModeTool + ExitPlanModeV2Tool state transitions.
type Controller struct {
	mu           sync.Mutex
	active       bool
	planFile     string
	previousMode permissions.Mode
	engine       *permissions.Engine
	approver     PlanApprover
	managed      bool
	draft        *managedDraft
}

// NewController constructs a Plan Mode controller wired to engine, planFile,
// and an optional exit approver.
func NewController(engine *permissions.Engine, planFile string, approver PlanApprover) *Controller {
	return &Controller{
		planFile: filepath.Clean(strings.TrimSpace(planFile)),
		engine:   engine,
		approver: approver,
	}
}

// Status returns a snapshot of the controller's current state.
func (c *Controller) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Status{
		Active:       c.active,
		PlanFile:     c.planFile,
		PreviousMode: c.previousMode,
	}
}

// Enter transitions the session into permissions.ModePlan, remembers the prior
// permission mode so Exit can restore it, and ensures the plan file directory exists.
func (c *Controller) Enter() (Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.planFile == "" || c.planFile == "." {
		return Status{}, errors.New("planmode: plan file path is required")
	}
	if c.managed {
		if c.engine == nil || (c.engine.Mode() == permissions.ModePlan) != c.active {
			return Status{}, errors.New("planmode: cannot take over a different permission policy")
		}
		root, err := openPlanDirectory(c.planFile, true)
		if err != nil {
			return Status{}, err
		}
		root.Close()
	} else if err := os.MkdirAll(filepath.Dir(c.planFile), 0o755); err != nil {
		return Status{}, fmt.Errorf("planmode: create plan dir: %w", err)
	}

	if !c.active {
		c.draft = nil
		if c.engine != nil {
			prev := c.engine.Mode()
			if prev == "" || prev == permissions.ModePlan {
				prev = permissions.ModeDefault
			}
			c.previousMode = prev
		} else {
			c.previousMode = permissions.ModeDefault
		}
		c.active = true
	}

	if c.engine != nil {
		path := c.planFile
		if c.managed {
			path = "" // Only the controller may save the submitted Markdown.
		}
		c.engine.SetPlanFilePath(path)
		c.engine.SetMode(permissions.ModePlan)
	}

	return Status{
		Active:       c.active,
		PlanFile:     c.planFile,
		PreviousMode: c.previousMode,
	}, nil
}

// ReadPlan returns the current markdown plan content from disk.
func (c *Controller) ReadPlan() (string, error) {
	c.mu.Lock()
	if c.managed {
		defer c.mu.Unlock()
		return c.draft.read(c.planFile)
	}
	planFile := c.planFile
	c.mu.Unlock()

	raw, err := os.ReadFile(planFile)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// Exit validates that a non-empty plan file has been written, asks PlanApprover
// for explicit approval, and restores the prior permission mode only when approved.
func (c *Controller) Exit(ctx context.Context) (ExitDecision, string, error) {
	if c.managed {
		return c.review(ctx, nil)
	}
	c.mu.Lock()
	active := c.active
	planFile := c.planFile
	prevMode := c.previousMode
	approver := c.approver
	c.mu.Unlock()

	if !active {
		return ExitDecision{}, "", errors.New("planmode: not currently in plan mode")
	}

	raw, err := os.ReadFile(planFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ExitDecision{}, "", fmt.Errorf("planmode: plan file %q does not exist yet; write the plan before exiting", planFile)
		}
		return ExitDecision{}, "", err
	}
	content := strings.TrimSpace(string(raw))
	if content == "" {
		return ExitDecision{}, "", fmt.Errorf("planmode: plan file %q is empty; write the plan before exiting", planFile)
	}

	if approver == nil {
		return ExitDecision{
			Approved: false,
			Feedback: "no plan approver configured; remaining in plan mode",
		}, content, nil
	}

	dec, err := approver.ApprovePlan(ctx, planFile, content)
	if err != nil {
		return ExitDecision{Approved: false}, content, err
	}
	if !dec.Approved {
		return dec, content, nil
	}

	nextMode := dec.NextMode
	if nextMode == "" || nextMode == permissions.ModePlan {
		nextMode = prevMode
		if nextMode == "" || nextMode == permissions.ModePlan {
			nextMode = permissions.ModeDefault
		}
	}
	dec.NextMode = nextMode

	c.mu.Lock()
	c.active = false
	if c.engine != nil {
		c.engine.SetPlanFilePath("")
		c.engine.SetMode(nextMode)
	}
	c.mu.Unlock()

	return dec, content, nil
}
