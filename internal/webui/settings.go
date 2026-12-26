package webui

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

// Only publish the controls the UI uses. Settings files and provider
// definitions can contain credentials and must stay on the server.
type sessionSettings struct {
	Thinking        ai.ModelThinkingLevel          `json:"thinking"`
	Levels          []ai.ModelThinkingLevel        `json:"levels"`
	DefaultThinking ai.ModelThinkingLevel          `json:"defaultThinking,omitempty"`
	MaxOutputTokens int                            `json:"maxOutputTokens,omitempty"`
	Usage           *coding.SessionContextUsage    `json:"usage,omitempty"`
	DefaultModel    string                         `json:"defaultModel,omitempty"`
	Retry           bool                           `json:"retry"`
	AutoCompact     bool                           `json:"autoCompact"`
	Strategy        codingagent.CompactionStrategy `json:"strategy"`
}

func describeSettings(s *coding.Session) sessionSettings {
	sm := s.SettingsManager()
	settings := sessionSettings{
		Thinking: s.ThinkingLevel(), Levels: s.AvailableThinkingLevels(), Usage: s.ContextUsage(),
		Retry: s.AutoRetryEnabled(), AutoCompact: s.AutoCompactionEnabled(), Strategy: s.CompactionStrategy(),
	}
	if model := s.Model(); model != nil {
		settings.DefaultThinking = model.Capabilities.DefaultThinking
		settings.MaxOutputTokens = model.Capabilities.MaxOutputTokens
	}
	if id := sm.GetDefaultModel(); id != "" {
		settings.DefaultModel = sm.GetDefaultProvider() + "/" + id
	}
	return settings
}

func (a *app) changeSetting(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if !decode(w, r, &in) {
		return
	}
	accepted(w, a.start(r.Header.Get("X-Hiro-Session"), "settings", func(ctx context.Context, s *coding.Session) error {
		sm := s.SettingsManager()
		var err error
		switch in.Key {
		case "deepSeekEnabled", "deepSeekTemplate":
			a.labelCommand(s, "/purge")
			return changeDeepSeek(ctx, s, in.Key, in.Value)
		case "permission", "mode":
			return a.setControl(ctx, s, in.Key, in.Value)
		case "thinking":
			level := ai.ModelThinkingLevel(in.Value)
			if !slices.Contains(s.AvailableThinkingLevels(), level) {
				return errors.New("当前模型不支持该思考强度")
			}
			return s.SetThinkingLevel(level)
		case "strategy":
			strategy, ok := codingagent.ParseCompactionStrategy(in.Value)
			if !ok {
				return errors.New("不支持的压缩策略")
			}
			s.SetCompactionStrategy(strategy)
			return nil
		case "defaultModel":
			current := s.Model()
			if current == nil || current.ProviderMeta.ProviderID+"/"+current.ID != in.Value {
				return errors.New("当前模型已变化，请重新选择")
			}
			err = sm.SetDefaultModelAndProvider(current.ProviderMeta.ProviderID, current.ID)
		case "retry", "autoCompact":
			if in.Value != "true" && in.Value != "false" {
				return errors.New("invalid switch value")
			}
			if in.Key == "retry" {
				err = sm.SetRetryEnabled(in.Value == "true")
			} else {
				err = sm.SetCompactionEnabled(in.Value == "true")
			}
		default:
			return errors.New("unknown setting")
		}
		if err != nil {
			return err
		}
		return sm.Flush()
	}))
}
