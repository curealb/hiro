package editguard

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Pi-in-Go/PiG/internal/codingagent/sandbox"
)

// NewLiveHistory is owned by one running session. Backups are private and
// short-lived. The SDK's explicit checkpoint API retains its own lifetime.
func NewLiveHistory(cwd string) *FileHistory {
	h := NewFileHistory("", cwd, 0)
	h.live = true
	h.baseDir = cwd
	h.root, h.rootErr = os.OpenRoot(cwd)
	return h
}

func (h *FileHistory) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.live || h.closed {
		return nil
	}
	h.closed = true
	h.checkpoints = nil
	var err error
	if h.root != nil {
		err = h.root.Close()
	}
	if h.backupDir != "" {
		err = errors.Join(err, os.RemoveAll(h.backupDir))
	}
	return err
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Observe records what the local reader actually returned, not a later
// version another process may already have written.
func (c *FileStateCache) Observe(path string, data []byte) {
	c.observe(path, int64(len(data)), digest(data))
}

// Matches checks the bytes returned by the authorized file operation, without
// re-opening an absolute path outside the workspace's descriptor boundary.
func (c *FileStateCache) Matches(path string, data []byte) bool {
	prev, ok := c.Get(path)
	return ok && prev.SHA256 == digest(data)
}

func (c *FileStateCache) observe(path string, size int64, sum string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[path] = FileSnapshot{Path: path, Size: size, SHA256: sum, ObservedAt: time.Now()}
}

type observedStream struct {
	h    hash.Hash
	size int64
}

func (s *observedStream) Write(p []byte) (int, error) {
	n, err := s.h.Write(p)
	s.size += int64(n)
	return n, err
}

// ObserveStream hashes exactly the bytes used by the read. Only commit a
// successful read. Reopening path could record a different file entirely.
func (c *FileStateCache) ObserveStream(path string, r io.Reader) (io.Reader, func()) {
	stream := &observedStream{h: sha256.New()}
	return io.TeeReader(r, stream), func() {
		c.observe(path, stream.size, hex.EncodeToString(stream.h.Sum(nil)))
	}
}

func (c *FileStateCache) Forget(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, path)
}

// OpenGuarded returns an existing file without truncation or creates a new
// file exclusively. The host supplies its own path confinement here.
type OpenGuarded func(path string, create bool) (*os.File, error)

// Apply runs in the native mutation queue, after approval. For edit, original
// is the exact input to the diff. For write, the last read must still match.
func (h *FileHistory) Apply(ctx context.Context, cache *FileStateCache, path, content string, allowCreate bool, original []byte, open OpenGuarded) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return errors.New("editguard: session closed")
	}
	if open == nil {
		return errors.New("editguard: guarded file opener unavailable")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	prev, seen := cache.Get(path)
	if !allowCreate && !seen {
		return ErrNotReadBeforeEdit
	}
	b := FileBackup{Path: path, after: digest([]byte(content))}
	if seen {
		f, err := open(path, false)
		if err != nil {
			return err
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			f.Close()
			return fmt.Errorf("editguard: not a regular file %q", path)
		}
		raw, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			return err
		}
		b.before = digest(raw)
		if prev.SHA256 != b.before || !allowCreate && digest(original) != b.before {
			return ErrFileModifiedExternally
		}
		if b.before == b.after {
			return nil
		}
		b.Existed, b.Mode = true, info.Mode().Perm()
		if h.backupDir == "" {
			h.backupDir, err = os.MkdirTemp("", "hiro-history-")
			if err != nil {
				return err
			}
		}
		b.BackupFile = filepath.Join(h.backupDir, rand.Text())
		if err := os.WriteFile(b.BackupFile, raw, 0600); err != nil {
			_ = os.Remove(b.BackupFile)
			return err
		}
		if err := b.commit(ctx, content, open, info); err != nil {
			_ = os.Remove(b.BackupFile)
			return err
		}
	} else if err := b.commit(ctx, content, open, nil); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%w: read %q first before modifying it", ErrNotReadBeforeEdit, path)
		}
		return err
	}
	cache.observe(path, int64(len(content)), b.after)
	h.liveCache = cache
	if len(h.checkpoints) == h.maxCheckpoints {
		dropBackups(h.checkpoints[:1])
	}
	idx := h.ensureCheckpointLocked(rand.Text())
	h.checkpoints[idx].Files[path] = b
	return nil
}

// Open through the same policy again after the backup. Never truncate by
// reopening a pathname after checking the object behind it.
func (b FileBackup) commit(ctx context.Context, content string, open OpenGuarded, before os.FileInfo) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := open(b.Path, !b.Existed)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if b.Existed {
		info, err := f.Stat()
		if err != nil || !os.SameFile(info, before) || info.Mode().Perm() != b.Mode {
			return ErrFileModifiedExternally
		}
		hash := sha256.New()
		if _, err := io.Copy(hash, f); err != nil {
			return err
		}
		if hex.EncodeToString(hash.Sum(nil)) != b.before {
			return ErrFileModifiedExternally
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := f.Truncate(0); err != nil {
			return err
		}
	}
	_, err = f.WriteString(content)
	return err
}

func dropBackups(points []Checkpoint) {
	for _, cp := range points {
		for _, b := range cp.Files {
			if b.Existed {
				_ = os.Remove(b.BackupFile)
			}
		}
	}
}

// Inspect the entire range before the first change. A later read by the
// model must not turn a user's intervening edit into an agent-owned edit.
func (h *FileHistory) restoreLive(idx int) ([]string, error) {
	if h.rootErr != nil {
		return nil, h.rootErr
	}
	first := map[string]FileBackup{}
	last := map[string]string{}
	var paths []string
	for _, cp := range h.checkpoints[idx:] {
		for path, b := range cp.Files {
			if prev, seen := last[path]; seen {
				if prev != b.before {
					return nil, fmt.Errorf("%w: %s", ErrFileModifiedExternally, path)
				}
			} else {
				first[path] = b
				paths = append(paths, path)
			}
			last[path] = b.after
		}
	}
	slices.Sort(paths)
	for _, path := range paths {
		if err := h.rewindFile(first[path], last[path], false); err != nil {
			return nil, err
		}
	}
	for i, path := range paths {
		if err := h.rewindFile(first[path], last[path], true); err != nil {
			return paths[:i], err
		}
	}
	dropBackups(h.checkpoints[idx:])
	h.checkpoints = h.checkpoints[:idx]
	return paths, nil
}

// Recheck the live file after staging the replacement. Every leaf operation
// uses the same pinned parent, including cleanup after a failure.
func (h *FileHistory) rewindFile(b FileBackup, after string, apply bool) error {
	parent, err := sandbox.OpenRewindParent(h.root, b.Path)
	if err != nil {
		return fmt.Errorf("rewind %q: %w", b.Path, err)
	}
	defer parent.Close()
	name := filepath.Base(b.Path)
	var data []byte
	var tmp string
	if b.Existed {
		data, err = os.ReadFile(b.BackupFile)
		if err != nil || digest(data) != b.before {
			return fmt.Errorf("rewind: invalid backup for %s", b.Path)
		}
		if apply {
			tmp = ".hiro-rewind-" + rand.Text()
			f, err := parent.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			defer parent.Remove(tmp)
			_, err = f.Write(data)
			if err == nil {
				err = f.Chmod(b.Mode)
			}
			if err = errors.Join(err, f.Close()); err != nil {
				return err
			}
		}
	}
	pinned, err := h.root.Stat(".")
	if err != nil {
		return err
	}
	current, err := os.Stat(h.baseDir)
	if err != nil || !os.SameFile(current, pinned) {
		return fmt.Errorf("rewind: workspace root changed")
	}
	raw, err := sandbox.ReadRewindTarget(h.root, parent, b.Path)
	if err != nil {
		return err
	}
	if digest(raw) != after {
		return fmt.Errorf("%w: %s", ErrFileModifiedExternally, b.Path)
	}
	if !apply {
		return nil
	}
	if b.Existed {
		if err := parent.Rename(tmp, name); err != nil {
			return err
		}
		h.liveCache.Observe(b.Path, data)
	} else {
		if err := parent.Remove(name); err != nil {
			return err
		}
		h.liveCache.Forget(b.Path)
	}
	return nil
}
