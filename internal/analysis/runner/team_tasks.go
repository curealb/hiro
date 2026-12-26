package runner

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// TeamTask contains only material explicitly shared on this session's board.
type TeamTask struct {
	ID          string   `json:"id"`
	Subject     string   `json:"subject"`
	Description string   `json:"description,omitempty"`
	Status      string   `json:"status"`
	Owner       string   `json:"owner,omitempty"`
	DependsOn   []string `json:"dependsOn,omitempty"`
	Result      string   `json:"result,omitempty"`
}

// The caller holds agentTeam.mu for an entire operation, including checking
// dependencies and committing a claim. No second lock or worker call is needed.
type teamBoard struct {
	order []string
	tasks map[string]TeamTask
}

func (b *teamBoard) snapshot() []TeamTask {
	out := make([]TeamTask, len(b.order))
	for i, id := range b.order {
		out[i] = b.tasks[id]
		out[i].DependsOn = slices.Clone(out[i].DependsOn)
	}
	return out
}

func (b *teamBoard) release(id string) {
	for key, task := range b.tasks {
		if task.Owner == id && task.Status != "completed" {
			task.Owner, task.Status = "", "pending"
			b.tasks[key] = task
		}
	}
}

// Only the outgoing edges of id change. A new cycle must lead back to id.
func (b *teamBoard) checkDependencies(id string, deps []string) error {
	if len(deps) > 32 {
		return errors.New("a task can depend on at most 32 tasks")
	}
	seen := make(map[string]bool)
	var reachesID func(string) bool
	reachesID = func(other string) bool {
		if other == id {
			return true
		}
		if seen[other] {
			return false
		}
		seen[other] = true
		return slices.ContainsFunc(b.tasks[other].DependsOn, reachesID)
	}
	for i, dep := range deps {
		if _, ok := b.tasks[dep]; !ok {
			return fmt.Errorf("unknown dependency %q", dep)
		}
		if slices.Contains(deps[:i], dep) || reachesID(dep) {
			return fmt.Errorf("duplicate or circular dependency %q", dep)
		}
	}
	return nil
}

func (b *teamBoard) run(name, actor string, a arguments, members map[string]*teamMember) (string, error) {
	if actor != leadID && members[actor] == nil {
		return "", errors.New("unknown team member")
	}
	task, exists := b.tasks[a.ID]
	switch name {
	case "task_list":
		list := b.snapshot()
		for i := range list {
			list[i].Description, list[i].Result = "", ""
		}
		return memberJSON(list)
	case "task_get", "task_update":
		if !exists {
			return "", errors.New("unknown task ID")
		}
		if name == "task_get" {
			return memberJSON(task)
		}
		if err := b.update(&task, actor, a, members); err != nil {
			return "", err
		}
	case "task_create":
		if len(b.order) >= 256 {
			return "", errors.New("task limit reached (256)")
		}
		task = TeamTask{
			ID:          fmt.Sprintf("task-%d", len(b.order)+1),
			Status:      "pending",
			Subject:     strings.TrimSpace(a.Subject),
			Description: strings.TrimSpace(a.Description),
		}
		if task.Subject == "" || len(task.Subject) > 512 || len(task.Description) > 8192 {
			return "", errors.New("subject must contain 1 to 512 bytes and description at most 8192 bytes")
		}
		if err := b.checkDependencies(task.ID, a.DependsOn); err != nil {
			return "", err
		}
		task.DependsOn = slices.Clone(a.DependsOn)
		if b.tasks == nil {
			b.tasks = make(map[string]TeamTask)
		}
		b.order = append(b.order, task.ID)
	default:
		return "", errors.New("unknown task tool")
	}
	b.tasks[task.ID] = task
	return memberJSON(task)
}

// Validate a private copy so a failed claim cannot leave a partial update.
func (b *teamBoard) update(task *TeamTask, actor string, a arguments, members map[string]*teamMember) error {
	if task.Status == "completed" {
		return errors.New("completed tasks are final")
	}
	if actor != leadID && task.Owner != "" && task.Owner != actor {
		return fmt.Errorf("task already assigned to %s", task.Owner)
	}
	if a.DependsOn != nil {
		if actor != leadID || task.Status != "pending" {
			return errors.New("only the parent can change dependencies on a pending task")
		}
		if err := b.checkDependencies(task.ID, a.DependsOn); err != nil {
			return err
		}
		task.DependsOn = slices.Clone(a.DependsOn)
	}
	if a.Owner != "" {
		if a.Owner != leadID && members[a.Owner] == nil {
			return errors.New("unknown task owner")
		}
		if actor != leadID && a.Owner != actor {
			return errors.New("only the parent can assign another owner")
		}
		// A worker claiming by owner alone must pass the same readiness
		// check as a status-based claim. Only the lead can reserve work.
		if actor != leadID && a.Status == "" {
			a.Status = "in_progress"
		}
		if task.Status == "in_progress" && task.Owner != a.Owner {
			return errors.New("release the in-progress task before reassigning it")
		}
		task.Owner = a.Owner
	}
	if a.Result != "" && (a.Status != "completed" || len(a.Result) > 8192) {
		return errors.New("provide result only on completion, up to 8192 bytes")
	}
	switch a.Status {
	case "":
		if a.Owner == "" && a.DependsOn == nil {
			return errors.New("task_update requires status, owner or dependsOn")
		}
		return nil
	case "pending":
		task.Owner = ""
		if actor == leadID {
			task.Owner = a.Owner
		}
	case "in_progress":
		for _, dep := range task.DependsOn {
			if b.tasks[dep].Status != "completed" {
				return fmt.Errorf("task blocked by %s", dep)
			}
		}
		if task.Owner == "" {
			task.Owner = actor
		}
	case "completed":
		if task.Status != "in_progress" {
			return errors.New("claim the task with status in_progress before completing it")
		}
		task.Result = strings.TrimSpace(a.Result)
	default:
		return errors.New("status must be pending, in_progress or completed")
	}
	task.Status = a.Status
	return nil
}
