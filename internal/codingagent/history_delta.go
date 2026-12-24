package codingagent

import (
	"context"
	"database/sql"
	"path/filepath"
)

// A query can reuse a committed snapshot while the writer catches up. Hide
// invalidated sessions before SQL ranking, then merge their current branches
// and any safe live suffix into the same bounded result collector.
type historyDelta struct {
	exclude []string
	scan    []historySource
	suffix  []BranchRef
}

func (d historyDelta) changed() bool {
	return len(d.exclude) != 0 || len(d.scan) != 0 || d.suffix != nil
}

func (h *HistoryService) historyDelta(ctx context.Context, tx *sql.Tx, sources []historySource, owner string, revision uint64) (historyDelta, error) {
	var d historyDelta
	prev, err := historyCheckpoints(ctx, tx)
	if err != nil {
		return d, err
	}
	for _, src := range sources {
		old, ok := prev[src.id]
		if !ok {
			d.scan = append(d.scan, src)
			continue
		}
		delete(prev, src.id)
		if src.id == h.current.ID() {
			if filepath.Clean(src.path) == filepath.Clean(h.current.Path()) && old.owner == owner {
				if old.revision == revision {
					continue
				}
				if suffix, valid := historySuffix(h.current.BranchRefs(), old.leaf); valid {
					d.suffix = suffix
					continue
				}
			}
		} else if old.owner == "" && old.size == src.info.Size() {
			stamp := historyChangeStamp(src.info)
			if stamp != "" && stamp == old.stamp {
				continue
			}
			if stamp == "" {
				// Some platforms have no trustworthy change stamp.
				_, same, err := historyDigest(ctx, src, old)
				if err != nil {
					return d, err
				}
				if same {
					continue
				}
			}
		}
		d.exclude = append(d.exclude, src.id)
		d.scan = append(d.scan, src)
	}
	// Missing, duplicate and out-of-scope logs have no replacement rows.
	for id := range prev {
		d.exclude = append(d.exclude, id)
	}
	return d, nil
}

func (h *HistoryService) mergeHistory(ctx context.Context, c *historySearch, d historyDelta) error {
	if len(d.suffix) != 0 {
		if err := walkHistoryRefs(ctx, h.current, d.suffix, c.query, c.add); err != nil {
			return err
		}
	}
	return h.searchHistorySources(ctx, c, d.scan)
}
