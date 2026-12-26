package codingagent

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"

	"github.com/Pi-in-Go/PiG/internal/analysis"
)

// GetAnalysisConfig resolves defaults only when requested. A project, even
// when trusted, cannot select local skills or change analysis limits.
func (sm *SettingsManager) GetAnalysisConfig() (analysis.Config, error) {
	raw := readGlobal(sm, func(s *Settings) json.RawMessage {
		return bytes.Clone(s.extra["analysis"])
	})
	cfg := analysis.DefaultConfig()
	if len(raw) == 0 {
		return cfg, nil
	}
	if err := jsonv2.Unmarshal(raw, &cfg); err != nil {
		return analysis.Config{}, fmt.Errorf("invalid analysis settings: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return analysis.Config{}, err
	}
	return cfg, nil
}

// SetAnalysisConfig saves a full set of defaults, preserving unknown fields
// for other versions. Explicit false values and empty lists replace defaults.
func (sm *SettingsManager) SetAnalysisConfig(cfg analysis.Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return sm.UpdateGlobal(func(s *Settings) {
		if s.extra == nil {
			s.extra = make(map[string]json.RawMessage)
		}
		s.extra["analysis"] = deepMergeJSONObjects(s.extra["analysis"], data)
	})
}
