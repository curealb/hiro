package historybench

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

func message(text string) agent.AgentMessage {
	return agent.AgentMessage{User: &agent.UserMessage{Role: agent.RoleUser, Content: ai.UserText(text)}}
}

func TestHistoryConcurrentAppend(t *testing.T) {
	dir := t.TempDir()
	s, err := codingagent.NewSessionManagerWithDir(dir, dir).Create("live", "")
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.AppendMessage(message("stable anchor"))
	if err != nil {
		t.Fatal(err)
	}
	h := codingagent.NewHistoryService(s, dir)
	done := make(chan error, 1)
	go func() {
		for i := 0; i < 100; i++ {
			if _, err := s.AppendMessage(message("concurrent")); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for i := 0; i < 10; i++ {
		result, err := h.Search(t.Context(), codingagent.HistorySearchRequest{Query: "anchor"})
		if err != nil || len(result.Matches) != 1 || result.Matches[0].EntryID != id {
			t.Errorf("unstable lookup: %+v %v", result, err)
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// Each iteration rediscovers and scans an older session on disk. Setup writes
// and the empty active session are excluded from the throughput measurement.
func BenchmarkHistoryScan(b *testing.B) {
	dir := b.TempDir()
	mgr := codingagent.NewSessionManagerWithDir(dir, dir)
	old, err := mgr.Create("past", "")
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 1024; i++ {
		if _, err := old.AppendMessage(message(fmt.Sprintf("task-%04d %s", i, strings.Repeat("worker log: abc ", 64)))); err != nil {
			b.Fatal(err)
		}
	}
	info, err := os.Stat(old.Path())
	if err != nil {
		b.Fatal(err)
	}
	current, err := mgr.Create("current", "")
	if err != nil {
		b.Fatal(err)
	}
	h := codingagent.NewHistoryService(current, dir)
	b.SetBytes(info.Size())
	b.ReportAllocs()
	for b.Loop() {
		result, err := h.Search(b.Context(), codingagent.HistorySearchRequest{Query: "task-0512"})
		if err != nil || len(result.Matches) != 1 || result.Partial {
			b.Fatalf("%+v %v", result, err)
		}
	}
}
