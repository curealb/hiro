package subagent

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/ai"
)

func TestTaskManagerLaunchCompleteAndNotifyOnce(t *testing.T) {
	model := &ai.Model{
		ID:           "mock-model",
		DisplayName:  "Mock Model",
		Input:        []string{"text"},
		ProviderMeta: ai.ProviderMetadata{ProviderID: "mock", API: ai.API("mock")},
	}

	var notifyCount atomic.Int32
	notifiedCh := make(chan TaskSnapshot, 1)
	mgr := NewTaskManager(func(snap TaskSnapshot) {
		notifyCount.Add(1)
		notifiedCh <- snap
	})

	streamFn := func(_ context.Context, m *ai.Model, _ ai.TranscriptContext, _ ai.StreamOptions) (*ai.AssistantMessageEventStream, error) {
		stream := ai.NewAssistantMessageEventStream()
		go func() {
			defer stream.End()
			msg := ai.AssistantMessage{
				Provider:   m.ProviderMeta.ProviderID,
				Model:      m.ID,
				StopReason: ai.StopReasonStop,
				Content:    []ai.AssistantContentBlock{ai.TextContent{Text: "background result ready"}},
				Usage:      ai.Usage{Input: 40, Output: 10, TotalTokens: 50},
			}
			_ = stream.Push(ai.DoneEvent{Reason: ai.StopReasonStop, Message: &msg})
		}()
		return stream, nil
	}

	reg := NewRegistry()
	explore, _ := reg.Get("explore")

	snap, err := mgr.Launch(RunRequest{
		Definition:  explore,
		Description: "scan background",
		Prompt:      "Scan files",
		Model:       model,
		StreamFn:    streamFn,
	})
	if err != nil {
		t.Fatalf("Launch failed: %v", err)
	}
	if snap.Status != TaskRunning || !strings.HasPrefix(snap.ID, "agent-") {
		t.Fatalf("unexpected initial snapshot: %+v", snap)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	doneSnap, err := mgr.Wait(ctx, snap.ID)
	if err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	if doneSnap.Status != TaskCompleted || doneSnap.Result.Content != "background result ready" {
		t.Fatalf("unexpected final snapshot: %+v", doneSnap)
	}

	select {
	case n := <-notifiedCh:
		if n.ID != snap.ID || n.Status != TaskCompleted {
			t.Fatalf("unexpected notification snapshot: %+v", n)
		}
		xml := FormatNotification(n)
		if !strings.Contains(xml, "<task-notification>") || !strings.Contains(xml, "background result ready") || !strings.Contains(xml, "total_tokens=50") {
			t.Fatalf("unexpected formatted notification:\n%s", xml)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for completion notification")
	}

	if notifyCount.Load() != 1 {
		t.Fatalf("expected exactly 1 notification, got %d", notifyCount.Load())
	}
}

func TestTaskManagerCancelStopsRunningTask(t *testing.T) {
	model := &ai.Model{
		ID:           "mock-model",
		DisplayName:  "Mock Model",
		Input:        []string{"text"},
		ProviderMeta: ai.ProviderMetadata{ProviderID: "mock", API: ai.API("mock")},
	}

	started := make(chan struct{})
	streamFn := func(ctx context.Context, _ *ai.Model, _ ai.TranscriptContext, _ ai.StreamOptions) (*ai.AssistantMessageEventStream, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}

	mgr := NewTaskManager(nil)
	reg := NewRegistry()
	def, _ := reg.Get("explore")

	snap, err := mgr.Launch(RunRequest{
		Definition:  def,
		Description: "slow job",
		Prompt:      "Wait forever",
		Model:       model,
		StreamFn:    streamFn,
	})
	if err != nil {
		t.Fatalf("Launch failed: %v", err)
	}

	<-started
	if !mgr.Cancel(snap.ID) {
		t.Fatal("expected Cancel to return true for running task")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	doneSnap, err := mgr.Wait(ctx, snap.ID)
	if err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	if doneSnap.Status != TaskCancelled {
		t.Fatalf("Status = %q, want %q", doneSnap.Status, TaskCancelled)
	}
	if mgr.Cancel(snap.ID) {
		t.Fatal("expected second Cancel on finished task to return false")
	}
}
