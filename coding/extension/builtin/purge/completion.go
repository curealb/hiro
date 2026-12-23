package purge

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/Pi-in-Go/PiG/coding/extension"
)

// The editor replaces all arguments after /purge, not just the last word.
// A trailing space leaves the cursor ready for the next argument.
func completeArguments(settings Settings, prefix string) ([]extension.AutocompleteItem, error) {
	prefix = strings.TrimLeftFunc(prefix, unicode.IsSpace)
	var items []extension.AutocompleteItem
	add := func(value, label, description string) {
		if strings.HasPrefix(value, prefix) {
			items = append(items, extension.AutocompleteItem{Value: value, Label: label, Description: description})
		}
	}
	switch {
	case strings.HasPrefix(prefix, "deepseek use "):
		if settings == nil {
			return nil, nil
		}
		names, err := promptNames(settings.AgentDir())
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			add("deepseek use "+name, name, "")
		}
	case strings.HasPrefix(prefix, "deepseek source "):
		if settings == nil {
			return nil, nil
		}
		path := strings.TrimPrefix(prefix, "deepseek source ")
		for _, candidate := range sourcePaths(settings.AgentDir(), path) {
			add("deepseek source "+candidate, candidate, "")
		}
	case strings.HasPrefix(prefix, "deepseek "):
		add("deepseek list", "list", "List named prompts")
		add("deepseek use ", "use", "Select a prompt by name")
		add("deepseek source ", "source", "Select a prompt by path")
		add("deepseek on", "on", "Enable the selected prompt")
		add("deepseek off", "off", "Restore the default prompt")
	default:
		add("deepseek ", "deepseek", "Manage DeepSeek prompts")
		add("help", "help", "Show commands")
		add("status", "status", "Show the switch and selected file")
	}
	// A fully typed command should submit on the first Enter.
	if len(items) == 1 && items[0].Value == prefix {
		return nil, nil
	}
	return items, nil
}

func sourcePaths(dir, prefix string) []string {
	if prefix == "~" {
		return []string{"~/"}
	}
	parent, base := filepath.Split(prefix)
	path, err := (config{Source: parent}).path(dir)
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil // A partially typed directory may not exist yet.
	}
	var paths []string
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, base) || strings.ContainsFunc(name, unicode.IsControl) {
			continue
		}
		if entry.IsDir() {
			name += "/"
		} else if !entry.Type().IsRegular() {
			continue
		}
		paths = append(paths, parent+name)
	}
	return paths
}
