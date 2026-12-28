package webui

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Pi-in-Go/PiG/agent"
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
	GlobalThinking  ai.ThinkingLevel               `json:"globalThinking,omitempty"`
	ModelThinking   ai.ThinkingLevel               `json:"modelThinking,omitempty"`
	MaxOutputTokens int                            `json:"maxOutputTokens,omitempty"`
	Usage           *coding.SessionContextUsage    `json:"usage,omitempty"`
	DefaultModel    string                         `json:"defaultModel,omitempty"`
	Retry           bool                           `json:"retry"`
	AutoCompact     bool                           `json:"autoCompact"`
	Strategy        codingagent.CompactionStrategy `json:"strategy"`
	SteeringMode    agent.QueueMode                `json:"steeringMode"`
	FollowUpMode    agent.QueueMode                `json:"followUpMode"`
	Transport       ai.Transport                   `json:"transport"`
	HTTPIdleTimeout int                            `json:"httpIdleTimeoutMs"`
	CacheWarming    codingagent.CacheWarmingMode   `json:"cacheWarmingMode"`
	BlockImages     bool                           `json:"blockImages"`
	ImageAutoResize bool                           `json:"imageAutoResize"`
}

func describeSettings(s *coding.Session) sessionSettings {
	sm := s.SettingsManager()
	settings := sessionSettings{
		Thinking: s.ThinkingLevel(), Levels: s.AvailableThinkingLevels(), Usage: s.ContextUsage(),
		Retry: s.AutoRetryEnabled(), AutoCompact: s.AutoCompactionEnabled(), Strategy: s.CompactionStrategy(),
		GlobalThinking: sm.GetDefaultThinkingLevel(),
		SteeringMode:   s.Agent().SteeringMode(), FollowUpMode: s.Agent().FollowUpMode(),
		Transport: s.Agent().Transport(), HTTPIdleTimeout: ai.ConfiguredHTTPIdleTimeoutMs(),
		CacheWarming: sm.GetCacheWarmingMode(), BlockImages: sm.GetBlockImages(), ImageAutoResize: sm.GetImageAutoResize(),
	}
	if model := s.Model(); model != nil {
		settings.DefaultThinking = model.Capabilities.DefaultThinking
		settings.ModelThinking = sm.GetModelThinkingLevel(model.ProviderMeta.ProviderID, model.ID)
		settings.MaxOutputTokens = model.Capabilities.MaxOutputTokens
	}
	if id := sm.GetDefaultModel(); id != "" {
		settings.DefaultModel = sm.GetDefaultProvider() + "/" + id
	}
	return settings
}

type settingChange struct {
	RunID string `json:"runId,omitempty"`
	Key   string `json:"key"`
	Value string `json:"value"`
	Model string `json:"model,omitempty"`
}

func (a *app) changeSetting(w http.ResponseWriter, r *http.Request) {
	var in settingChange
	if !decode(w, r, &in) {
		return
	}
	if in.Key == "permission" && in.RunID != "" {
		if _, ok := permissionModes[in.Value]; !ok {
			http.Error(w, "未知权限设置", http.StatusBadRequest)
			return
		}
		accepted(w, a.nextPermission(r.Header.Get("X-Hiro-Session"), r.Header.Get("X-Hiro-Transcript"), in.RunID, in.Value))
		return
	}
	accepted(w, a.applySetting(r, in))
}

func (a *app) startSetting(r *http.Request, key, value string) error {
	return a.applySetting(r, settingChange{Key: key, Value: value})
}

func (a *app) applySetting(r *http.Request, in settingChange) error {
	return a.startRequest(r, "settings", func(ctx context.Context, s *coding.Session) error {
		sm := s.SettingsManager()
		var err error
		switch in.Key {
		case "deepSeekEnabled", "deepSeekTemplate":
			a.labelCommand(s, "/purge")
			return changeDeepSeek(ctx, s, in.Key, in.Value)
		case "permission", "mode":
			return a.setControl(ctx, s, in.Key, in.Value)
		case "thinking", "globalThinking", "modelThinking":
			return changeThinking(s, in)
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
		case "steeringMode", "followUpMode":
			mode := agent.QueueMode(in.Value)
			if mode != agent.QueueModeOneAtATime && mode != agent.QueueModeAll {
				return errors.New("不支持的队列模式")
			}
			// Match /settings. Update the live queue only after the write succeeds.
			if in.Key == "steeringMode" {
				if err = sm.SetSteeringMode(in.Value); err == nil {
					s.Agent().SetSteeringMode(agent.QueueMode(sm.GetSteeringMode()))
				}
			} else if err = sm.SetFollowUpMode(in.Value); err == nil {
				s.Agent().SetFollowUpMode(agent.QueueMode(sm.GetFollowUpMode()))
			}
		case "transport":
			switch ai.Transport(in.Value) {
			case ai.TransportAuto, ai.TransportSSE, ai.TransportWebSocket, ai.TransportWebSocketCached:
			default:
				return errors.New("不支持的传输方式")
			}
			if err = sm.SetTransport(in.Value); err == nil {
				s.Agent().SetTransport(ai.Transport(sm.GetTransport()))
			}
		case "httpIdleTimeoutMs":
			timeout, parseErr := strconv.Atoi(in.Value)
			if parseErr != nil || !slices.Contains([]int{0, 30_000, 60_000, 120_000, 300_000}, timeout) {
				return errors.New("不支持的 HTTP 空闲超时时间")
			}
			if err = sm.SetHttpIdleTimeoutMs(float64(timeout)); err == nil {
				timeout, err = sm.GetHttpIdleTimeoutMs()
				if err == nil {
					err = ai.ConfigureHTTPDispatcher(timeout)
				}
			}
		case "cacheWarmingMode":
			mode := codingagent.CacheWarmingMode(in.Value)
			if !slices.Contains(codingagent.CacheWarmingModes, mode) {
				return errors.New("不支持的缓存预热模式")
			}
			err = s.SetCacheWarmingMode(mode)
		case "retry", "autoCompact", "blockImages", "imageAutoResize":
			if in.Value != "true" && in.Value != "false" {
				return errors.New("invalid switch value")
			}
			value := in.Value == "true"
			switch in.Key {
			case "retry":
				err = sm.SetRetryEnabled(value)
			case "autoCompact":
				err = sm.SetCompactionEnabled(value)
			case "blockImages":
				err = sm.SetBlockImages(value)
			case "imageAutoResize":
				err = sm.SetImageAutoResize(value)
			}
		default:
			return errors.New("unknown setting")
		}
		if err != nil {
			return err
		}
		return sm.Flush()
	})
}

func changeThinking(s *coding.Session, in settingChange) error {
	model := s.Model()
	if model == nil || (in.Model != "" || in.Key != "thinking") && in.Model != model.ProviderMeta.ProviderID+"/"+model.ID {
		return errors.New("当前模型已变化，请重新选择")
	}
	sm := s.SettingsManager()
	// "Save current" persists the session's actual level. A browser can still
	// show an older value until the next event reaches it.
	if in.Key == "globalThinking" {
		return sm.SetDefaultThinkingLevel(ai.ThinkingLevel(s.ThinkingLevel()))
	}
	level := ai.ModelThinkingLevel(strings.ToLower(in.Value))
	if in.Key == "modelThinking" && level == "" {
		if err := sm.RemoveModelThinkingLevel(model.ProviderMeta.ProviderID, model.ID); err != nil {
			return err
		}
		// Match the CLI's applyModelThinkingLevel when removing an override.
		level = ai.ModelThinkingLevel(sm.GetDefaultThinkingLevel())
		if level == "" {
			level = codingagent.DefaultThinkingLevel
		}
	} else {
		if !slices.Contains(s.AvailableThinkingLevels(), level) {
			return errors.New("当前模型不支持该思考强度")
		}
		if in.Key == "modelThinking" {
			if err := sm.SetModelThinkingLevel(model.ProviderMeta.ProviderID, model.ID, ai.ThinkingLevel(level)); err != nil {
				return err
			}
		}
	}
	return s.SetThinkingLevel(level)
}
