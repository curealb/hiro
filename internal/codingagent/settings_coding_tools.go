package codingagent

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"

	"github.com/Pi-in-Go/PiG/internal/analysis"
)

// Only user settings may select local Skills, child privileges or a model
// that receives delegated tasks. Keep project settings out of this choice.
func (sm *SettingsManager) GetCodingToolsConfig() (analysis.CodingConfig, error) {
	raw := readGlobal(sm, func(s *Settings) json.RawMessage {
		return bytes.Clone(s.extra["codingTools"])
	})
	cfg := analysis.DefaultCodingConfig()
	if len(raw) == 0 {
		return cfg, nil
	}
	if err := jsonv2.Unmarshal(raw, &cfg); err != nil {
		return analysis.CodingConfig{}, fmt.Errorf("invalid codingTools settings: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return analysis.CodingConfig{}, err
	}
	return cfg, nil
}

func (sm *SettingsManager) SetCodingToolsConfig(cfg analysis.CodingConfig) error {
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
		s.extra["codingTools"] = deepMergeJSONObjects(s.extra["codingTools"], data)
	})
}
