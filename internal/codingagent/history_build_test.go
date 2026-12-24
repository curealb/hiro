package codingagent

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestHistoryAsyncFirstSearch(t *testing.T) {
	sm := tempSessionMgr(t)
	s := historyFixture(t, sm, "live")
	root := *s.GetLeafID()
	mustAppendContextMessage(t, s, mkUserMsg("marker abandoned"))
	h := NewHistoryService(s, sm.CWD())
	t.Cleanup(h.builder.Close)
	req := HistorySearchRequest{Query: "marker"}
	want, err := h.SearchJSONL(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}

	// Hold SQLite's writer lock on an empty file. The first search must
	// return the log result while the background writer is still blocked.
	db := inspectHistoryIndex(t, h)
	lock, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback()
	ctx, cancel := context.WithCancel(t.Context())
	got, err := h.Search(ctx, req)
	cancel() // End the tool call before the builder can write anything.
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("first search=%+v, want %+v: %v", got, want, err)
	}
	if _, ok := historyBuilds.Load(h.indexPath()); !ok {
		t.Fatal("expected a pending import")
	}
	if err := s.Branch(root); err != nil {
		t.Fatal(err)
	}
	kept := mustAppendContextMessage(t, s, mkUserMsg("marker visible"))
	want, err = h.Search(t.Context(), req)
	if err != nil || len(want.Matches) != 1 || want.Matches[0].EntryID != kept {
		t.Fatal(want, err)
	}
	if err := lock.Rollback(); err != nil {
		t.Fatal(err)
	}
	h.builder.wg.Wait()
	c, _ := newHistorySearch(req)
	if got, err := h.indexedSearch(t.Context(), c); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("warm search=%+v, want %+v: %v", got, want, err)
	}
}

func TestHistoryAsyncDedupAndClose(t *testing.T) {
	sm := tempSessionMgr(t)
	s := historyFixture(t, sm, "live")
	h := NewHistoryService(s, sm.CWD())
	t.Cleanup(h.builder.Close)
	other := NewHistoryService(s, sm.CWD())
	t.Cleanup(other.builder.Close)
	path := h.indexPath()
	stopped := make(chan struct{})
	h.builder.start(path, func(ctx context.Context) {
		<-ctx.Done()
		close(stopped)
	})
	other.builder.start(path, func(context.Context) { t.Error("duplicate builder") })
	other.builder.wg.Wait()
	h.builder.Close()
	select {
	case <-stopped:
	default:
		t.Fatal("close returned before background worker stopped")
	}
	if _, loaded := historyBuilds.Load(path); loaded {
		t.Fatal("build slot leaked")
	}
	h.builder.start(path, func(context.Context) { t.Error("started after close") })
	h.builder.Close()
}

func TestHistoryAsyncRetry(t *testing.T) {
	sm := tempSessionMgr(t)
	h := NewHistoryService(historyFixture(t, sm, "live"), sm.CWD())
	t.Cleanup(h.builder.Close)
	db := inspectHistoryIndex(t, h)
	// Fail late in the bulk import, after records and checkpoints are written.
	if _, err := db.Exec("CREATE TABLE terms(blocker TEXT)"); err != nil {
		t.Fatal(err)
	}
	req := HistorySearchRequest{Query: "first"}
	for attempt := range 2 {
		got, err := h.Search(t.Context(), req)
		if err != nil || len(got.Matches) != 1 {
			t.Fatal(got, err)
		}
		h.builder.wg.Wait()
		c, _ := newHistorySearch(req)
		warm, err := h.indexedSearch(t.Context(), c)
		if attempt == 0 {
			if !errors.Is(err, errHistoryCold) {
				t.Fatal("failed import published", err)
			}
			if _, err := db.Exec("DROP TABLE terms"); err != nil {
				t.Fatal(err)
			}
		} else if err != nil || !reflect.DeepEqual(got, warm) {
			t.Fatal(warm, err)
		}
	}
}
