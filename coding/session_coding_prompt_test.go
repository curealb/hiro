package coding

import (
	"slices"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/analysis"
)

func TestCodingToolPromptSelection(t *testing.T) {
	s, err := NewSession(newTestServices(t), SessionOptions{Model: fakeModel()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg := analysis.DefaultCodingConfig()
	cfg.Tools = analysis.CodingToolNames()
	if err := s.ConfigureCodingTools(cfg, nil, nil); err != nil {
		t.Fatal(err)
	}
	opts := s.GetSystemPromptOptions()
	for _, name := range cfg.Tools {
		summary := opts.ToolSnippets[name]
		if !slices.Contains(opts.SelectedTools, name) || summary == "" || strings.ContainsAny(summary, "\n{}") {
			t.Errorf("%s missing or unsuitable summary %q", name, summary)
		}
	}
	if strings.Contains(opts.ToolSnippets["load_skill"], "builtin:") {
		t.Fatal("skill catalog duplicated in system prompt")
	}
	guide := strings.Join(opts.ToolGuidelines["spawn_agent"], " ")
	if !strings.Contains(guide, "parallel") {
		t.Fatal(guide)
	}
}

func TestCodingToolNotice(t *testing.T) {
	const marker = "[hiro tool update]"
	user := ai.UserMessage{Content: ai.UserText("first question"), Timestamp: 1}
	first := []ai.Message{ai.SystemMessage{ToolsAdded: []ai.ToolSchema{{Name: "read"}, {Name: "spawn_agent"}}}, user}
	var n codingToolNotice
	if got := n.project(first); got[1] != user {
		t.Fatal("unexpected update for a fresh chat")
	}

	// An old reply may say delegation is impossible even though the most
	// recent recorded declaration already includes spawn_agent.
	n = codingToolNotice{restored: true}
	projected := n.project(first)
	text := string(projected[1].(ai.UserMessage).Content.(ai.UserText))
	if !strings.HasPrefix(text, marker) || !strings.Contains(text, "spawn_agent") || first[1] != user {
		t.Fatalf("restore changed original or missed current tools: %s", text)
	}
	later := ai.UserMessage{Content: ai.UserText("next"), Timestamp: 2}
	same := append(first, ai.SystemMessage{ToolsRemoved: []ai.ToolReference{{Name: "read"}}, ToolsAdded: []ai.ToolSchema{{Name: "read", Description: "revised"}}}, later)
	if got := n.project(same); got[1] != projected[1] || got[3] != later {
		t.Fatal("a schema-only change moved or duplicated the notice")
	}
	image := ai.ImageContent{Data: "data", MimeType: "image/png"}
	blocks := ai.UserContentBlocks{image, ai.TextContent{Text: "question"}}
	disabled := append(same, ai.SystemMessage{ToolsRemoved: []ai.ToolReference{{Name: "spawn_agent"}, {Name: "read"}}}, ai.UserMessage{Content: blocks, Timestamp: 3})
	out := n.project(disabled)
	content := out[5].(ai.UserMessage).Content.(ai.UserContentBlocks)
	if len(content) != 3 || content[1].(ai.ImageContent).Data != "data" || ai.ContentText(blocks) != "question" || out[1] != user {
		t.Fatal("notice changed a prior message or the original content")
	}
	if !strings.Contains(ai.ContentText(content), marker) || strings.Contains(ai.ContentText(content), "spawn_agent") {
		t.Fatal(ai.ContentText(content))
	}
	// A compaction may reuse the original message index for a new question.
	disabled[5] = later
	if n.project(disabled)[5] != later {
		t.Fatal("stale notice moved after compaction")
	}
}
