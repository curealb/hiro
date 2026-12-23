package memory

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	// EntrypointName is the per-project memory index filename loaded into the system prompt.
	// Mirrors Claude Code's ENTRYPOINT_NAME in src/memdir/memdir.ts.
	EntrypointName = "MEMORY.md"
	// MaxEntrypointLines caps MEMORY.md line count to keep the index concise.
	MaxEntrypointLines = 200
	// MaxEntrypointBytes caps MEMORY.md byte size (~125 bytes/line at 200 lines) to catch long-line indexes.
	MaxEntrypointBytes = 25_000
	// MaxMemoryFiles caps the number of topic files returned by ScanTopicFiles.
	MaxMemoryFiles = 200

	frontmatterMaxLines = 30
)

// MemoryType classifies durable memory topic files (mirrors Claude Code's MemoryType).
type MemoryType string

const (
	MemoryTypeUser      MemoryType = "user"
	MemoryTypeFeedback  MemoryType = "feedback"
	MemoryTypeProject   MemoryType = "project"
	MemoryTypeReference MemoryType = "reference"
)

// ParseMemoryType normalizes a frontmatter type value, returning "" if unknown.
func ParseMemoryType(raw string) MemoryType {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(MemoryTypeUser):
		return MemoryTypeUser
	case string(MemoryTypeFeedback):
		return MemoryTypeFeedback
	case string(MemoryTypeProject):
		return MemoryTypeProject
	case string(MemoryTypeReference):
		return MemoryTypeReference
	default:
		return ""
	}
}

// EntrypointTruncation holds the possibly-truncated MEMORY.md index and cap metadata.
type EntrypointTruncation struct {
	Content          string
	LineCount        int
	ByteCount        int
	WasLineTruncated bool
	WasByteTruncated bool
}

// TruncateEntrypointContent enforces both line (200) and byte (25 KB) caps on MEMORY.md.
// Line-truncates first (natural boundary), then byte-truncates at the last newline before
// MaxEntrypointBytes, appending a warning that names which cap fired.
// Mirrors Claude Code's truncateEntrypointContent in src/memdir/memdir.ts.
func TruncateEntrypointContent(raw string) EntrypointTruncation {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return EntrypointTruncation{}
	}
	lines := strings.Split(trimmed, "\n")
	lineCount := len(lines)
	byteCount := len(trimmed)

	wasLineTruncated := lineCount > MaxEntrypointLines
	wasByteTruncated := byteCount > MaxEntrypointBytes

	if !wasLineTruncated && !wasByteTruncated {
		return EntrypointTruncation{
			Content:   trimmed,
			LineCount: lineCount,
			ByteCount: byteCount,
		}
	}

	truncated := trimmed
	if wasLineTruncated {
		truncated = strings.Join(lines[:MaxEntrypointLines], "\n")
	}
	if len(truncated) > MaxEntrypointBytes {
		cutAt := strings.LastIndexByte(truncated[:MaxEntrypointBytes], '\n')
		if cutAt > 0 {
			truncated = truncated[:cutAt]
		} else {
			truncated = truncated[:MaxEntrypointBytes]
		}
	}

	var reason string
	switch {
	case wasByteTruncated && !wasLineTruncated:
		reason = fmt.Sprintf("%d bytes (limit: %d bytes) — index entries are too long", byteCount, MaxEntrypointBytes)
	case wasLineTruncated && !wasByteTruncated:
		reason = fmt.Sprintf("%d lines (limit: %d)", lineCount, MaxEntrypointLines)
	default:
		reason = fmt.Sprintf("%d lines and %d bytes", lineCount, byteCount)
	}

	warning := fmt.Sprintf(
		"\n\n> WARNING: %s is %s. Only part of it was loaded. Keep index entries to one line under ~200 chars; move detail into topic files.",
		EntrypointName, reason,
	)
	return EntrypointTruncation{
		Content:          truncated + warning,
		LineCount:        lineCount,
		ByteCount:        byteCount,
		WasLineTruncated: wasLineTruncated,
		WasByteTruncated: wasByteTruncated,
	}
}

// MemoryHeader holds frontmatter metadata for one topic file in a memory directory.
type MemoryHeader struct {
	Filename    string
	FilePath    string
	ModTime     time.Time
	Name        string
	Description string
	Type        MemoryType
}

// ProjectMemoryDir returns the deterministic per-project memory directory:
// <configRoot>/projects/<slug>-<shortHash>/memory.
func ProjectMemoryDir(configRoot, projectCWD string) string {
	cleaned := filepath.Clean(projectCWD)
	base := filepath.Base(cleaned)
	var slug strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			slug.WriteRune(r)
		default:
			slug.WriteByte('_')
		}
	}
	prefix := strings.Trim(slug.String(), "_")
	if prefix == "" {
		prefix = "project"
	}
	sum := sha256.Sum256([]byte(cleaned))
	shortHash := hex.EncodeToString(sum[:6])
	return filepath.Join(configRoot, "projects", prefix+"-"+shortHash, "memory")
}

// Store manages reading, writing, and scanning files under one project memory directory.
type Store struct {
	Dir string
}

// NewStore returns a Store rooted at dir.
func NewStore(dir string) *Store {
	return &Store{Dir: dir}
}

// EnsureDir creates the memory directory if it does not exist.
func (s *Store) EnsureDir() error {
	if strings.TrimSpace(s.Dir) == "" {
		return errors.New("memory: empty store directory")
	}
	return os.MkdirAll(s.Dir, 0o755)
}

// EntrypointPath returns the path to MEMORY.md inside the store.
func (s *Store) EntrypointPath() string {
	return filepath.Join(s.Dir, EntrypointName)
}

// ReadEntrypoint reads MEMORY.md and applies line/byte truncation.
// Returns (zero, false, nil) when MEMORY.md does not exist.
func (s *Store) ReadEntrypoint() (EntrypointTruncation, bool, error) {
	raw, err := os.ReadFile(s.EntrypointPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return EntrypointTruncation{}, false, nil
		}
		return EntrypointTruncation{}, false, err
	}
	return TruncateEntrypointContent(string(raw)), true, nil
}

// WriteEntrypoint atomically writes MEMORY.md.
func (s *Store) WriteEntrypoint(content string) error {
	if err := s.EnsureDir(); err != nil {
		return err
	}
	return writeFileAtomic(s.EntrypointPath(), []byte(content))
}

// WriteTopic atomically writes a topic markdown file inside the store directory.
// Rejects absolute paths, path traversal outside s.Dir, or non-.md filenames.
func (s *Store) WriteTopic(relativeFilename, content string) (string, error) {
	if err := s.EnsureDir(); err != nil {
		return "", err
	}
	cleaned := filepath.Clean(relativeFilename)
	if filepath.IsAbs(cleaned) || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("memory: invalid topic path %q", relativeFilename)
	}
	if !strings.HasSuffix(strings.ToLower(cleaned), ".md") {
		return "", fmt.Errorf("memory: topic file %q must end with .md", relativeFilename)
	}
	fullPath := filepath.Join(s.Dir, cleaned)
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return "", err
	}
	if err := writeFileAtomic(fullPath, []byte(content)); err != nil {
		return "", err
	}
	return fullPath, nil
}

// ScanTopicFiles walks the memory directory for topic .md files (excluding MEMORY.md),
// parses their YAML frontmatter header, and returns them sorted newest-first (capped at MaxMemoryFiles).
// Returns an empty slice without error if the directory does not exist.
func (s *Store) ScanTopicFiles() ([]MemoryHeader, error) {
	if _, err := os.Stat(s.Dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	var headers []MemoryHeader
	err := filepath.WalkDir(s.Dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") || d.Name() == EntrypointName {
			return nil
		}
		rel, err := filepath.Rel(s.Dir, path)
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		fm := readFrontmatter(path, frontmatterMaxLines)
		headers = append(headers, MemoryHeader{
			Filename:    filepath.ToSlash(rel),
			FilePath:    path,
			ModTime:     info.ModTime(),
			Name:        fm["name"],
			Description: fm["description"],
			Type:        ParseMemoryType(fm["type"]),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	slices.SortFunc(headers, func(a, b MemoryHeader) int {
		if !a.ModTime.Equal(b.ModTime) {
			if a.ModTime.After(b.ModTime) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Filename, b.Filename)
	})
	if len(headers) > MaxMemoryFiles {
		headers = headers[:MaxMemoryFiles]
	}
	return headers, nil
}

// FormatMemoryManifest renders topic headers as a compact one-line-per-file manifest.
func FormatMemoryManifest(headers []MemoryHeader) string {
	if len(headers) == 0 {
		return ""
	}
	var b strings.Builder
	for i, h := range headers {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("- ")
		b.WriteString(h.Filename)
		if h.Type != "" {
			fmt.Fprintf(&b, " [%s]", h.Type)
		}
		if h.Description != "" {
			b.WriteString(": ")
			b.WriteString(h.Description)
		}
	}
	return b.String()
}

func readFrontmatter(path string, maxLines int) map[string]string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	if !scanner.Scan() || strings.TrimSpace(scanner.Text()) != "---" {
		return nil
	}
	fields := map[string]string{}
	for lineNum := 1; lineNum < maxLines && scanner.Scan(); lineNum++ {
		line := strings.TrimSpace(scanner.Text())
		if line == "---" {
			return fields
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.TrimSpace(val)
		val = strings.Trim(val, `"'`)
		if key != "" && val != "" {
			fields[key] = val
		}
	}
	return fields
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".mem-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, path)
}
