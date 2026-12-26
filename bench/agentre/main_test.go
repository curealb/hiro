package main

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/Pi-in-Go/PiG/ai"
)

func TestFlashWireContract(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("code-re.md", []byte("---\nid: demo\n---\nTrial body\n"), 0600); err != nil {
		t.Fatal(err)
	}
	model := &ai.Model{ID: flashID}
	if _, err := flashPrompt(t.Context(), model, "test"); err == nil {
		t.Fatal("purge accepted a model without the DeepSeek provider")
	}
	model.ProviderMeta.ProviderID = "deepseek"
	strict, err := flashPrompt(t.Context(), model, "test")
	if err != nil || strict != "Trial body\n\nCurrent working directory: ." {
		t.Fatalf("unexpected hook result %q, %v", strict, err)
	}
	var definitions []map[string]any
	for _, name := range tools {
		definitions = append(definitions, map[string]any{"type": "function",
			"function": map[string]any{"name": name, "parameters": map[string]any{"type": "object"}}})
	}
	system := map[string]string{"role": "system", "content": "You are Hiro's read-only local analysis assistant."}
	base := map[string]any{
		"model": flashID, "thinking": map[string]string{"type": "enabled"}, "reasoning_effort": "high",
		"tools": definitions, "messages": []any{system, map[string]string{"role": "user", "content": "test"}},
	}
	r := runtime{flash: true, control: &trialControl{}}
	response, err := r.flashPayload(base, nil)
	if err != nil || string(response.(map[string]json.RawMessage)["response_format"]) != `{"type":"json_object"}` {
		t.Fatalf("invalid JSON mode request: %v", err)
	}
	r.strict = strict
	if _, err := r.flashPayload(base, nil); err == nil {
		t.Fatal("accepted default instructions for the purge arm")
	}
	system["content"] = strict
	if _, err := r.flashPayload(base, nil); err != nil {
		t.Fatal(err)
	}
	first := r.out.Toolset
	for _, change := range []func(){
		func() { base["reasoning_effort"] = "max" },
		func() { base["reasoning_effort"] = "high"; base["model"] = "other" },
		func() { base["model"] = flashID; definitions[0]["description"] = "changed" },
		func() { delete(definitions[0], "description"); definitions[0]["function"] = nil },
	} {
		change()
		if _, err := r.flashPayload(base, nil); err == nil || r.out.Verified != 2 || r.out.Toolset != first {
			t.Fatal("invalid Flash request accepted or validation state changed")
		}
	}
}

func TestWireContract(t *testing.T) {
	var definitions []map[string]string
	for _, name := range tools {
		definitions = append(definitions, map[string]string{"name": name, "type": "function"})
	}
	r := runtime{schema: json.RawMessage(`{"type":"object","additionalProperties":false}`), control: &trialControl{}}
	base := map[string]any{
		"model": modelID, "service_tier": "priority",
		"reasoning": map[string]string{"effort": "xhigh"}, "tools": definitions,
		"text": map[string]string{"verbosity": "low"},
	}
	response, err := r.payload(base, nil)
	if err != nil {
		t.Fatal(err)
	}
	var text struct {
		Verbosity string
		Format    struct {
			Strict bool
			Type   string
			Schema json.RawMessage
		}
	}
	if err := json.Unmarshal(response.(map[string]json.RawMessage)["text"], &text); err != nil ||
		!text.Format.Strict || text.Format.Type != "json_schema" || text.Verbosity != "low" ||
		string(text.Format.Schema) != string(r.schema) {
		t.Fatalf("missing schema or changed provider settings: %+v, %v", text, err)
	}
	first := r.out.Toolset
	delete(base, "tools")
	base["reasoning"] = map[string]string{"effort": "medium"}
	update := map[string]any{"type": "configuration_update", "reasoning": map[string]string{"effort": "xhigh"}}
	base["input"] = []any{map[string]any{"type": "additional_tools", "tools": definitions}, update}
	if _, err := r.payload(base, nil); err != nil || first == "" || first != r.out.Toolset || r.out.Verified != 2 {
		t.Fatalf("valid additional_tools request rejected: %v", err)
	}
	for _, change := range []func(){
		func() { base["service_tier"] = "default" },
		func() { base["service_tier"] = "priority"; update["reasoning"] = map[string]string{"effort": "high"} },
		func() { update["reasoning"] = map[string]string{"effort": "xhigh"}; definitions[0]["type"] = "custom" },
		func() { definitions[0]["type"] = "function"; definitions[0]["name"] = "write" },
	} {
		change()
		if _, err := r.payload(base, nil); err == nil || r.out.Verified != 2 || r.out.Toolset != first {
			t.Fatal("unexpected request accepted or validation state changed")
		}
	}
}
