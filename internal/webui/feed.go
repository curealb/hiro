package webui

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/analysis/runner"
)

// Publish only display data. In particular, do not marshal provider configs,
// hidden system messages, thinking signatures or tool-private metadata.
type message struct {
	Attached string  `json:"attached,omitempty"`
	Role     string  `json:"role"`
	Text     string  `json:"text,omitempty"`
	Thinking string  `json:"thinking,omitempty"`
	Calls    []call  `json:"calls,omitempty"`
	Result   *result `json:"result,omitempty"`
	Error    string  `json:"error,omitempty"`
	Aborted  bool    `json:"aborted,omitempty"`
	Tokens   int     `json:"tokens,omitempty"`
}

type call struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
}

type result struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Output   string `json:"output"`
	Failed   bool   `json:"failed,omitempty"`
	Duration *int64 `json:"duration,omitempty"`
	Running  bool   `json:"running,omitempty"`
}

func display(m agent.AgentMessage) message {
	switch {
	case m.User != nil:
		var text string
		switch content := m.User.Content.(type) {
		case ai.UserText:
			text = string(content)
		case ai.UserContentBlocks:
			text = ai.ContentText(content)
		}
		body, attached := splitAttachments(text)
		return message{Role: "user", Text: body, Attached: attached}
	case m.Assistant != nil:
		reply := m.Assistant.Observe()
		out := message{Role: "assistant", Text: ai.ContentText(reply.Content), Error: reply.ErrorMessage, Aborted: reply.StopReason == ai.StopReasonAborted}
		if reply.Usage != nil {
			out.Tokens = reply.Usage.TotalTokens
		}
		for _, block := range reply.Content {
			switch v := block.(type) {
			case ai.ThinkingContent:
				if !v.Redacted {
					out.Thinking += v.Thinking
				}
			case ai.ToolCall:
				raw, err := v.ArgumentsJSON()
				if err != nil {
					out.Error = err.Error()
					continue
				}
				out.Calls = append(out.Calls, call{v.ID, v.Name, raw})
			}
		}
		return out
	case m.ToolResult != nil:
		v := m.ToolResult
		return message{Role: "tool", Result: &result{ID: v.ToolCallID, Name: v.ToolName, Output: v.Text(), Failed: v.IsError, Duration: v.DurationMs}}
	}
	return message{}
}

func transcript(history []agent.AgentMessage) []message {
	rows := make([]message, 0, len(history))
	for _, m := range history {
		if row := display(m); row.Role != "" {
			rows = append(rows, row)
		}
	}
	return rows
}

type status struct {
	Mode            string          `json:"mode"`
	Permission      string          `json:"permission"`
	TaskRevision    uint64          `json:"taskRevision"`
	HistoryRevision uint64          `json:"historyRevision"`
	ModelRevision   uint64          `json:"modelRevision"`
	PluginRevision  uint64          `json:"pluginRevision"`
	Settings        sessionSettings `json:"settings"`
	Workspaces      []workspace     `json:"workspaces"`
	SessionID       string          `json:"sessionId"`
	CWD             string          `json:"cwd"`
	Name            string          `json:"name"`
	Model           model           `json:"model"`
	Busy            string          `json:"busy"`
	Modified        int64           `json:"modified,omitempty"`
	Error           string          `json:"error,omitempty"`
	Notice          string          `json:"notice,omitempty"`
	NoticeKind      string          `json:"noticeKind,omitempty"`
	Command         string          `json:"command,omitempty"`
}

// Completed messages are immutable. Each subscriber tracks its own prefix;
// changes coalesce while the network is slow. A reconnect starts at zero.
type feed struct {
	status
	changed          chan struct{}
	generation       uint64
	agentRevision    uint64
	codingAgents     []runner.MemberInfo
	codingTeam       *runner.TeamState
	analysisTeam     *runner.TeamSnapshot
	analysisRevision uint64
	history          []message
	text, thinking   strings.Builder
	tools            map[string]result
}

type cursor struct {
	analysisRevision uint64
	generation       uint64
	agentRevision    uint64
	count            int
}

type frame struct {
	CodingTeam   *runner.TeamState    `json:"codingTeam,omitempty"`
	AnalysisTeam *runner.TeamSnapshot `json:"analysisTeam,omitempty"`
	status
	From         int                 `json:"from"`
	Messages     []message           `json:"messages"`
	Partial      *message            `json:"partial,omitempty"`
	Tools        map[string]result   `json:"tools,omitempty"`
	Dialog       *dialog             `json:"dialog,omitempty"`
	CodingAgents []runner.MemberInfo `json:"codingAgents,omitzero"`
}

func (a *app) snapshot(c *cursor) (frame, <-chan struct{}) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c.generation != a.generation {
		c.generation, c.count = a.generation, 0
	}
	update := frame{status: a.status, From: c.count, Messages: slices.Clone(a.history[c.count:]), Tools: maps.Clone(a.tools)}
	// Child answers can be large. Send a replacement snapshot only when
	// one changed, including an explicit empty array on session changes.
	if c.agentRevision != a.agentRevision {
		c.agentRevision = a.agentRevision
		update.CodingAgents = a.codingAgents
		update.CodingTeam = a.codingTeam
	}
	if c.analysisRevision != a.analysisRevision {
		c.analysisRevision = a.analysisRevision
		update.AnalysisTeam = a.analysisTeam
	}
	c.count = len(a.history)
	if a.text.Len()+a.thinking.Len() != 0 {
		update.Partial = &message{Role: "assistant", Text: a.text.String(), Thinking: a.thinking.String()}
	}
	if len(a.pending) != 0 {
		update.Dialog = a.pending[0]
	}
	return update, a.changed
}

func (f *feed) signal() {
	close(f.changed)
	f.changed = make(chan struct{})
}

func (f *feed) reset(history []message) {
	f.generation++
	f.setCodingAgents(nil)
	f.setAnalysisTeam(runner.TeamSnapshot{})
	f.Modified = 0
	f.history = history
	f.tools = make(map[string]result)
	f.text.Reset()
	f.thinking.Reset()
}

func (f *feed) setAnalysisTeam(team runner.TeamSnapshot) {
	f.analysisRevision++
	if team.CurrentAgentIDs == nil {
		team.CurrentAgentIDs = []string{}
	}
	if team.Agents == nil {
		team.Agents = []runner.MemberInfo{}
	}
	if team.Messages == nil {
		team.Messages = []runner.TeamMessage{}
	}
	if team.Tasks == nil {
		team.Tasks = []runner.TeamTask{}
	}
	f.analysisTeam = &team
}

func (f *feed) setCodingAgents(members []runner.MemberInfo) {
	f.agentRevision++
	f.codingTeam = nil
	f.codingAgents = append([]runner.MemberInfo{}, members...)
}

func (f *feed) observe(ev agent.AgentEvent) {
	switch e := ev.(type) {
	case agent.MessageUpdateEvent:
		switch d := e.AssistantMessageEvent.(type) {
		case ai.TextDeltaEvent:
			f.text.WriteString(d.Delta)
		case ai.ThinkingDeltaEvent:
			f.thinking.WriteString(d.Delta)
		default:
			return
		}
	case agent.MessageEndEvent:
		row := display(e.Message)
		if row.Role == "assistant" {
			f.text.Reset()
			f.thinking.Reset()
		}
		if row.Result != nil {
			delete(f.tools, row.Result.ID)
		}
		if row.Role != "" {
			f.history = append(f.history, row)
			f.Modified = time.Now().UnixMilli()
		}
	case agent.ToolExecutionStartEvent:
		f.tools[e.ToolCallID] = result{ID: e.ToolCallID, Name: e.ToolName, Running: true}
	case agent.ToolExecutionUpdateEvent:
		f.tools[e.ToolCallID] = result{ID: e.ToolCallID, Name: e.ToolName, Running: true, Output: e.PartialResult.Text()}
	case agent.ToolExecutionEndEvent:
		f.tools[e.ToolCallID] = result{ID: e.ToolCallID, Name: e.ToolName, Output: e.Result.Text(), Failed: e.IsError, Duration: e.DurationMs}
	case agent.AgentSettledEvent:
		clear(f.tools)
		f.text.Reset()
		f.thinking.Reset()
	case agent.AutoRetryStartEvent:
		f.Notice, f.NoticeKind = e.ErrorMessage, "warning"
	case agent.AutoRetryEndEvent:
		f.Notice, f.NoticeKind = "", ""
	case agent.SessionInfoChangedEvent:
		f.Name = e.Name
	default:
		return
	}
	f.signal()
}
