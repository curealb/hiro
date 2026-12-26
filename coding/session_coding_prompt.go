package coding

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding/extension"
)

// The schema carries full usage examples even with a custom system prompt.
// Keep the ordinary prompt short. Its renderer selects snippets and rules
// only for tools actually declared in this turn.
func codingToolDefinition(tool agent.AgentTool) extension.ToolDefinition {
	def := builtinToolDefinition(tool)
	summary, _, _ := strings.Cut(def.Description, ". ")
	def.PromptSnippet = strings.TrimSuffix(summary, ".")
	switch def.Name {
	case "spawn_agent":
		def.PromptGuidelines = append(def.PromptGuidelines,
			"For requested delegation, use spawn_agent directly. For parallel work, send one call per independent task before waiting, within available slots. A mock test is not a live delegation.")
	case "wait_agent":
		def.PromptGuidelines = append(def.PromptGuidelines,
			"Collect each assigned agent's result with wait_agent in this turn. Report failures or timeouts accurately.")
	}
	return def
}

// Only the parent agent loop updates this state. Reconfiguration happens
// while idle. The notice belongs to one user message in the provider view,
// never to the chat log, system prompt override or a tool result.
type codingToolNotice struct {
	restored  bool
	names     []string
	anchor    int // one-based index into the projected transcript
	timestamp int64
}

func (n *codingToolNotice) project(messages []ai.Message) []ai.Message {
	// Use the post-extension, post-visibility declarations. A schema change
	// (e.g. switching the Bash sandbox) can reorder tools without adding any.
	tools := ai.BorrowedCurrentTools(messages)
	names := make([]string, len(tools))
	for i, t := range tools {
		names[i] = t.Name
	}
	slices.Sort(names)
	if n.names == nil && !n.restored {
		n.names = names
		return messages
	}
	if n.restored || !slices.Equal(n.names, names) {
		for i, m := range slices.Backward(messages) {
			if user, ok := m.(ai.UserMessage); ok {
				n.anchor, n.timestamp = i+1, user.Timestamp
				n.names, n.restored = names, false
				break
			}
		}
	}
	// Replay the same prefix for subsequent tool calls. Never move an old
	// notice onto a different message after compaction or a branch switch.
	if n.anchor == 0 || n.anchor > len(messages) {
		return messages
	}
	user, ok := messages[n.anchor-1].(ai.UserMessage)
	if !ok || user.Timestamp != n.timestamp {
		return messages
	}
	data, _ := json.Marshal(n.names)
	text := "[hiro tool update] Current tools: " + string(data) +
		". Use this request's tool definitions. Earlier claims about available tools may be outdated. [/hiro tool update]\n\n"
	switch body := user.Content.(type) {
	case ai.UserText:
		user.Content = ai.UserText(text + string(body))
	case ai.UserContentBlocks:
		user.Content = slices.Concat(ai.UserContentBlocks{ai.TextContent{Text: text}}, body)
	default:
		return messages
	}
	out := slices.Clone(messages)
	out[n.anchor-1] = user
	return out
}
