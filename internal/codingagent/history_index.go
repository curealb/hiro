package codingagent

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// A session directory may contain several workspaces. Never share an index
// between them. Bump the filename version for incompatible projections or
// visibility changes. Additive indexes migrate in place via user_version.
func (h *HistoryService) indexPath() string {
	key := sha256.Sum256([]byte(canonicalDir(h.cwd)))
	return filepath.Join(h.current.GetSessionDir(), ".hiro-history", fmt.Sprintf("v1-%x.sqlite", key))
}

func openHistoryIndex(path string, allowEmpty bool) (*sql.DB, error) {
	dir := filepath.Dir(path)
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, errHistoryUnavailable
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err == nil {
		if err := f.Close(); err != nil {
			return nil, err
		}
	} else if !os.IsExist(err) {
		return nil, err
	}
	info, err = os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, errHistoryUnavailable
	}
	// Concurrent first searches can all arrive before the builder registers.
	// An empty file needs no SQLite writer lock to identify a cold cache.
	if !allowEmpty && info.Size() == 0 {
		return nil, errHistoryCold
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	name := filepath.ToSlash(abs)
	if !strings.HasPrefix(name, "/") {
		name = "/" + name
	}
	// Acquire the writer lock before reading checkpoints, including across
	// processes. A busy or unavailable cache must never block a JSONL search.
	dsn := url.URL{Scheme: "file", Path: name, RawQuery: "_txlock=immediate&_pragma=busy_timeout(500)"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

const historyTablesSQL = historyRecordsSQL + `;
CREATE TABLE sources (
 session TEXT PRIMARY KEY, owner TEXT, revision INTEGER, leaf TEXT,
 stamp TEXT, size INTEGER, digest BLOB
);`

// Load a new projection before building the indexes. FTS5 can then read
// records in rowid order without firing an INSERT trigger for every row.
const historyIndexesSQL = `
CREATE INDEX by_time ON records(` + historyOrder + `);
CREATE INDEX by_session ON records(session);
` + historyFTSSQL + `;
INSERT INTO terms(terms) VALUES('rebuild');
CREATE TRIGGER added AFTER INSERT ON records BEGIN
 INSERT INTO terms(rowid,body,folded_tool) VALUES(new.id,new.body,new.folded_tool);
END;
CREATE TRIGGER removed AFTER DELETE ON records BEGIN
 INSERT INTO terms(terms,rowid,body,folded_tool) VALUES('delete',old.id,old.body,old.folded_tool);
END;`

// Import without a search collector. The normal sync pass after this bulk
// load reconciles appends, edits and leaf changes during the expensive work
// before any transaction can publish the new cache.
func (h *HistoryService) importHistory(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, historyTablesSQL+historyHanSQL); err != nil {
		return err
	}
	owner, revision := h.current.historyVersion()
	sources, _, err := h.sources(ctx)
	if err != nil {
		return err
	}
	if _, err := h.syncHistory(ctx, tx, sources, owner, revision, true); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, historyIndexesSQL)
	return err
}

type historyCheckpoint struct {
	owner       string
	revision    uint64
	leaf, stamp string
	size        int64
	digest      []byte
}

func historyCheckpoints(ctx context.Context, tx *sql.Tx) (map[string]historyCheckpoint, error) {
	rows, err := tx.QueryContext(ctx, "SELECT session,owner,revision,leaf,stamp,size,digest FROM sources")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	prev := make(map[string]historyCheckpoint)
	for rows.Next() {
		var id string
		var p historyCheckpoint
		if err := rows.Scan(&id, &p.owner, &p.revision, &p.leaf, &p.stamp, &p.size, &p.digest); err != nil {
			return nil, err
		}
		prev[id] = p
	}
	return prev, rows.Err()
}

func removeHistorySource(ctx context.Context, tx *sql.Tx, id string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM records WHERE session=?", id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM sources WHERE session=?", id)
	return err
}

var errHistoryCold = errors.New("history: index not built")

// A nil collector builds or upgrades an index under the same writer lock.
// Synchronization and search share a transaction so no reader
// can observe a half-switched branch or a checkpoint ahead of its rows.
func (h *HistoryService) indexedSearch(ctx context.Context, c *historySearch) (HistorySearchResult, error) {
	var empty HistorySearchResult
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if h.current == nil || !h.current.IsPersisted() || !sessionCwdMatches(h.current.GetHeader().CWD, h.cwd) {
		return empty, errHistoryUnavailable
	}
	path := h.indexPath()
	if c != nil {
		if _, building := historyBuilds.Load(path); building {
			return empty, errHistoryUnavailable
		}
	}
	db, err := openHistoryIndex(path, c == nil)
	if err != nil {
		return empty, err
	}
	defer db.Close()
	if c != nil {
		// A v1 database can still answer this query. Detect it without
		// acquiring the writer lock, so a competing writer can send us
		// straight to JSONL. The transaction rechecks the actual schema.
		var hint int
		if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&hint); err != nil {
			return empty, err
		}
		if hint == 1 {
			// Release the foreground transaction before starting the upgrade.
			defer h.startIndexBuild(ctx)
			if _, err := db.ExecContext(ctx, "PRAGMA busy_timeout=0"); err != nil {
				return empty, err
			}
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return empty, err
	}
	hasHan := true
	switch version {
	case 0:
		if c != nil {
			return empty, errHistoryCold
		}
		if err := h.importHistory(ctx, tx); err != nil {
			return empty, err
		}
	case 1:
		if c != nil {
			// Keep normal sync and branch checks, but use v1's literal
			// substring scan for short queries until the upgrade commits.
			hasHan = false
		} else if err := upgradeHistoryIndex(ctx, tx); err != nil {
			return empty, err
		}
	case 2:
		// Another process may have completed the work before we got the lock.
		if c == nil {
			return empty, nil
		}
	default:
		return empty, errHistoryUnavailable
	}
	owner, revision := h.current.historyVersion()
	sources, partial, err := h.sources(ctx)
	if err != nil {
		return empty, err
	}
	skipped, err := h.syncHistory(ctx, tx, sources, owner, revision, hasHan)
	if err != nil {
		return empty, err
	}
	var got HistorySearchResult
	if c != nil {
		c.result.Partial = partial || skipped
		if err := searchHistoryIndex(ctx, tx, c, hasHan, nil); err != nil {
			return empty, err
		}
		got = c.finish()
	}

	// SQLite's lock cannot stop another process changing a JSONL file, or a
	// tree navigation that moves the live leaf without appending anything.
	after, incomplete, err := h.sources(ctx)
	if err != nil {
		return empty, err
	}
	if incomplete != partial || !slices.EqualFunc(sources, after, sameHistorySource) || h.current.Revision() != revision {
		return empty, errHistoryUnavailable
	}
	if err := tx.Commit(); err != nil {
		return empty, err
	}
	return got, nil
}

func sameHistorySource(a, b historySource) bool {
	return a.id == b.id && a.path == b.path && os.SameFile(a.info, b.info) &&
		a.info.Size() == b.info.Size() && a.info.ModTime().Equal(b.info.ModTime()) &&
		historyChangeStamp(a.info) == historyChangeStamp(b.info)
}
