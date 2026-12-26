package coding

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/ai"
)

func TestDeepSeekModelRefresh(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", "test-key")
	services, _, cwd, agentDir := sessionManagerFixture(t)
	runtime := services.ModelRuntime()
	model := runtime.GetModel("deepseek", "deepseek-v4-pro")
	session, err := NewSession(services, SessionOptions{Model: model, NoSession: true, SkipBuiltinTools: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })

	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	requests := 0
	http.DefaultTransport = catalogRoundTripper(func(req *http.Request) (*http.Response, error) {
		requests++
		if requests > 1 {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
		}
		if req.Method != "GET" || req.URL.String() != "https://api.deepseek.com/models" || req.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected catalog request to %s", req.URL)
		}
		const data = `{"data":[{"id":"deepseek-v4-pro","context_window":1048576,"max_output_tokens":393216,
			"effort":{"supported_levels":["medium","high","max"],"default_level":"medium"}}]}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(data))}, nil
	})
	options := ai.ModelsRefreshOptions{Providers: []string{"deepseek"}, AllowNetwork: new(true)}
	if result := runtime.Refresh(t.Context(), options); result.Aborted || len(result.Errors) != 0 {
		t.Fatal(result)
	}
	want := []ai.ModelThinkingLevel{ai.ThinkingOff, ai.ThinkingMedium, ai.ThinkingHigh, ai.ThinkingMax}
	if levels := session.AvailableThinkingLevels(); !slices.Equal(levels, want) || session.ThinkingLevel() != ai.ThinkingMedium {
		t.Fatalf("levels = %v, selected = %s", levels, session.ThinkingLevel())
	}
	caps := session.Model().Capabilities
	if caps.ContextWindow != 1048576 || caps.MaxOutputTokens != 393216 || caps.DefaultThinking != ai.ThinkingMedium {
		t.Fatalf("unexpected model capabilities: %+v", caps)
	}
	reopened, err := CreateAgentSessionServices(CreateAgentSessionServicesOptions{CWD: cwd, AgentDir: agentDir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	restored := reopened.ModelRuntime()
	cached, err := BuildModel("deepseek/"+model.ID, reopened)
	if err != nil {
		t.Fatal(err)
	}
	if cached.Capabilities.DefaultThinking != ai.ThinkingMedium || !slices.Equal(ai.GetSupportedThinkingLevels(cached), want) {
		t.Fatal("offline startup lost the cached effort metadata")
	}
	if result := restored.Refresh(t.Context(), options); len(result.Errors) != 0 || requests != 1 {
		t.Fatalf("fresh cache was not reused: %v, requests = %d", result, requests)
	}
	if err := session.SetThinkingLevel(ai.ThinkingMax); err != nil {
		t.Fatal(err)
	}
	options.Force = new(true)
	result := runtime.Refresh(t.Context(), options)
	fallback := session.Model().Capabilities
	if result.Errors["deepseek"] == nil || requests != 2 || fallback.ContextWindow != caps.ContextWindow ||
		fallback.MaxOutputTokens != caps.MaxOutputTokens || session.ThinkingLevel() != ai.ThinkingMax {
		t.Fatalf("failed refresh did not preserve the cached model and manual selection: %v", result)
	}
}
