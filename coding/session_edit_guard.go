package coding

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/editguard"
	"github.com/Pi-in-Go/PiG/internal/codingagent/permissions"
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
	if !s.IsIdle() {
		return nil, errors.New("rewind: session is busy")
	}
	if a := s.PermissionApprover(); a != nil && a.Engine.Mode() == permissions.ModePlan {
		return nil, errors.New("rewind: read-only mode")
	}
	restored, err := hist.Rewind(checkpointID)
	// Live rewind updates its cache from the exact backup bytes while the
	// history lock is still held. Reopening the path can race another edit.
	if _, live := s.liveEditGuard(); live == nil {
		cache := s.EditStateCache()
		for _, p := range restored {
			if _, e := cache.RecordWrite(p); errors.Is(e, os.ErrNotExist) {
				cache.Forget(p)
			}
		}
	}
	if err != nil && len(restored) > 0 {
		err = fmt.Errorf("rewind partially completed for %q: %w", restored, err)
	}
	return restored, err
}

func (s *Session) editGuardBeforeToolCallHook(_ context.Context, toolCallID, toolName string, args json.RawMessage) agent.ToolCallHookResult {
	if _, live := s.liveEditGuard(); live != nil {
		return agent.ToolCallHookResult{}
	}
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
	if _, live := s.liveEditGuard(); live != nil || result.IsError {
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

// EnableCodingEditGuard places checks at the write itself, after the host has
// approved the final arguments. Both parent and child use these bound tools.
func (s *Session) EnableCodingEditGuard() {
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	if s.fileHistory != nil {
		return
	}
	s.editStateCache = editguard.NewFileStateCache(s.CWD())
	s.fileHistory = editguard.NewLiveHistory(s.CWD())
}

func (s *Session) liveEditGuard() (*editguard.FileStateCache, *editguard.FileHistory) {
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	if s.editGuardHooksInstalled {
		return nil, nil
	}
	return s.editStateCache, s.fileHistory
}

func (s *Session) resetCodingEditGuard(replace bool) {
	s.compactMu.Lock()
	if s.fileHistory == nil || s.editGuardHooksInstalled {
		s.compactMu.Unlock()
		return
	}
	old := s.fileHistory
	s.fileHistory, s.editStateCache = nil, nil
	if replace {
		s.fileHistory = editguard.NewLiveHistory(s.CWD())
		s.editStateCache = editguard.NewFileStateCache(s.CWD())
	}
	s.compactMu.Unlock()
	_ = old.Close()
}
