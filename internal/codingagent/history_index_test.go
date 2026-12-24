package codingagent

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func searchIndex(t testing.TB, h *HistoryService, query string) HistorySearchResult {
	t.Helper()
	return searchIndexRequest(t, h, HistorySearchRequest{Query: query})
}

// Exercise the SQL path without JSONL fallback, including synchronous build
// cost in the original cold-import benchmark.
func searchIndexRequest(t testing.TB, h *HistoryService, req HistorySearchRequest) HistorySearchResult {
	t.Helper()
	c, err := newHistorySearch(req)
	if err != nil {
		t.Fatal(err)
	}
	got, err := h.indexedSearch(t.Context(), c)
	if errors.Is(err, errHistoryCold) {
		if err := h.refreshHistoryIndex(t.Context()); err != nil {
			t.Fatal(err)
		}
		got, err = h.indexedSearch(t.Context(), c)
	}
	if err != nil {
		t.Fatal(err)
	}
	h.builder.Wait()
	return got
}

func inspectHistoryIndex(t testing.TB, h *HistoryService) *sql.DB {
	t.Helper()
	db, err := openHistoryIndex(h.indexPath(), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestHistoryIndexIncremental(t *testing.T) {
	sm := tempSessionMgr(t)
	old := historyFixture(t, sm, "old")
	live := historyFixture(t, sm, "live")
	h := NewHistoryService(live, sm.CWD())
	if got := searchIndex(t, h, "first"); got.Partial || len(got.Matches) != 2 {
		t.Fatal(got)
	}
	db := inspectHistoryIndex(t, h)
	// Count physical changes, including delete/reinsert with reused rowids.
	if _, err := db.Exec(`CREATE TABLE writes(op TEXT);
	CREATE TRIGGER observe_insert AFTER INSERT ON records BEGIN INSERT INTO writes VALUES('insert'); END;
	CREATE TRIGGER observe_delete AFTER DELETE ON records BEGIN INSERT INTO writes VALUES('delete'); END;`); err != nil {
		t.Fatal(err)
	}
	checkWrites := func(want int) {
		t.Helper()
		var n int
		if err := db.QueryRow("SELECT count(*) FROM writes").Scan(&n); err != nil || n != want {
			t.Fatalf("writes=%d want %d: %v", n, want, err)
		}
	}
	searchIndex(t, NewHistoryService(live, sm.CWD()), "first")
	checkWrites(0)
	mustAppendContextMessage(t, live, mkUserMsg("live addition"))
	if got := searchIndex(t, h, "addition"); len(got.Matches) != 1 {
		t.Fatal(got)
	}
	checkWrites(1)
	mustAppendContextMessage(t, old, mkUserMsg("older addition"))
	if got := searchIndex(t, h, "addition"); len(got.Matches) != 2 {
		t.Fatal(got)
	}
	checkWrites(2)
	if err := os.Remove(old.Path()); err != nil {
		t.Fatal(err)
	}
	if got := searchIndex(t, h, "older"); len(got.Matches) != 0 {
		t.Fatal(got)
	}
	checkWrites(4)
	if _, err := db.Exec(`INSERT INTO terms(terms,rank) VALUES('integrity-check',1)`); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryIndexBranchAndEdits(t *testing.T) {
	sm := tempSessionMgr(t)
	old := historyFixture(t, sm, "old")
	fork := *old.GetLeafID()
	mustAppendContextMessage(t, old, mkUserMsg("dropped branch"))
	live := historyFixture(t, sm, "live")
	root := *live.GetLeafID()
	target := mustAppendContextMessage(t, live, mkUserMsg("original TOKEN=hiddenvalue"))
	h := NewHistoryService(live, sm.CWD())
	check := func(q string, n int) {
		t.Helper()
		got := searchIndex(t, h, q)
		if got.Partial || len(got.Matches) != n {
			t.Fatalf("%s: %+v", q, got)
		}
	}
	check("original", 1)
	check("hiddenvalue", 0)
	check("dropped", 1)
	if err := old.Branch(fork); err != nil {
		t.Fatal(err)
	}
	mustAppendContextMessage(t, old, mkUserMsg("kept branch"))
	check("dropped", 0)
	check("kept", 1)
	mustEdit(t, live, target, replacementText(t, "replacement"))
	check("original", 0)
	check("replacement", 1)
	mustEdit(t, live, target, nil)
	check("replacement", 0)
	check("original", 0)
	if err := live.Branch(target); err != nil {
		t.Fatal(err)
	}
	check("original", 1)
	if err := live.Branch(root); err != nil {
		t.Fatal(err)
	}
	check("original", 0)
	if err := live.SetLeafID(nil); err != nil {
		t.Fatal(err)
	}
	check("first message", 1)
	mustAppendContextMessage(t, live, mkUserMsg("new root"))
	check("new root", 1)
	check("original", 0)
	// A different live session must resolve the persisted leaf of this file.
	if got := searchIndex(t, NewHistoryService(old, sm.CWD()), "new root"); len(got.Matches) != 1 {
		t.Fatal(got)
	}
}

func TestHistoryIndexInvalidation(t *testing.T) {
	sm := tempSessionMgr(t)
	old := historyFixture(t, sm, "old")
	mustAppendContextMessage(t, old, mkUserMsg("rewrite-old"))
	live := historyFixture(t, sm, "live")
	h := NewHistoryService(live, sm.CWD())
	searchIndex(t, h, "rewrite-old")
	info, err := os.Stat(old.Path())
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(old.Path())
	if err != nil {
		t.Fatal(err)
	}
	body = bytes.ReplaceAll(body, []byte("rewrite-old"), []byte("rewrite-new"))
	if err := os.WriteFile(old.Path(), body, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(old.Path(), info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	got := searchIndex(t, h, "rewrite")
	if len(got.Matches) != 1 || got.Matches[0].Snippet != "rewrite-new" {
		t.Fatal(got)
	}
	duplicate := filepath.Join(sm.SessionDir(), "copy.jsonl")
	if err := os.WriteFile(duplicate, body, 0600); err != nil {
		t.Fatal(err)
	}
	got = searchIndex(t, h, "rewrite")
	if !got.Partial || len(got.Matches) != 0 {
		t.Fatal(got)
	}
	if err := os.Remove(duplicate); err != nil {
		t.Fatal(err)
	}
	searchIndex(t, h, "rewrite")
	if err := os.WriteFile(old.Path(), append(body, []byte("{broken")...), 0600); err != nil {
		t.Fatal(err)
	}
	got = searchIndex(t, h, "rewrite")
	if !got.Partial || len(got.Matches) != 0 {
		t.Fatal(got)
	}
}

func TestHistoryIndexStorage(t *testing.T) {
	sm := tempSessionMgr(t)
	s := historyFixture(t, sm, "live")
	other := historyFixture(t, NewSessionManagerWithDir(t.TempDir(), sm.SessionDir()), "foreign")
	mustAppendContextMessage(t, other, mkUserMsg("foreign only"))
	h := NewHistoryService(s, sm.CWD())
	if got := searchIndex(t, h, "foreign"); len(got.Matches) != 0 {
		t.Fatal(got)
	}
	h2 := NewHistoryService(other, other.CWD())
	if h.indexPath() == h2.indexPath() || len(searchIndex(t, h2, "foreign").Matches) != 1 {
		t.Fatal("shared scope")
	}
	for _, path := range []string{h.indexPath(), filepath.Dir(h.indexPath())} {
		stat, err := os.Stat(path)
		if err != nil || runtime.GOOS != "windows" && stat.Mode().Perm()&0077 != 0 {
			t.Fatalf("%s: %v %v", path, stat, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c, _ := newHistorySearch(HistorySearchRequest{Query: "first"})
	if _, err := h.indexedSearch(ctx, c); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	want, err := h.SearchJSONL(t.Context(), HistorySearchRequest{Query: "first"})
	if err != nil || !reflect.DeepEqual(want, searchIndex(t, h, "first")) {
		t.Fatal(want, err)
	}
}

func TestHistorySearchLazyFallback(t *testing.T) {
	sm := tempSessionMgr(t)
	live := historyFixture(t, sm, "live")
	h := NewHistoryService(live, sm.CWD())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := h.Search(ctx, HistorySearchRequest{Query: "first"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := h.Search(t.Context(), HistorySearchRequest{}); err == nil {
		t.Fatal("accepted empty query")
	}
	if _, err := h.Read(t.Context(), HistoryReadRequest{SessionID: live.ID(), EntryIDs: []string{*live.GetLeafID()}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(h.indexPath()); !os.IsNotExist(err) {
		t.Fatal("unexpected index before search", err)
	}
	if err := os.Mkdir(filepath.Dir(h.indexPath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.indexPath(), []byte("not a database"), 0600); err != nil {
		t.Fatal(err)
	}
	req := HistorySearchRequest{Query: "first"}
	got, err := h.Search(t.Context(), req)
	if err != nil || got.Partial || len(got.Matches) != 1 {
		t.Fatal(got, err)
	}
	// The cache can be removed without losing history.
	if err := os.Remove(h.indexPath()); err != nil {
		t.Fatal(err)
	}
	if rebuilt := searchIndex(t, h, "first"); !reflect.DeepEqual(rebuilt, got) {
		t.Fatal(rebuilt)
	}
}

func TestHistorySearchRollsBackFailedSync(t *testing.T) {
	sm := tempSessionMgr(t)
	live := historyFixture(t, sm, "live")
	first := *live.GetLeafID()
	abandoned := mustAppendContextMessage(t, live, mkUserMsg("evidence obsolete"))
	h := NewHistoryService(live, sm.CWD())
	searchIndex(t, h, "evidence")
	db := inspectHistoryIndex(t, h)
	if _, err := db.Exec("CREATE TRIGGER fail BEFORE INSERT ON records BEGIN SELECT RAISE(ABORT,'test failure'); END;"); err != nil {
		t.Fatal(err)
	}
	if err := live.Branch(first); err != nil {
		t.Fatal(err)
	}
	kept := mustAppendContextMessage(t, live, mkUserMsg("evidence updated"))
	got, err := h.Search(t.Context(), HistorySearchRequest{Query: "evidence"})
	if err != nil || len(got.Matches) != 1 || got.Matches[0].EntryID != kept {
		t.Fatal(got, err)
	}
	h.builder.Wait()
	// The pre-failure checkpoint and row survive together, but neither
	// is allowed to answer this search or a read on the new branch.
	var leaf, entry string
	if err := db.QueryRow("SELECT leaf,entry FROM sources JOIN records USING(session) WHERE body LIKE 'evidence%'").Scan(&leaf, &entry); err != nil || leaf != abandoned || entry != abandoned {
		t.Fatal(leaf, entry, err)
	}
	if _, err := h.Read(t.Context(), HistoryReadRequest{SessionID: live.ID(), EntryIDs: []string{abandoned}}); !errors.Is(err, errHistoryUnavailable) {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TRIGGER fail"); err != nil {
		t.Fatal(err)
	}
	if recovered := searchIndex(t, h, "evidence"); !reflect.DeepEqual(got, recovered) {
		t.Fatal(recovered)
	}
}

// Two independently loaded views share a database but can select different
// leaves without touching the underlying file. Neither may inherit the other.
func TestHistoryIndexConcurrentLeaves(t *testing.T) {
	sm := tempSessionMgr(t)
	a := historyFixture(t, sm, "two-views")
	root := *a.GetLeafID()
	left := mustAppendContextMessage(t, a, mkUserMsg("marker left"))
	if err := a.Branch(root); err != nil {
		t.Fatal(err)
	}
	right := mustAppendContextMessage(t, a, mkUserMsg("marker right"))
	b, err := sm.Load(a.Path())
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Branch(left); err != nil {
		t.Fatal(err)
	}
	if err := b.Branch(right); err != nil {
		t.Fatal(err)
	}
	first, second := NewHistoryService(a, sm.CWD()), NewHistoryService(b, sm.CWD())
	t.Cleanup(first.builder.Close)
	t.Cleanup(second.builder.Close)
	if first.indexPath() != second.indexPath() {
		t.Fatal("expected shared index")
	}
	for _, tc := range []struct {
		h  *HistoryService
		id string
	}{{first, left}, {second, right}, {first, left}} {
		got := searchIndex(t, tc.h, "marker")
		if len(got.Matches) != 1 || got.Matches[0].EntryID != tc.id {
			t.Fatal(got)
		}
	}
	done := make(chan struct{}, 2)
	run := func(h *HistoryService, want string) {
		defer func() { done <- struct{}{} }()
		for range 8 {
			got, err := h.Search(t.Context(), HistorySearchRequest{Query: "marker"})
			if err != nil || got.Partial || len(got.Matches) != 1 || got.Matches[0].EntryID != want {
				t.Errorf("crossed branch: %+v want %q, %v", got, want, err)
				return
			}
		}
	}
	go run(first, left)
	go run(second, right)
	<-done
	<-done
}

func TestHistoryIndexReusedEntryID(t *testing.T) {
	sm := tempSessionMgr(t)
	live := historyFixture(t, sm, "live")
	h := NewHistoryService(live, sm.CWD())
	leaf := *live.GetLeafID()
	searchIndex(t, h, "first message")
	if err := live.AppendEntry(MessageEntry{Type: "message", ID: leaf, Timestamp: "2026-01-01T00:00:00Z", Message: mkUserMsg("new content")}); err != nil {
		t.Fatal(err)
	}
	if got := searchIndex(t, h, "first message"); len(got.Matches) != 0 {
		t.Fatal(got)
	}
	if got := searchIndex(t, h, "new content"); len(got.Matches) != 1 {
		t.Fatal(got)
	}
}

func TestHistoryIndexRefresh(t *testing.T) {
	sm := tempSessionMgr(t)
	s := historyFixture(t, sm, "live")
	h := NewHistoryService(s, sm.CWD())
	if err := h.refreshHistoryIndex(t.Context()); err != nil {
		t.Fatal(err)
	}
	next := mustAppendContextMessage(t, s, mkUserMsg("new marker"))
	// Maintenance must also catch up an existing database.
	if err := h.refreshHistoryIndex(t.Context()); err != nil {
		t.Fatal(err)
	}
	db := inspectHistoryIndex(t, h)
	var n int
	if err := db.QueryRow("SELECT count(*) FROM records").Scan(&n); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if got := searchIndex(t, h, "marker"); len(got.Matches) != 1 || got.Matches[0].EntryID != next {
		t.Fatal(got)
	}
}
