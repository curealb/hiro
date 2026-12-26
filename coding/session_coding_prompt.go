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
	announced []string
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
		// A search result already explains the new declarations. Do not
		// rewrite the user's earlier message on every discovery.
		addedOnly := !n.restored && len(names) > len(n.names) && !slices.ContainsFunc(n.names, func(name string) bool {
			_, ok := slices.BinarySearch(names, name)
			return !ok
		})
		discovered := false
		for i, m := range slices.Backward(messages) {
			if result, ok := m.(ai.ToolResultMessage); ok && result.ToolName == "tool_search" && !result.IsError {
				discovered = true
			}
			if user, ok := m.(ai.UserMessage); ok {
				if !discovered || !addedOnly {
					n.anchor, n.timestamp, n.announced = i+1, user.Timestamp, names
				}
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
	data, _ := json.Marshal(n.announced)
	text := "[hiro tool update] Current tools: " + string(data) +
		". Use this request's tool definitions. Earlier claims about available tools may be outdated. [/hiro tool update]\n\n"
	return prefixCodingUser(messages, user, n.anchor-1, text)
}

// Interactive commands are local. Tell the model about /plan without
// changing the persisted question or a user's custom system prompt.
func projectCLIPlan(messages []ai.Message) []ai.Message {
	for i, m := range slices.Backward(messages) {
		if user, ok := m.(ai.UserMessage); ok {
			return prefixCodingUser(messages, user, i, "[hiro] Read-only Plan Mode is active. Use exit_plan_mode with the full Markdown plan for approval. Discover it through tool_search if needed.\n\n")
		}
	}
	return messages
}

func prefixCodingUser(messages []ai.Message, user ai.UserMessage, index int, text string) []ai.Message {
	switch body := user.Content.(type) {
	case ai.UserText:
		user.Content = ai.UserText(text + string(body))
	case ai.UserContentBlocks:
		user.Content = slices.Concat(ai.UserContentBlocks{ai.TextContent{Text: text}}, body)
	default:
		return messages
	}
	out := slices.Clone(messages)
	out[index] = user
	return out
}
