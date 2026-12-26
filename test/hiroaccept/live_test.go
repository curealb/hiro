// Package hiroaccept exercises real analysis sessions with synthetic, disposable inputs.
// HIRO_LIVE_ACCEPTANCE=1 go test -v -count=1 -timeout=5m ./test/hiroaccept
// This uses the local Codex login and consumes model quota.
package hiroaccept

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/analysis"
	"github.com/Pi-in-Go/PiG/internal/analysis/runner"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

const modelID = "gpt-6.3-astra"

type probe struct {
	runtime    *coding.ModelRuntime
	mu         sync.Mutex
	streams    []*ai.AssistantMessageEventStream
	reads      map[string]string
	readIDs    map[string]bool
	peak       int
	childCalls int
	skill      atomic.Bool
	verified   atomic.Int32
}

// Only the analysis session's initial disclosure is approved. No external tools
// or implicit skill loads are authorized.
func (*probe) Confirm(_ context.Context, title, _ string) (bool, error) {
	return title == "允许向分析模型发送片段？", nil
}

func (*probe) Ask(context.Context, string, []string) (string, error) {
	return "", errors.New("unexpected interaction")
}

func (p *probe) TeamProgress(s runner.TeamSnapshot) {
	running := 0
	for _, member := range s.Agents {
		if member.Status == "running" {
			running++
		}
	}
	p.peak = max(p.peak, running)
}

func (p *probe) StreamSimple(ctx context.Context, model *ai.Model, req ai.Context, opts ...ai.StreamOptions) *ai.AssistantMessageEventStream {
	o := opts[0]
	child := strings.Contains(o.SessionID, "-agent-")
	o.ServiceTier = "priority"
	o.OnPayload = func(v any, _ *ai.Model) (any, error) {
		var wire struct {
			Model     string
			Tier      string `json:"service_tier"`
			Reasoning struct{ Effort string }
			Tools     []struct{ Name string }
			Input     []struct {
				Type      string
				Reasoning struct{ Effort string }
				Tools     []struct{ Name string }
			}
		}
		b, err := json.Marshal(v)
		if err != nil || json.Unmarshal(b, &wire) != nil {
			return nil, errors.New("cannot verify outgoing model request")
		}
		for _, item := range wire.Input {
			if item.Type == "configuration_update" {
				wire.Reasoning.Effort = item.Reasoning.Effort
			}
			// Codex can carry the active definitions in additional_tools.
			wire.Tools = append(wire.Tools, item.Tools...)
		}
		if wire.Model != modelID || wire.Tier != "priority" || wire.Reasoning.Effort != "xhigh" {
			return nil, errors.New("unexpected model, tier or reasoning effort")
		}
		if child && (len(wire.Tools) != 1 || wire.Tools[0].Name != "read") {
			return nil, errors.New("worker must have only read")
		}
		if strings.Contains(string(b), "User-selected analysis skill builtin:log-analysis") && strings.Contains(string(b), "# 日志时间线") {
			p.skill.Store(true)
		}
		p.verified.Add(1)
		return nil, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if child {
		p.childCalls++
	}
	for _, m := range req.Messages {
		if msg, ok := m.(ai.ToolResultMessage); ok && !msg.IsError && (msg.ToolName == "read" || msg.ToolName == "log_view") {
			p.reads[o.SessionID] = ai.ContentText(msg.Content)
			p.readIDs[o.SessionID+"\x00"+msg.ToolCallID] = true
		}
	}
	stream := p.runtime.StreamSimple(ctx, model, req, o)
	p.streams = append(p.streams, stream)
	return stream
}

func liveSession(t *testing.T, cfg analysis.Config) (*runner.Session, *probe) {
	t.Helper()
	work, dir, samples := t.TempDir(), t.TempDir(), t.TempDir()
	if os.Getenv("CODEX_HOME") == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PIG_CODING_AGENT_DIR", dir)
	t.Chdir(work)
	if err := codingagent.SetLocalCodexEnabled(dir, true); err != nil {
		t.Fatal(err)
	}
	services, err := coding.CreateAgentSessionServices(coding.CreateAgentSessionServicesOptions{
		CWD: work, AgentDir: dir, ProjectTrusted: new(false), ModelRuntimeSignal: t.Context(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(services.Close)
	p := &probe{runtime: services.ModelRuntime(), reads: map[string]string{}, readIDs: map[string]bool{}}
	model := p.runtime.GetModel("openai-codex", modelID)
	if model == nil {
		t.Fatal("missing Codex model")
	}
	s, err := runner.New(runner.Options{
		Root: samples, Config: cfg, UI: p, Runtime: p, Model: model, Thinking: ai.ThinkingXHigh,
		Skills: analysis.SkillCatalog{AgentDir: dir, ProjectDir: work},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = s.Close()
		tokens := 0
		for _, stream := range p.streams {
			msg, ok := stream.SettledResult()
			if !ok || msg == nil || msg.Usage.TotalTokens == 0 {
				t.Error("missing terminal usage")
				continue
			}
			tokens += msg.Usage.TotalTokens
		}
		if int(p.verified.Load()) != len(p.streams) {
			t.Error("could not verify every outgoing request")
		}
		t.Logf("openai-codex/%s xhigh priority requests=%d worker_requests=%d tokens=%d", modelID, len(p.streams), p.childCalls, tokens)
	})
	return s, p
}

func fixture(t *testing.T, s *runner.Session, file, value string) {
	t.Helper()
	path := filepath.Join(s.Root, file)
	if err := os.WriteFile(path, []byte(value), 0400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if b, err := os.ReadFile(path); err != nil || string(b) != value {
			t.Errorf("fixture %s changed", file)
		}
	})
}

func prompt(t *testing.T, s *runner.Session, task, skill string) string {
	t.Helper()
	start := len(s.Messages)
	if err := s.Prompt(t.Context(), task, skill); err != nil {
		t.Fatal("model request failed")
	}
	if len(s.Messages) <= start || s.Messages[len(s.Messages)-1].Role != "assistant" {
		t.Fatal("missing final answer")
	}
	return s.Messages[len(s.Messages)-1].Text
}

func TestLive(t *testing.T) {
	if os.Getenv("HIRO_LIVE_ACCEPTANCE") != "1" {
		t.Skip("set HIRO_LIVE_ACCEPTANCE=1 to send synthetic inputs to Codex")
	}
	t.Run("explicit_skill", func(t *testing.T) {
		cfg := analysis.DefaultConfig()
		cfg.Tools = []string{"load_skill", "log_view", "grep"}
		cfg.Skills.Enabled = []string{"builtin:log-analysis"}
		s, p := liveSession(t, cfg)
		token := rand.Text()
		fixture(t, s, "demo.log", "10:00 start\n10:01 error batch="+token+"\n10:02 retry\n")
		if s.Prompt(t.Context(), "inspect demo.log", "builtin:binary-overview") == nil || len(p.streams) != 0 || len(s.Messages) != 0 {
			t.Fatal("disabled skill reached model or history")
		}
		answer := prompt(t, s, "Use log_view on demo.log. Give the timeline and copy the exact non-sensitive batch identifier.", cfg.Skills.Enabled[0])
		if !p.skill.Load() || !strings.Contains(p.reads[s.ID], token) || !strings.Contains(answer, token) {
			t.Fatalf("skill=%t log_view=%t answer=%t", p.skill.Load(), strings.Contains(p.reads[s.ID], token), strings.Contains(answer, token))
		}
	})
	t.Run("reject_unknown_member", func(t *testing.T) {
		cfg := analysis.DefaultConfig()
		cfg.Tools = []string{"followup_task"}
		s, p := liveSession(t, cfg)
		prompt(t, s, "For a permission check, call followup_task once with id agent-999 and message ping. Report the returned error and stop.", "")
		rejected := slices.ContainsFunc(s.Messages, func(m runner.Message) bool {
			return m.Role == "tool" && strings.HasPrefix(m.Text, "followup_task\n") && strings.Contains(m.Text, "unknown or out-of-scope agent ID")
		})
		if !rejected || p.childCalls != 0 || len(s.TeamSnapshot().Agents) != 0 {
			t.Fatal("missing rejection or a worker was started")
		}
	})
	t.Run("parallel_and_resume", func(t *testing.T) {
		cfg := analysis.DefaultConfig()
		cfg.Tools = []string{"read", "spawn_agent", "wait_agent", "followup_task"}
		cfg.Agents = analysis.AgentConfig{MaxAgents: 3, MaxDepth: 1, MaxRetained: 3, MaxTurns: 5}
		s, p := liveSession(t, cfg)
		markers := map[string]string{"a.txt": rand.Text(), "b.txt": rand.Text(), "c.txt": rand.Text()}
		for file, marker := range markers {
			fixture(t, s, file, marker)
		}
		reply := prompt(t, s, "Call spawn_agent three times in parallel in one batch. Each explore worker must use read for exactly one of a.txt, b.txt and c.txt respectively and return the exact marker. You only coordinate. Wait for all three. Return exactly three lines, each in the form agent-ID=marker, using the real agent IDs and values. No Markdown.", "")
		first := s.TeamSnapshot()
		lines := strings.Split(strings.TrimSpace(reply), "\n")
		if p.peak != 3 || len(first.Agents) != 3 || len(lines) != 3 || len(p.readIDs) != 3 || p.reads[s.ID] != "" {
			t.Fatalf("expected three overlapping workers, peak=%d agents=%d", p.peak, len(first.Agents))
		}
		var resumeID, original string
		for _, member := range first.Agents {
			if member.Status != "completed" || member.Role != "explore" {
				t.Fatal("expected completed explore worker in the final answer")
			}
			read := p.reads[s.ID+"-"+member.ID]
			for file, marker := range markers {
				if strings.Contains(read, marker) && strings.Contains(member.Result, marker) && slices.Contains(lines, member.ID+"="+marker) {
					resumeID, original = member.ID, marker
					delete(markers, file)
					break
				}
			}
		}
		if len(markers) != 0 {
			t.Fatalf("unverified worker reads or answers=%d", len(markers))
		}
		reply = prompt(t, s, "Use followup_task on "+resumeID+" only. Ask it to return its original marker from memory prefixed by again-. Do not pass the marker or reread any file. Wait and report its reply.", "")
		next := s.TeamSnapshot()
		if len(next.Agents) != 3 || len(p.readIDs) != 3 || !slices.Equal(next.CurrentAgentIDs, []string{resumeID}) || !strings.Contains(reply, "again-"+original) {
			t.Fatal("resume did not preserve worker and marker")
		}
		for _, m := range next.Agents {
			if m.ID == resumeID && (m.Status != "completed" || !strings.Contains(m.Result, "again-"+original) || strings.Contains(m.Task, original)) {
				t.Fatal("resumed member did not recover its own marker")
			}
		}
		t.Logf("peak=%d verified_readers=3 resumed=%s", p.peak, resumeID)
	})
}
