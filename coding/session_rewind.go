package coding

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// RewindPoint describes one successful local file mutation. The opaque token
// binds the preview to both its selected point and the current history tip.
type RewindPoint struct {
	Token   string `json:"token"`
	Path    string `json:"path"`
	Created bool   `json:"created"`
}

func (s *Session) RewindPoints() []RewindPoint {
	_, h := s.liveEditGuard()
	points := h.Checkpoints()
	out := make([]RewindPoint, 0, len(points))
	for _, cp := range points {
		for _, b := range cp.Files {
			path, err := filepath.Rel(s.CWD(), b.Path)
			if err != nil || !filepath.IsLocal(path) {
				path = b.Path
			}
			out = append(out, RewindPoint{cp.ID + "." + points[len(points)-1].ID, path, !b.Existed})
		}
	}
	return out
}

// RewindCommand is invoked only by a local user command or a session-bound
// Web action. It is deliberately absent from the model's tool registry.
func (s *Session) RewindCommand(token string) (string, error) {
	if s.CodingPlanActive() {
		return "", errors.New("计划模式禁止回滚")
	}
	points := s.RewindPoints()
	if token == "" {
		if len(points) == 0 {
			return "没有可回滚的文件修改。", nil
		}
		var msg strings.Builder
		msg.WriteString("从选中项起撤销后续全部文件修改，不更改聊天记录。新建文件会删除。\n")
		for _, p := range points {
			op := "修改"
			if p.Created {
				op = "新建"
			}
			fmt.Fprintf(&msg, "/rewind %s  %s %q\n", p.Token, op, p.Path)
		}
		return msg.String(), nil
	}
	for _, point := range points {
		if token != point.Token {
			continue
		}
		id, _, _ := strings.Cut(token, ".")
		restored, err := s.RewindFiles(id)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("已回滚 %d 个文件。", len(restored)), nil
	}
	return "", errors.New("回滚记录已变化，请重新查看检查点")
}
