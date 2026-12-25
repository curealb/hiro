package coding

import icodingagent "github.com/Pi-in-Go/PiG/internal/codingagent"

// maxConsecutiveAutoCompactFailures mirrors Claude Code's
// MAX_CONSECUTIVE_AUTOCOMPACT_FAILURES (services/compact/autoCompact.ts).
// After this many consecutive non-aborted auto-compaction failures, the
// circuit breaker opens and skips further automatic compaction attempts
// until a compaction succeeds or the session/strategy resets.
const maxConsecutiveAutoCompactFailures = 3

// AutoCompactConsecutiveFailures reports the current consecutive failure count
// tracked by the auto-compaction circuit breaker.
func (s *Session) AutoCompactConsecutiveFailures() int {
	return int(s.autoCompactFailures.Load())
}

func (s *Session) autoCompactBreakerOpen() bool {
	if s.CompactionStrategy() != icodingagent.CompactionStrategyMultiTier {
		return false
	}
	return s.autoCompactFailures.Load() >= maxConsecutiveAutoCompactFailures
}

func (s *Session) recordAutoCompactFailure() {
	if s.CompactionStrategy() != icodingagent.CompactionStrategyMultiTier {
		return
	}
	s.autoCompactFailures.Add(1)
}

func (s *Session) resetAutoCompactBreaker() {
	s.autoCompactFailures.Store(0)
}
