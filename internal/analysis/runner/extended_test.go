package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/analysis"
)

func TestAnalysisCatalog(t *testing.T) {
	cfg := analysis.DefaultConfig()
	for _, name := range []string{"spawn_agent", "web_search", "list_mcp_resources", "read_mcp_resource", "exec_command", "apply_patch"} {
		if slices.Contains(cfg.Tools, name) {
			t.Fatalf("%s must be opt-in", name)
		}
	}
	cfg.Tools = analysis.ToolNames()
	if len(cfg.Tools) != 41 || len(specs) != len(cfg.Tools) {
		t.Fatalf("tools %d, schemas %d", len(cfg.Tools), len(specs))
	}
	s, err := New(Options{Config: cfg, Root: t.TempDir(), Skills: analysis.SkillCatalog{AgentDir: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, name := range cfg.Tools {
		schema := (tool{s, name}).Schema()
		if schema.Description == "" || schema.Parameters["additionalProperties"] != false {
			t.Errorf("invalid schema: %s", name)
		}
	}
	for _, name := range []string{"list_mcp_resources", "list_mcp_resource_templates", "list_agents"} {
		if _, err := s.Local(t.Context(), name, json.RawMessage("{}")); err == nil {
			t.Errorf("offline dispatch: %s", name)
		}
	}
	next := cfg
	next.External = analysis.ExternalConfig{SearchURL: "http://localhost:3030/search"}
	next.Agents.MaxTurns = 24
	if err := s.Configure(next); err != nil || s.Config.External.SearchURL != "" || s.Config.Agents != next.Agents {
		t.Fatalf("session changed endpoints or ignored agent limits: %v", err)
	}
}

func TestAnalysisSampleTools(t *testing.T) {
	cfg := analysis.DefaultConfig()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string]string{
		"a.log": "a0\nneedle One\n", "nested/b.log": "b0\nneedle Two\n", "raw.bin": "\x00needle",
	} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := New(Options{Config: cfg, Root: root, Skills: analysis.SkillCatalog{AgentDir: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tc := range []struct{ name, args, want, exclude string }{
		{"directory_tree", `{"depth":1}`, "nested/", "b.log"},
		{"directory_tree", `{}`, `  "b.log"`, "../"},
		{"search_files", `{"query":"needle"}`, "2: needle Two", "raw.bin"},
		{"search_files", `{"query":"needle","lines":1}`, "needle One", "needle Two"},
		{"read_many", `{"paths":["a.log","nested/b.log"],"startLine":2,"lines":1}`, "2: needle Two", "a0"},
		{"compare_files", `{"path":"a.log","otherPath":"nested/b.log","length":3}`, "differing=1 first offsets: 0x0", "needle"},
		{"compare_files", `{"path":"a.log","otherPath":"nested/b.log","offset":1,"length":4}`, "differing=0", "needle"},
	} {
		out, err := s.Local(t.Context(), tc.name, json.RawMessage(tc.args))
		if err != nil || !strings.Contains(out, tc.want) || strings.Contains(out, tc.exclude) {
			t.Errorf("%s %s: %q %v", tc.name, tc.args, out, err)
		}
	}
	for name, params := range map[string]string{
		"read_many": `{"paths":["a.log","../secret"]}`, "directory_tree": `{"path":".."}`,
		"compare_files": `{"path":"a.log","otherPath":"/etc/passwd"}`, "search_files": `{"query":"x","depth":9}`,
	} {
		if _, err := s.Local(t.Context(), name, json.RawMessage(params)); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestAnalysisJobControl(t *testing.T) {
	cfg := analysis.DefaultConfig()
	cfg.Tools = []string{"exec_command", "write_stdin", "read"}
	cfg.Sandbox.MaxConcurrency = 1
	s, err := New(Options{Config: cfg, Root: t.TempDir(), Skills: analysis.SkillCatalog{AgentDir: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := os.WriteFile(filepath.Join(s.Root, "example.txt"), []byte("expected"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for _, data := range []string{`{"operation":"binary_info","path":"example.txt"}`, `{"operation":"bash","path":"example.txt"}`, `{"cmd":"ls"}`} {
		if _, err := s.Local(ctx, "exec_command", json.RawMessage(data)); err == nil {
			t.Errorf("accepted %s", data)
		}
	}
	s.turnCtx = ctx
	// Hold the sole sample slot until the asynchronous call returns.
	start := func() string {
		s.slots <- struct{}{}
		result, err := (tool{s, "exec_command"}).run(ctx, json.RawMessage(`{"operation":"read","path":"example.txt","yieldTimeMs":1}`), false)
		<-s.slots
		if err != nil || !strings.HasPrefix(result.Text, "Pending job id=") {
			t.Fatalf("start: %+v %v", result, err)
		}
		return strings.Split(strings.TrimPrefix(result.Text, "Pending job id="), ";")[0]
	}
	id := start()
	if _, err := s.jobTool(ctx, "write_stdin", arguments{ID: id, Chars: "anything"}, false); err == nil {
		t.Fatal("accepted arbitrary stdin")
	}
	if out, err := s.jobTool(ctx, "write_stdin", arguments{ID: id}, false); err != nil || !strings.Contains(out.Text, "expected") {
		t.Fatalf("poll: %q %v", out.Text, err)
	}
	if _, err := s.jobTool(ctx, "write_stdin", arguments{ID: id}, false); err == nil {
		t.Fatal("reused expired handle")
	}
	if _, err := s.jobTool(ctx, "write_stdin", arguments{ID: start(), Chars: "\x03"}, false); err != nil || len(s.jobs) != 0 {
		t.Fatalf("cancel: %v", err)
	}
	start()
	s.stopJobs()
	if len(s.jobs) != 0 {
		t.Fatal("uncollected job survived prompt")
	}
}

func TestAnalysisContextTools(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "demo.log"), []byte("old-evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	rt := &recordingRuntime{}
	cfg := analysis.DefaultConfig()
	s, err := New(Options{Config: cfg, Root: root, Skills: analysis.SkillCatalog{AgentDir: t.TempDir()},
		UI: &testUI{allow: true}, Runtime: rt, Model: &ai.Model{ID: "mock", ProviderMeta: ai.ProviderMetadata{ProviderID: "test"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	for _, text := range []string{"old-prompt", "new-prompt"} {
		if err := s.Prompt(ctx, text, ""); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.Messages) != 5 {
		t.Fatalf("expected only new messages per turn, got %+v", s.Messages)
	}
	cached, err := s.Local(ctx, "cache_result", json.RawMessage(`{"id":"id"}`))
	if err != nil {
		t.Fatal(err)
	}
	_, id, _ := strings.Cut(cached, "id=")
	if out, err := s.Local(ctx, "read_artifact", json.RawMessage(`{"id":"`+id+`"}`)); err != nil || !strings.Contains(out, "old-evidence") {
		t.Fatalf("cache: %q %v", out, err)
	}
	if _, err := s.Local(ctx, "compact_context", json.RawMessage(`{"summary":"condensed note"}`)); err != nil {
		t.Fatal(err)
	}
	cfg.Tools = []string{"search_history"}
	if err := s.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.Prompt(ctx, "after-compaction", ""); err != nil {
		t.Fatal(err)
	}
	last := rt.requests[len(rt.requests)-1]
	if strings.Contains(last, "old-evidence") || strings.Contains(last, "old-prompt") || !strings.Contains(last, "condensed note") || !strings.Contains(last, "new-prompt") || !strings.Contains(last, "after-compaction") || len(rt.tools[len(rt.tools)-1]) != 1 {
		t.Fatal("context projection lost a retained turn or tool selection")
	}
	out, err := s.Local(ctx, "search_history", json.RawMessage(`{"query":"old-evidence"}`))
	if err != nil || strings.Count(out, "old-evidence") != 1 {
		t.Fatalf("history: %q %v", out, err)
	}
}
