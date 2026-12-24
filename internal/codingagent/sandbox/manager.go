package sandbox

import (
	"sync"
	"time"
)

// Manager owns the active sandbox configuration, optional host-side domain
// allowlist proxy, and violation log for one session.
// Mirrors Claude Code's SandboxManager in src/utils/sandbox/sandbox-adapter.ts.
type Manager struct {
	mu         sync.RWMutex
	cfg        Config
	proxy      *Proxy
	Violations *ViolationStore
}

// NewManager initializes a sandbox Manager. When cfg.Enabled && cfg.AllowNetwork
// && len(cfg.AllowedDomains) > 0, it starts a host-side HTTP/HTTPS forward proxy
// and wires blocked-domain callbacks directly into Violations.
func NewManager(cfg Config) (*Manager, error) {
	store := NewViolationStore(0)
	m := &Manager{
		cfg:        cfg,
		Violations: store,
	}

	if cfg.Enabled && cfg.AllowNetwork && len(cfg.AllowedDomains) > 0 {
		proxy, err := StartProxy(cfg.AllowedDomains, func(host, reason string) {
			store.Record(Violation{
				Kind:   ViolationNetwork,
				Target: host,
				Reason: reason,
			})
		})
		if err != nil {
			return nil, err
		}
		m.proxy = proxy
	}
	return m, nil
}

// Config returns a copy of the active sandbox configuration.
func (m *Manager) Config() Config {
	if m == nil {
		return Config{}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg
}

// Proxy returns the host-side forward proxy, or nil when network proxying is inactive.
func (m *Manager) Proxy() *Proxy {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.proxy
}

// WrapCommand wraps command into a bwrap invocation according to the active
// Config and injects proxy environment variables when the proxy is running.
func (m *Manager) WrapCommand(command string) (wrapped string, sandboxed bool, err error) {
	if m == nil {
		return command, false, nil
	}
	m.mu.RLock()
	cfg := m.cfg
	proxy := m.proxy
	m.mu.RUnlock()

	var env map[string]string
	if proxy != nil {
		env = proxy.EnvOverrides()
	}
	return WrapShellCommand(cfg, command, env)
}

// AnnotateFailure enriches failed command output with any recorded proxy
// violations since startedAt plus inferred filesystem/network sandbox hints.
func (m *Manager) AnnotateFailure(command, output string, startedAt time.Time) string {
	if m == nil {
		return output
	}
	return AnnotateStderr(command, output, m.Violations.Since(startedAt))
}

// Close shuts down the host-side proxy (if running).
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	proxy := m.proxy
	m.proxy = nil
	m.mu.Unlock()
	if proxy != nil {
		return proxy.Close()
	}
	return nil
}
