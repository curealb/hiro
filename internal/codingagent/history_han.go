package codingagent

import (
	"context"
	"database/sql"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Trigrams cannot match one or two characters. Index only Han runs, with
// one posting per term and record, without storing text or positions.
const historyHanSQL = `CREATE VIRTUAL TABLE han USING fts5(
 grams, tokenize='ascii', content='', contentless_delete=1, detail=none
);
CREATE TRIGGER removed_han AFTER DELETE ON records BEGIN
 DELETE FROM han WHERE rowid=old.id;
END;
PRAGMA user_version=2;`

const historyHanInsertSQL = "INSERT INTO han(rowid,grams) VALUES(?,?)"

func historyShortHan(q string) bool {
	if n := utf8.RuneCountInString(q); n < 1 || n > 2 {
		return false
	}
	for _, r := range q {
		if !unicode.Is(unicode.Han, r) {
			return false
		}
	}
	return true
}

func historyHanTerms(body, tool string) string {
	var b strings.Builder
	for _, field := range []string{body, tool} {
		var prev rune
		for _, r := range field {
			if r < utf8.RuneSelf || !unicode.Is(unicode.Han, r) {
				prev = 0
				continue
			}
			b.WriteRune(r)
			b.WriteByte(' ')
			if prev != 0 {
				b.WriteRune(prev)
				b.WriteRune(r)
				b.WriteByte(' ')
			}
			prev = r
		}
	}
	return b.String()
}

// Upgrade v1 from its redacted projection. Schema, postings, user_version
// and the subsequent synchronization must all commit together.
func upgradeHistoryIndex(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, historyHanSQL); err != nil {
		return err
	}
	insert, err := tx.PrepareContext(ctx, historyHanInsertSQL)
	if err != nil {
		return err
	}
	defer insert.Close()
	rows, err := tx.QueryContext(ctx, "SELECT id,body,folded_tool FROM records")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var body, tool string
		if err := rows.Scan(&id, &body, &tool); err != nil {
			return err
		}
		if grams := historyHanTerms(body, tool); grams != "" {
			if _, err := insert.ExecContext(ctx, id, grams); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}
