// Package inspect reads a single, pre-opened sample. It never resolves paths,
// discovers executables on PATH, downloads tools, or executes sample code.
package inspect

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"
)

type Args struct {
	Offset    int64  `json:"offset"`
	Length    int    `json:"length"`
	StartLine int    `json:"startLine"`
	Lines     int    `json:"lines"`
	Query     string `json:"query"`
	Native    bool   `json:"native"`
}

type Limits struct {
	DefaultLines, MaxLines, MaxBytes int
	MaxMemoryMiB, TempSpaceMiB       int
	Deduplicate                      bool
}

type Result struct {
	Text  string
	Image []byte
	MIME  string
}

// Run borrows a read-only descriptor from its caller, which owns the deadline.
// All offsets are absolute and no operation advances the shared file position.
func Run(ctx context.Context, name string, file *os.File, args Args, limits Limits) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if limits.MaxBytes < 1 || limits.MaxBytes > 256<<10 {
		return Result{}, errors.New("invalid read byte limit")
	}
	if args.Native && name != "binary_info" {
		return Result{}, errors.New("native is only valid for binary_info")
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 0 {
		return Result{}, errors.New("expected a readable regular file")
	}
	src := io.NewSectionReader(file, 0, info.Size())
	var text string
	switch name {
	case "file_info":
		text, err = fileInfo(ctx, src)
	case "binary_info":
		text, err = binaryInfo(ctx, file, src, args.Native, limits)
	case "read", "log_view", "grep":
		text, err = lines(ctx, src, name, args, limits)
	case "hex_view", "strings_view":
		text, err = byteRange(src, name, args, limits)
	case "view_image":
		return preview(ctx, src, limits)
	default:
		return Result{}, fmt.Errorf("unknown inspection tool %q", name)
	}
	if err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	return Result{Text: clip(text, limits.MaxBytes)}, nil
}

func clip(s string, limit int) string {
	s = strings.ToValidUTF8(s, "�")
	if len(s) <= limit {
		return s
	}
	const notice = "\n[truncated]"
	end := max(0, limit-len(notice))
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + notice[:min(limit, len(notice))]
}

func fileInfo(ctx context.Context, src *io.SectionReader) (string, error) {
	header := make([]byte, 512)
	n, err := src.ReadAt(header, 0)
	if err != nil && err != io.EOF {
		return "", err
	}
	mime := http.DetectContentType(header[:n])
	hash := sha256.New()
	buf := make([]byte, 64<<10)
	for remaining := src.Size(); remaining > 0; {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := io.ReadFull(src, buf[:min(int64(len(buf)), remaining)])
		if err != nil {
			return "", err
		}
		hash.Write(buf[:n])
		remaining -= int64(n)
	}
	return fmt.Sprintf("size=%d bytes\ntype=%s\nsha256=%x", src.Size(), mime, hash.Sum(nil)), nil
}

func lines(ctx context.Context, src io.Reader, name string, args Args, limits Limits) (string, error) {
	if args.StartLine == 0 {
		args.StartLine = 1
	}
	if args.Lines == 0 {
		args.Lines = limits.DefaultLines
	}
	if args.StartLine < 1 || args.Lines < 1 || args.Lines > limits.MaxLines {
		return "", fmt.Errorf("expected startLine >= 1 and lines between 1 and %d", limits.MaxLines)
	}
	if name == "grep" && args.Query == "" {
		return "", errors.New("grep requires a non-empty literal query")
	}
	scan := bufio.NewScanner(src)
	scan.Buffer(make([]byte, 32<<10), 1<<20)
	var out strings.Builder
	var previous string
	var matches, repeats int
	flush := func() {
		if repeats > 0 {
			fmt.Fprintf(&out, "[repeated %d more times]\n", repeats)
			repeats = 0
		}
	}
	for number := 1; scan.Scan(); number++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if number < args.StartLine {
			continue
		}
		line := scan.Bytes()
		if bytes.IndexByte(line, 0) >= 0 || !utf8.Valid(line) {
			return "", errors.New("expected UTF-8 text, use hex_view or strings_view for binary data")
		}
		if args.Query != "" && !bytes.Contains(line, []byte(args.Query)) {
			flush()
			previous = ""
			continue
		}
		matches++
		if name == "log_view" && limits.Deduplicate && matches > 1 && previous == string(line) {
			repeats++
		} else {
			flush()
			fmt.Fprintf(&out, "%d: %s\n", number, line)
			if name == "log_view" && limits.Deduplicate {
				previous = string(line)
			}
		}
		if matches >= args.Lines || out.Len() >= limits.MaxBytes {
			break
		}
	}
	flush()
	if err := scan.Err(); err != nil {
		return "", fmt.Errorf("reading text (1 MiB maximum line): %w", err)
	}
	if matches == 0 {
		return "No matching lines.", nil
	}
	return out.String(), nil
}

func byteRange(src *io.SectionReader, name string, args Args, limits Limits) (string, error) {
	if args.Offset < 0 || args.Offset > src.Size() || args.Length < 0 || args.Length > limits.MaxBytes {
		return "", fmt.Errorf("expected an offset within the file and length up to %d bytes", limits.MaxBytes)
	}
	if args.Length == 0 {
		args.Length = min(limits.MaxBytes, 64<<10)
		if name == "hex_view" {
			args.Length = min(args.Length, 256)
		}
	}
	data := make([]byte, min(int64(args.Length), src.Size()-args.Offset))
	if _, err := src.ReadAt(data, args.Offset); err != nil && len(data) > 0 {
		return "", err
	}
	var out strings.Builder
	if name == "hex_view" {
		for start := 0; start < len(data) && out.Len() < limits.MaxBytes; start += 16 {
			row := data[start:min(start+16, len(data))]
			fmt.Fprintf(&out, "%08x  %-47s  ", args.Offset+int64(start), fmt.Sprintf("% x", row))
			for _, c := range row {
				if c < ' ' || c > '~' {
					c = '.'
				}
				out.WriteByte(c)
			}
			out.WriteByte('\n')
		}
	} else {
		start := 0
		for i := 0; i <= len(data) && out.Len() < limits.MaxBytes; i++ {
			if i < len(data) && data[i] >= ' ' && data[i] <= '~' {
				continue
			}
			if i-start >= 4 {
				fmt.Fprintf(&out, "%08x  %s\n", args.Offset+int64(start), data[start:i])
			}
			start = i + 1
		}
	}
	if out.Len() == 0 {
		return "No matching bytes in range.", nil
	}
	return out.String(), nil
}
