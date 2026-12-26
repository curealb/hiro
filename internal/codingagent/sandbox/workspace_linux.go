package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"syscall"

	"golang.org/x/sys/unix"
)

// A bind mount does not copy inodes. Refuse files with names outside the
// writable tree and special files, even when the other name is not visible
// in the sandbox. Protected top-level directories are mounted read-only.
func checkWorkspaceTree(ctx context.Context, root *os.Root) error {
	type sharedFile struct {
		name      string
		remaining uint64
	}
	links := make(map[uint64]sharedFile)
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if slices.Contains(protectedNames, path) && d.IsDir() {
			return fs.SkipDir
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		// Check mount identity, not just st_dev. A bind mount of another
		// directory on this filesystem has the same device number.
		f, err := openWorkspaceAt(dir, path, unix.O_PATH)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		info, err := f.Stat()
		f.Close()
		if err != nil {
			return err
		}
		stat := info.Sys().(*syscall.Stat_t)
		if !(info.IsDir() || info.Mode().IsRegular()) {
			return fmt.Errorf("工作区包含特殊文件 %q", path)
		}
		if info.Mode().IsRegular() && stat.Nlink > 1 {
			file, ok := links[stat.Ino]
			if !ok {
				file = sharedFile{path, uint64(stat.Nlink)}
			}
			file.remaining--
			links[stat.Ino] = file
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, file := range links {
		if file.remaining != 0 {
			return fmt.Errorf("工作区文件 %q 有外部硬链接", file.name)
		}
	}
	return nil
}
