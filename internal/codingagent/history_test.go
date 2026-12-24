package codingagent

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func historyFixture(t testing.TB, sm *SessionManager, id string) *Session {
	t.Helper()
	s, err := sm.Create(id, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.AppendMessage(mkUserMsg("first message")); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestHistorySources(t *testing.T) {
	sm := tempSessionMgr(t)
	old := historyFixture(t, sm, "old")
	root := *old.GetLeafID()
	flushSession(t, old)
	if err := old.Branch(root); err != nil {
		t.Fatal(err)
	}
	flushSession(t, old)
	original, err := os.ReadFile(old.Path())
	if err != nil {
		t.Fatal(err)
	}
	original = bytes.TrimSuffix(original, []byte("\n"))
	if err = os.WriteFile(old.Path(), original, 0600); err != nil {
		t.Fatal(err)
	}
	historyFixture(t, NewSessionManagerWithDir(t.TempDir(), sm.SessionDir()), "foreign")
	live := historyFixture(t, sm, "current")
	leaf := *live.GetLeafID()
	flushSession(t, live)
	if err = live.Branch(leaf); err != nil {
		t.Fatal(err)
	}
	h := NewHistoryService(live, sm.CWD())
	sources, partial, err := h.sources(t.Context())
	if err != nil || partial || len(sources) != 2 {
		t.Fatalf("sources: %+v %v %v", sources, partial, err)
	}
	for _, src := range sources {
		s, err := h.open(t.Context(), src)
		if err != nil {
			t.Fatal(err)
		}
		switch s.ID() {
		case "old":
			if path := s.BranchRefs(); len(path) != 2 || path[1].ID != *old.GetLeafID() {
				t.Fatal(path)
			}
		case "current":
			if s != live || len(s.BranchRefs()) != 1 {
				t.Fatal("lost live leaf")
			}
		default:
			t.Fatal(s.ID())
		}
	}
	got, err := os.ReadFile(old.Path())
	if err != nil || !bytes.Equal(got, original) || sm.Current() != live {
		t.Fatal("history changed the session or file")
	}
	if err = os.WriteFile(filepath.Join(sm.SessionDir(), "copy.jsonl"), original, 0600); err != nil {
		t.Fatal(err)
	}
	sources, partial, err = h.sources(t.Context())
	if err != nil || !partial || len(sources) != 1 || sources[0].id != "current" {
		t.Fatalf("ambiguous source: %v", sources)
	}
}

func TestHistorySourcesDisabledAndCancelled(t *testing.T) {
	sm := tempSessionMgr(t)
	if _, _, err := NewHistoryService(NewSession("tmp", sm.CWD()), sm.CWD()).sources(t.Context()); !errors.Is(err, errHistoryUnavailable) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := NewHistoryService(historyFixture(t, sm, "live"), sm.CWD()).sources(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
