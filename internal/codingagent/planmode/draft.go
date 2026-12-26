package planmode

import (
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Keep all file operations relative to a checked, pinned plans directory.
// The caller supplies the trusted agent directory, never a model-selected path.
func openPlanDirectory(plan string, create bool) (*os.Root, error) {
	if !filepath.IsAbs(plan) {
		return nil, errors.New("planmode: managed plan path must be absolute")
	}
	dir := filepath.Dir(plan)
	parent := filepath.Dir(dir)
	if create {
		if err := os.MkdirAll(parent, 0700); err != nil {
			return nil, err
		}
	}
	base, err := os.Lstat(parent)
	if err != nil || !base.IsDir() {
		return nil, errors.New("planmode: unsafe agent directory")
	}
	if create {
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	before, err := os.Lstat(dir)
	if err != nil || !before.IsDir() || !privatePlanPath(before) {
		return nil, errors.New("planmode: expected a private plans directory without symbolic links")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if after, err := root.Stat("."); err != nil || !os.SameFile(before, after) {
		root.Close()
		return nil, errors.New("planmode: plans directory changed")
	}
	return root, nil
}

func writePlan(path, text string) (os.FileInfo, error) {
	root, err := openPlanDirectory(path, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	name := filepath.Base(path)
	if info, err := root.Lstat(name); err == nil {
		if !info.Mode().IsRegular() || !privatePlanPath(info) {
			return nil, errors.New("planmode: unsafe plan file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	tmp := ".draft-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	defer root.Remove(tmp)
	_, writeErr := f.WriteString(text)
	info, statErr := f.Stat()
	if err := errors.Join(writeErr, statErr, f.Close()); err != nil {
		return nil, err
	}
	if err := root.Rename(tmp, name); err != nil {
		return nil, err
	}
	return info, nil
}

func (d *managedDraft) read(path string) (string, error) {
	if d == nil {
		return "", errors.New("planmode: submit a fresh Markdown plan for this session")
	}
	root, err := openPlanDirectory(path, false)
	if err != nil {
		return "", err
	}
	defer root.Close()
	name := filepath.Base(path)
	changed := errors.New("planmode: saved plan changed, resubmit the full plan for review")
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || !privatePlanPath(info) || !os.SameFile(info, d.file) || info.Size() != int64(len(d.text)) {
		return "", changed
	}
	f, err := root.OpenFile(name, os.O_RDONLY|planReadFlags, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if actual, err := f.Stat(); err != nil || !os.SameFile(info, actual) {
		return "", changed
	}
	data, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
	if err != nil || string(data) != d.text {
		return "", changed
	}
	return d.text, nil
}
