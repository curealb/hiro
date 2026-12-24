package coding

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/editguard"
)

// EnableEditGuard activates read-before-edit validation, external-modification
// conflict detection, and pre-edit file backup/rewind on this Session.
func (s *Session) EnableEditGuard() (*editguard.FileStateCache, *editguard.FileHistory) {
	var cwd, agentDir, sessionID string
	if s.services != nil {
		cwd = s.services.CWD()
		agentDir = s.services.AgentDir()
	}
	if in := s.inner.Load(); in != nil {
		sessionID = in.ID()
	}
	if strings.TrimSpace(sessionID) == "" {
		sessionID = "default"
	}

	cache := editguard.NewFileStateCache(cwd)
	backupDir := filepath.Join(agentDir, "file-history", sanitizeSessionSegment(sessionID))
	hist := editguard.NewFileHistory(backupDir, cwd, 0)

	s.compactMu.Lock()
	s.editStateCache = cache
	s.fileHistory = hist
	needHooks := !s.editGuardHooksInstalled && s.agent != nil
	if needHooks {
		s.editGuardHooksInstalled = true
	}
	s.compactMu.Unlock()

	if needHooks {
		s.agent.AddBeforeToolCallHook(s.editGuardBeforeToolCallHook)
		s.agent.AddAfterToolCallHook(s.editGuardAfterToolCallHook)
	}
	return cache, hist
}

// EditStateCache returns the active FileStateCache, or nil if EnableEditGuard was not called.
func (s *Session) EditStateCache() *editguard.FileStateCache {
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	return s.editStateCache
}

// FileHistory returns the active FileHistory, or nil if EnableEditGuard was not called.
func (s *Session) FileHistory() *editguard.FileHistory {
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	return s.fileHistory
}

// RewindFiles restores all files touched in checkpointID and later checkpoints
// back to their pre-checkpoint state, refreshing the FileStateCache accordingly.
func (s *Session) RewindFiles(checkpointID string) ([]string, error) {
	hist := s.FileHistory()
	if hist == nil {
		return nil, errors.New("editguard: file history is not enabled")
	}
	restored, err := hist.Rewind(checkpointID)
	if err != nil {
		return nil, err
	}
	if cache := s.EditStateCache(); cache != nil {
		for _, p := range restored {
			_, _ = cache.RecordWrite(p)
		}
	}
	return restored, nil
}

func (s *Session) editGuardBeforeToolCallHook(_ context.Context, toolCallID, toolName string, args json.RawMessage) agent.ToolCallHookResult {
	cache := s.EditStateCache()
	hist := s.FileHistory()
	if cache == nil && hist == nil {
		return agent.ToolCallHookResult{}
	}

	tool := strings.ToLower(strings.TrimSpace(toolName))
	if tool != "edit" && tool != "write" {
		return agent.ToolCallHookResult{}
	}

	path := extractToolPermissionSubject(tool, args)
	if path == "" {
		return agent.ToolCallHookResult{}
	}

	if cache != nil {
		allowCreate := tool == "write"
		if err := cache.ValidateBeforeEdit(path, allowCreate); err != nil {
			s.recordToolDecision(tool, "edit_guard", true)
			return agent.ToolCallHookResult{
				Block:  true,
				Reason: err.Error(),
			}
		}
	}

	if hist != nil {
		if _, err := hist.TrackBeforeEdit(toolCallID, path); err != nil {
			s.recordToolDecision(tool, "backup", true)
			return agent.ToolCallHookResult{Block: true, Reason: err.Error()}
		}
		s.recordToolDecision(tool, "edit_guard", false)
	}
	return agent.ToolCallHookResult{}
}

func (s *Session) editGuardAfterToolCallHook(_ context.Context, _ string, toolName string, args json.RawMessage, result agent.AgentToolResult) agent.AfterToolCallResult {
	if result.IsError {
		return agent.AfterToolCallResult{}
	}
	cache := s.EditStateCache()
	if cache == nil {
		return agent.AfterToolCallResult{}
	}

	tool := strings.ToLower(strings.TrimSpace(toolName))
	path := extractToolPermissionSubject(tool, args)
	if path == "" {
		return agent.AfterToolCallResult{}
	}

	switch tool {
	case "read":
		_, _ = cache.RecordRead(path)
	case "edit", "write":
		_, _ = cache.RecordWrite(path)
	}
	return agent.AfterToolCallResult{}
}

func sanitizeSessionSegment(id string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		default:
			return '_'
		}
	}, strings.TrimSpace(id))
}
