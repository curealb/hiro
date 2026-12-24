package codingagent

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestHistoryAsyncFirstSearch(t *testing.T) {
	checkHistoryPendingSearch(t, false)
}

func TestHistoryAsyncUpgrade(t *testing.T) {
	checkHistoryPendingSearch(t, true)
}

func checkHistoryPendingSearch(t *testing.T, upgrade bool) {
	t.Helper()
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

	// Hold SQLite's writer lock on an empty or v1 file. The first search must
	// return the log result while the background writer is still blocked.
	db := inspectHistoryIndex(t, h)
	if upgrade {
		searchIndex(t, h, "marker")
		if _, err := db.Exec(restoreHistoryV1SQL); err != nil {
			t.Fatal(err)
		}
	}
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
		t.Fatal("expected pending index work")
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
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 2 {
		t.Fatalf("version=%d err=%v", version, err)
	}
	// Check the committed view before a warm query can repair stale rows.
	var entry string
	if err := db.QueryRow("SELECT entry FROM records WHERE body LIKE 'marker%'").Scan(&entry); err != nil || entry != kept {
		t.Fatalf("committed marker=%q want %q err=%v", entry, kept, err)
	}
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

func TestHistoryAsyncUpgradeRetry(t *testing.T) {
	sm := tempSessionMgr(t)
	s := historyFixture(t, sm, "live")
	h := NewHistoryService(s, sm.CWD())
	t.Cleanup(h.builder.Close)
	searchIndex(t, h, "first")
	db := inspectHistoryIndex(t, h)
	// The trigger name conflicts only after the new FTS table is created.
	if _, err := db.Exec(restoreHistoryV1SQL + `
		CREATE TRIGGER removed_han AFTER DELETE ON records BEGIN SELECT 1; END;`); err != nil {
		t.Fatal(err)
	}
	id := mustAppendContextMessage(t, s, mkUserMsg("索引 marker"))
	for _, q := range []string{"索引", "marker"} {
		// Require v1 itself to serve both query modes, including a new append.
		c, _ := newHistorySearch(HistorySearchRequest{Query: q})
		got, err := h.indexedSearch(t.Context(), c)
		if err != nil || len(got.Matches) != 1 || got.Matches[0].EntryID != id {
			t.Fatal(got, err)
		}
		h.builder.wg.Wait()
		var version, tables int
		if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
			t.Fatalf("version=%d err=%v", version, err)
		}
		if err := db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='han'").Scan(&tables); err != nil || tables != 0 {
			t.Fatalf("partial schema: tables=%d err=%v", tables, err)
		}
	}
	if _, err := db.Exec("DROP TRIGGER removed_han"); err != nil {
		t.Fatal(err)
	}
	req := HistorySearchRequest{Query: "索引"}
	got, err := h.Search(t.Context(), req)
	if err != nil || len(got.Matches) != 1 || got.Matches[0].EntryID != id {
		t.Fatal(got, err)
	}
	h.builder.wg.Wait()
	var entry string
	if err := db.QueryRow(`SELECT entry FROM records JOIN han ON records.id=han.rowid WHERE han MATCH '索引'`).Scan(&entry); err != nil || entry != id {
		t.Fatal(entry, err)
	}
}

func TestHistoryAsyncSessionRefresh(t *testing.T) {
	sm := tempSessionMgr(t)
	s := historyFixture(t, sm, "live")
	h := NewHistoryService(s, sm.CWD())
	t.Cleanup(h.builder.Close)
	root := *s.GetLeafID()
	mustAppendContextMessage(t, s, mkUserMsg("marker abandoned"))
	searchIndex(t, h, "marker")
	db := inspectHistoryIndex(t, h)
	lock, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback()

	// An immediate writer blocks any foreground write. Do not allow the
	// full JSONL fallback to hide lock contention or a failed SQL query.
	check := func() {
		t.Helper()
		req := HistorySearchRequest{Query: "marker"}
		c, _ := newHistorySearch(req)
		got, err := h.indexedSearch(t.Context(), c)
		if err != nil {
			t.Fatal(err)
		}
		want, err := h.SearchJSONL(t.Context(), req)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("merged=%+v JSONL=%+v err=%v", got, want, err)
		}
	}
	mustAppendContextMessage(t, s, mkUserMsg("marker suffix"))
	check()
	if _, ok := historyBuilds.Load(h.indexPath()); !ok {
		t.Fatal("missing pending refresh")
	}
	if err := s.Branch(root); err != nil {
		t.Fatal(err)
	}
	kept := mustAppendContextMessage(t, s, mkUserMsg("marker visible"))
	check()
	mustEdit(t, s, kept, replacementText(t, "marker edited"))
	check()
	if err := lock.Rollback(); err != nil {
		t.Fatal(err)
	}
	h.builder.Wait()
	var count int
	var body string
	if err := db.QueryRow("SELECT count(*), min(body) FROM records WHERE body LIKE 'marker%'").Scan(&count, &body); err != nil || count != 1 || body != "marker edited" {
		t.Fatalf("committed %d rows, body=%q err=%v", count, body, err)
	}
}
