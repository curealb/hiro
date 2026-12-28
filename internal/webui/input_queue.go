package webui

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/internal/jsstring"
)

// Snapshots only contain a preview of the submitted draft. The resolved files,
// image data, plan instructions and input-hook transformations stay server-side.
type queueItem struct {
	ID     string `json:"id"`
	Mode   string `json:"mode"`
	Text   string `json:"text"`
	Files  int    `json:"files,omitempty"`
	Paused bool   `json:"paused,omitempty"`
}

type queuedInput struct {
	queueItem
	draft        promptInput
	user         *agent.UserMessage
	held         bool   // follow-up waiting for a policy change, outside the Agent queue
	receipt      string // never included in the shared queue preview
	reader       string
	claimedUntil time.Time
}

func (a *app) queuePrompt(w http.ResponseWriter, r *http.Request, in promptInput) {
	cmd := jsstring.Trim(in.Message)
	if (in.StreamingBehavior != "steer" && in.StreamingBehavior != "followUp") ||
		strings.HasPrefix(cmd, "/") || strings.HasPrefix(cmd, "!") {
		http.Error(w, "只能引导或追加普通消息，指令请等本轮结束后再发送", http.StatusBadRequest)
		return
	}

	// Keep input hooks in submission order and prevent the owner from settling
	// while a hook awaits a dialog. The session may still abort or be replaced.
	a.inputMu.Lock()
	defer a.inputMu.Unlock()
	a.mu.Lock()
	ctx, s := a.runCtx, a.session
	current := func() bool {
		return ctx != nil && in.RunID != "" && in.RunID == a.RunID && s == a.session &&
			r.Header.Get("X-Hiro-Session") == a.SessionID && !a.stopping && ctx.Err() == nil
	}
	if !current() || (a.Busy != "compact" && !s.IsStreaming()) {
		a.mu.Unlock()
		accepted(w, errBusy)
		return
	}
	vision, plan := a.Model.Images, a.Mode == "plan"
	a.mu.Unlock()

	draft := in
	if err := a.resolveReferences(ctx, &in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	text, images, err := in.prepare(vision, plan)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	text, images, handled, err := s.RunInputHandlers(ctx, text, images, extension.InputSourceUser, in.StreamingBehavior)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !handled {
		a.mu.Lock()
		if !current() {
			a.mu.Unlock()
			accepted(w, errBusy)
			return
		}
		// Match InteractiveMode. These are local, queue-only operations, with
		// no callbacks. Publish the identity before message_start can consume it.
		msg := s.QueuedUserMessage(text, images)
		item := queueItem{ID: rand.Text(), Mode: in.StreamingBehavior, Text: fmt.Sprintf("%.180s", draft.Message), Files: len(in.Attachments)}
		held := in.StreamingBehavior == "followUp" && a.PendingPermission != ""
		a.queued = append(a.queued, queuedInput{queueItem: item, draft: draft, user: msg.User, held: held})
		if in.StreamingBehavior == "steer" {
			s.Agent().Steer(msg)
		} else if !held {
			s.Agent().FollowUp(msg)
		}
		a.signal()
		a.mu.Unlock()
	}
	w.WriteHeader(http.StatusAccepted)
}

func (a *app) withdraw(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID      string `json:"id"`
		Receipt string `json:"receipt"`
		Reader  string `json:"reader"`
	}
	if !decode(w, r, &in) {
		return
	}
	a.mu.Lock()
	i := slices.IndexFunc(a.queued, func(q queuedInput) bool { return q.ID == in.ID })
	if i < 0 || r.Header.Get("X-Hiro-Session") != a.SessionID || len(in.Reader) > 128 {
		a.mu.Unlock()
		accepted(w, errBusy)
		return
	}
	q := &a.queued[i]
	if in.Receipt != "" {
		if q.receipt != in.Receipt {
			a.mu.Unlock()
			accepted(w, errBusy)
			return
		}
		a.queued = slices.Delete(a.queued, i, i+1)
		a.signal()
		a.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// A second tab must not restore the same draft while the first is
	// acknowledging it. Allow the original tab to retry across a reload,
	// and release abandoned claims without expiring the draft itself.
	if q.reader != "" && q.reader != in.Reader && time.Now().Before(q.claimedUntil) {
		a.mu.Unlock()
		http.Error(w, "其他页面正在取回这条消息，请稍后重试", http.StatusLocked)
		return
	}
	// Stop delivery immediately. Until the editor confirms receipt, a lost
	// response or a reload must leave the original draft available to retry.
	if !q.Paused {
		if q.held {
			a.session.ForgetQueuedImages(q.user)
			q.held = false
		} else if !a.session.WithdrawQueuedUserMessage(q.user) {
			a.mu.Unlock()
			accepted(w, errBusy)
			return
		}
		q.Paused, q.user = true, nil
		a.signal()
	}
	if q.receipt == "" || q.reader != in.Reader {
		q.receipt = rand.Text()
	}
	q.reader = in.Reader
	q.claimedUntil = time.Now().Add(30 * time.Second)
	reply := struct {
		promptInput
		Receipt string `json:"receipt"`
	}{q.draft, q.receipt}
	a.mu.Unlock()
	writeJSON(w, reply)
}

// While a run is active a claimed message can still produce message_start.
// Once it settles, an input drained but never started is also recoverable.
func (a *app) pauseQueue(settled bool) {
	for j := range a.queued {
		q := &a.queued[j]
		if q.Paused {
			continue
		}
		if !a.session.WithdrawQueuedUserMessage(q.user) {
			if !settled && !q.held {
				continue
			}
			// A drained input whose turn failed before message_start.
			a.session.ForgetQueuedImages(q.user)
		}
		q.Paused, q.user, q.held = true, nil, false
	}
}

// Called with mu held, after binding the new policy or cancelling the change.
func (a *app) releaseFollowUps() {
	for i := range a.queued {
		q := &a.queued[i]
		if q.held {
			a.session.Agent().FollowUp(agent.AgentMessage{User: q.user})
			q.held = false
		}
	}
}

// The active Agent normally drains both queues. A manual compaction has no
// active Agent, and a submission can also land after a running Agent's last
// poll. Claim such inputs before publishing idle. An abort or a failed start
// leaves unprocessed drafts visible for withdrawal, never for implicit replay.
func (a *app) finishQueued(ctx context.Context, s *coding.Session, cancel context.CancelFunc, result error) error {
	for {
		a.inputMu.Lock()
		a.mu.Lock()
		a.inputMu.Unlock()
		if a.session != s || a.runCtx != ctx {
			a.mu.Unlock()
			return result
		}
		pending := slices.ContainsFunc(a.queued, func(q queuedInput) bool { return !q.Paused })
		failed := ctx.Err() != nil || a.Busy == "prompt" && (result != nil || s.AgentRunAbortRequested())
		// Late steering still belongs to the outgoing task. Once it settles,
		// close admission for the old run before probing a new sandbox.
		if value := a.PendingPermission; value != "" && (failed || !pending || !s.Agent().HasQueuedMessages()) {
			a.RunID = ""
			a.mu.Unlock()
			err := a.setControl(a.ctx, s, "permission", value)
			a.mu.Lock()
			a.PendingPermission = ""
			if err != nil {
				result = errors.Join(result, err)
				failed = true
			}
			if !failed && ctx.Err() == nil {
				a.RunID = rand.Text()
				a.releaseFollowUps()
			}
		}
		if failed || ctx.Err() != nil || !pending || !s.Agent().HasQueuedMessages() {
			a.pauseQueue(true)
			a.RunID, a.runCtx = "", nil
			a.mu.Unlock()
			return result
		}
		// Keep each draft until its own message_start. The Agent selects the
		// first batch using the same modes and priority as subsequent turns.
		a.Busy, a.abort = "prompt", cancel
		a.signal()
		a.mu.Unlock()

		if err := s.SendQueuedPrompt(ctx); err != nil {
			result = errors.Join(result, err)
		}
	}
}
