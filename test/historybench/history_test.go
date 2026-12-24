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
	var builder codingagent.HistoryIndexBuilder
	t.Cleanup(builder.Close)
	h := builder.NewService(s, dir)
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

func TestHistoryAcrossSimilarSessions(t *testing.T) {
	root, dir, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	tc := task{kind: "command", topic: "ParserRetry issue-418", want: "pytest -k retry --maxfail=3"}
	evidence := seed(t, root, cwd, dir, tc)
	mgr := codingagent.NewSessionManagerWithDir(cwd, dir)
	for i := range 16 {
		s, err := mgr.Create(fmt.Sprintf("noise-%02d", i), "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AppendMessage(message(fmt.Sprintf("ParserRetry issue-%d 建议试试 make check", i))); err != nil {
			t.Fatal(err)
		}
	}
	current, err := mgr.Create("current", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := current.AppendMessage(message("ParserRetry issue-418 实际执行了什么命令？")); err != nil {
		t.Fatal(err)
	}
	var builder codingagent.HistoryIndexBuilder
	t.Cleanup(builder.Close)
	h := builder.NewService(current, cwd)
	broad, err := h.Search(t.Context(), codingagent.HistorySearchRequest{Query: "ParserRetry"})
	if err != nil || broad.Partial || !broad.Truncated || len(broad.Matches) != 10 {
		t.Fatalf("broad search: %+v %v", broad, err)
	}
	hits, err := h.Search(t.Context(), codingagent.HistorySearchRequest{Query: "issue-418", Role: "user"})
	if err != nil || hits.Partial || hits.Truncated || len(hits.Matches) != 2 {
		t.Fatalf("specific search: %+v %v", hits, err)
	}
	// Follow the actual hit IDs. The question in the active session also
	// matches the issue number, but provides no evidence of execution.
	for _, hit := range hits.Matches {
		if hit.SessionID == current.ID() {
			continue
		}
		window, err := h.Read(t.Context(), codingagent.HistoryReadRequest{SessionID: hit.SessionID, EntryIDs: []string{hit.EntryID}})
		if err != nil || window.Truncated {
			t.Fatalf("read: %+v %v", window, err)
		}
		for _, entry := range window.Entries {
			if entry.Role == "toolCall" && entry.Content == tc.want && entry.EntryID == evidence && entry.SessionID == "past" {
				return
			}
		}
	}
	t.Fatal("missing original command among similar sessions")
}

func historyCorpus(b *testing.B, sessions int) (*codingagent.HistoryService, int64) {
	dir := b.TempDir()
	mgr := codingagent.NewSessionManagerWithDir(dir, dir)
	var size int64
	padding := strings.Repeat("worker log: abc ", 64)
	for n := range sessions {
		old, err := mgr.Create(fmt.Sprintf("past-%03d", n), "")
		if err != nil {
			b.Fatal(err)
		}
		for i := range 1024 {
			if _, err := old.AppendMessage(message(fmt.Sprintf("task-%04d %s", n*1024+i, padding))); err != nil {
				b.Fatal(err)
			}
		}
		info, err := os.Stat(old.Path())
		if err != nil {
			b.Fatal(err)
		}
		size += info.Size()
	}
	current, err := mgr.Create("current", "")
	if err != nil {
		b.Fatal(err)
	}
	return codingagent.NewHistoryService(current, dir), size
}

// Each iteration rediscovers and scans the sessions on disk. Setup writes
// and the empty active session are excluded from the throughput measurement.
func BenchmarkHistoryScan(b *testing.B) {
	h, size := historyCorpus(b, 1)
	benchmarkHistoryQuery(b, h, size, "task-0512", 1)
}

func BenchmarkHistoryScale(b *testing.B) {
	for _, sessions := range []int{1, 16, 64} {
		b.Run(fmt.Sprintf("sessions-%d", sessions), func(b *testing.B) {
			h, size := historyCorpus(b, sessions)
			b.Run("specific", func(b *testing.B) {
				benchmarkHistoryQuery(b, h, size, "task-0512", 1)
			})
			b.Run("common", func(b *testing.B) {
				benchmarkHistoryQuery(b, h, size, "worker", sessions*1024)
			})
		})
	}
}

func benchmarkHistoryQuery(b *testing.B, h *codingagent.HistoryService, size int64, query string, totalMatches int) {
	const defaultLimit = 10
	b.SetBytes(size)
	b.ReportAllocs()
	for b.Loop() {
		result, err := h.SearchJSONL(b.Context(), codingagent.HistorySearchRequest{Query: query})
		if err != nil || len(result.Matches) != min(totalMatches, defaultLimit) || result.Partial || result.Truncated != (totalMatches > defaultLimit) {
			b.Fatalf("%+v %v", result, err)
		}
	}
}
