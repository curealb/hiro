package purge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/internal/codingagent/frontmatter"
	"github.com/Pi-in-Go/PiG/internal/configroot"
)

const promptDir = "purge/deepseek"

const helpText = `DeepSeek system prompt (strict mode)
/purge help                    Show this help
/purge status                  Show the switch and selected file
/purge deepseek list           List prompts (* marks the selection)
/purge deepseek use <name>     Select a file by name without .md
/purge deepseek source <path>  Select a custom file
/purge deepseek on             Replace the system prompt on the next DeepSeek run
/purge deepseek off            Restore the default system prompt

Type a prefix and press Tab to complete a command, prompt name or path.
Startup adds missing templates to ` + promptDir + `/ under your agent directory.
Add your own .md files there. Existing files are preserved.
Selection and switch are saved separately. Strict mode sends the entire
body after YAML frontmatter plus the working directory.`

// Settings is the user settings layer shared by the CLI's sessions.
type Settings interface {
	AgentDir() string
	GlobalPurgeSettings() json.RawMessage
	UpdatePurgeSettings(json.RawMessage) error
}

type config struct {
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode"`
	Source  string `json:"source"`
}

func readConfig(settings Settings) (config, error) {
	var options struct {
		DeepSeek config `json:"deepseek"`
	}
	if raw := settings.GlobalPurgeSettings(); len(raw) != 0 {
		if err := json.Unmarshal(raw, &options); err != nil {
			return config{}, fmt.Errorf("invalid purge settings: %w", err)
		}
	}
	c := options.DeepSeek
	if c.Mode == "" {
		c.Mode = modeStrict
	}
	if c.Source == "" {
		// Keep the file outside prompts/, where it would become a slash command.
		c.Source = "purge/deepseek.md"
	}
	return c, nil
}

func (c config) path(dir string) (string, error) {
	path, err := configroot.ExpandHome(c.Source)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) {
		if dir == "" {
			return "", errors.New("purge: missing agent directory")
		}
		path = filepath.Join(dir, path)
	}
	return path, nil
}

func (c config) load(dir string) (string, error) {
	if c.Mode != modeStrict {
		return "", fmt.Errorf("purge: unsupported DeepSeek mode %q (expected strict)", c.Mode)
	}
	path, err := c.path(dir)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("purge: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("purge: expected a regular prompt file at %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("purge: %w", err)
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("purge: expected UTF-8 text in %s", path)
	}
	body := strings.TrimSpace(strings.TrimPrefix(string(data), "\uFEFF"))
	if strings.HasPrefix(body, "---\n") || strings.HasPrefix(body, "---\r\n") {
		if !strings.Contains(body, "\n---") {
			return "", fmt.Errorf("purge: unclosed frontmatter in %s", path)
		}
		body, err = frontmatter.Strip(body)
		if err != nil {
			return "", fmt.Errorf("purge: invalid frontmatter in %s: %w", path, err)
		}
	}
	if body == "" {
		return "", fmt.Errorf("purge: empty prompt body in %s", path)
	}
	return body, nil
}

// Use the filename stem so listing prompts never needs to read their contents.
func promptNames(dir string) ([]string, error) {
	if dir == "" {
		return nil, errors.New("purge: missing agent directory")
	}
	entries, err := os.ReadDir(filepath.Join(dir, promptDir))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("purge: %w", err)
	}
	var names []string
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".md")
		if ok && name != "" && entry.Type().IsRegular() {
			names = append(names, name)
		}
	}
	return names, nil
}

func (c config) list(dir string) (string, error) {
	names, err := promptNames(dir)
	if err != nil {
		return "", err
	}
	if len(names) == 0 {
		return "No DeepSeek prompts in " + filepath.Join(dir, promptDir), nil
	}
	current, err := c.path(dir)
	if err != nil {
		return "", err
	}
	for i, name := range names {
		if filepath.Join(dir, promptDir, name+".md") == current {
			names[i] = "* " + name
		}
	}
	return strings.Join(names, "\n"), nil
}

func (c config) status(dir string) (string, error) {
	path, err := c.path(dir)
	if err != nil {
		return "", err
	}
	state := "off"
	if c.Enabled {
		state = "on"
	}
	return fmt.Sprintf("DeepSeek %s (%s)\nPrompt file: %s", state, c.Mode, path), nil
}

func command(settings Settings, args string) (string, error) {
	args = strings.TrimSpace(args)
	if args == "help" {
		return helpText, nil
	}
	if settings == nil {
		return "", errors.New("purge: user settings unavailable")
	}
	c, err := readConfig(settings)
	if err != nil {
		return "", err
	}
	dir := settings.AgentDir()
	switch args {
	case "", "status":
		if c.Enabled {
			if _, err := c.load(dir); err != nil {
				return "", fmt.Errorf("DeepSeek is on but the override is unavailable: %w", err)
			}
		}
		return c.status(dir)
	case "deepseek on", "deepseek off":
		c.Enabled = args == "deepseek on"
	case "deepseek list":
		return c.list(dir)
	default:
		if name, ok := strings.CutPrefix(args, "deepseek use "); ok {
			name = strings.TrimSpace(name)
			names, err := promptNames(dir)
			if err != nil {
				return "", err
			}
			if !slices.Contains(names, name) {
				return "", fmt.Errorf("purge: unknown DeepSeek prompt %q, see /purge deepseek list", name)
			}
			c.Source = promptDir + "/" + name + ".md"
		} else if source, ok := strings.CutPrefix(args, "deepseek source "); ok {
			c.Source = strings.TrimSpace(source)
		} else {
			return "", errors.New("unknown /purge command or missing argument. See /purge help")
		}
	}
	if args != "deepseek off" {
		if _, err := c.load(dir); err != nil {
			return "", err
		}
	}
	patch, err := json.Marshal(map[string]config{"deepseek": c})
	if err != nil {
		return "", err
	}
	if err := settings.UpdatePurgeSettings(patch); err != nil {
		return "", fmt.Errorf("purge: saving settings: %w", err)
	}
	return c.status(dir)
}

// Factory registers the native command and applies the override only to a
// DeepSeek run. A model switch takes effect without any session-local state.
func Factory(settings Settings) extension.ExtensionFactory {
	return func(pi extension.API) error {
		if settings != nil {
			pi.OnSessionStart(func(context.Context, extension.SessionStartEvent) error {
				if err := installTemplates(settings.AgentDir()); err != nil {
					return fmt.Errorf("purge: cannot install DeepSeek templates: %w", err)
				}
				return nil
			})
		}
		pi.RegisterCommand("purge", extension.CommandOptions{
			Description: "Manage the DeepSeek system prompt. See /purge help for commands.",
			GetArgumentCompletions: func(prefix string) ([]extension.AutocompleteItem, error) {
				return completeArguments(settings, prefix)
			},
			Handler: func(ctx context.Context, args string) error {
				message, err := command(settings, args)
				if err != nil {
					return err
				}
				if ext := extension.FromContext(ctx); ext != nil {
					ui, err := ext.UI()
					if err != nil {
						return err
					}
					if ui != nil {
						ui.Notify(message, "info")
					}
				}
				return nil
			},
		})
		pi.OnBeforeAgentStart(func(_ context.Context, event extension.BeforeAgentStartEvent) (extension.BeforeAgentStartEventResult, error) {
			var result extension.BeforeAgentStartEventResult
			opts := event.SystemPromptOptions
			if settings == nil || opts.Model == nil || opts.Model.Provider != "deepseek" {
				return result, nil
			}
			c, err := readConfig(settings)
			if err != nil || !c.Enabled {
				return result, err
			}
			body, err := c.load(settings.AgentDir())
			if err != nil {
				return result, err
			}
			// Strict replaces the entire prompt. Avoid rendering the host prompt.
			result.SystemPrompt = new(strictPrompt(body, opts.Cwd))
			return result, nil
		})
		return nil
	}
}
