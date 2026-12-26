package editguard

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// NewLiveHistory is owned by one running session. Backups are private and
// short-lived. The SDK's explicit checkpoint API retains its own lifetime.
func NewLiveHistory(cwd string) *FileHistory {
	h := NewFileHistory("", cwd, 0)
	h.live = true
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
	if h.backupDir != "" {
		return os.RemoveAll(h.backupDir)
	}
	return nil
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Observe records what the local reader actually returned, not a later
// version another process may already have written.
func (c *FileStateCache) Observe(path string, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[path] = FileSnapshot{Path: path, Size: int64(len(data)), SHA256: digest(data), ObservedAt: time.Now()}
}

func (c *FileStateCache) Forget(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, path)
}

// Apply runs inside the native mutation queue, after authorization. Publish a
// checkpoint only after the original (possibly sandboxed) writer succeeds.
func (h *FileHistory) Apply(cache *FileStateCache, path, content string, create bool, write func(string, string) error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return errors.New("editguard: session closed")
	}
	if err := cache.ValidateBeforeEdit(path, create); err != nil {
		return err
	}
	b := FileBackup{Path: path, after: digest([]byte(content))}
	info, err := os.Stat(path)
	switch {
	case err == nil:
		if !info.Mode().IsRegular() {
			return fmt.Errorf("editguard: not a regular file %q", path)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		b.before = digest(raw)
		if prev, seen := cache.Get(path); !seen || prev.SHA256 != b.before {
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
			return err
		}
	case !create || !errors.Is(err, os.ErrNotExist):
		return err
	}
	if err := write(path, content); err != nil {
		if b.Existed {
			_ = os.Remove(b.BackupFile)
		}
		return err
	}
	cache.Observe(path, []byte(content))
	if len(h.checkpoints) == h.maxCheckpoints {
		dropBackups(h.checkpoints[:1])
	}
	idx := h.ensureCheckpointLocked(rand.Text())
	h.checkpoints[idx].Files[path] = b
	return nil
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
	root, err := os.OpenRoot(h.baseDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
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
	check := func(path string) (string, error) {
		rel, err := filepath.Rel(h.baseDir, path)
		if err != nil || !filepath.IsLocal(rel) {
			return "", fmt.Errorf("rewind: outside workspace: %s", path)
		}
		cur := ""
		for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
			if part == ".git" || part == ".hiro" || part == ".agents" || part == ".codex" {
				return "", fmt.Errorf("rewind: protected path %s", path)
			}
			cur = filepath.Join(cur, part)
			info, err := root.Lstat(cur)
			if err != nil {
				return "", err
			}
			if info.Mode()&os.ModeSymlink != 0 || (cur == rel && !info.Mode().IsRegular()) {
				return "", fmt.Errorf("rewind: unsafe path %s", path)
			}
		}
		data, err := root.ReadFile(rel)
		if err != nil {
			return "", err
		}
		if digest(data) != last[path] {
			return "", fmt.Errorf("%w: %s", ErrFileModifiedExternally, path)
		}
		return rel, nil
	}
	for _, path := range paths {
		if _, err := check(path); err != nil {
			return nil, err
		}
		if b := first[path]; b.Existed {
			data, err := os.ReadFile(b.BackupFile)
			if err != nil || digest(data) != b.before {
				return nil, fmt.Errorf("rewind: missing or modified backup for %s", path)
			}
		}
	}
	for i, path := range paths {
		rel, err := check(path)
		if err != nil {
			return paths[:i], err
		}
		b := first[path]
		if !b.Existed {
			err = root.Remove(rel)
		} else {
			err = replaceFromBackup(root, rel, b)
		}
		if err != nil {
			return paths[:i], err
		}
	}
	dropBackups(h.checkpoints[idx:])
	h.checkpoints = h.checkpoints[:idx]
	return paths, nil
}

func replaceFromBackup(root *os.Root, rel string, b FileBackup) error {
	data, err := os.ReadFile(b.BackupFile)
	if err != nil || digest(data) != b.before {
		return fmt.Errorf("rewind: invalid backup for %s", rel)
	}
	tmp := filepath.Join(filepath.Dir(rel), ".hiro-rewind-"+rand.Text())
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(b.Mode)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return root.Rename(tmp, rel)
}
