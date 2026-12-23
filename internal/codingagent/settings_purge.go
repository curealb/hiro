//go:build !pig_strip_purge

package codingagent

import (
	"bytes"
	"encoding/json"
)

// GlobalPurgeSettings deliberately ignores project settings. A project's settings
// must never select a local file to send to a model as a system prompt.
func (sm *SettingsManager) GlobalPurgeSettings() json.RawMessage {
	return readGlobal(sm, func(s *Settings) json.RawMessage {
		return bytes.Clone(s.extra["purge"])
	})
}

// UpdatePurgeSettings uses the regular settings writer so concurrent changes to
// unrelated keys and other providers survive a toggle.
func (sm *SettingsManager) UpdatePurgeSettings(patch json.RawMessage) error {
	return sm.UpdateGlobal(func(s *Settings) {
		if s.extra == nil {
			s.extra = make(map[string]json.RawMessage)
		}
		s.extra["purge"] = deepMergeJSONObjects(s.extra["purge"], patch)
	})
}
