package codingagent

import (
	"context"
	"database/sql"
	"strings"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

// Match compareHistory, including its tie break for records from different
// sessions. The last key preserves traversal order for otherwise equal blocks.
const historyOrder = "seconds DESC, nanos DESC, session, entry, role, id"

const historyRecordsSQL = `CREATE TABLE records(
		id INTEGER PRIMARY KEY, session TEXT, entry TEXT, stamp TEXT, seconds INTEGER, nanos INTEGER,
		role TEXT, tool TEXT, folded_tool TEXT, body TEXT, original TEXT)`

const historyInsertSQL = `INSERT INTO records
		(session,entry,stamp,seconds,nanos,role,tool,folded_tool,body,original)
		VALUES(?,?,?,?,?,?,?,?,?,?)`

const historyFTSSQL = `CREATE VIRTUAL TABLE terms USING fts5(
		body,folded_tool,content='records',content_rowid='id',tokenize='trigram case_sensitive 1')`

// Fold in Go so matching and snippets have the same Unicode semantics as JSONL.
func insertHistoryRecord(ctx context.Context, insert, han *sql.Stmt, r HistoryRecord) error {
	at, _ := time.Parse(time.RFC3339Nano, r.Timestamp)
	body := strings.ToLower(r.Content)
	var original any
	if body != r.Content {
		original = r.Content
	}
	tool := strings.ToLower(r.ToolName)
	result, err := insert.ExecContext(ctx, r.SessionID, r.EntryID, r.Timestamp, at.Unix(), at.Nanosecond(),
		r.Role, r.ToolName, tool, body, original)
	if err != nil || han == nil {
		return err
	}
	grams := historyHanTerms(body, tool)
	if grams == "" {
		return nil
	}
	id, err := result.LastInsertId()
	if err != nil {
		return err
	}
	_, err = han.ExecContext(ctx, id, grams)
	return err
}

type historyQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

type historyQueryMode int

const (
	historyScan historyQueryMode = iota
	historyRecent
	historyFTS
	historyHan
)

func queryHistorySQL(ctx context.Context, db historyQueryer, c *historySearch, mode historyQueryMode) (HistorySearchResult, error) {
	var empty HistorySearchResult
	// instr handles short substrings and embedded NULs, which cannot be
	// expressed as a trigram MATCH phrase. Neither path interprets wildcards.
	source := "records"
	if mode == historyRecent {
		source = "(SELECT * FROM records ORDER BY " + historyOrder + " LIMIT 128)"
	}
	from := source + " AS r WHERE (instr(body, ?1)>0 OR instr(folded_tool, ?1)>0)"
	arg := c.query
	if mode == historyFTS && historyCanUseFTS(c.query) {
		from = "terms CROSS JOIN records AS r ON r.id=terms.rowid WHERE terms MATCH ?1"
		arg = `"` + strings.ReplaceAll(c.query, `"`, `""`) + `"`
	} else if mode == historyHan {
		from = "han CROSS JOIN records AS r ON r.id=han.rowid WHERE han MATCH ?1"
	}
	rows, err := db.QueryContext(ctx, `SELECT session,entry,stamp,role,tool,coalesce(original,r.body)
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

func historyCanUseFTS(query string) bool {
	return utf8.RuneCountInString(query) >= 3 && !strings.ContainsRune(query, 0)
}

// A full recent window proves that older hits cannot change the top results.
// Otherwise query the entire index. Never merge the probe into that result.
func searchHistoryIndex(ctx context.Context, db historyQueryer, c *historySearch, hasHan bool) (HistorySearchResult, error) {
	mode := historyScan
	if historyCanUseFTS(c.query) {
		mode = historyFTS
	} else if hasHan && historyShortHan(c.query) {
		mode = historyHan
	}
	if mode != historyScan {
		probe := *c
		got, err := queryHistorySQL(ctx, db, &probe, historyRecent)
		if err != nil || got.Truncated {
			return got, err
		}
	}
	return queryHistorySQL(ctx, db, c, mode)
}
