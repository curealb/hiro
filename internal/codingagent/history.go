package codingagent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Pi-in-Go/PiG/internal/sessionentry"
)

// HistoryService is scoped to one live, persistent session. No caller-supplied
// value is used as a file path. Each operation rediscovers the available logs.
type HistoryService struct {
	current *Session
	cwd     string
	builder *HistoryIndexBuilder
}

func NewHistoryService(current *Session, cwd string) *HistoryService {
	return new(HistoryIndexBuilder).NewService(current, cwd)
}

var errHistoryUnavailable = errors.New("history: session or entry unavailable")

type historySource struct {
	id, path string
	info     os.FileInfo
}

func (h *HistoryService) checkHistoryScope(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if h.current == nil || !h.current.IsPersisted() || !sessionCwdMatches(h.current.GetHeader().CWD, h.cwd) {
		return errHistoryUnavailable
	}
	return nil
}

// sources only reads headers. SessionManager.Load may migrate files or repair
// unterminated records, both of which would make a search a write.
func (h *HistoryService) sources(ctx context.Context) ([]historySource, bool, error) {
	if err := h.checkHistoryScope(ctx); err != nil {
		return nil, false, err
	}
	dir := h.current.GetSessionDir()
	files, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, false, errors.New("history: cannot list sessions")
	}
	var sources []historySource
	counts := make(map[string]int)
	partial := false
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if !strings.HasSuffix(file.Name(), ".jsonl") || !file.Type().IsRegular() {
			continue
		}
		path := filepath.Join(dir, file.Name())
		info, err := file.Info()
		if err != nil || !info.Mode().IsRegular() {
			partial = true
			continue
		}
		header, err := ReadSessionHeader(path)
		if err != nil || header == nil || header.ID == "" {
			partial = true
			continue
		}
		if !sessionCwdMatches(header.CWD, h.cwd) {
			continue
		}
		if header.Version < 2 || header.Version > CurrentSessionVersion {
			partial = true
			continue
		}
		counts[header.ID]++
		sources = append(sources, historySource{header.ID, path, info})
	}
	unique := sources[:0]
	for _, src := range sources {
		if counts[src.id] != 1 {
			partial = true
			continue
		}
		unique = append(unique, src)
	}
	return unique, partial, nil
}

func (h *HistoryService) open(ctx context.Context, src historySource) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if src.id == h.current.ID() {
		// A live leaf move may not yet have produced any new records on disk.
		if filepath.Clean(src.path) != filepath.Clean(h.current.Path()) {
			return nil, errHistoryUnavailable
		}
		return h.current, nil
	}
	f, err := os.Open(src.path)
	if err != nil {
		return nil, errHistoryUnavailable
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(info, src.info) {
		return nil, errHistoryUnavailable
	}

	// Reject incomplete or ambiguous paths rather than following a stale leaf or
	// skipping a damaged context edit. Restore just one session at a time.
	var records []FileEntry
	seen := make(map[string]bool)
	err = forEachJSONLLineContext(ctx, io.LimitReader(f, info.Size()), func(line []byte) error {
		if len(bytes.TrimSpace(line)) == 0 {
			return nil
		}
		record := sessionentry.DecodeFileEntry(bytes.Clone(line))
		if len(records) == 0 {
			header, ok := record.(SessionHeader)
			if !ok || header.ID != src.id || !sessionCwdMatches(header.CWD, h.cwd) || header.Version < 2 || header.Version > CurrentSessionVersion {
				return errHistoryUnavailable
			}
		} else {
			entry, ok := record.(SessionEntry)
			if !ok {
				return errHistoryUnavailable
			}
			base := entry.Base()
			if base.ID == "" || seen[base.ID] || base.ParentID != nil && !seen[*base.ParentID] {
				return errHistoryUnavailable
			}
			seen[base.ID] = true
		}
		records = append(records, record)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, errHistoryUnavailable
	}
	return restoreSessionEntries(src.path, records, false)
}
