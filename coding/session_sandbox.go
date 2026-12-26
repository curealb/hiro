package coding

import (
	"github.com/Pi-in-Go/PiG/internal/codingagent/sandbox"
	"github.com/Pi-in-Go/PiG/internal/codingagent/tools"
)

// EnableSandbox initializes (or replaces) the Session's local lightweight
// sandbox manager. The manager is automatically closed on Session.Close().
func (s *Session) EnableSandbox(cfg sandbox.Config) (*sandbox.Manager, error) {
	if cfg.WorkspaceDir == "" && s.services != nil {
		cfg.WorkspaceDir = s.services.CWD()
	}
	mgr, err := sandbox.NewManager(cfg)
	if err != nil {
		return nil, err
	}
	s.compactMu.Lock()
	prev := s.sandboxManager
	s.sandboxManager = mgr
	s.compactMu.Unlock()
	if prev != nil {
		_ = prev.Close()
	}
	return mgr, nil
}

// SandboxManager returns the active sandbox manager for this Session, or nil if
// sandboxing has not been enabled.
func (s *Session) SandboxManager() *sandbox.Manager {
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	return s.sandboxManager
}

// SandboxSpawnHook returns a tools.BashSpawnHook that wraps shell commands with
// the Session's active sandbox manager (no-op when sandboxing is disabled or a
// command matches ExcludedCommands).
func (s *Session) SandboxSpawnHook() tools.BashSpawnHook {
	return func(spawn tools.BashSpawnContext) tools.BashSpawnContext {
		mgr := s.SandboxManager()
		if mgr == nil {
			return spawn
		}
		wrapped, sandboxed, err := mgr.WrapCommand(spawn.Command)
		if err != nil {
			// Spawn hooks cannot return an error. Never run the original command
			// when permissions were granted on the assumption of isolation.
			spawn.Command = "echo 'sandbox setup failed' >&2; exit 126"
			return spawn
		}
		if !sandboxed {
			return spawn
		}
		spawn.Command = wrapped
		return spawn
	}
}

// NewSandboxedBashTool constructs a BashTool bound to this Session's CWD and
// SandboxSpawnHook.
func (s *Session) NewSandboxedBashTool() *tools.BashTool {
	var cwd string
	if s.services != nil {
		cwd = s.services.CWD()
	}
	return &tools.BashTool{
		CWD:       cwd,
		Settings:  s.SettingsManager(),
		SpawnHook: s.SandboxSpawnHook(),
	}
}

func (s *Session) closeSandbox() {
	if p := s.boundPermissions.Load(); p != nil {
		p.workspace.Close()
	}
	s.compactMu.Lock()
	mgr := s.sandboxManager
	s.sandboxManager = nil
	s.compactMu.Unlock()
	if mgr != nil {
		_ = mgr.Close()
	}
}
