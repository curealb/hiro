package webui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
	"github.com/Pi-in-Go/PiG/internal/sessionentry"
)

type branchNode struct {
	ID     string `json:"id"`
	Parent string `json:"parent,omitempty"`
	Role   string `json:"role"`
	Text   string `json:"text"`
	Label  string `json:"label,omitempty"`
	Depth  int    `json:"depth"`
}

type branchTree struct {
	Revision uint64       `json:"revision"`
	LeafID   string       `json:"leafId"`
	Current  string       `json:"current"`
	Nodes    []branchNode `json:"nodes"`
}

func branchLeaf(s *codingagent.Session) string {
	if leaf := s.GetLeafID(); leaf != nil {
		return *leaf
	}
	return ""
}

// Never return raw log entries, hidden prompts, thinking, or attachment bodies.
func branchPreview(entry codingagent.SessionEntry) (role, text string, err error) {
	switch entry.Base().Type {
	case "branch_summary", "compaction":
		switch e := entry.(type) {
		case codingagent.BranchSummaryEntry:
			text = e.Summary
		case codingagent.CompactionEntry:
			text = e.Summary
		}
		return entry.Base().Type, fmt.Sprintf("%.160s", strings.TrimSpace(text)), nil
	case "message":
		m, ok, err := sessionentry.AsMessage(entry)
		if err != nil || !ok {
			return "", "", err
		}
		row := display(m.Message)
		switch row.Role {
		case "assistant":
			if row.Text == "" && len(row.Calls) > 0 {
				row.Text = row.Calls[0].Name
			}
		case "tool":
			row.Text = row.Result.Name
		case "user", "bashExecution":
		default:
			return "", "", nil
		}
		return row.Role, fmt.Sprintf("%.160s", strings.TrimSpace(row.Text)), nil
	}
	return "", "", nil
}

func (a *app) branches(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	if a.Busy != "" || r.Header.Get("X-Hiro-Session") != a.SessionID {
		a.mu.Unlock()
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	log := a.session.Inner()
	a.mu.Unlock()

	tree := branchTree{Revision: log.Revision(), LeafID: branchLeaf(log), Nodes: []branchNode{}}
	// Indent only at forks. A long linear conversation stays readable.
	seen := make(map[string]bool)
	var walk func([]*codingagent.SessionTreeNode, string, int) error
	walk = func(nodes []*codingagent.SessionTreeNode, parent string, depth int) error {
		if len(nodes) > 1 && parent != "" {
			depth++
		}
		for _, n := range nodes {
			if err := r.Context().Err(); err != nil {
				return err
			}
			id := n.Entry.Base().ID
			if seen[id] {
				continue
			}
			seen[id] = true
			role, text, err := branchPreview(n.Entry)
			if err != nil {
				return err
			}
			next := parent
			if role != "" {
				tree.Nodes = append(tree.Nodes, branchNode{id, parent, role, text, n.Label, depth})
				next = id
			}
			if id == tree.LeafID {
				tree.Current = next
			}
			if err := walk(n.Children, next, depth); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(codingagent.HandleReads{Session: log}.GetTree(), "", 0); err != nil || log.Revision() != tree.Revision {
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, tree)
}

type branchChange struct {
	Action       string `json:"action"`
	Revision     uint64 `json:"revision"`
	LeafID       string `json:"leafId"`
	EntryID      string `json:"entryId"`
	Label        string `json:"label"`
	Summarize    bool   `json:"summarize"`
	Instructions string `json:"instructions"`
}

func (a *app) changeBranch(w http.ResponseWriter, r *http.Request) {
	var in branchChange
	if !decode(w, r, &in) {
		return
	}
	id := r.Header.Get("X-Hiro-Session")
	if id == "" {
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	// Send the previous prompt to the initiating editor only, after the actual
	// session change. Other tabs receive the new transcript through the feed.
	var response struct {
		SessionID string `json:"sessionId"`
		Draft     string `json:"draft,omitempty"`
	}
	done := make(chan error, 1)
	op := "branches"
	if in.Action == "navigate" && in.Summarize {
		op = "branchSummary"
	}
	err := a.startOperation(id, op, func(ctx context.Context, s *coding.Session) error {
		log := s.Inner()
		if log.Revision() != in.Revision || branchLeaf(log) != in.LeafID {
			return errBusy
		}
		draft, err := a.applyBranch(ctx, s, in)
		active := a.rt.Session()
		response.SessionID = active.ID()
		response.Draft, _ = splitAttachments(draft)
		// A navigation changes the active transcript in place, unlike a fork
		// which rebinds the runtime. Reconcile even after a post-move hook error.
		if active == s && log.Revision() == in.Revision {
			return err
		}
		var history []message
		if active == s && in.Action == "navigate" {
			history = transcript(s.Messages())
		}
		plugins := describePlugins(active)
		a.mu.Lock()
		defer a.mu.Unlock()
		if history != nil {
			a.replaceHistory(history)
		}
		a.plugins = plugins
		a.PluginRevision++
		a.HistoryRevision++
		a.Name = active.SessionName()
		a.refreshSessionInfo(active)
		return err
	}, done)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	select {
	case err := <-done:
		if errors.Is(err, errBusy) {
			http.Error(w, err.Error(), http.StatusConflict)
		} else if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
		} else {
			writeJSON(w, response)
		}
	case <-r.Context().Done():
	}
}

func (a *app) applyBranch(ctx context.Context, s *coding.Session, in branchChange) (string, error) {
	log := s.Inner()
	if in.Action == "clone" {
		if in.LeafID == "" {
			return "", errors.New("当前会话没有可复制的内容")
		}
		in.EntryID = in.LeafID
	} else {
		entry, ok := log.GetEntry(in.EntryID)
		if !ok {
			return "", errors.New("未找到所选节点")
		}
		if role, _, err := branchPreview(entry); err != nil || role == "" {
			return "", errors.New("无法选择此节点")
		}
	}
	switch in.Action {
	case "clone", "fork":
		options := &extension.ForkOptions{Position: "before"}
		if in.Action == "clone" {
			options.Position = "at"
		}
		if err := s.ValidateFork(in.EntryID, options.Position); err != nil {
			return "", err
		}
		result, err := a.rt.Fork(ctx, in.EntryID, options)
		if err != nil {
			return "", err
		}
		if result.Cancelled {
			return "", errors.New("已取消创建新会话")
		}
		if result.SelectedText != nil {
			return *result.SelectedText, nil
		}
		return "", nil
	case "navigate":
		result, err := s.NavigateTree(ctx, in.EntryID, coding.NavigateTreeOptions{
			Summarize: in.Summarize, CustomInstructions: in.Instructions,
		})
		if result.Cancelled {
			return "", errors.New("已取消切换分支")
		}
		return result.EditorText, err
	case "label":
		label := strings.TrimSpace(in.Label)
		if utf8.RuneCountInString(label) > 100 {
			return "", errors.New("标签最多 100 个字符")
		}
		var value *string
		if label != "" {
			value = &label
		}
		_, err := log.AppendLabelChange(in.EntryID, value)
		return "", err
	default:
		return "", errors.New("未知分支操作")
	}
}
