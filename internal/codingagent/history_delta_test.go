package codingagent

import (
	"os"
	"reflect"
	"testing"
)

func TestHistorySnapshotMerge(t *testing.T) {
	sm := tempSessionMgr(t)
	stable := historyFixture(t, sm, "stable")
	for range 20 {
		mustAppendContextMessage(t, stable, mkUserMsg("marker 缓存 x stable"))
	}
	removed := historyFixture(t, sm, "removed")
	for range 150 {
		mustAppendContextMessage(t, removed, mkUserMsg("marker 缓存 x stale"))
	}
	live := historyFixture(t, sm, "live")
	root := mustAppendContextMessage(t, live, mkUserMsg("marker 缓存 x root"))
	h := NewHistoryService(live, sm.CWD())
	searchIndex(t, h, "marker")
	if err := os.Remove(removed.Path()); err != nil {
		t.Fatal(err)
	}
	newLog := historyFixture(t, sm, "new")
	mustAppendContextMessage(t, newLog, mkUserMsg("marker 缓存 x new"))
	target := mustAppendContextMessage(t, live, mkUserMsg("marker 缓存 x suffix TOKEN=private"))
	db := inspectHistoryIndex(t, h)
	check := func(suffix bool) {
		t.Helper()
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		owner, revision := live.historyVersion()
		sources, _, err := h.sources(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		d, err := h.historyDelta(t.Context(), tx, sources, owner, revision)
		if err != nil || !d.changed() || (len(d.suffix) > 0) != suffix {
			t.Fatalf("unexpected changes: %+v %v", d, err)
		}
		for _, src := range d.scan {
			if src.id == stable.ID() || suffix && src.id == live.ID() {
				t.Fatalf("unnecessary scan of %s", src.id)
			}
		}
		for _, q := range []string{"marker", "缓存", "x", "stale", "private", "root", "suffix", "edited"} {
			req := HistorySearchRequest{Query: q, Role: "user", Limit: new(3)}
			want, err := h.SearchJSONL(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			c, _ := newHistorySearch(req)
			if err := searchHistoryIndex(t.Context(), tx, c, true, d.exclude); err != nil {
				t.Fatal(err)
			}
			if err := h.mergeHistory(t.Context(), c, d); err != nil {
				t.Fatal(err)
			}
			if got := c.finish(); !reflect.DeepEqual(got, want) {
				t.Fatalf("%q: merged=%+v JSONL=%+v", q, got, want)
			}
		}
	}
	check(true)
	mustEdit(t, live, target, replacementText(t, "edited"))
	check(false)
	if err := live.Branch(root); err != nil {
		t.Fatal(err)
	}
	mustEdit(t, live, root, nil)
	check(false)
}
