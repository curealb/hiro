package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Pi-in-Go/PiG/internal/analysis"
	"github.com/Pi-in-Go/PiG/internal/analysis/inspect"
)

func (s *Session) sampleTool(ctx context.Context, name string, a arguments) (inspect.Result, error) {
	var out strings.Builder
	var empty inspect.Result
	limit := s.Config.Read.MaxBytes
	switch name {
	case "compare_files":
		text, err := s.compare(a)
		return inspect.Result{Text: clipText(text, limit)}, err
	case "read_many":
		if len(a.Paths) < 1 || len(a.Paths) > 12 {
			return empty, errors.New("expected 1 to 12 paths")
		}
		for _, path := range a.Paths {
			if err := ctx.Err(); err != nil {
				return empty, err
			}
			f, err := analysis.OpenRegular(s.workspace.Samples, path)
			if err != nil {
				return empty, err
			}
			result, err := inspect.Run(ctx, "read", f, a.Args, s.limits())
			f.Close()
			if err != nil {
				return empty, fmt.Errorf("%q: %w", path, err)
			}
			fmt.Fprintf(&out, "--- %q ---\n%s\n", path, result.Text)
			if out.Len() >= limit {
				break
			}
		}
	case "directory_tree", "search_files":
		if a.Depth == 0 {
			a.Depth = 3
		}
		if a.Depth < 1 || a.Depth > 8 {
			return empty, errors.New("depth must be between 1 and 8")
		}
		if name == "search_files" && a.Query == "" {
			return empty, errors.New("missing literal query")
		}
		if a.Lines == 0 {
			a.Lines = min(30, s.Config.Read.MaxLines)
		}
		if a.Lines < 1 || a.Lines > s.Config.Read.MaxLines {
			return empty, errors.New("invalid match limit")
		}
		// Bound work independently of output size, including scans with no matches.
		entries, skipped, bytesLeft := 0, 0, int64(16<<20)
		truncated, err := s.workspace.WalkSamples(ctx, a.Path, a.Depth, func(path string, dir bool, level int) bool {
			if name == "directory_tree" {
				entries++
				label := filepath.Base(path)
				if dir {
					label += "/"
				}
				fmt.Fprintf(&out, "%s%q\n", strings.Repeat("  ", level-1), label)
				return entries < 500 && out.Len() < limit
			}
			if dir {
				return true
			}
			if entries >= 256 || bytesLeft <= 0 {
				return false
			}
			entries++
			f, err := analysis.OpenRegular(s.workspace.Samples, path)
			if err != nil {
				skipped++
				return true
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil || info.Size() > min(bytesLeft, 2<<20) {
				skipped++
				return true
			}
			bytesLeft -= info.Size()
			result, err := inspect.Run(ctx, "grep", f, a.Args, s.limits())
			if err != nil {
				skipped++
				return true
			}
			if result.Text == "No matching lines." {
				return true
			}
			fmt.Fprintf(&out, "%q\n%s\n", path, result.Text)
			a.Lines -= strings.Count(result.Text, "\n")
			return a.Lines > 0 && out.Len() < limit
		})
		if err != nil {
			return empty, err
		}
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		if out.Len() == 0 {
			out.WriteString("(no entries matched)\n")
		}
		if skipped > 0 {
			fmt.Fprintf(&out, "[skipped %d large, binary or unreadable files]\n", skipped)
		}
		if truncated {
			out.WriteString("[scan limit]")
		}
	}
	return inspect.Result{Text: clipText(out.String(), limit)}, nil
}

// Compare a selected range, reporting offsets rather than returning the raw
// bytes of both inputs. A matching prefix is not a full-file equality claim.
func (s *Session) compare(a arguments) (string, error) {
	if a.Offset < 0 || a.Length < 0 || a.Length > s.Config.Read.MaxBytes {
		return "", errors.New("invalid comparison range")
	}
	if a.Length == 0 {
		a.Length = min(64<<10, s.Config.Read.MaxBytes)
	}
	load := func(path string) ([]byte, int64, error) {
		f, err := analysis.OpenRegular(s.workspace.Samples, path)
		if err != nil {
			return nil, 0, err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return nil, 0, err
		}
		if a.Offset > info.Size() {
			return nil, info.Size(), nil
		}
		body, err := readRange(f, a.Offset, min(int64(a.Length), info.Size()-a.Offset))
		return body, info.Size(), err
	}
	x, n, err := load(a.Path)
	if err != nil {
		return "", err
	}
	y, m, err := load(a.OtherPath)
	if err != nil {
		return "", err
	}
	if a.Offset > max(n, m) {
		return "", errors.New("offset beyond both files")
	}
	var offsets strings.Builder
	count := 0
	for i := 0; i < max(len(x), len(y)); i++ {
		if i >= len(x) || i >= len(y) || x[i] != y[i] {
			if count < 16 {
				fmt.Fprintf(&offsets, " %#x", a.Offset+int64(i))
			}
			count++
		}
	}
	return fmt.Sprintf("sizes=%d,%d offset=%#x compared=%d differing=%d first offsets:%s", n, m, a.Offset, max(len(x), len(y)), count, offsets.String()), nil
}

func readRange(f *os.File, offset, size int64) ([]byte, error) {
	data := make([]byte, size)
	_, err := io.ReadFull(io.NewSectionReader(f, offset, size), data)
	return data, err
}
