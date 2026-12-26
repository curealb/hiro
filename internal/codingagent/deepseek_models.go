package codingagent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Pi-in-Go/PiG/ai"
)

// GET /models reports capabilities for each ID. Only merge those fields into
// known models so prices, API compatibility and request routing stay local.
type deepSeekModel struct {
	ID              string `json:"id"`
	ContextWindow   int    `json:"context_window"`
	MaxOutputTokens int    `json:"max_output_tokens"`
	Effort          struct {
		Levels  []ai.ModelThinkingLevel `json:"supported_levels"`
		Default ai.ModelThinkingLevel   `json:"default_level"`
	} `json:"effort"`
}

func (info deepSeekModel) apply(model *ai.Model) {
	if info.ContextWindow > 0 {
		model.Capabilities.ContextWindow = info.ContextWindow
	}
	if info.MaxOutputTokens > 0 {
		model.Capabilities.MaxOutputTokens = info.MaxOutputTokens
	}
	// Off is a separate switch. An omitted or unrecognized list must not
	// disable all of the bundled reasoning levels.
	levels := ai.ThinkingLevelMap{}
	var highest ai.ModelThinkingLevel
	for _, level := range []ai.ModelThinkingLevel{ai.ThinkingMinimal, ai.ThinkingLow, ai.ThinkingMedium, ai.ThinkingHigh, ai.ThinkingXHigh, ai.ThinkingMax} {
		if slices.Contains(info.Effort.Levels, level) {
			levels[level] = new(string(level))
			highest = level
		} else {
			levels[level] = nil
		}
	}
	if highest != "" {
		model.ThinkingLevelMap = levels
		model.Capabilities.MaxThinking = ai.ThinkingLevel(highest)
		if levels[info.Effort.Default] != nil {
			model.Capabilities.DefaultThinking = info.Effort.Default
		}
	}
}

func refreshDeepSeekModels(overlay *remoteCatalogOverlay, refresh ai.RefreshModelsContext) error {
	base := strings.TrimRight(refresh.BaseURL, "/")
	if base != "https://api.deepseek.com" && base != "https://api.deepseek.com/v1" {
		return nil
	}
	if !refresh.AllowNetwork || refresh.Credential == nil || refresh.Credential.Key == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(refresh.Signal, http.MethodGet, base+"/models", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+refresh.Credential.Key)
	client := http.Client{Timeout: remoteCatalogAttemptTimeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("DeepSeek model list request failed: %d", resp.StatusCode)
	}
	var list struct {
		Data []deepSeekModel `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return err
	}
	var models []ai.AnyModel
	for _, model := range builtinChatModels("deepseek") {
		for _, info := range list.Data {
			if info.ID == model.ID {
				info.apply(model)
				models = append(models, model)
				break
			}
		}
	}
	if len(models) > 0 {
		_, err = refresh.Publish(ai.ModelsPublication{Update: func() { overlay.set(models) }})
	}
	return err
}
