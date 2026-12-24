package editguard

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	// ErrNotReadBeforeEdit indicates an existing file was targeted by edit/write
	// before being read in the current session.
	ErrNotReadBeforeEdit = errors.New("editguard: file must be read before editing")

	// ErrFileModifiedExternally indicates a file changed on disk since the model
	// last read or wrote it.
	ErrFileModifiedExternally = errors.New("editguard: file was modified externally since last read")
)

// FileSnapshot captures a file's observed disk state at the time of a read or write.
type FileSnapshot struct {
	Path       string
	ModTime    time.Time
	Size       int64
	SHA256     string
	ObservedAt time.Time
}

// FileStateCache enforces read-before-edit and stale-write conflict detection
// for a coding session.
// Mirrors Claude Code's readFileState cache in src/utils/fileStateCache.ts and
// FileEditTool / FileWriteTool freshness checks.
type FileStateCache struct {
	mu      sync.RWMutex
	baseDir string
	entries map[string]FileSnapshot
}

// NewFileStateCache creates a cache resolving relative paths against baseDir.
func NewFileStateCache(baseDir string) *FileStateCache {
	return &FileStateCache{
		baseDir: strings.TrimSpace(baseDir),
		entries: make(map[string]FileSnapshot),
	}
}

// ResolvePath normalizes raw relative to baseDir into a clean path key.
func (c *FileStateCache) ResolvePath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if !filepath.IsAbs(p) && c != nil && c.baseDir != "" {
		p = filepath.Join(c.baseDir, p)
	}
	return filepath.Clean(p)
}

// RecordRead snapshots the current disk state of path after a successful read tool call.
func (c *FileStateCache) RecordRead(path string) (FileSnapshot, error) {
	return c.record(path)
}

// RecordWrite refreshes the cached snapshot after a successful edit/write tool call
// so subsequent edits by the same agent do not falsely trigger stale-file errors.
func (c *FileStateCache) RecordWrite(path string) (FileSnapshot, error) {
	return c.record(path)
}

func (c *FileStateCache) record(path string) (FileSnapshot, error) {
	if c == nil {
		return FileSnapshot{}, nil
	}
	resolved := c.ResolvePath(path)
	if resolved == "" {
		return FileSnapshot{}, errors.New("editguard: empty file path")
	}
	snap, err := snapshotDiskFile(resolved)
	if err != nil {
		return FileSnapshot{}, err
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[string]FileSnapshot)
	}
	c.entries[resolved] = snap
	c.mu.Unlock()
	return snap, nil
}

// Get returns the last cached snapshot for path, if any.
func (c *FileStateCache) Get(path string) (FileSnapshot, bool) {
	if c == nil {
		return FileSnapshot{}, false
	}
	resolved := c.ResolvePath(path)
	c.mu.RLock()
	defer c.mu.RUnlock()
	snap, ok := c.entries[resolved]
	return snap, ok
}

// ValidateBeforeEdit enforces:
//  1. Creating a brand-new file is permitted when allowCreate is true (e.g. write tool).
//  2. Modifying an existing file requires a prior RecordRead/RecordWrite in this session.
//  3. The file's current disk content hash must still match the last observed snapshot
//     (preventing silent clobbering of external edits by the user or a formatter).
func (c *FileStateCache) ValidateBeforeEdit(path string, allowCreate bool) error {
	if c == nil {
		return nil
	}
	resolved := c.ResolvePath(path)
	if resolved == "" {
		return errors.New("editguard: empty file path")
	}

	current, err := snapshotDiskFile(resolved)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if allowCreate {
				return nil
			}
			return fmt.Errorf("editguard: target file %q does not exist", resolved)
		}
		return err
	}

	c.mu.RLock()
	prev, seen := c.entries[resolved]
	c.mu.RUnlock()

	if !seen {
		return fmt.Errorf("%w: read %q first before modifying it", ErrNotReadBeforeEdit, resolved)
	}

	// Fast path: identical mtime + size; if either changed, confirm via SHA256
	// so touches without content changes do not cause false positives.
	if current.ModTime.Equal(prev.ModTime) && current.Size == prev.Size {
		return nil
	}
	if current.SHA256 != prev.SHA256 {
		return fmt.Errorf("%w: %q changed on disk since last read; re-read before editing", ErrFileModifiedExternally, resolved)
	}
	return nil
}

func snapshotDiskFile(path string) (FileSnapshot, error) {
	info, err := os.Stat(path)
	if err != nil {
		return FileSnapshot{}, err
	}
	if info.IsDir() {
		return FileSnapshot{}, fmt.Errorf("editguard: %q is a directory", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return FileSnapshot{}, err
	}
	sum := sha256.Sum256(raw)
	return FileSnapshot{
		Path:       path,
		ModTime:    info.ModTime(),
		Size:       info.Size(),
		SHA256:     hex.EncodeToString(sum[:]),
		ObservedAt: time.Now(),
	}, nil
}
