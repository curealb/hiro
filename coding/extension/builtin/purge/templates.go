package purge

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/Pi-in-Go/PiG/examples/purge"
)

// Install only missing templates. A concurrent session or an existing user
// file always wins, even if the user intentionally left the file empty.
func installTemplates(dir string) error {
	if dir == "" {
		return nil // In-memory settings have no user directory.
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll(promptDir, 0700); err != nil {
		return err
	}
	entries, err := prompts.Templates.ReadDir(".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		data, err := prompts.Templates.ReadFile(entry.Name())
		if err != nil {
			return err
		}
		path := filepath.Join(promptDir, entry.Name())
		f, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		if err = errors.Join(err, f.Close()); err != nil {
			_ = root.Remove(path)
			return err
		}
	}
	return nil
}
