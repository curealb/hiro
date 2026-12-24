//go:build historyfts5

package codingagent

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

// An immutable, disposable snapshot of synthetic sessions. The runtime never
// opens this DB. Rebuild after any change to the logs or the active leaf.
type historySnapshot struct {
	db                       *sql.DB
	partial                  bool
	projectTime, indexTime   time.Duration
	projectBytes, totalBytes int64
}

// Match compareHistory, including its tie break for records from different
// sessions. The last key preserves traversal order for otherwise equal blocks.
const historyOrder = "seconds DESC, nanos DESC, session, entry, role, id"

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
	if _, err := tx.ExecContext(ctx, `CREATE TABLE records(
		id INTEGER PRIMARY KEY, session TEXT, entry TEXT, stamp TEXT, seconds INTEGER, nanos INTEGER,
		role TEXT, tool TEXT, folded_tool TEXT, body TEXT, original TEXT)`); err != nil {
		t.Fatal(err)
	}
	// Fold in Go to match strings.ToLower even for non-ASCII queries. Retain
	// original casing for snippets only when it differs from the indexed text.
	insert, err := tx.PrepareContext(ctx, `INSERT INTO records
		(session,entry,stamp,seconds,nanos,role,tool,folded_tool,body,original)
		VALUES(?,?,?,?,?,?,?,?,?,?)`)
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
			at, _ := time.Parse(time.RFC3339Nano, r.Timestamp)
			body := strings.ToLower(r.Content)
			var original any
			if body != r.Content {
				original = r.Content
			}
			_, err := insert.ExecContext(ctx, r.SessionID, r.EntryID, r.Timestamp, at.Unix(), at.Nanosecond(),
				r.Role, r.ToolName, strings.ToLower(r.ToolName), body, original)
			if err != nil {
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
	if _, err := db.ExecContext(ctx, `CREATE VIRTUAL TABLE terms USING fts5(
		body,folded_tool,content='records',content_rowid='id',tokenize='trigram case_sensitive 1');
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
	// instr handles short substrings and embedded NULs, which cannot be
	// expressed as a trigram MATCH phrase. Neither path interprets wildcards.
	from := "records AS r WHERE (instr(body, ?1)>0 OR instr(folded_tool, ?1)>0)"
	arg := c.query
	if useFTS && utf8.RuneCountInString(c.query) >= 3 && !strings.ContainsRune(c.query, 0) {
		from = "terms CROSS JOIN records AS r ON r.id=terms.rowid WHERE terms MATCH ?1"
		arg = `"` + strings.ReplaceAll(c.query, `"`, `""`) + `"`
	}
	rows, err := s.db.QueryContext(ctx, `SELECT session,entry,stamp,role,tool,coalesce(original,r.body)
		FROM `+from+` AND (?2='' OR role=?2) ORDER BY `+historyOrder+" LIMIT ?3", arg, c.role, c.limit+1)
	if err != nil {
		return empty, err
	}
	defer rows.Close()
	for rows.Next() {
		var r HistoryRecord
		if err := rows.Scan(&r.SessionID, &r.EntryID, &r.Timestamp, &r.Role, &r.ToolName, &r.Content); err != nil {
			return empty, err
		}
		c.add(r)
	}
	if err := rows.Err(); err != nil {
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
