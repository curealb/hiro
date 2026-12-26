package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/analysis/runner"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

func TestAnalysisModelThinking(t *testing.T) {
	t.Setenv("PIG_OFFLINE", "1")
	services := testServices(t, t.TempDir())
	defer services.Close()
	model := &ai.Model{
		ID: "test", ProviderMeta: ai.ProviderMetadata{ProviderID: "local", API: ai.APIOpenAICompletions, Reasoning: true},
		Capabilities: ai.ModelCapabilities{DefaultThinking: ai.ThinkingHigh, MaxThinking: ai.ThinkingLevelHigh, ContextWindow: 1024, MaxOutputTokens: 128},
	}
	if err := services.ModelRuntime().RegisterNativeProvider(&ai.ModelsProvider{
		ID: "local", Name: "local", GetModels: func() ([]*ai.Model, error) { return []*ai.Model{model}, nil },
	}); err != nil {
		t.Fatal(err)
	}
	check := func(want ai.ModelThinkingLevel) {
		t.Helper()
		var opts runner.Options
		if err := setAnalysisModel(&opts, services, "local/test"); err != nil || opts.Thinking != want {
			t.Fatalf("analysis level = %q, want %q, err = %v", opts.Thinking, want, err)
		}
	}
	check(ai.ThinkingHigh)
	if err := services.SettingsManager().SetDefaultThinkingLevel("low"); err != nil {
		t.Fatal(err)
	}
	check(ai.ThinkingLow)
	if err := services.SettingsManager().SetModelThinkingLevel("local", "test", "off"); err != nil {
		t.Fatal(err)
	}
	check(ai.ThinkingOff)
}

func TestAnalysisCommand(t *testing.T) {
	cwd, root := t.TempDir(), t.TempDir()
	dir := filepath.Join(t.TempDir(), "agent")
	t.Setenv(codingagent.AgentDirEnvName(), dir)
	t.Setenv("PIG_TEST_FAUX", "1")
	t.Setenv("PIG_TEST_FAUX_SCENARIO", "parity-basic")
	t.Setenv("PIG_OFFLINE", "1")
	run := func(stdin string, args ...string) (int, string, string) {
		var out, diag bytes.Buffer
		code := runAnalysisCommand(args, cwd, strings.NewReader(stdin), &out, &diag)
		return code, out.String(), diag.String()
	}
	t.Run("help and invalid flags stay outside startup", func(t *testing.T) {
		if code, out, _ := run("", "--help"); code != 0 || !strings.Contains(out, "hiro analysis") {
			t.Fatalf("help: %d, %s", code, out)
		}
		for _, args := range [][]string{
			{}, {"--model", "unqualified", root}, {"--tool", "", root},
			{"--args", "{}", root}, {"--tool", "ls", root, "question"}, {root, "--tool", "ls"},
		} {
			if code, _, diag := run("", args...); code != 2 {
				t.Errorf("args %q: exit %d, %s", args, code, diag)
			}
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("unexpected agent directory: %v", err)
		}
	})
	t.Run("preserve samples on first run", func(t *testing.T) {
		inside := filepath.Join(root, "config")
		t.Setenv(codingagent.AgentDirEnvName(), filepath.Join(inside, "agent"))
		if code, _, diag := run("", "--tool", "ls", root); code == 0 {
			t.Fatalf("accepted agent directory inside samples: %s", diag)
		}
		if _, err := os.Stat(inside); !os.IsNotExist(err) {
			t.Fatalf("wrote to samples: %v", err)
		}
	})
	t.Run("temporary IDs require a session and named reports survive", func(t *testing.T) {
		agentDir := filepath.Join(t.TempDir(), "agent")
		t.Setenv(codingagent.AgentDirEnvName(), agentDir)
		for _, tool := range []string{"cache_result", "read_artifact"} {
			code, out, diag := run("", "--tool", tool, "--args", `{"content":"temporary"}`, root)
			if code != 2 || out != "" || !strings.Contains(diag, "save_report") {
				t.Fatalf("%s: %d, %q, %q", tool, code, out, diag)
			}
		}
		if _, err := os.Stat(agentDir); !os.IsNotExist(err) {
			t.Fatalf("offline cache attempt touched settings or reports: %v", err)
		}
		code, out, diag := run("", "--tool", "save_report", "--args", `{"name":"summary.md","content":"retained"}`, root)
		if code != 0 || !strings.Contains(out, "summary.md") {
			t.Fatalf("save_report: %d, %q, %q", code, out, diag)
		}
		reportDir := strings.TrimPrefix(strings.TrimSpace(diag), "报告目录 ")
		body, err := os.ReadFile(filepath.Join(reportDir, "summary.md"))
		if err != nil || string(body) != "retained" {
			t.Fatalf("report: %q, %v", body, err)
		}
	})
	t.Run("tools are offline scoped and terminal safe", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(root, "log"), []byte("start\x1b]52;c;xyz\x07\u009b2J\r\u202eend"), 0600); err != nil {
			t.Fatal(err)
		}
		code, out, diag := run("", "--tool", "read", "--args", `{"path":"log"}`, root)
		if code != 0 || !strings.Contains(out, "startend") || diag != "" {
			t.Fatalf("read: %d, %q, %q", code, out, diag)
		}
		if _, err := os.Stat(filepath.Join(dir, "auth.json")); !os.IsNotExist(err) {
			t.Fatalf("offline invocation touched credentials: %v", err)
		}
		for _, args := range [][]string{
			{"--tools", "read", "--tool", "ls", root},
			{"--tool", "bash", root},
			{"--tool", "read", "--args", `{"path":"../outside"}`, root},
			{"--tool", "read", "--args", `{"path":"log","shell":"unused"}`, root},
		} {
			if code, _, diag := run("", args...); code == 0 {
				t.Errorf("accepted %q: %s", args, diag)
			}
		}
		code, out, diag = run("2\n", "--tool", "request_user_input", "--args", `{"question":"select","options":["A","B"]}`, root)
		if code != 0 || strings.TrimSpace(out) != "B" || !strings.Contains(diag, "select") {
			t.Fatalf("ask: %d, %q, %q", code, out, diag)
		}
	})
	t.Run("one shot requires explicit consent", func(t *testing.T) {
		for _, input := range []string{"", "\n", "no\n"} {
			code, out, diag := run(input, "--model", "test-faux/faux-1", root, "What is 20+22?")
			if code == 0 || out != "" || !strings.Contains(diag, "test-faux/faux-1") || !strings.Contains(diag, "yes") {
				t.Errorf("input %q: %d, %q, %q", input, code, out, diag)
			}
		}
	})
	t.Run("interactive session uses global model and one consent", func(t *testing.T) {
		config := `{"defaultProvider":"test-faux","defaultModel":"faux-1"}`
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		project := codingagent.ProjectConfigDir(cwd)
		if err := os.MkdirAll(project, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(project, "settings.json"), []byte(`{"analysis":{"tools":["bash"]}}`), 0600); err != nil {
			t.Fatal(err)
		}
		input := "/tools\n/skills\n/skill builtin:log-analysis What is 20+22?\nyes\nWhat is 20+22?\n/exit\n"
		code, out, diag := run(input, "--tools", "read,load_skill", root)
		if code != 0 || !strings.Contains(out, "read, load_skill") || !strings.Contains(out, "builtin:log-analysis") ||
			!strings.HasSuffix(out, "42\n42\n") || strings.Count(diag, "输入 yes") != 1 {
			t.Fatalf("session: %d, %q, %q", code, out, diag)
		}
	})
}
