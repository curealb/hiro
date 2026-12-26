package codingagent

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestHistoryReadWindowsAndPairs(t *testing.T) {
	sm := tempSessionMgr(t)
	old := historyFixture(t, sm, "old")
	call := historyCall(t, old, "c", "go test -count=100 ./worker")
	middle := mustAppendContextMessage(t, old, mkUserMsg("wait"))
	result := historyResult(t, old, "bash", "c", "FAIL worker")
	mustCompact(t, old, "done", "", 1000)
	h := NewHistoryService(historyFixture(t, sm, "live"), sm.CWD())
	req := HistoryReadRequest{SessionID: "old", EntryIDs: []string{result}, Before: new(0), After: new(0)}
	got, err := h.Read(t.Context(), req)
	if err != nil || len(got.Entries) != 2 || got.Entries[0].EntryID != call || got.Entries[1].EntryID != result || got.Entries[1].Content != "FAIL worker" {
		t.Fatalf("%+v %v", got, err)
	}
	req.EntryIDs = []string{middle, result, middle}
	req.Before, req.After = new(1), new(1)
	got, err = h.Read(t.Context(), req)
	if err != nil || len(got.Entries) != 5 || got.Entries[2].EntryID != middle || got.Entries[4].Role != "compaction" {
		t.Fatalf("%+v %v", got, err)
	}
	if err := os.Remove(old.Path()); err != nil {
		t.Fatal(err)
	}
	if _, err = h.Read(t.Context(), req); !errors.Is(err, errHistoryUnavailable) {
		t.Fatal(err)
	}
}

func TestHistoryReadRejectsInaccessibleIDs(t *testing.T) {
	sm := tempSessionMgr(t)
	other := historyFixture(t, NewSessionManagerWithDir(t.TempDir(), sm.SessionDir()), "other")
	s := historyFixture(t, sm, "live")
	first := *s.GetLeafID()
	branch := mustAppendContextMessage(t, s, mkUserMsg("abandoned"))
	if err := s.Branch(first); err != nil {
		t.Fatal(err)
	}
	hidden := mustAppendContextMessage(t, s, mkUserMsg("hidden"))
	mustEdit(t, s, hidden, nil)
	h := NewHistoryService(s, sm.CWD())
	for _, req := range []HistoryReadRequest{
		{SessionID: "live", EntryIDs: []string{first, branch}},
		{SessionID: "live", EntryIDs: []string{hidden}},
		{SessionID: "other", EntryIDs: []string{*other.GetLeafID()}},
		{SessionID: other.Path(), EntryIDs: []string{first}},
		{SessionID: "live", EntryIDs: []string{first}, Before: new(-1)},
		{SessionID: "live", EntryIDs: []string{first}, After: new(11)},
		{SessionID: "live", EntryIDs: make([]string, 11)},
		{},
	} {
		if got, err := h.Read(t.Context(), req); err == nil || len(got.Entries) > 0 {
			t.Fatalf("unexpected access: %+v", got)
		}
	}
}

func TestHistoryReadBounded(t *testing.T) {
	sm := tempSessionMgr(t)
	s := historyFixture(t, sm, "live")
	for i := 0; i < 8; i++ {
		mustAppendContextMessage(t, s, mkUserMsg(strings.Repeat("泄漏", 2000)))
	}
	target := mustAppendContextMessage(t, s, mkUserMsg("evidence"+strings.Repeat("<", 10000)))
	h := NewHistoryService(s, sm.CWD())
	got, err := h.Read(t.Context(), HistoryReadRequest{SessionID: s.ID(), EntryIDs: []string{target}, Before: new(10)})
	raw, _ := json.Marshal(got)
	if err != nil || len(raw) > 32768 || !got.Truncated || len(got.Entries) == 0 || got.Entries[len(got.Entries)-1].EntryID != target {
		t.Fatalf("len=%d err=%v", len(raw), err)
	}
	for _, r := range got.Entries {
		if !utf8.ValidString(r.Content) || len(r.Content) > 8192 || (r.Content != "first message" && !r.Truncated) {
			t.Fatal(r.EntryID)
		}
	}
}

func TestHistoryConversationScopeAndRedaction(t *testing.T) {
	sm := tempSessionMgr(t)
	old := historyFixture(t, sm, "old")
	historyCall(t, old, "c", "private command")
	historyResult(t, old, "bash", "c", "private output")
	mustAppendContextMessage(t, old, mkUserMsg("answer token=plain-secret"))
	h := NewHistoryService(historyFixture(t, sm, "live"), sm.CWD())
	var got []string
	err := h.WalkConversation(t.Context(), "old", func(r HistoryRecord) { got = append(got, r.Content) })
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(got, "\n")
	if !strings.Contains(all, "answer token=[redacted]") || strings.Contains(all, "private") || strings.Contains(all, "plain-secret") {
		t.Fatal(all)
	}
	if err := h.WalkConversation(t.Context(), "../old", func(HistoryRecord) {}); !errors.Is(err, errHistoryUnavailable) {
		t.Fatalf("bad session: %v", err)
	}
}
