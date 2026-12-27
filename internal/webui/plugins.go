package webui

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/internal/analysis"
)

type resource struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source,omitempty"`
	Active      bool   `json:"active,omitempty"`
	Completes   bool   `json:"completes,omitempty"`
	MCP         bool   `json:"mcp,omitempty"`
}

type catalog struct {
	Extensions  []resource `json:"extensions"`
	Commands    []resource `json:"commands"`
	Tools       []resource `json:"tools"`
	completions map[string]extension.ArgumentCompletionsFunc
}

// Label command output across tabs without echoing free-form arguments.
// A template list can be a single filename, indistinguishable from plain text.
func (a *app) labelCommand(s *coding.Session, text string) {
	runner := s.ExtensionRunner()
	if runner == nil {
		return
	}
	label, args, _ := strings.Cut(text, " ")
	cmd, ok := runner.Command(strings.TrimPrefix(label, "/"))
	if !ok {
		return
	}
	args = strings.TrimSpace(args)
	if cmd.SourceInfo.Path == "builtin:purge" && (args == "help" || args == "deepseek list") {
		label += " " + args
	}
	a.mu.Lock()
	a.Command = label
	a.mu.Unlock()
}

// Do not expose extension settings, tool schemas or the text of prompt files.
func describePlugins(s *coding.Session) catalog {
	out := catalog{
		Extensions: []resource{}, Commands: []resource{}, Tools: []resource{},
		completions: make(map[string]extension.ArgumentCompletionsFunc),
	}
	if runner := s.ExtensionRunner(); runner != nil {
		names := runner.ExtensionNames()
		for i, ext := range runner.ExtensionSources() {
			if ext.Hidden {
				continue
			}
			out.Extensions = append(out.Extensions, resource{
				Name: filepath.Base(names[i]), Description: ext.ResolvedPath, Source: ext.SourceInfo.Scope,
			})
		}
		for _, cmd := range runner.Commands() {
			name := strings.TrimPrefix(cmd.InvocationName, "/")
			if cmd.GetArgumentCompletions != nil {
				out.completions[name] = cmd.GetArgumentCompletions
			}
			out.Commands = append(out.Commands, resource{
				Name: name, Description: cmd.Description, Source: "extension", Completes: cmd.GetArgumentCompletions != nil,
				MCP: cmd.SourceInfo.Path == "builtin:mcp",
			})
		}
	}
	// The runner commands above are followed by the session's templates and skills.
	for _, cmd := range s.SlashCommandsFor(nil) {
		out.Commands = append(out.Commands, resource{Name: cmd.Name, Description: cmd.Description, Source: cmd.Source})
	}
	active := s.ActiveToolNames()
	var scope extension.ToolScope
	managed := append(analysis.CodingToolNames(), "tool_search")
	for _, tool := range s.GetAllTools() {
		if tool.Exposure == extension.ToolExposureHidden || managedCodingTool(tool) && slices.Contains(managed, tool.Name) {
			continue
		}
		class, _ := scope.KindOf(tool)
		out.Tools = append(out.Tools, resource{
			Name: tool.Name, Description: tool.Description, Active: slices.Contains(active, tool.Name), Source: tool.SourceInfo.Source,
			MCP: class == extension.ToolClassMCP,
		})
	}
	slices.SortFunc(out.Tools, func(a, b resource) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (a *app) completeCommand(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name     string `json:"name"`
		Prefix   string `json:"prefix"`
		Revision uint64 `json:"revision"`
	}
	if !decode(w, r, &in) {
		return
	}
	a.mu.Lock()
	complete := a.plugins.completions[in.Name]
	current := a.Busy == "" && in.Revision == a.PluginRevision
	a.mu.Unlock()
	if !current || complete == nil {
		writeJSON(w, []extension.AutocompleteItem{})
		return
	}
	// The callback receives the entire argument prefix, including trailing spaces.
	items, err := complete(in.Prefix)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if items == nil {
		items = []extension.AutocompleteItem{}
	}
	writeJSON(w, items[:min(len(items), 80)])
}

func managedCodingTool(tool extension.ToolInfo) bool {
	return tool.SourceInfo.Source == "builtin" && (tool.Name != "tool_search" || tool.SourceInfo.Path == "builtin:tool_search")
}

func toggleTool(s *coding.Session, name string, enabled bool) error {
	// Related tools must be changed together via the validated configuration.
	if name == "tool_search" || slices.Contains(analysis.CodingToolNames(), name) {
		for _, tool := range s.GetAllTools() {
			if tool.Name == name && managedCodingTool(tool) {
				return errors.New("请在编程工具面板调整此工具")
			}
		}
	}
	tool, ok := s.GetToolDefinition(name)
	if !ok || tool.Exposure == extension.ToolExposureHidden {
		return errors.New("找不到工具")
	}
	names := s.ActiveToolNames()
	if slices.Contains(names, name) == enabled {
		return nil
	}
	if enabled {
		names = append(names, name)
	} else {
		names = slices.DeleteFunc(names, func(n string) bool { return n == name })
	}
	s.SetActiveToolsByName(names)
	if slices.Contains(s.ActiveToolNames(), name) != enabled {
		return errors.New("此工具的状态由当前运行配置管理")
	}
	return nil
}

func (a *app) reload(ctx context.Context, s *coding.Session) error {
	return s.Reload(ctx, coding.WithBeforeSessionStart(func(context.Context) error {
		if host := s.ExtensionHost(); host != nil && host.UIBridge() != nil {
			host.UIBridge().SetUIPromptScope(s.ExtensionRunner())
		}
		return nil
	}))
}

func (a *app) changePlugin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action  string `json:"action"`
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
	}
	if !decode(w, r, &in) {
		return
	}
	accepted(w, a.start(r.Header.Get("X-Hiro-Session"), "plugins", func(ctx context.Context, s *coding.Session) error {
		switch in.Action {
		case "tool":
			return toggleTool(s, in.Name, in.Enabled)
		case "reload":
			return a.reloadPlugins(ctx, s)
		}
		return errors.New("unknown plugin action")
	}))
}

func (a *app) reloadPlugins(ctx context.Context, s *coding.Session) error {
	if err := a.reload(ctx, s); err != nil {
		return err
	}
	a.mu.Lock()
	a.Notice, a.NoticeKind = "已重新加载插件", "success"
	a.mu.Unlock()
	return nil
}
