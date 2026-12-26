package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding/extension"
	"github.com/Pi-in-Go/PiG/coding/extension/builtin/purge"
	"github.com/Pi-in-Go/PiG/coding/extension/factoryload"
	"github.com/Pi-in-Go/PiG/coding/extension/host/inproc"
)

const flashID = "deepseek-flash"

// Only the benchmark's isolated working directory contains this copy of the
// selected template. Never read or modify the user's active purge settings.
type trialSettings struct{}

func (trialSettings) AgentDir() string { return "." }
func (trialSettings) GlobalPurgeSettings() json.RawMessage {
	return json.RawMessage(`{"deepseek":{"enabled":true,"mode":"strict","source":"code-re.md"}}`)
}
func (trialSettings) UpdatePurgeSettings(json.RawMessage) error {
	return errors.New("read-only trial")
}

// Standalone analysis doesn't load coding extensions. In the third arm only,
// run the real before-agent-start hook and apply its output to each request.
func flashPrompt(ctx context.Context, model *ai.Model, prompt string) (string, error) {
	rt := extension.CreateExtensionRuntime()
	ext, err := factoryload.LoadExtensionFromFactory(purge.Factory(trialSettings{}), ".", extension.CreateEventBus(), rt, "builtin:purge")
	if err != nil {
		return "", err
	}
	host := inproc.NewRunner([]extension.Extension{ext}, ".", rt)
	opts := extension.BuildSystemPromptOptions{Cwd: ".", Model: &extension.SystemPromptModel{
		Provider: model.ProviderID(), ID: model.ID,
	}}
	got, err := host.EmitBeforeAgentStart(ctx, extension.UserPromptTrigger(prompt, nil), opts)
	if err != nil || got == nil || got.SystemPrompt == nil || *got.SystemPrompt == "" {
		return "", errors.New("missing purge override")
	}
	return *got.SystemPrompt, nil
}

func (r *runtime) flashPayload(value any, _ *ai.Model) (any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var p map[string]json.RawMessage
	var meta struct {
		Model    string
		Effort   string `json:"reasoning_effort"`
		Thinking struct{ Type string }
		Messages []struct {
			Role    string
			Content json.RawMessage
		}
		Tools []struct {
			Type     string
			Function struct {
				Name       string
				Parameters json.RawMessage
			}
		}
	}
	if json.Unmarshal(raw, &p) != nil || json.Unmarshal(raw, &meta) != nil ||
		meta.Model != flashID || meta.Thinking.Type != "enabled" || meta.Effort != "high" ||
		len(meta.Tools) != len(tools) {
		return nil, errors.New("unexpected Flash request")
	}
	for i, def := range meta.Tools {
		if def.Type != "function" || def.Function.Name != tools[i] || len(def.Function.Parameters) == 0 {
			return nil, errors.New("unexpected Flash tool")
		}
	}
	var system string
	for i, m := range meta.Messages {
		if m.Role == "system" || m.Role == "developer" {
			if i != 0 || json.Unmarshal(m.Content, &system) != nil {
				return nil, errors.New("unexpected system message")
			}
		}
	}
	if r.strict != "" || buildArm == "pig" {
		if system != r.strict {
			return nil, errors.New("unexpected system prompt")
		}
	} else if !strings.HasPrefix(system, "You are Hiro's read-only local analysis assistant.") {
		return nil, errors.New("missing analysis system prompt")
	}
	p["response_format"] = json.RawMessage(`{"type":"json_object"}`)
	return r.verified(p, p["tools"])
}
