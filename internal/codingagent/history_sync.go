package codingagent

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"io"
	"os"
	"path/filepath"
)

// A live leaf may move without a file write. Never reuse a revision from a
// different process, reopened session, or replacement of the underlying log.
func (s *Session) historyVersion() (string, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.historyEpoch == "" {
		s.historyEpoch = rand.Text()
	}
	return s.historyEpoch, s.revision
}

// Verify an archived log's previous bytes before reusing any rows from it.
// Changed archives are also parsed with open() to validate all IDs and parents.
func historyDigest(ctx context.Context, src historySource, old historyCheckpoint) ([]byte, bool, error) {
	f, err := os.Open(src.path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(info, src.info) {
		return nil, false, errHistoryUnavailable
	}
	hash := sha256.New()
	write := func(n int64) error {
		for n > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			count, err := io.CopyN(hash, f, min(n, 1<<20))
			if err != nil {
				return err
			}
			n -= count
		}
		return nil
	}
	size := src.info.Size()
	var prefix int64
	extends := false
	if old.owner == "" && old.size > 0 && old.size <= size {
		prefix = old.size
		if err := write(prefix); err != nil {
			return nil, false, err
		}
		extends = bytes.Equal(hash.Sum(nil), old.digest)
	}
	if err := write(size - prefix); err != nil {
		return nil, false, err
	}
	return hash.Sum(nil), extends, nil
}

// A changed parent chain or a new context edit can hide or replace old rows.
// In either case reproject this session only, including its current edit set.
func historySuffix(refs []BranchRef, leaf string) ([]BranchRef, bool) {
	if leaf == "" {
		return nil, false
	}
	for i := len(refs) - 1; i >= 0; i-- {
		if refs[i].ID == leaf {
			return refs[i+1:], true
		}
		if refs[i].Type == "context_edit" {
			break
		}
	}
	return nil, false
}

func (h *HistoryService) syncHistory(ctx context.Context, tx *sql.Tx, sources []historySource, owner string, revision uint64, hasHan bool) (bool, error) {
	prev, err := historyCheckpoints(ctx, tx)
	if err != nil {
		return false, err
	}
	insert, err := tx.PrepareContext(ctx, historyInsertSQL)
	if err != nil {
		return false, err
	}
	defer insert.Close()
	var han *sql.Stmt
	if hasHan {
		han, err = tx.PrepareContext(ctx, historyHanInsertSQL)
		if err != nil {
			return false, err
		}
		defer han.Close()
	}
	partial := false
	for _, src := range sources {
		old, ok := prev[src.id]
		delete(prev, src.id)
		next := historyCheckpoint{size: src.info.Size(), stamp: historyChangeStamp(src.info)}
		appendOnly := false
		if src.id == h.current.ID() {
			if filepath.Clean(src.path) != filepath.Clean(h.current.Path()) {
				return false, errHistoryUnavailable
			}
			next.owner, next.revision = owner, revision
			appendOnly = ok && old.owner == owner
			if appendOnly && old.revision == revision {
				continue
			}
		} else {
			if ok && old.owner == "" && next.stamp != "" && old.stamp == next.stamp && next.size == old.size {
				continue
			}
			next.digest, appendOnly, err = historyDigest(ctx, src, old)
			if err != nil {
				return false, err
			}
			if appendOnly && next.size == old.size && next.stamp == old.stamp {
				continue
			}
		}
		s, err := h.open(ctx, src)
		if err != nil {
			if err := removeHistorySource(ctx, tx, src.id); err != nil {
				return false, err
			}
			partial = true
			continue
		}
		refs := s.BranchRefs()
		if len(refs) > 0 {
			next.leaf = refs[len(refs)-1].ID
		}
		if appendOnly {
			suffix, valid := historySuffix(refs, old.leaf)
			if valid {
				refs = suffix
			}
			appendOnly = valid
		}
		if ok && !appendOnly {
			if err := removeHistorySource(ctx, tx, src.id); err != nil {
				return false, err
			}
		}
		var writeErr error
		err = walkHistoryRefs(ctx, s, refs, "", func(r HistoryRecord) {
			if writeErr == nil {
				writeErr = insertHistoryRecord(ctx, insert, han, r)
			}
		})
		if writeErr != nil {
			return false, writeErr
		}
		if err != nil {
			if err := removeHistorySource(ctx, tx, src.id); err != nil {
				return false, err
			}
			partial = true
			continue
		}
		_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO sources
		 (session,owner,revision,leaf,stamp,size,digest) VALUES(?,?,?,?,?,?,?)`,
			src.id, next.owner, next.revision, next.leaf, next.stamp, next.size, next.digest)
		if err != nil {
			return false, err
		}
	}
	// Removed, unreadable, duplicate-ID and out-of-scope logs cannot retain hits.
	for id := range prev {
		if err := removeHistorySource(ctx, tx, id); err != nil {
			return false, err
		}
	}
	return partial, ctx.Err()
}
