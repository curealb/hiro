package analysis

import (
	"bufio"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Pi-in-Go/PiG/internal/codingagent/frontmatter"
)

//go:embed skills/*/SKILL.md
var builtinSkills embed.FS

const (
	maxSkillHeader = 8 << 10
	maxSkillBytes  = 64 << 10
	maxSkillDirs   = 1024
)

// SkillCatalog resolves only selected sources. ProjectDir is the workspace,
// independent of the sample directory selected for an analysis session.
type SkillCatalog struct {
	AgentDir   string
	ProjectDir string
}

// SkillInfo is the entire discovery surface. Never carry bodies, local paths
// or extra frontmatter (including tool permissions) into the model prompt.
type SkillInfo struct {
	ID          string `json:"id"`
	Description string `json:"description"`
}

// List reads metadata in source order. A missing optional directory is empty.
func (c SkillCatalog) List(sources []string) ([]SkillInfo, error) {
	out := []SkillInfo{}
	for _, source := range sources {
		items, err := c.listSource(source)
		if err != nil {
			return nil, fmt.Errorf("list %s skills: %w", source, err)
		}
		out = append(out, items...)
	}
	return out, nil
}

func (c SkillCatalog) listSource(source string) ([]SkillInfo, error) {
	root, err := c.skillRoot(source)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []fs.DirEntry
	if root == nil {
		entries, err = builtinSkills.ReadDir("skills")
	} else {
		defer root.Close()
		dir, openErr := root.Open(".")
		if openErr != nil {
			return nil, openErr
		}
		defer dir.Close()
		entries, err = dir.ReadDir(maxSkillDirs + 1)
		if err == io.EOF {
			err = nil
		}
		if len(entries) > maxSkillDirs {
			return nil, fmt.Errorf("more than %d entries in skills directory", maxSkillDirs)
		}
		slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	}
	if err != nil {
		return nil, err
	}
	var items []SkillInfo
	for _, entry := range entries {
		if !entry.IsDir() || !validSkillDir(entry.Name()) {
			continue
		}
		description, _, err := readSkill(root, entry.Name(), false)
		if err != nil {
			continue // A missing or malformed local skill does not hide other entries.
		}
		items = append(items, SkillInfo{ID: source + ":" + entry.Name(), Description: description})
	}
	return items, nil
}

// Load resolves the exact source-qualified ID again at invocation time.
// The body is Markdown only. No commands, templates or sibling files run.
func (c SkillCatalog) Load(cfg SkillConfig, id string) (string, error) {
	source, name, ok := strings.Cut(id, ":")
	if !ok || !validSkillDir(name) || cfg.ImplicitInvocation ||
		!slices.Contains(cfg.Sources, source) || !slices.Contains(cfg.Enabled, id) {
		return "", fmt.Errorf("skill %q is not enabled for explicit invocation", id)
	}
	root, err := c.skillRoot(source)
	if err != nil {
		return "", err
	}
	if root != nil {
		defer root.Close()
	}
	_, body, err := readSkill(root, name, true)
	return body, err
}

func validSkillDir(name string) bool {
	return fs.ValidPath(name) && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, ":/\\\x00\r\n\t ")
}

// A nil root denotes the embedded filesystem. Anchor each local directory
// below a trusted base, so a workspace cannot redirect .agents to the home.
func (c SkillCatalog) skillRoot(source string) (*os.Root, error) {
	var base string
	dir := "skills"
	switch source {
	case "builtin":
		return nil, nil
	case "hiro":
		base = c.AgentDir
	case "project":
		base, dir = c.ProjectDir, ".agents/skills"
	case "agents", "codex":
		if source == "codex" {
			base = os.Getenv("CODEX_HOME")
		}
		if base == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, err
			}
			base, dir = home, "."+source+"/skills"
		}
	default:
		return nil, fmt.Errorf("unknown skill source %q", source)
	}
	if base == "" {
		return nil, fs.ErrNotExist
	}
	if !filepath.IsAbs(base) {
		return nil, errors.New("skill source requires an absolute directory")
	}
	parent, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	return openDirectory(parent, dir)
}

func readSkill(root *os.Root, dir string, withBody bool) (description, body string, err error) {
	var f fs.File
	if root == nil {
		f, err = builtinSkills.Open("skills/" + dir + "/SKILL.md")
	} else {
		f, err = OpenRegular(root, dir+"/SKILL.md")
	}
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", "", err
	}
	if info.Size() > maxSkillBytes {
		return "", "", fmt.Errorf("SKILL.md exceeds %d bytes", maxSkillBytes)
	}
	limit := &io.LimitedReader{R: f, N: maxSkillHeader}
	reader := bufio.NewReaderSize(limit, 256)
	var header strings.Builder
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return "", "", errors.New("missing or excessive skill frontmatter")
		}
		if header.Len() == 0 {
			line = strings.TrimPrefix(line, "\ufeff")
		}
		boundary := strings.TrimRight(line, "\r\n") == "---"
		if header.Len() == 0 && !boundary {
			return "", "", errors.New("missing skill frontmatter")
		}
		header.WriteString(line)
		if header.Len() > len(line) && boundary {
			break
		}
	}
	doc := frontmatter.Parse(header.String())
	description, _ = doc.Frontmatter["description"].(string)
	description = strings.TrimSpace(description)
	if doc.Err != nil || description == "" || !utf8.ValidString(description) || utf8.RuneCountInString(description) > 1024 {
		return "", "", errors.New("invalid skill description")
	}
	if !withBody {
		return description, "", nil
	}
	limit.N += maxSkillBytes + 1 - maxSkillHeader
	data, err := io.ReadAll(reader)
	if err != nil {
		return "", "", err
	}
	body = strings.TrimSpace(string(data))
	if limit.N == 0 || body == "" || !utf8.ValidString(body) || strings.ContainsRune(body, 0) {
		return "", "", errors.New("invalid skill body")
	}
	return description, body, nil
}
