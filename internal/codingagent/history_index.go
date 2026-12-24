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

func openHistoryIndex(path string, writer bool) (*sql.DB, error) {
	dir := filepath.Dir(path)
	if writer {
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return nil, err
		}
	}
	info, err := os.Lstat(dir)
	if !writer && os.IsNotExist(err) {
		return nil, errHistoryCold
	}
	if err != nil || !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, errHistoryUnavailable
	}
	if writer {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err == nil {
			if err := f.Close(); err != nil {
				return nil, err
			}
		} else if !os.IsExist(err) {
			return nil, err
		}
	}
	info, err = os.Lstat(path)
	if !writer && os.IsNotExist(err) {
		return nil, errHistoryCold
	}
	if err != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, errHistoryUnavailable
	}
	if !writer && info.Size() == 0 {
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
	options := "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(0)"
	if writer {
		options = "_txlock=immediate&_pragma=busy_timeout(500)"
	}
	dsn := url.URL{Scheme: "file", Path: name, RawQuery: options}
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
	if err := h.syncHistory(ctx, tx, sources, owner, revision); err != nil {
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

// A search uses one committed snapshot for checkpoints and matching rows.
// Release its read lock before accessing changed logs or scheduling a writer.
func (h *HistoryService) indexedSearch(ctx context.Context, c *historySearch) (HistorySearchResult, error) {
	var empty HistorySearchResult
	if err := h.checkHistoryScope(ctx); err != nil {
		return empty, err
	}
	owner, revision := h.current.historyVersion()
	sources, partial, err := h.sources(ctx)
	if err != nil {
		return empty, err
	}
	c.result.Partial = partial
	delta, upgrade, err := h.readHistoryIndex(ctx, c, sources, owner, revision)
	if err != nil {
		return empty, err
	}
	if upgrade || delta.changed() {
		h.scheduleHistory(ctx, delta.changed())
	}
	if err := h.mergeHistory(ctx, c, delta); err != nil {
		return empty, err
	}
	if err := h.checkHistoryView(ctx, sources, partial, revision); err != nil {
		h.scheduleHistory(ctx, true)
		return empty, err
	}
	return c.finish(), nil
}

func (h *HistoryService) readHistoryIndex(ctx context.Context, c *historySearch, sources []historySource, owner string, revision uint64) (historyDelta, bool, error) {
	var empty historyDelta
	db, err := openHistoryIndex(h.indexPath(), false)
	if err != nil {
		return empty, false, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return empty, false, err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return empty, false, err
	}
	switch version {
	case 0:
		return empty, false, errHistoryCold
	case 1, 2:
	default:
		return empty, false, errHistoryUnavailable
	}
	delta, err := h.historyDelta(ctx, tx, sources, owner, revision)
	if err != nil {
		return empty, false, err
	}
	if err := searchHistoryIndex(ctx, tx, c, version == 2, delta.exclude); err != nil {
		return empty, false, err
	}
	return delta, version == 1, nil
}

// Only background jobs take a writer lock. Re-read checkpoints under that
// lock, since another process may already have completed some of the work.
func (h *HistoryService) refreshHistoryIndex(ctx context.Context) error {
	if err := h.checkHistoryScope(ctx); err != nil {
		return err
	}
	db, err := openHistoryIndex(h.indexPath(), true)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case 0:
		if err := h.importHistory(ctx, tx); err != nil {
			return err
		}
	case 1:
		if err := upgradeHistoryIndex(ctx, tx); err != nil {
			return err
		}
	case 2:
	default:
		return errHistoryUnavailable
	}
	// A log can advance during a large projection. Reconcile from the
	// uncommitted checkpoints, but bound retries on continuously active logs.
	for range 3 {
		owner, revision := h.current.historyVersion()
		sources, partial, err := h.sources(ctx)
		if err != nil {
			return err
		}
		if err := h.syncHistory(ctx, tx, sources, owner, revision); err != nil {
			return err
		}
		if err := h.checkHistoryView(ctx, sources, partial, revision); err == nil {
			return tx.Commit()
		} else if !errors.Is(err, errHistoryUnavailable) {
			return err
		}
	}
	return errHistoryUnavailable
}

// SQLite locks cannot prevent a log rewrite or an in-memory leaf change.
func (h *HistoryService) checkHistoryView(ctx context.Context, sources []historySource, partial bool, revision uint64) error {
	after, incomplete, err := h.sources(ctx)
	if err != nil {
		return err
	}
	if incomplete != partial || !slices.EqualFunc(sources, after, sameHistorySource) || h.current.Revision() != revision {
		return errHistoryUnavailable
	}
	return ctx.Err()
}

func sameHistorySource(a, b historySource) bool {
	return a.id == b.id && a.path == b.path && os.SameFile(a.info, b.info) &&
		a.info.Size() == b.info.Size() && a.info.ModTime().Equal(b.info.ModTime()) &&
		historyChangeStamp(a.info) == historyChangeStamp(b.info)
}
