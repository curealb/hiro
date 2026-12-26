package planmode

import (
	"context"
	"errors"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
)

// NewManagedController keeps all ordinary file writes disabled while planning.
// The host supplies the session's private PlanFilePath and an interactive review.
func NewManagedController(engine *permissions.Engine, planFile string, approver PlanApprover) *Controller {
	c := NewController(engine, planFile, approver)
	c.managed = true
	return c
}

// Managed distinguishes the host-controlled submission flow from SDK file-based plans.
func (c *Controller) Managed() bool { return c != nil && c.managed }

type managedDraft struct {
	text   string
	file   os.FileInfo
	cancel context.CancelFunc // non-nil only during review
}

// Cancel abandons a plan at the user's request. A late approval cannot apply
// to a subsequent plan, even if its content is identical.
func (c *Controller) Cancel() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active {
		return
	}
	if c.draft != nil && c.draft.cancel != nil {
		c.draft.cancel()
	}
	c.active, c.draft = false, nil
	if c.engine != nil && c.engine.Mode() == permissions.ModePlan {
		c.engine.SetPlanFilePath("")
		c.engine.SetMode(c.previousMode)
	}
}

// SavePlan replaces the draft for the current managed planning session.
func (c *Controller) SavePlan(content string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.saveLocked(content)
}

func (c *Controller) saveLocked(content string) error {
	if !c.managed || !c.active || c.engine.Mode() != permissions.ModePlan {
		return errors.New("planmode: enter managed plan mode before saving a plan")
	}
	if strings.TrimSpace(content) == "" || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return errors.New("planmode: plan must contain nonempty Markdown text")
	}
	file, err := writePlan(c.planFile, content)
	if err != nil {
		return err
	}
	if c.draft != nil && c.draft.cancel != nil {
		c.draft.cancel()
	}
	c.draft = &managedDraft{text: content, file: file}
	return nil
}

// SubmitPlan binds the tool's exact content to the review without leaving a
// gap between SavePlan and Exit in which another caller could swap drafts.
func (c *Controller) SubmitPlan(ctx context.Context, content string) (ExitDecision, string, error) {
	return c.review(ctx, &content)
}

func (c *Controller) review(ctx context.Context, content *string) (ExitDecision, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return ExitDecision{}, "", err
	}
	if !c.managed || !c.active || c.engine.Mode() != permissions.ModePlan {
		return ExitDecision{}, "", errors.New("planmode: not currently in managed plan mode")
	}
	if c.draft != nil && c.draft.cancel != nil {
		return ExitDecision{}, "", errors.New("planmode: already awaiting approval")
	}
	if content != nil {
		if err := c.saveLocked(*content); err != nil {
			return ExitDecision{}, "", err
		}
	}
	draft := c.draft
	text, err := draft.read(c.planFile)
	if err != nil {
		return ExitDecision{}, "", err
	}
	if c.approver == nil {
		return ExitDecision{Feedback: "no plan approver configured"}, text, nil
	}
	reviewCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	draft.cancel = cancel
	// The approver can call Status or Cancel. Reacquire the lock even if a
	// host callback panics and the caller's tool boundary recovers.
	dec, err := func() (ExitDecision, error) {
		c.mu.Unlock()
		defer func() {
			c.mu.Lock()
			draft.cancel = nil
		}()
		return c.approver.ApprovePlan(reviewCtx, c.planFile, text)
	}()
	if err != nil {
		return ExitDecision{}, text, err
	}
	if err := reviewCtx.Err(); err != nil {
		return ExitDecision{}, text, err
	}
	if !c.active || c.draft != draft || c.engine.Mode() != permissions.ModePlan {
		return ExitDecision{}, text, errors.New("planmode: the reviewed plan is no longer active")
	}
	if !dec.Approved {
		return dec, text, nil
	}
	if _, err := draft.read(c.planFile); err != nil {
		return ExitDecision{}, text, err
	}
	if err := reviewCtx.Err(); err != nil {
		return ExitDecision{}, text, err
	}
	// Approval never grants a more permissive policy than the original.
	dec.NextMode = c.previousMode
	c.active = false
	c.engine.SetMode(dec.NextMode)
	return dec, text, nil
}
