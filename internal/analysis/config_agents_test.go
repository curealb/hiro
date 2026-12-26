package analysis

import "testing"

func TestAgentDefaults(t *testing.T) {
	const concurrency = "CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS"
	const depth = "CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH"
	t.Setenv(concurrency, "")
	t.Setenv(depth, "")
	for memory, limit := range map[uint64]int{0: 32, 4 << 30: 32, (4 << 30) + 1: 64} {
		want := AgentConfig{MaxAgents: limit, MaxDepth: 3, AutoWake: true}
		if got := defaultAgents(memory); got != want {
			t.Fatalf("memory %d: got %+v, want %+v", memory, got, want)
		}
	}
	for _, invalid := range []string{"0", "-3", "+4", " 5", "6 ", "7.0", "0x10", "1_000", "99999999999999999999999"} {
		t.Setenv(concurrency, invalid)
		t.Setenv(depth, invalid)
		if cfg := defaultAgents(8 << 30); cfg.MaxAgents != 64 || cfg.MaxDepth != 3 {
			t.Errorf("accepted %q: %+v", invalid, cfg)
		}
	}
	t.Setenv(concurrency, "128")
	t.Setenv(depth, "1")
	cfg := DefaultCodingConfig()
	if err := cfg.Validate(); err != nil || cfg.Agents != (AgentConfig{MaxAgents: 128, MaxDepth: 1, AutoWake: true}) {
		t.Fatalf("explicit defaults: %+v, %v", cfg.Agents, err)
	}
}
