//go:build historyfts5

package codingagent

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An immutable, disposable snapshot of synthetic sessions. The runtime never
// opens this DB. Rebuild after any change to the logs or the active leaf.
type historySnapshot struct {
	db                       *sql.DB
	partial                  bool
	projectTime, indexTime   time.Duration
	projectBytes, totalBytes int64
}

func buildHistorySnapshot(t testing.TB, h *HistoryService) *historySnapshot {
	t.Helper()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "snapshot.db")
	start := time.Now()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	db.SetMaxOpenConns(1)
	snap := &historySnapshot{db: db}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, historyRecordsSQL); err != nil {
		t.Fatal(err)
	}
	// Fold in Go to match strings.ToLower even for non-ASCII queries. Retain
	// original casing for snippets only when it differs from the indexed text.
	insert, err := tx.PrepareContext(ctx, historyInsertSQL)
	if err != nil {
		t.Fatal(err)
	}
	defer insert.Close()
	sources, partial, err := h.sources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	snap.partial = partial
	for _, src := range sources {
		s, err := h.open(ctx, src)
		if err != nil {
			snap.partial = true
			continue
		}
		err = walkHistory(ctx, s, "", func(r HistoryRecord) {
			if err := insertHistoryRecord(ctx, insert, nil, r); err != nil {
				t.Fatal(err)
			}
		})
		if err != nil {
			snap.partial = true
		}
	}
	if _, err := tx.ExecContext(ctx, "CREATE INDEX by_time ON records("+historyOrder+")"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	snap.projectTime = time.Since(start)
	size := func() int64 {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	snap.projectBytes = size()
	start = time.Now()
	// External content avoids a second copy of the text in the FTS table.
	if _, err := db.ExecContext(ctx, historyFTSSQL+`;
		INSERT INTO terms(terms) VALUES('rebuild')`); err != nil {
		t.Fatal(err)
	}
	snap.indexTime = time.Since(start)
	snap.totalBytes = size()
	return snap
}

func (s *historySnapshot) search(ctx context.Context, req HistorySearchRequest, useFTS bool) (HistorySearchResult, error) {
	var empty HistorySearchResult
	c, err := newHistorySearch(req)
	if err != nil {
		return empty, err
	}
	c.result.Partial = s.partial
	mode := historyScan
	if useFTS {
		mode = historyFTS
	}
	if err := queryHistorySQL(ctx, s.db, c, mode, nil); err != nil {
		return empty, err
	}
	return c.finish(), nil
}

func TestHistorySQLiteSnapshot(t *testing.T) {
	sm := tempSessionMgr(t)
	old := historyFixture(t, sm, "old")
	id := mustAppendContextMessage(t, old, mkUserMsg("Reproduce issue-418"))
	h := NewHistoryService(historyFixture(t, sm, "live"), sm.CWD())
	snap := buildHistorySnapshot(t, h)
	for _, useFTS := range []bool{false, true} {
		hits, err := snap.search(t.Context(), HistorySearchRequest{Query: "ISSUE-418"}, useFTS)
		if err != nil || hits.Partial || len(hits.Matches) != 1 || hits.Matches[0].EntryID != id || hits.Matches[0].Snippet != "Reproduce issue-418" {
			t.Fatalf("fts=%t: %+v %v", useFTS, hits, err)
		}
	}
}
