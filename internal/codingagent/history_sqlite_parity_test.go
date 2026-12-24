//go:build historyfts5

package codingagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Compare the full ordered responses, including snippets, truncation and partial
// flags. Compare both SQL paths to the original log on the same frozen corpus.
func checkHistoryParity(t *testing.T, h *HistoryService, snap *historySnapshot, req HistorySearchRequest) HistorySearchResult {
	t.Helper()
	want, err := h.SearchJSONL(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	for _, fts := range []bool{false, true} {
		got, err := snap.search(t.Context(), req, fts)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("query=%q role=%q fts=%t error=%v\nSQL=%+v\nJSONL=%+v", req.Query, req.Role, fts, err, got, want)
		}
	}
	c, err := newHistorySearch(req)
	if err != nil {
		t.Fatal(err)
	}
	c.result.Partial = snap.partial
	got, err := searchHistoryIndex(t.Context(), snap.db, c)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("hybrid %q: %+v %v, want %+v", req.Query, got, err, want)
	}
	c, _ = newHistorySearch(req)
	got, err = h.indexedSearch(t.Context(), c)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("persistent %q: %+v %v, want %+v", req.Query, got, err, want)
	}
	return want
}

func TestHistorySQLiteParity(t *testing.T) {
	sm := tempSessionMgr(t)
	old := historyFixture(t, sm, "past")
	mustAppendContextMessage(t, old, mkUserMsg(strings.Repeat("甲", 300)+`内存泄漏 "quoted" Straße ÉCHO * OR x%_ y:~`+strings.Repeat("乙", 300)))
	mustAppendContextMessage(t, old, mkUserMsg("before\x00after"))
	call := historyCall(t, old, "cmd", "TOKEN=privateValue go test -run TestLeak -count=100 ./pkg/a.go")
	historyResult(t, old, "bash", "cmd", "FAIL: LEAK_712")
	mustCompact(t, old, "Earlier summary", "", 9000)
	other := historyFixture(t, NewSessionManagerWithDir(t.TempDir(), sm.SessionDir()), "other")
	mustAppendContextMessage(t, other, mkUserMsg("foreignMarker"))
	s := historyFixture(t, sm, "current")
	root := *s.GetLeafID()
	mustAppendContextMessage(t, s, mkUserMsg("abandonedMarker"))
	if err := s.Branch(root); err != nil {
		t.Fatal(err)
	}
	mustEdit(t, s, mustAppendContextMessage(t, s, mkUserMsg("hiddenMarker")), nil)
	mustEdit(t, s, mustAppendContextMessage(t, s, mkUserMsg("replacedMarker")), replacementText(t, "visibleReplacement"))
	historyResult(t, s, "history_read", "self", "recursiveMarker")
	for range 150 {
		mustAppendContextMessage(t, s, mkUserMsg("shared"+strings.Repeat("<", 280)))
	}
	h := NewHistoryService(s, sm.CWD())
	snap := buildHistorySnapshot(t, h)
	for _, q := range []string{"内", "泄漏", "内存泄漏", `"quoted"`, ` "quoted" straße `, "écho", "* OR", "x%_", "y:~", "before", "\x00", "after", "e\x00a", "-count=100", "./pkg/a.go", "bash", "LEAK_712", "redacted", "summary", "visibleReplacement", "first message"} {
		got := checkHistoryParity(t, h, snap, HistorySearchRequest{Query: q})
		if len(got.Matches) == 0 || got.Partial {
			t.Fatalf("missing match for %q", q)
		}
	}
	for _, q := range []string{"privateValue", "foreignMarker", "abandonedMarker", "hiddenMarker", "replacedMarker", "recursiveMarker", "go.*", `" OR "`} {
		got := checkHistoryParity(t, h, snap, HistorySearchRequest{Query: q})
		if len(got.Matches) != 0 {
			t.Fatalf("unexpected hit for %q", q)
		}
	}
	for _, role := range []string{"all", "user", "assistant", "toolCall", "toolResult"} {
		checkHistoryParity(t, h, snap, HistorySearchRequest{Query: "bash", Role: role, Limit: new(1)})
	}
	for _, limit := range []int{1, 10, 30} {
		got := checkHistoryParity(t, h, snap, HistorySearchRequest{Query: "shared", Limit: &limit})
		if !got.Truncated || len(got.Matches) == 0 || len(got.Matches) > limit {
			t.Fatal("response limit not applied")
		}
	}
	// Verify original logs remain authoritative even for IDs returned by FTS.
	hits, err := snap.search(t.Context(), HistorySearchRequest{Query: "TestLeak"}, true)
	if err != nil || len(hits.Matches) != 1 || hits.Matches[0].EntryID != call {
		t.Fatal(hits, err)
	}
	hit := hits.Matches[0]
	read, err := h.Read(t.Context(), HistoryReadRequest{SessionID: hit.SessionID, EntryIDs: []string{hit.EntryID}, Before: new(0), After: new(0)})
	if err != nil || len(read.Entries) != 3 || read.Entries[0].Role != "toolCall" ||
		read.Entries[1].Role != "assistant" || read.Entries[2].Content != "FAIL: LEAK_712" ||
		read.Entries[0].ToolCallID != read.Entries[2].ToolCallID {
		t.Fatal(read, err)
	}
}

func TestHistorySQLiteRebuild(t *testing.T) {
	sm := tempSessionMgr(t)
	old := historyFixture(t, sm, "older")
	id := mustAppendContextMessage(t, old, mkUserMsg("old data"))
	s := historyFixture(t, sm, "current")
	leaf := *s.GetLeafID()
	mustAppendContextMessage(t, s, mkUserMsg("moving leaf"))
	h := NewHistoryService(s, sm.CWD())
	first := buildHistorySnapshot(t, h)
	for _, q := range []string{"old data", "moving leaf"} {
		if got := checkHistoryParity(t, h, first, HistorySearchRequest{Query: q}); len(got.Matches) != 1 {
			t.Fatal(got)
		}
	}
	if err := s.Branch(leaf); err != nil {
		t.Fatal(err)
	}
	mustAppendContextMessage(t, s, mkUserMsg("new branch"))
	if err := os.Remove(old.Path()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Read(t.Context(), HistoryReadRequest{SessionID: old.ID(), EntryIDs: []string{id}}); !errors.Is(err, errHistoryUnavailable) {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sm.SessionDir(), "bad.jsonl"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	next := buildHistorySnapshot(t, h)
	for _, q := range []string{"old data", "moving leaf", "new branch"} {
		got := checkHistoryParity(t, h, next, HistorySearchRequest{Query: q})
		want := 0
		if q == "new branch" {
			want = 1
		}
		if !got.Partial || len(got.Matches) != want {
			t.Fatal(got)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, fts := range []bool{false, true} {
		if _, err := next.search(ctx, HistorySearchRequest{Query: "branch"}, fts); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		for _, req := range []HistorySearchRequest{{Query: " "}, {Query: "a", Limit: new(31)}, {Query: "b", Role: "system"}} {
			if _, err := next.search(t.Context(), req, fts); err == nil {
				t.Fatalf("accepted %+v", req)
			}
		}
	}
}
