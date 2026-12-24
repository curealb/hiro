package codingagent

import (
	"reflect"
	"testing"
)

func TestHistoryHanIndex(t *testing.T) {
	sm := tempSessionMgr(t)
	s := historyFixture(t, sm, "live")
	root := *s.GetLeafID()
	mustAppendContextMessage(t, s, mkUserMsg("a中 内存泄漏 甲，乙 𠀀字 TOKEN=秘密"))
	historyResult(t, s, "查找", "tool", "输出末")
	h := NewHistoryService(s, sm.CWD())
	check := func(q string, n int) {
		t.Helper()
		got := searchIndex(t, h, q)
		want, err := h.SearchJSONL(t.Context(), HistorySearchRequest{Query: q})
		if err != nil || len(got.Matches) != n || !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: index=%+v JSONL=%+v err=%v", q, got, want, err)
		}
	}
	for _, q := range []string{"漏", "存泄", "泄漏", "查找", "𠀀字", "A中", "甲，", "内存泄漏"} {
		check(q, 1)
	}
	db := inspectHistoryIndex(t, h)
	postings := func(term string, want int) {
		t.Helper()
		var n int
		if err := db.QueryRow("SELECT count(*) FROM han WHERE han MATCH ?", term).Scan(&n); err != nil || n != want {
			t.Fatalf("postings for %q: got %d want %d err=%v", term, n, want, err)
		}
	}
	for _, q := range []string{"秘密", "甲乙", "末查"} {
		check(q, 0)
		postings(q, 0)
	}
	postings("查找", 1)
	postings("漏", 1)
	if err := s.Branch(root); err != nil {
		t.Fatal(err)
	}
	id := mustAppendContextMessage(t, s, mkUserMsg("修复"))
	check("泄漏", 0)
	postings("泄漏", 0)
	postings("查找", 0)
	check("修复", 1)
	mustEdit(t, s, id, replacementText(t, "替换"))
	check("替换", 1)
	postings("修复", 0)
	mustEdit(t, s, id, nil)
	check("替换", 0)
	postings("替换", 0)
	for range 140 {
		mustAppendContextMessage(t, s, mkUserMsg("缓存"))
	}
	check("缓存", 10)
	postings("缓存", 140)
}

const restoreHistoryV1SQL = `DROP TRIGGER removed_han; DROP TABLE han; PRAGMA user_version=1;`

func TestHistoryHanUpgrade(t *testing.T) {
	sm := tempSessionMgr(t)
	s := historyFixture(t, sm, "live")
	mustAppendContextMessage(t, s, mkUserMsg("索引"))
	historyResult(t, s, "索引", "tool", "done")
	h := NewHistoryService(s, sm.CWD())
	searchIndex(t, h, "first")
	db := inspectHistoryIndex(t, h)
	// Simulate a v1 cache and disallow any rebuild of the original rows.
	if _, err := db.Exec(restoreHistoryV1SQL + `
		CREATE TRIGGER guard BEFORE INSERT ON records BEGIN SELECT RAISE(ABORT,'unexpected rewrite'); END;`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.indexedSearch(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 2 {
		t.Fatalf("version=%d err=%v", version, err)
	}
	if _, err := db.Exec("DROP TRIGGER guard"); err != nil {
		t.Fatal(err)
	}
	if got := searchIndex(t, h, "索引"); len(got.Matches) != 2 {
		t.Fatal(got)
	}
	mustAppendContextMessage(t, s, mkUserMsg("新索引"))
	if got := searchIndex(t, h, "索引"); len(got.Matches) != 3 {
		t.Fatal(got)
	}
}
