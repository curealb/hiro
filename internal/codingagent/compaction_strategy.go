package codingagent

import (
	"fmt"
	"strings"

	"github.com/Pi-in-Go/PiG/tui"
)

// CompactionStrategy selects which context compaction algorithm a session uses.
type CompactionStrategy string

const (
	// CompactionStrategySummary is the single-tier full LLM summary compaction.
	CompactionStrategySummary CompactionStrategy = "full-summary"
	// CompactionStrategyLayered is the multi-tier compaction
	// (micro-compaction -> rolling session memory -> LLM summary fallback + circuit breaker).
	CompactionStrategyLayered CompactionStrategy = "multi-tier"

	// Semantic aliases matching the canonical strategy names.
	CompactionStrategyFullSummary = CompactionStrategySummary
	CompactionStrategyMultiTier   = CompactionStrategyLayered
)

// CompactionStrategyOption describes one selectable compaction strategy for
// autocomplete previews, selector lists, and help output.
type CompactionStrategyOption struct {
	Strategy    CompactionStrategy
	Label       string
	Description string
}

var compactionStrategyOptions = []CompactionStrategyOption{
	{
		Strategy:    CompactionStrategySummary,
		Label:       string(CompactionStrategySummary),
		Description: "Single-tier full LLM summary compaction",
	},
	{
		Strategy:    CompactionStrategyLayered,
		Label:       string(CompactionStrategyLayered),
		Description: "Multi-tier compaction (micro-compact -> rolling session memory -> LLM summary + circuit breaker)",
	},
}

// CompactionStrategyOptions returns all available compaction strategies in display order.
func CompactionStrategyOptions() []CompactionStrategyOption {
	out := make([]CompactionStrategyOption, len(compactionStrategyOptions))
	copy(out, compactionStrategyOptions)
	return out
}

// ParseCompactionStrategy parses a strategy name (case-insensitive),
// accepting legacy aliases ("summary" -> "full-summary", "layered" -> "multi-tier").
func ParseCompactionStrategy(raw string) (CompactionStrategy, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(CompactionStrategySummary), "summary":
		return CompactionStrategySummary, true
	case string(CompactionStrategyLayered), "layered":
		return CompactionStrategyLayered, true
	default:
		return "", false
	}
}

// CompactionStrategyDescription returns the human-readable description for strategy.
func CompactionStrategyDescription(strategy CompactionStrategy) string {
	for _, opt := range compactionStrategyOptions {
		if opt.Strategy == strategy {
			return opt.Description
		}
	}
	return ""
}

func normalizeCompactionStrategy(strategy CompactionStrategy) CompactionStrategy {
	if parsed, ok := ParseCompactionStrategy(string(strategy)); ok {
		return parsed
	}
	return CompactionStrategySummary
}

func compactionStrategyNames() []string {
	names := make([]string, len(compactionStrategyOptions))
	for i, opt := range compactionStrategyOptions {
		names[i] = string(opt.Strategy)
	}
	return names
}

func applyCompactionStrategy(sc *SlashContext, strategy CompactionStrategy) {
	if sc.SetCompactionStrategy != nil {
		sc.SetCompactionStrategy(strategy)
	}
	msg := fmt.Sprintf("Compaction strategy: %s (%s)", strategy, CompactionStrategyDescription(strategy))
	if sc.ShowStatus != nil {
		sc.ShowStatus(msg)
		return
	}
	if sc.Append != nil {
		sc.Append(msg)
	}
}

// compactionStrategyHandler implements `/compaction [strategy]`.
// Without arguments it opens the interactive selector (with per-strategy descriptions)
// or prints the current and available strategies in headless mode.
// With an argument it switches directly to the named strategy.
func compactionStrategyHandler(sc *SlashContext) error {
	current := CompactionStrategySummary
	if sc.GetCompactionStrategy != nil {
		current = normalizeCompactionStrategy(sc.GetCompactionStrategy())
	}

	if arg := strings.TrimSpace(sc.Args); arg != "" {
		strategy, ok := ParseCompactionStrategy(arg)
		if !ok {
			return fmt.Errorf("Unknown compaction strategy %q. Available strategies: %s.", arg, strings.Join(compactionStrategyNames(), ", "))
		}
		applyCompactionStrategy(sc, strategy)
		return nil
	}

	if sc.ShowSelectList != nil {
		options := make([]tui.SelectItem, len(compactionStrategyOptions))
		for i, opt := range compactionStrategyOptions {
			options[i] = tui.SelectItem{
				Value:       string(opt.Strategy),
				Label:       opt.Label,
				Description: opt.Description,
			}
		}
		subtitle := fmt.Sprintf("Current: %s — select context compaction algorithm", current)
		if chosen, ok := sc.ShowSelectList("Compaction Strategy", subtitle, options, string(current)); ok && chosen != "" {
			if strategy, valid := ParseCompactionStrategy(chosen); valid {
				applyCompactionStrategy(sc, strategy)
			}
		}
		return nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Current compaction strategy: %s\n", current)
	b.WriteString("Available strategies:\n")
	for _, opt := range compactionStrategyOptions {
		marker := " "
		if opt.Strategy == current {
			marker = "*"
		}
		fmt.Fprintf(&b, " %s %s - %s\n", marker, opt.Strategy, opt.Description)
	}
	if sc.Append != nil {
		sc.Append(strings.TrimRight(b.String(), "\n"))
	}
	return nil
}
