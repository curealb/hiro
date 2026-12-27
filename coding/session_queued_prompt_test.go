package coding

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding/extension"
)

func TestSendQueuedPromptStoppedDuringBeforeAgentStart(t *testing.T) {
	for _, stop := range []string{"cancel context", "request abort"} {
		t.Run(stop, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			h := newQueueCharacterizationHarness(t, extension.Extension{Handlers: map[string][]extension.HandlerFn{
				"before_agent_start": {func(args ...any) (any, error) {
					close(entered)
					<-release // The hook returns normally even when its caller stopped.
					return nil, nil
				}},
			}}, nil)
			s := h.session
			images := []ai.ImageContent{sessionImageFixture(t)}
			const text = "UNSENT-DRAFT"
			msg := s.QueuedUserMessage(text, images)
			key := &msg.User.Content.(ai.UserContentBlocks)[0]
			s.Agent().Steer(msg)
			starts := 0
			s.Subscribe(func(ev agent.AgentEvent) {
				if _, ok := ev.(agent.MessageStartEvent); ok {
					starts++
				}
			})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- s.SendQueuedPrompt(ctx) }()
			select {
			case <-entered:
			case err := <-done:
				t.Fatalf("run ended before the hook: %v", err)
			}
			if s.Agent().HasQueuedMessages() {
				t.Error("expected the first batch to be claimed before before_agent_start")
			}
			if stop == "cancel context" {
				cancel()
			} else {
				s.RequestAbort()
			}
			close(release)
			err := <-done
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if starts != 0 || h.provider.callCount() != 0 || len(queueUserTexts(h)) > 0 || projectionContains(h, text) {
				t.Fatalf("stopped batch reached delivery: starts=%d, calls=%d, users=%v", starts, h.provider.callCount(), queueUserTexts(h))
			}
			if _, tracked := s.queuedImageMessages.Load(key); tracked || !s.IsIdle() || s.Agent().HasQueuedMessages() {
				t.Fatalf("after stop: tracked=%v, idle=%v, queued=%v", tracked, s.IsIdle(), s.Agent().HasQueuedMessages())
			}
			if !reflect.DeepEqual(msg.User.Content, BuildUserContent(text, images)) {
				t.Fatal("the undelivered draft changed")
			}
		})
	}
}

func TestSendQueuedPromptStartsWithOneBatch(t *testing.T) {
	for _, steer := range []bool{true, false} {
		name := "follow-up all"
		if steer {
			name = "steer one at a time"
		}
		t.Run(name, func(t *testing.T) {
			var triggers []string
			h := newQueueCharacterizationHarness(t, extension.Extension{Handlers: map[string][]extension.HandlerFn{
				"before_agent_start": {func(args ...any) (any, error) {
					triggers = append(triggers, args[0].(extension.BeforeAgentStartEvent).Prompt)
					return nil, nil
				}},
			}}, nil)
			reply := fauxReply("answer", ai.StopReasonStop, 0)
			h.provider.responses = []scriptedResponse{reply, reply}
			s := h.session
			s.Agent().SetSteeringMode(agent.QueueModeOneAtATime)
			s.Agent().SetFollowUpMode(agent.QueueModeAll)
			enqueue := s.Agent().FollowUp
			if steer {
				enqueue = s.Agent().Steer
			}
			first := s.QueuedUserMessage("BATCH-FIRST", nil)
			second := s.QueuedUserMessage("BATCH-SECOND", nil)
			enqueue(first)
			enqueue(second)
			var delivered []any
			s.Subscribe(func(ev agent.AgentEvent) {
				if start, ok := ev.(agent.MessageStartEvent); ok && start.Message.User != nil {
					delivered = append(delivered, start.Message.Identity())
				}
			})
			if err := s.SendQueuedPrompt(t.Context()); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(triggers, []string{"BATCH-FIRST"}) || !slices.Equal(delivered, []any{first.User, second.User}) {
				t.Fatalf("triggers %v, delivered identities %v", triggers, delivered)
			}
			wantCalls := 1
			if steer {
				wantCalls = 2
			}
			if h.provider.callCount() != wantCalls || s.Agent().HasQueuedMessages() || !s.IsIdle() {
				t.Fatalf("provider calls %d, queued %v, idle %v", h.provider.callCount(), s.Agent().HasQueuedMessages(), s.IsIdle())
			}
			for i := range wantCalls {
				request := requestJSON(h, i)
				wantSecond := 1
				if steer && i == 0 {
					wantSecond = 0
				}
				if strings.Count(request, "BATCH-FIRST") != 1 || strings.Count(request, "BATCH-SECOND") != wantSecond {
					t.Fatalf("unexpected batch in request %d: %s", i, request)
				}
			}
		})
	}
}

func TestSendQueuedPromptRejectsActiveCompactionWithoutClaimingMessages(t *testing.T) {
	h := newQueueCharacterizationHarness(t, extension.Extension{}, nil)
	s := h.session
	if err := s.beginManualCompaction(t.Context()); err != nil {
		t.Fatal(err)
	}
	msg := s.QueuedUserMessage("queued", nil)
	s.Agent().Steer(msg)
	err := s.SendQueuedPrompt(t.Context())
	s.finishCompaction()
	if !errors.Is(err, errPromptDuringCompaction) || !s.WithdrawQueuedUserMessage(msg.User) {
		t.Fatalf("expected rejection with message still withdrawable, got %v", err)
	}
	if err := s.SendQueuedPrompt(t.Context()); err != nil || h.provider.callCount() != 0 || len(queueUserTexts(h)) > 0 || !s.IsIdle() {
		t.Fatalf("withdrawal followed by empty dispatch: err=%v, calls=%d, transcript=%v, idle=%v", err, h.provider.callCount(), queueUserTexts(h), s.IsIdle())
	}
}
