package main

import (
	"encoding/json"
	"testing"
)

func TestWireContract(t *testing.T) {
	var definitions []map[string]string
	for _, name := range tools {
		definitions = append(definitions, map[string]string{"name": name, "type": "function"})
	}
	r := runtime{schema: json.RawMessage(`{"type":"object","additionalProperties":false}`)}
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
