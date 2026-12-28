package webui

import (
	"crypto/rand"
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
	Timestamp          int64             `json:"timestamp,omitempty"`
	Images             []attachmentImage `json:"images,omitempty"`
	Output             string            `json:"output,omitempty"`
	ExitCode           *int              `json:"exitCode,omitempty"`
	Truncated          bool              `json:"truncated,omitempty"`
	ExcludeFromContext bool              `json:"excludeFromContext,omitempty"`
	Attached           string            `json:"attached,omitempty"`
	Role               string            `json:"role"`
	Text               string            `json:"text,omitempty"`
	Thinking           string            `json:"thinking,omitempty"`
	Calls              []call            `json:"calls,omitempty"`
	Result             *result           `json:"result,omitempty"`
	Error              string            `json:"error,omitempty"`
	Aborted            bool              `json:"aborted,omitempty"`
	Tokens             int               `json:"tokens,omitempty"`
	Before             int               `json:"before,omitempty"`
	After              int               `json:"after,omitempty"`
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
		var images []attachmentImage
		switch content := m.User.Content.(type) {
		case ai.UserText:
			text = string(content)
		case ai.UserContentBlocks:
			text = ai.ContentText(content)
			for _, block := range content {
				if img, ok := block.(ai.ImageContent); ok {
					images = append(images, attachmentImage{data: img.Data})
				}
			}
		}
		body, attached := splitAttachments(text)
		return message{Role: "user", Timestamp: m.User.Timestamp, Text: body, Attached: describeAttachments(attached, images), Images: images}
	case m.Assistant != nil:
		reply := m.Assistant.Observe()
		out := message{Role: "assistant", Timestamp: reply.Timestamp, Text: ai.ContentText(reply.Content), Error: reply.ErrorMessage, Aborted: reply.StopReason == ai.StopReasonAborted}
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
	case m.Role() == agent.RoleBashExecution:
		row := message{Role: agent.RoleBashExecution}
		row.Text, _ = m.Custom["command"].(string)
		row.Output, _ = m.Custom["output"].(string)
		row.Aborted, _ = m.Custom["cancelled"].(bool)
		row.Truncated, _ = m.Custom["truncated"].(bool)
		row.ExcludeFromContext, _ = m.Custom["excludeFromContext"].(bool)
		if code, ok := m.Custom["exitCode"].(float64); ok {
			row.ExitCode = new(int(code))
		}
		return row
	case m.Role() == agent.RoleCompactionSummary || m.Role() == agent.RoleBranchSummary:
		// Only the public summary survives rebind. Other custom message
		// fields can hold private hook details or hidden system text.
		summary, _ := m.Custom["summary"].(string)
		before, _ := m.Custom["tokensBefore"].(int)
		if n, ok := m.Custom["tokensBefore"].(float64); ok {
			before = int(n)
		}
		return message{Role: m.Role(), Text: summary, Before: before}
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
	Mode              string          `json:"mode"`
	Permission        string          `json:"permission"`
	PendingPermission string          `json:"pendingPermission,omitempty"`
	TaskRevision      uint64          `json:"taskRevision"`
	HistoryRevision   uint64          `json:"historyRevision"`
	ModelRevision     uint64          `json:"modelRevision"`
	PluginRevision    uint64          `json:"pluginRevision"`
	Settings          sessionSettings `json:"settings"`
	Workspaces        []workspace     `json:"workspaces"`
	SessionID         string          `json:"sessionId"`
	TranscriptID      string          `json:"transcriptId"`
	CWD               string          `json:"cwd"`
	Name              string          `json:"name"`
	Model             model           `json:"model"`
	RunID             string          `json:"runId,omitempty"`
	Busy              string          `json:"busy"`
	Modified          int64           `json:"modified,omitempty"`
	Error             string          `json:"error,omitempty"`
	Notice            string          `json:"notice,omitempty"`
	NoticeKind        string          `json:"noticeKind,omitempty"`
	Command           string          `json:"command,omitempty"`
}

// Completed messages are immutable. Each subscriber tracks its own prefix;
// changes coalesce while the network is slow. A reconnect starts at zero.
type feed struct {
	status
	changed          chan struct{}
	agentRevision    uint64
	codingAgents     []runner.MemberInfo
	codingTeam       *runner.TeamState
	analysisTeam     *runner.TeamSnapshot
	analysisRevision uint64
	history          []message
	bash             *message
	queued           []queuedInput
	text, thinking   strings.Builder
	tools            map[string]result
	compaction       *compactionProgress
	compactAborted   bool
}

type cursor struct {
	analysisRevision uint64
	transcriptID     string
	agentRevision    uint64
	count            int
}

type frame struct {
	Compaction   *compactionProgress  `json:"compaction,omitempty"`
	CodingTeam   *runner.TeamState    `json:"codingTeam,omitempty"`
	AnalysisTeam *runner.TeamSnapshot `json:"analysisTeam,omitempty"`
	status
	From         int                 `json:"from"`
	Messages     []message           `json:"messages"`
	Queued       []queueItem         `json:"queued,omitempty"`
	Partial      *message            `json:"partial,omitempty"`
	Tools        map[string]result   `json:"tools,omitempty"`
	Dialog       *dialog             `json:"dialog,omitempty"`
	CodingAgents []runner.MemberInfo `json:"codingAgents,omitzero"`
}

func (a *app) snapshot(c *cursor) (frame, <-chan struct{}) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c.transcriptID != a.TranscriptID {
		c.transcriptID, c.count = a.TranscriptID, 0
	}
	update := frame{status: a.status, From: c.count, Messages: slices.Clone(a.history[c.count:]), Tools: maps.Clone(a.tools)}
	if a.compaction != nil {
		progress := *a.compaction
		progress.Seconds = int(time.Since(progress.started).Seconds())
		progress.Tokens = a.session.CompactionStreamedTokens()
		update.Compaction = &progress
	}
	for _, q := range a.queued {
		update.Queued = append(update.Queued, q.queueItem)
	}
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
	if a.bash != nil {
		row := *a.bash
		update.Partial = &row
	} else if a.text.Len()+a.thinking.Len() != 0 {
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

// A branch change can replace the whole transcript without changing session ID.
// Ordinary appends keep the same ID so incremental updates and drafts survive.
func (f *feed) replaceHistory(history []message) {
	f.TranscriptID = rand.Text()
	f.history = history
}

func (f *feed) reset(history []message) {
	f.replaceHistory(history)
	f.compaction, f.compactAborted = nil, false
	f.setCodingAgents(nil)
	f.setAnalysisTeam(runner.TeamSnapshot{})
	f.Modified = 0
	f.bash = nil
	f.queued = nil
	f.RunID = ""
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
	case agent.MessageStartEvent:
		if e.Message.User == nil || len(f.queued) == 0 {
			return
		}
		for i, q := range f.queued {
			if q.user == e.Message.Identity() {
				f.queued = slices.Delete(f.queued, i, i+1)
				break
			}
		}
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
	case agent.CompactionStartEvent:
		f.compaction = &compactionProgress{ID: rand.Text(), Reason: e.Reason, started: time.Now()}
		f.compactAborted = false
	case agent.CompactionEndEvent:
		f.compaction, f.compactAborted = nil, e.Aborted
		switch {
		case e.Aborted:
			f.Notice, f.NoticeKind = "已取消上下文压缩", "info"
		case e.HasResult:
			f.history = append(f.history, message{Role: agent.RoleCompactionSummary, Text: e.Summary, Before: e.TokensBefore, After: e.EstimatedTokensAfter})
			f.Modified = time.Now().UnixMilli()
		case e.ErrorMessage != "":
			f.Error = e.ErrorMessage
		}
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
