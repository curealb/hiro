package editguard

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const defaultMaxCheckpoints = 100

// FileBackup records the pre-edit state of a single file within a checkpoint.
// Existed == false mirrors Claude Code's backupFileName: null (file was created
// during the checkpoint, so rewinding removes it).
type FileBackup struct {
	Path          string
	Existed       bool
	BackupFile    string
	Mode          os.FileMode
	Version       int
	before, after string
}

// Checkpoint groups all pre-edit file backups captured for one turn or checkpoint ID.
type Checkpoint struct {
	ID        string
	Timestamp time.Time
	Files     map[string]FileBackup
}

// FileHistory captures pre-edit backups of modified/created files and supports
// lossless rollback (Rewind) to any prior checkpoint without requiring git.
// Mirrors Claude Code's fileHistoryTrackEdit and rewind in src/utils/fileHistory.ts.
type FileHistory struct {
	mu             sync.Mutex
	backupDir      string
	baseDir        string
	maxCheckpoints int
	seq            int
	versionByPath  map[string]int
	checkpoints    []Checkpoint
	live           bool
	root           *os.Root
	rootErr        error
	liveCache      *FileStateCache
	closed         bool
}

// NewFileHistory creates a FileHistory storing backup blobs under backupDir.
func NewFileHistory(backupDir, baseDir string, maxCheckpoints int) *FileHistory {
	if maxCheckpoints <= 0 {
		maxCheckpoints = defaultMaxCheckpoints
	}
	return &FileHistory{
		backupDir:      strings.TrimSpace(backupDir),
		baseDir:        strings.TrimSpace(baseDir),
		maxCheckpoints: maxCheckpoints,
		versionByPath:  make(map[string]int),
	}
}

// TrackBeforeEdit snapshots path's current disk state under checkpointID before
// an edit or write mutates it. Calling TrackBeforeEdit multiple times for the
// same (checkpointID, path) preserves the first pre-edit snapshot.
func (h *FileHistory) TrackBeforeEdit(checkpointID, path string) (FileBackup, error) {
	if h == nil {
		return FileBackup{}, nil
	}
	resolved := h.resolvePath(path)
	if resolved == "" {
		return FileBackup{}, errors.New("editguard: empty file path")
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	cpIdx := h.ensureCheckpointLocked(checkpointID)
	if existing, ok := h.checkpoints[cpIdx].Files[resolved]; ok {
		return existing, nil
	}

	info, err := os.Stat(resolved)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			backup := FileBackup{Path: resolved, Existed: false}
			h.checkpoints[cpIdx].Files[resolved] = backup
			return backup, nil
		}
		return FileBackup{}, err
	}
	if info.IsDir() {
		return FileBackup{}, fmt.Errorf("editguard: cannot snapshot directory %q", resolved)
	}

	if h.backupDir == "" {
		return FileBackup{}, errors.New("editguard: backup directory is empty")
	}
	if err := os.MkdirAll(h.backupDir, 0o755); err != nil {
		return FileBackup{}, fmt.Errorf("editguard: create backup dir: %w", err)
	}

	raw, err := os.ReadFile(resolved)
	if err != nil {
		return FileBackup{}, err
	}

	h.versionByPath[resolved]++
	ver := h.versionByPath[resolved]
	backupPath := filepath.Join(h.backupDir, fmt.Sprintf("%s@v%d", shortPathHash(resolved), ver))
	if err := os.WriteFile(backupPath, raw, 0o600); err != nil {
		return FileBackup{}, fmt.Errorf("editguard: write backup: %w", err)
	}

	backup := FileBackup{
		Path:       resolved,
		Existed:    true,
		BackupFile: backupPath,
		Mode:       info.Mode().Perm(),
		Version:    ver,
	}
	h.checkpoints[cpIdx].Files[resolved] = backup
	return backup, nil
}

// Checkpoints returns a shallow snapshot of retained checkpoints in chronological order.
func (h *FileHistory) Checkpoints() []Checkpoint {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Checkpoint, len(h.checkpoints))
	for i, cp := range h.checkpoints {
		filesCopy := make(map[string]FileBackup, len(cp.Files))
		for k, v := range cp.Files {
			filesCopy[k] = v
		}
		out[i] = Checkpoint{
			ID:        cp.ID,
			Timestamp: cp.Timestamp,
			Files:     filesCopy,
		}
	}
	return out
}

// Rewind restores all files modified in checkpointID and any subsequent
// checkpoints back to their state immediately before checkpointID began.
// Returns the sorted list of restored or removed file paths.
func (h *FileHistory) Rewind(checkpointID string) ([]string, error) {
	if h == nil {
		return nil, errors.New("editguard: file history is nil")
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	targetIdx := -1
	for i, cp := range h.checkpoints {
		if cp.ID == checkpointID {
			targetIdx = i
			break
		}
	}
	if targetIdx == -1 {
		return nil, fmt.Errorf("editguard: unknown checkpoint %q", checkpointID)
	}

	if h.live {
		return h.restoreLive(targetIdx)
	}

	// Collect the earliest pre-edit state from targetIdx onward for each affected file.
	earliest := make(map[string]FileBackup)
	for i := targetIdx; i < len(h.checkpoints); i++ {
		for path, backup := range h.checkpoints[i].Files {
			if _, seen := earliest[path]; !seen {
				earliest[path] = backup
			}
		}
	}

	restored := make([]string, 0, len(earliest))
	for path, backup := range earliest {
		if !backup.Existed {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("editguard: remove created file %q: %w", path, err)
			}
		} else {
			raw, err := os.ReadFile(backup.BackupFile)
			if err != nil {
				return nil, fmt.Errorf("editguard: read backup %q: %w", backup.BackupFile, err)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return nil, err
			}
			mode := backup.Mode
			if mode == 0 {
				mode = 0o644
			}
			if err := os.WriteFile(path, raw, mode); err != nil {
				return nil, fmt.Errorf("editguard: restore file %q: %w", path, err)
			}
		}
		restored = append(restored, path)
	}

	h.checkpoints = h.checkpoints[:targetIdx]
	sort.Strings(restored)
	return restored, nil
}

func (h *FileHistory) ensureCheckpointLocked(id string) int {
	id = strings.TrimSpace(id)
	if id == "" {
		h.seq++
		id = fmt.Sprintf("cp-%d", h.seq)
	}
	for i := range h.checkpoints {
		if h.checkpoints[i].ID == id {
			return i
		}
	}
	h.checkpoints = append(h.checkpoints, Checkpoint{
		ID:        id,
		Timestamp: time.Now(),
		Files:     make(map[string]FileBackup),
	})
	if len(h.checkpoints) > h.maxCheckpoints {
		h.checkpoints = h.checkpoints[len(h.checkpoints)-h.maxCheckpoints:]
	}
	return len(h.checkpoints) - 1
}

func (h *FileHistory) resolvePath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if !filepath.IsAbs(p) && h.baseDir != "" {
		p = filepath.Join(h.baseDir, p)
	}
	return filepath.Clean(p)
}

func shortPathHash(p string) string {
	sum := sha256.Sum256([]byte(p))
	return hex.EncodeToString(sum[:8])
}
