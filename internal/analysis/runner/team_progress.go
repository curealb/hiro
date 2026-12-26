package runner

import (
	"cmp"
	"maps"
	"slices"
)

// TeamState is the local user's view. No model tool returns this snapshot:
// workers see only the contents of their own mailbox.
type TeamState struct {
	Messages        []TeamMessage `json:"messages"`
	Tasks           []TeamTask    `json:"tasks"`
	Unread          int           `json:"unread"`
	CurrentAgentIDs []string      `json:"currentAgentIds"`
}

type TeamSnapshot struct {
	SessionID string       `json:"sessionId"`
	Agents    []MemberInfo `json:"agents"`
	TeamState
}

type teamObserver interface{ TeamProgress(TeamSnapshot) }

func (s *Session) TeamSnapshot() TeamSnapshot {
	s.team.mu.Lock()
	defer s.team.mu.Unlock()
	return s.team.snapshot(s.ID)
}

func (t *agentTeam) snapshot(id string) TeamSnapshot {
	out := TeamSnapshot{SessionID: id, Agents: t.memberInfos()}
	out.CurrentAgentIDs = []string{}
	for _, a := range out.Agents {
		if t.members[a.ID].current {
			out.CurrentAgentIDs = append(out.CurrentAgentIDs, a.ID)
		}
	}
	out.Messages = make([]TeamMessage, len(t.mail.log))
	for i, d := range t.mail.log {
		out.Messages[i] = d.TeamMessage
	}
	out.Tasks = t.board.snapshot()
	out.Unread = t.mail.unread(leadID)
	return out
}

func (t *agentTeam) memberInfos() []MemberInfo {
	list := make([]MemberInfo, 0, len(t.members))
	// IDs are agent-N without leading zeros. Length first keeps agent-10
	// after agent-9, even if earlier agents have been closed.
	ids := slices.SortedFunc(maps.Keys(t.members), func(a, b string) int {
		return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
	})
	for _, id := range ids {
		m := t.members[id]
		item := m.info
		item.Task, item.Turns = m.task, m.turns
		item.Unread = t.mail.unread(id)
		list = append(list, item)
	}
	return list
}
