package codingagent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

func historyCall(t *testing.T, s *Session, callID, cmd string) string {
	t.Helper()
	m := contextEditAssistant("执行测试")
	m.Assistant.Content = append(m.Assistant.Content, ai.ToolCall{Name: "bash", ID: callID, Arguments: ai.JsonObject{"command": cmd}})
	return mustAppendContextMessage(t, s, m)
}
func historyResult(t *testing.T, s *Session, name, callID, text string) string {
	t.Helper()
	return mustAppendContextMessage(t, s, agent.AgentMessage{ToolResult: &agent.ToolResultMessage{
		Role: agent.RoleToolResult, ToolName: name, ToolCallID: callID, IsError: true, Details: map[string]any{"fullOutputPath": "/tmp/invisible"},
		Content: []ai.ToolResultMessageContent{ai.TextContent{Text: text}},
	}})
}

func TestHistoryRecordsVisibility(t *testing.T) {
	s := historyFixture(t, tempSessionMgr(t), "visible")
	hidden := mustAppendContextMessage(t, s, mkUserMsg("invisible"))
	mustEdit(t, s, hidden, nil)
	historyCall(t, s, "c1", "API_KEY=invisible go test")
	result := historyResult(t, s, "bash", "c1", "invisible")
	mustEdit(t, s, result, replacementText(t, "replacement"))
	historyResult(t, s, "history_search", "c2", "invisible")
	if _, err := s.AppendBashExecution(BashExecutionMessage{Command: "invisible", Output: "invisible", ExcludeFromContext: new(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendBashExecution(BashExecutionMessage{Command: "ls", Output: "main.go", ExitCode: new(1), Truncated: true}); err != nil {
		t.Fatal(err)
	}
	mustCompact(t, s, "summary", "", 1000)
	var records []HistoryRecord
	if err := walkHistory(t.Context(), s, "", func(r HistoryRecord) { records = append(records, r) }); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(records)
	if strings.Contains(string(raw), "invisible") || len(records) != 7 || records[1].Content != "API_KEY=[redacted] go test" || records[3].Content != "replacement" || !records[3].IsError || !records[3].Truncated || records[4].Content != "ls" || records[5].Content != "main.go" || !records[5].IsError || !records[5].Truncated || records[6].Role != "compaction" {
		t.Fatal(string(raw))
	}
}

func TestHistoryCredentialFiltering(t *testing.T) {
	for _, input := range []string{"Bearer invisible", "--password 'my invisible secret'", "https://user:invisible@example.com/", "-----BEGIN RSA PRIVATE KEY-----\ninvisible\n-----END RSA PRIVATE KEY-----", `{"access_token":"invisible"}`, "ghp_invisible123456789", "OPENAI_API_KEY=invisible", "export GITHUB_TOKEN=\"invisible\"", "Authorization: Bearer invisible"} {
		if got := redactHistory(input); strings.Contains(got, "invisible") {
			t.Errorf("not redacted: %q", got)
		}
	}
}

// Compare with the original, unconditionally applied rule sequence. A fast
// rejection must never change what is persisted in the search database.
func TestHistoryRedactionGuards(t *testing.T) {
	for _, input := range []string{
		"worker log: abc", "内存泄漏", "-----BEGIN PRIVATE KEY-----\nexample\n-----END PRIVATE KEY-----",
		"Bearer fake", "BASIC abc==", "sk-abcdefghijkl", "ghp_abcdefghijkl",
		"task-0001 sk-abcdefghijkl", "Ksk-abcdefghijkl", "baſic fake",
		"github_pat_abcdefghijkl", "xoxb-abcdefghijkl", "AKIA0123456789ABCDEF",
		"API_KEY=fake", "ACCESS-KEY=fake", "privateKey: fake", "PASSWD=fake",
		"--password fake", "--token fake", "--api-key fake", "--secret fake",
		"Authorization: Bearer fake", "Cookie: fake", "https://user:fake@example.org",
		"ſecret=fake", "API_KEY=fake", "token=https://a:fake@host",
	} {
		for _, text := range []string{input, strings.ToUpper(input), strings.Repeat("日志 ", 80) + input + " tail"} {
			want := historyPrivateKey.ReplaceAllString(text, historyMask)
			want = historyToken.ReplaceAllString(want, historyMask)
			want = historyURLAuth.ReplaceAllString(want, "$1"+historyMask+"@")
			want = historyCredential.ReplaceAllString(want, "$1"+historyMask)
			if got := redactHistory(text); got != want {
				t.Errorf("input %q: got %q, want %q", text, got, want)
			}
		}
	}
}
