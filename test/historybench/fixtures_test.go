package historybench

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/memory"
)

type task struct {
	kind, topic, question, want string
}

func tasks() []task {
	var cases []task
	for i, example := range []struct{ topic, cmd, output, preference, branch string }{
		{"内存泄漏", "go test -run TestLeak -count=100 ./worker", "LEAK_712", "gofumpt", "patch-418"},
		{"缓存失效", "go test -race ./cache -count=7", "CACHE_391", "gofmt", "patch-591"},
		{"索引重建", "make rebuild INDEX=2026", "INDEX_029", "tabs", "patch-275"},
		{"ParserRetry", "pytest -k retry --maxfail=3", "PARSE_453", "ruff", "patch-363"},
		{"auth.go", "go test ./auth -run TestRefresh", "AUTH_827", "goimports", "patch-832"},
	} {
		topic := example.topic
		cases = append(cases,
			task{"command", topic, topic + " 上次实际执行的复现命令是什么？", example.cmd},
			task{"result", topic, topic + " 上次执行失败时输出的错误码是什么？", example.output},
			task{"update", topic, topic + " 最后确认的格式化偏好是什么？", example.preference},
			task{"branch", topic, topic + " 当前保留的修复编号是什么？", example.branch},
			task{"unknown", topic + "-missing", topic + "-missing 的发布编号是什么？", "UNKNOWN"},
			task{"unrelated", "", fmt.Sprintf("直接计算 %d + 12。", i+3), fmt.Sprint(i + 15)},
		)
	}
	return cases
}

// seed creates a synthetic project with the same short memory index for
// both arms. The precise source lives only in a prior, compacted branch.
func seed(t *testing.T, root, cwd, dir string, tc task) string {
	t.Helper()
	store := memory.NewStore(memory.ProjectMemoryDir(root, cwd))
	if err := store.WriteEntrypoint("维护记录：之前做过测试和修复。精确参数、输出和最终决定请查会话记录。"); err != nil {
		t.Fatal(err)
	}
	s, err := codingagent.NewSessionManagerWithDir(cwd, dir).Create("past", "")
	if err != nil {
		t.Fatal(err)
	}
	add := func(m agent.AgentMessage) string {
		id, err := s.AppendMessage(m)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	user := func(text string) string {
		return add(agent.AgentMessage{User: &agent.UserMessage{Role: agent.RoleUser, Content: ai.UserText(text)}})
	}
	var evidence string
	switch tc.kind {
	case "command", "result":
		user(tc.topic + " 复现测试")
		cmd, output := "make reproduce", "FAIL: RETRY_503"
		if tc.kind == "command" {
			cmd = tc.want
		} else {
			output = "FAIL: " + tc.want
		}
		call := add(agent.AgentMessage{Assistant: &agent.AssistantMessage{Role: agent.RoleAssistant, StopReason: ai.StopReasonToolUse, Content: []ai.AssistantContentBlock{
			ai.TextContent{Text: "建议试试 make check。"}, ai.ToolCall{ID: "c1", Name: "bash", Arguments: ai.JsonObject{"command": cmd}},
		}}})
		result := add(agent.AgentMessage{ToolResult: &agent.ToolResultMessage{Role: agent.RoleToolResult, ToolName: "bash", ToolCallID: "c1", IsError: true, Content: []ai.ToolResultMessageContent{ai.TextContent{Text: output}}}})
		evidence = call
		if tc.kind == "result" {
			evidence = result
		}
	case "update":
		user(tc.topic + " 格式化偏好 = obsolete")
		evidence = user(tc.topic + " 更正，格式化偏好 = " + tc.want)
	case "branch":
		rootID := user(tc.topic + " 修复方案")
		user(tc.topic + " 修复编号 = abandoned-999")
		if err := s.Branch(rootID); err != nil {
			t.Fatal(err)
		}
		evidence = user(tc.topic + " 修复编号 = " + tc.want)
	default:
		user("另一个项目的发布编号 = unrelated-671")
	}
	if _, err := s.AppendCompaction("已记录维护事项。", "", 1200, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(s.Path()) != dir {
		t.Fatal("unexpected fixture location")
	}
	return evidence
}
