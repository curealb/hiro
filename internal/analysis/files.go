package analysis

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// Always operate relative to a pinned directory. Reject links even when their
// target is inside the root. os.Root independently enforces containment if the
// filesystem changes between inspection and open.
func checkedPath(root *os.Root, name string) (fs.FileInfo, error) {
	if len(name) > 4096 || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00") || !filepath.IsLocal(name) {
		return nil, errors.New("expected a relative path inside the selected directory")
	}
	var info fs.FileInfo
	var err error
	for i := 0; i <= len(name); i++ {
		if i < len(name) && name[i] != '/' {
			continue
		}
		info, err = root.Lstat(name[:i])
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("symbolic links are not allowed")
		}
	}
	return info, nil
}

func openDirectory(parent *os.Root, dir string) (*os.Root, error) {
	before, err := checkedPath(parent, dir)
	if err != nil {
		return nil, err
	}
	root, err := parent.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if after, err := root.Stat("."); err != nil || !os.SameFile(before, after) {
		root.Close()
		return nil, errors.New("directory changed while opening")
	}
	return root, nil
}

// OpenRegular only opens a regular file for reading. Never follow a replaced
// file or wait on a FIFO in a user-selected tree.
func OpenRegular(root *os.Root, name string) (*os.File, error) {
	before, err := checkedPath(root, name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("expected a regular file")
	}
	f, err := root.OpenFile(name, os.O_RDONLY|readFlags, 0)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) {
		f.Close()
		return nil, errors.New("file changed while opening")
	}
	return f, nil
}

type Workspace struct {
	Samples   *os.Root
	Reports   *os.Root
	base      *os.Root
	limits    ResultConfig
	mu        sync.Mutex
	used      int64
	artifacts map[string]string
	temporary []string
}

func OpenWorkspace(samples, agentDir string, limits ResultConfig) (*Workspace, error) {
	if strings.TrimSpace(samples) == "" || agentDir == "" {
		return nil, errors.New("select a sample directory")
	}
	abs, err := filepath.Abs(samples)
	if err != nil {
		return nil, err
	}
	path, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	ws, err := newWorkspace(root, agentDir, limits)
	if err != nil {
		root.Close()
	}
	return ws, err
}

func newWorkspace(root *os.Root, agentDir string, limits ResultConfig) (*Workspace, error) {
	parent, err := filepath.Abs(agentDir)
	if err != nil {
		return nil, err
	}
	parent, err = filepath.EvalSymlinks(parent)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(parent, "analysis")
	if rel, err := filepath.Rel(root.Name(), dir); err == nil && filepath.IsLocal(rel) {
		return nil, errors.New("sample directory must not contain the analysis output directory")
	}
	agent, err := os.OpenRoot(parent)
	if err != nil {
		return nil, err
	}
	defer agent.Close()
	if err := agent.Mkdir("analysis", 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	base, err := openDirectory(agent, "analysis")
	if err != nil {
		return nil, err
	}
	id := rand.Text()
	if err := base.Mkdir(id, 0700); err != nil {
		base.Close()
		return nil, err
	}
	reports, err := openDirectory(base, id)
	if err != nil {
		base.Close()
		return nil, err
	}
	return &Workspace{Samples: root, Reports: reports, base: base, limits: limits, artifacts: make(map[string]string)}, nil
}

func (w *Workspace) Close() error {
	// Only named reports outlive a session. Never recursively delete the
	// directory, which the user may also have opened while reviewing results.
	var cleanup error
	for _, name := range w.temporary {
		if err := w.Reports.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			cleanup = errors.Join(cleanup, err)
		}
	}
	dir := filepath.Base(w.Reports.Name())
	original, _ := w.Reports.Stat(".")
	err := errors.Join(cleanup, w.Samples.Close(), w.Reports.Close())
	if len(w.artifacts) == len(w.temporary) {
		if current, statErr := w.base.Lstat(dir); statErr == nil && os.SameFile(original, current) {
			_ = w.base.Remove(dir) // Skip nonempty directories.
		}
	}
	return errors.Join(err, w.base.Close())
}

// Save creates a new text file, never truncating an existing report. Only
// generated IDs, not paths supplied by the model, can reopen saved results.
func (w *Workspace) Save(name, body string) (string, error) {
	temporary := name == ""
	if temporary {
		name = "artifact-" + rand.Text() + ".txt"
	} else if !fs.ValidPath(name) || strings.ContainsAny(name, "/\\:\x00\r\n") || !filepath.IsLocal(name) ||
		!strings.HasSuffix(name, ".md") && !strings.HasSuffix(name, ".txt") {
		return "", errors.New("report name must be a single .md or .txt filename")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	size := int64(len(body))
	if size == 0 || size > int64(w.limits.MaxArtifactMiB)<<20 || (w.used+size-1)>>20 >= int64(w.limits.SessionStorageMiB) {
		return "", errors.New("empty result or analysis storage limit exceeded")
	}
	f, err := w.Reports.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	_, err = io.WriteString(f, body)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = w.Reports.Remove(name)
		return "", err
	}
	w.used += size
	if temporary {
		w.temporary = append(w.temporary, name)
	}
	id := rand.Text()
	w.artifacts[id] = name
	return id, nil
}

func (w *Workspace) Artifact(id string) (*os.File, error) {
	w.mu.Lock()
	name, ok := w.artifacts[id]
	w.mu.Unlock()
	if !ok {
		return nil, errors.New("unknown result ID for this session")
	}
	return OpenRegular(w.Reports, name)
}

// OpenReport accepts only a named report in the current session.
func (w *Workspace) OpenReport(id string) (*os.File, error) {
	w.mu.Lock()
	name, ok := w.artifacts[id]
	temporary := slices.Contains(w.temporary, name)
	w.mu.Unlock()
	if !ok || temporary {
		return nil, errors.New("expected an existing report ID for this session")
	}
	return OpenRegular(w.Reports, name)
}

// WalkSamples visits regular files and directories under a pinned root. Stop
// at a caller limit or after examining 10,000 entries, including skipped links.
// The boolean result distinguishes an incomplete scan from no matches.
func (w *Workspace) WalkSamples(ctx context.Context, dir string, depth int, visit func(string, bool, int) bool) (bool, error) {
	if dir == "" {
		dir = "."
	}
	remaining := 10000
	var walk func(string, int) (bool, error)
	walk = func(parent string, level int) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		root, err := openDirectory(w.Samples, parent)
		if err != nil {
			return false, err
		}
		d, err := root.Open(".")
		root.Close()
		if err != nil {
			return false, err
		}
		entries, err := d.ReadDir(remaining)
		d.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		remaining -= len(entries)
		slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		for _, item := range entries {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			if !item.IsDir() && !item.Type().IsRegular() {
				continue
			}
			path := item.Name()
			if parent != "." {
				path = parent + "/" + path
			}
			if !visit(path, item.IsDir(), level) {
				return true, nil
			}
			if item.IsDir() && level < depth && remaining > 0 {
				if stop, err := walk(path, level+1); stop || err != nil {
					return stop, err
				}
			}
		}
		return remaining == 0, nil
	}
	return walk(dir, 1)
}

func (w *Workspace) List(ctx context.Context, dir, query string) (string, error) {
	depth := 1
	if query != "" {
		depth = 4096
	}
	var out strings.Builder
	matches := 0
	truncated, err := w.WalkSamples(ctx, dir, depth, func(path string, isDir bool, level int) bool {
		if !strings.Contains(filepath.Base(path), query) {
			return true
		}
		if isDir {
			path += "/"
		}
		fmt.Fprintf(&out, "%q\n", path)
		matches++
		return matches < 500 && out.Len() < 256<<10
	})
	if err != nil {
		return "", err
	}
	if truncated {
		out.WriteString("[truncated]")
	}
	if out.Len() == 0 {
		return "(no entries)", nil
	}
	return out.String(), nil
}
