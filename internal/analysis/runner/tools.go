package runner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/analysis"
	"github.com/Pi-in-Go/PiG/internal/analysis/external"
	"github.com/Pi-in-Go/PiG/internal/analysis/inspect"
)

type tool struct {
	s    *Session
	name string
}

func (t tool) Name() string  { return t.name }
func (t tool) Label() string { return t.name }
func (t tool) ExecutionMode() agent.ToolExecutionMode {
	switch t.name {
	case "request_user_input", "update_plan", "view_image", "load_skill", "save_report",
		"spawn_agent", "send_message", "read_mailbox", "task_create", "task_get", "task_list", "task_update", "followup_task", "list_agents", "wait_agent", "interrupt_agent", "close_agent",
		"exec_command", "write_stdin", "apply_patch", "compact_context", "cache_result",
		"list_mcp_resources", "list_mcp_resource_templates", "read_mcp_resource", "web_search":
		return agent.ToolModeSequential
	}
	return agent.ToolModeParallel
}

type spec struct {
	description string
	required    string
	optional    string
}

var specs = map[string]spec{
	"ls":                          {"List one sample directory (default .).", "", "path"},
	"find":                        {"Search filenames recursively by literal substring under a sample directory.", "query", "path"},
	"read":                        {"Read a UTF-8 text or decompiler excerpt by 1-based line number.", "path", "startLine lines"},
	"grep":                        {"Find case-sensitive literal text in a single file, with line numbers.", "path query", "startLine lines"},
	"log_view":                    {"Read log lines, optionally filtering by literal text.", "path", "startLine lines query"},
	"file_info":                   {"Get file size, type and SHA-256 digest.", "path", ""},
	"binary_info":                 {"Inspect ELF, PE or generic binary metadata. native=true adds sandboxed system header inspection on Linux.", "path", "native"},
	"hex_view":                    {"Display a byte range with hexadecimal offsets. Offset starts at zero.", "path", "offset length"},
	"strings_view":                {"Extract printable strings from a bounded byte range. Offset starts at zero.", "path", "offset length"},
	"view_image":                  {"Request permission to share a reduced JPEG preview of a PNG or JPEG.", "path", ""},
	"read_artifact":               {"Read a saved text result by its session-specific ID.", "id", "startLine lines"},
	"save_report":                 {"Save a new report in the private output directory. Name must be a single .md or .txt filename.", "name content", ""},
	"update_plan":                 {"Show the current analysis plan with one status per step.", "plan", ""},
	"request_user_input":          {"Ask the user a short question. Omit options for free text.", "question", "options"},
	"load_skill":                  {"Request explicit user approval to load an enabled Skill by source:name.", "id", ""},
	"read_many":                   {"Read the same bounded line range from up to 12 relative text paths.", "paths", "startLine lines"},
	"directory_tree":              {"Show a recursive tree of relative paths up to depth (default 3, max 8).", "", "path depth"},
	"compare_files":               {"Compare two files at the same byte offset. Return sizes and differing offsets in a bounded range.", "path otherPath", "offset length"},
	"search_files":                {"Find a literal string across text files below path. Limit recursion with depth (default 3).", "query", "path depth lines"},
	"search_history":              {"Search completed messages in this analysis session only. Returns message numbers and short matches.", "query", "lines"},
	"cache_result":                {"Save text for this session by passing content OR a previous tool call id. Use read_artifact to retrieve it.", "", "id content"},
	"compact_context":             {"Replace earlier turns in model context with your factual summary. Keep the latest keepTurns user turns (default 1); original display history is preserved.", "summary", "keepTurns"},
	"exec_command":                {"Run one enabled read-only analyzer, never a shell. Supply operation and sample path. Poll a returned job id using write_stdin before this turn ends.", "operation path", "offset length startLine lines query native yieldTimeMs"},
	"write_stdin":                 {"Poll an inspection job by id. No interactive programs: chars may only be empty or Ctrl-C to cancel.", "id", "chars yieldTimeMs"},
	"apply_patch":                 {"Revise a saved report by id into a new .md or .txt name. Patch format: @@ then lines prefixed with space, - or +; use unique matching context. Never edits samples.", "id name patch", ""},
	"spawn_agent":                 {"Start a read-only child on a focused task in message. Returns an id. Wait for results in this turn.", "message", "role"},
	"send_message":                {"Send a message to an agent ID, parent for a progress report, or * to broadcast to everyone else. Direct messages can wake a completed agent. Broadcasts stay queued for idle recipients.", "id message", ""},
	"task_create":                 {"Add a pending team task with a short subject, optional description and prerequisite task IDs in dependsOn. Share only relevant information.", "subject", "description dependsOn"},
	"task_get":                    {"Read a shared task by ID, including its description, dependencies and final result.", "id", ""},
	"task_list":                   {"List shared task IDs, subjects, owners, status and dependencies. Claim only ready work.", "", ""},
	"task_update":                 {"Claim a ready task with status in_progress, release with pending or confirm completion with completed and result. Only the lead may assign another owner by ID or replace pending dependencies.", "id", "owner status dependsOn result"},
	"read_mailbox":                {"Read and acknowledge your unread team messages. Pass includeRead=true to preview recent history without changing read state.", "", "includeRead"},
	"followup_task":               {"Resume a finished analysis child by id with a new task.", "id message", ""},
	"list_agents":                 {"List this session's child agents and their states.", "", ""},
	"wait_agent":                  {"Wait for one specified child or any child, returning its result or status (default timeoutMs 10000). If status is message, process the report and wait again.", "", "id timeoutMs"},
	"interrupt_agent":             {"Cancel a running child and keep its state.", "id", ""},
	"close_agent":                 {"Stop and release a child and its history.", "id", ""},
	"list_mcp_resources":          {"List configured server names, or request one page of read-only resources from an approved server.", "", "server cursor"},
	"list_mcp_resource_templates": {"List configured server names, or request resource templates from one server.", "", "server cursor"},
	"read_mcp_resource":           {"Read a text resource URI via a configured MCP server, with user approval.", "server uri", ""},
	"web_search":                  {"Request an approved public search via the configured search service. Do not include sample data.", "query", ""},
}

func (t tool) Schema() ai.ToolSchema {
	spec := specs[t.name]
	roles := []string{"general", "explore", "log", "binary"}
	if t.s != nil && t.s.coding != nil {
		roles = []string{"general", "explore", "worker", "plan"}
		spec.description = t.s.codingDescription(t.name, spec.description)
	}
	if t.name == "load_skill" && t.s != nil {
		if len(t.s.Config.Skills.Enabled) == 0 {
			spec.description = "No Skills are enabled for this session."
		} else {
			spec.description += " Enabled IDs: " + strings.Join(t.s.Config.Skills.Enabled, ", ")
		}
	}
	required := strings.Fields(spec.required)
	if required == nil {
		required = []string{}
	}
	props := map[string]any{}
	for _, key := range strings.Fields(spec.required + " " + spec.optional) {
		switch key {
		case "startLine", "lines", "length", "offset":
			minimum := 1
			if key == "offset" {
				minimum = 0
			}
			props[key] = map[string]any{"type": "integer", "minimum": minimum}
		case "native", "includeRead":
			props[key] = map[string]any{"type": "boolean"}
		case "status":
			props[key] = map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "completed"}}
		case "dependsOn":
			props[key] = map[string]any{"type": "array", "maxItems": 32, "items": map[string]any{"type": "string", "minLength": 1}}
		case "paths":
			props[key] = map[string]any{"type": "array", "minItems": 1, "maxItems": 12, "items": map[string]any{"type": "string", "minLength": 1}}
		case "depth", "keepTurns":
			props[key] = map[string]any{"type": "integer", "minimum": 1, "maximum": 8}
		case "timeoutMs", "yieldTimeMs":
			props[key] = map[string]any{"type": "integer", "minimum": 0, "maximum": 60000}
		case "chars":
			props[key] = map[string]any{"type": "string", "enum": []string{"", "\x03"}}
		case "operation":
			props[key] = map[string]any{"type": "string", "enum": inspectionNames}
		case "role":
			props[key] = map[string]any{"type": "string", "enum": roles}
		case "options":
			props[key] = map[string]any{"type": "array", "maxItems": 8, "items": map[string]any{"type": "string", "maxLength": 256}}
		case "plan":
			props[key] = map[string]any{"type": "array", "minItems": 1, "maxItems": 20, "items": map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"step", "status"}, "properties": map[string]any{
					"step":   map[string]any{"type": "string", "minLength": 1, "maxLength": 512},
					"status": map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "completed"}},
				},
			}}
		default:
			props[key] = map[string]any{"type": "string", "minLength": 1}
		}
	}
	return ai.ToolSchema{Name: t.name, Description: spec.description, Parameters: map[string]any{
		"type": "object", "properties": props, "required": required, "additionalProperties": false,
	}}
}

type arguments struct {
	Subject     string   `json:"subject"`
	Description string   `json:"description"`
	DependsOn   []string `json:"dependsOn"`
	Owner       string   `json:"owner"`
	Status      string   `json:"status"`
	Result      string   `json:"result"`
	IncludeRead bool     `json:"includeRead"`
	inspect.Args
	Paths       []string `json:"paths"`
	OtherPath   string   `json:"otherPath"`
	Depth       int      `json:"depth"`
	KeepTurns   int      `json:"keepTurns"`
	Summary     string   `json:"summary"`
	Operation   string   `json:"operation"`
	Chars       string   `json:"chars"`
	YieldTimeMS *int     `json:"yieldTimeMs"`
	Patch       string   `json:"patch"`
	Message     string   `json:"message"`
	TimeoutMS   int      `json:"timeoutMs"`
	Role        string   `json:"role"`
	Server      string   `json:"server"`
	URI         string   `json:"uri"`
	Cursor      string   `json:"cursor"`
	Path        string   `json:"path"`
	Name        string   `json:"name"`
	Content     string   `json:"content"`
	ID          string   `json:"id"`
	Question    string   `json:"question"`
	Options     []string `json:"options"`
	Plan        []struct {
		Step   string `json:"step"`
		Status string `json:"status"`
	} `json:"plan"`
}

// Local runs one explicitly selected tool without any model request.
func (s *Session) Local(ctx context.Context, name string, params json.RawMessage) (string, error) {
	if !slices.Contains(s.Config.Tools, name) {
		return "", errors.New("analysis tool is disabled or unknown")
	}
	t := tool{s, name}
	validated, err := ai.ValidateToolArgumentsSchema(name, t.Schema().Parameters, params)
	if err != nil {
		return "", err
	}
	s.resetBudget()
	result, err := t.run(ctx, validated, true)
	return result.Text, err
}

func (t tool) Execute(ctx context.Context, _ string, params json.RawMessage, _ agent.ToolUpdateCallback) (agent.AgentToolResult, error) {
	result, err := t.run(ctx, params, false)
	if err != nil {
		return agent.AgentToolResult{}, err
	}
	text, err := t.s.inline(result.Text, t.name)
	if err != nil {
		return agent.AgentToolResult{}, err
	}
	out := agent.AgentToolResult{Content: []ai.ToolResultMessageContent{ai.TextContent{Text: text}}}
	if result.Image != nil {
		out.Content = append(out.Content, ai.ImageContent{Data: base64.StdEncoding.EncodeToString(result.Image), MimeType: result.MIME})
	}
	return out, nil
}

func (t tool) run(ctx context.Context, params json.RawMessage, local bool) (inspect.Result, error) {
	s := t.s
	var a arguments
	var result inspect.Result
	if !slices.Contains(s.Config.Tools, t.name) {
		return result, errors.New("analysis tool disabled")
	}
	if err := jsonv2.Unmarshal(params, &a, jsonv2.RejectUnknownMembers(true)); err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	switch t.name {
	case "spawn_agent", "send_message", "read_mailbox", "task_create", "task_get", "task_list", "task_update", "followup_task", "list_agents", "wait_agent", "interrupt_agent", "close_agent":
		if local {
			return result, errors.New("agent collaboration requires a model session")
		}
		text, err := s.agentTool(ctx, t.name, a)
		return inspect.Result{Text: text}, err
	case "list_mcp_resources", "list_mcp_resource_templates", "read_mcp_resource", "web_search":
		if local {
			return result, errors.New("external tools are unavailable in offline --tool mode")
		}
		text, err := external.Run(ctx, s.Config.External, t.name, external.Args{Server: a.Server, URI: a.URI, Cursor: a.Cursor, Query: a.Query}, s.confirm, time.Duration(s.Config.Sandbox.TimeoutSeconds)*time.Second, s.Config.Read.MaxBytes)
		return inspect.Result{Text: text}, err
	case "exec_command", "write_stdin":
		if err := s.ensureWorkspace(); err != nil {
			return result, err
		}
		return s.jobTool(ctx, t.name, a, local)
	case "compact_context", "search_history", "cache_result":
		text, err := s.contextTool(t.name, a)
		return inspect.Result{Text: text}, err
	case "request_user_input":
		if s.ui == nil {
			return result, errors.New("interactive input unavailable")
		}
		answer, err := s.ui.Ask(ctx, a.Question, a.Options)
		return inspect.Result{Text: answer}, err
	case "update_plan":
		var plan strings.Builder
		active := 0
		for _, step := range a.Plan {
			if step.Status == "in_progress" {
				active++
			}
			fmt.Fprintf(&plan, "[%s] %s\n", step.Status, step.Step)
		}
		if active > 1 {
			return result, errors.New("only one step may be in progress")
		}
		return inspect.Result{Text: plan.String()}, nil
	case "load_skill":
		if !slices.Contains(s.Config.Skills.Enabled, a.ID) {
			return result, errors.New("Skill is not enabled")
		}
		if !local {
			if err := s.confirm(ctx, "允许加载 Skill？", a.ID+" 的正文将发给 "+s.Model); err != nil {
				return result, err
			}
		}
		body, err := s.skills.Load(s.Config.Skills, a.ID)
		return inspect.Result{Text: body}, err
	case "view_image":
		if !local {
			model := s.model
			if s.coding != nil {
				model = s.coding.parent
			}
			if model == nil || !slices.Contains(model.Input, ai.ModelInputImage) {
				return result, errors.New("model does not support images")
			}
			if err := s.confirm(ctx, "允许发送图片预览？", fmt.Sprintf("%q 的缩略图将发给 %s", a.Path, s.Model)); err != nil {
				return result, err
			}
		}
	}
	if err := s.ensureWorkspace(); err != nil {
		return result, err
	}
	return s.runInspection(ctx, t.name, a)
}

func (s *Session) runInspection(ctx context.Context, operation string, a arguments) (inspect.Result, error) {
	var result inspect.Result
	ctx, cancel := context.WithTimeout(ctx, time.Duration(s.Config.Sandbox.TimeoutSeconds)*time.Second)
	defer cancel()
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return result, ctx.Err()
	}
	switch operation {
	case "read_many", "directory_tree", "compare_files", "search_files":
		return s.sampleTool(ctx, operation, a)
	case "apply_patch":
		text, err := s.reviseReport(a)
		return inspect.Result{Text: text}, err
	case "ls", "find":
		if operation == "find" && a.Query == "" {
			return result, errors.New("find requires a filename substring")
		}
		text, err := s.workspace.List(ctx, a.Path, a.Query)
		return inspect.Result{Text: text}, err
	case "save_report":
		if a.Name == "" {
			return result, errors.New("missing report name")
		}
		id, err := s.workspace.Save(a.Name, a.Content)
		if err != nil {
			return result, err
		}
		text := fmt.Sprintf("Saved %q (id %s)", a.Name, id)
		if s.coding != nil {
			text += " in " + s.Reports
		}
		return inspect.Result{Text: text}, nil
	}
	var f *os.File
	var err error
	name := operation
	if name == "read_artifact" {
		f, err = s.workspace.Artifact(a.ID)
		name = "read"
	} else {
		f, err = analysis.OpenRegular(s.workspace.Samples, a.Path)
	}
	if err != nil {
		return result, err
	}
	defer f.Close()
	return inspect.Run(ctx, name, f, a.Args, s.limits())
}

func (s *Session) limits() inspect.Limits {
	cfg := s.Config
	return inspect.Limits{
		DefaultLines: cfg.Read.DefaultLines, MaxLines: cfg.Read.MaxLines, MaxBytes: cfg.Read.MaxBytes, Deduplicate: cfg.Read.Deduplicate,
		MaxMemoryMiB: cfg.Sandbox.MaxMemoryMiB, TempSpaceMiB: cfg.Sandbox.TempSpaceMiB,
	}
}

func (s *Session) resetBudget() {
	s.resultBudget.reset(s.Config.Results.BatchTokenBudget)
}

func (b *resultBudget) reset(batch int) {
	b.budgetMu.Lock()
	defer b.budgetMu.Unlock()
	b.remaining = batch
}

// Count a UTF-8 byte per token as a conservative approximation, independent
// of the provider's tokenizer. Spill oversized results only to this session.
func (s *Session) inline(text, name string) (string, error) {
	s.budgetMu.Lock()
	defer s.budgetMu.Unlock()
	n := min(len(text), s.remaining, s.Config.Results.InlineTokenBudget)
	s.remaining -= n
	if n == len(text) {
		return text, nil
	}
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	if name == "read_artifact" || !slices.Contains(s.Config.Tools, "read_artifact") {
		return text[:n] + "\n[truncated]", nil
	}
	if err := s.ensureWorkspace(); err != nil {
		return "", err
	}
	id, err := s.workspace.Save("", text)
	if err != nil {
		return "", err
	}
	return text[:n] + "\n[truncated; read_artifact id=" + id + "]", nil
}
