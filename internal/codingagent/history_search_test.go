package codingagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestHistorySearch(t *testing.T) {
	sm := tempSessionMgr(t)
	old := historyFixture(t, sm, "past")
	long := strings.Repeat("甲", 300) + "内存泄漏" + strings.Repeat("乙", 300)
	id := mustAppendContextMessage(t, old, mkUserMsg(long))
	call := historyCall(t, old, "c", "go test -run TestLeak -count=100 ./pkg/a.go")
	historyResult(t, old, "bash", "c", "token=hiddenValue")
	mustCompact(t, old, "summary", "", 9999)
	current := historyFixture(t, sm, "live")
	h := NewHistoryService(current, sm.CWD())
	t.Cleanup(h.builder.Close)
	for _, tc := range []struct{ query, role, id string }{
		{"泄漏", "user", id}, {"内存泄漏", "all", id}, {"TESTLEAK", "toolCall", call}, {"./pkg/a.go", "", call}, {"-count=100", "", call},
	} {
		res, err := h.Search(t.Context(), HistorySearchRequest{Query: tc.query, Role: tc.role})
		if err != nil || res.Partial || res.Truncated || len(res.Matches) != 1 || res.Matches[0].EntryID != tc.id || res.Matches[0].SessionID != "past" {
			t.Fatalf("%s: %+v %v", tc.query, res, err)
		}
		snippet := res.Matches[0].Snippet
		if utf8.RuneCountInString(snippet) > 240 || !strings.Contains(strings.ToLower(snippet), strings.ToLower(tc.query)) {
			t.Fatal(snippet)
		}
	}
	for _, req := range []HistorySearchRequest{{Query: "hiddenValue"}, {Query: "TestLeak", Role: "assistant"}, {Query: "go.*"}} {
		res, err := h.Search(t.Context(), req)
		if err != nil || len(res.Matches) != 0 || res.Partial {
			t.Fatalf("%+v %v", res, err)
		}
	}
}

func TestHistorySearchRedactedMatches(t *testing.T) {
	sm := tempSessionMgr(t)
	s := historyFixture(t, sm, "live")
	historyResult(t, s, "bash", "c", "TOKEN=hiddenValue done")
	h := NewHistoryService(s, sm.CWD())
	t.Cleanup(h.builder.Close)
	for _, query := range []string{"bash", "TOKEN", "redacted", "token=[red", "ted] done", "done"} {
		got, err := h.Search(t.Context(), HistorySearchRequest{Query: query})
		if err != nil || len(got.Matches) != 1 || got.Matches[0].Snippet != "TOKEN=[redacted] done" {
			t.Fatalf("%q: %+v %v", query, got, err)
		}
	}
	for _, query := range []string{"hiddenValue", "token=h"} {
		got, err := h.Search(t.Context(), HistorySearchRequest{Query: query})
		if err != nil || len(got.Matches) != 0 {
			t.Fatalf("%q: %+v %v", query, got, err)
		}
	}
}

func TestHistorySearchLimits(t *testing.T) {
	sm := tempSessionMgr(t)
	s := historyFixture(t, sm, "live")
	h := NewHistoryService(s, sm.CWD())
	t.Cleanup(h.builder.Close)
	for i := 0; i < 72; i++ {
		mustAppendContextMessage(t, s, mkUserMsg("match"))
	}
	if err := os.WriteFile(filepath.Join(sm.SessionDir(), "bad.jsonl"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	res, err := h.Search(t.Context(), HistorySearchRequest{Query: "match"})
	if err != nil || len(res.Matches) != 10 || !res.Truncated || !res.Partial {
		t.Fatalf("%+v %v", res, err)
	}
	for i := 1; i < len(res.Matches); i++ {
		if compareHistory(res.Matches[i-1], res.Matches[i]) > 0 {
			t.Fatal("unstable order")
		}
	}
	for _, req := range []HistorySearchRequest{{Query: " "}, {Query: "a", Role: "system"}, {Query: "a", Limit: new(31)}, {Query: "a", Limit: new(0)}} {
		if _, err = h.Search(t.Context(), req); err == nil {
			t.Fatal(req)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = h.Search(ctx, HistorySearchRequest{Query: "match"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
