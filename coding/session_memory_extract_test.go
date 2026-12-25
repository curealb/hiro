package coding

import (
	"context"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/internal/codingagent/memory"
)

func TestSessionExtractProjectMemories(t *testing.T) {
	model := fakeModelWithProvider(&scriptedProvider{})
	model.Capabilities.ContextWindow = 20000
	model.Capabilities.MaxOutputTokens = 1024

	s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: model, NoSession: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	seedSessionWithVerboseTools(t, s, 200)

	completer := memory.ExtractCompleterFunc(func(_ context.Context, _, _ string) (string, error) {
		return `{"memories":[{"filename":"project_layout.md","name":"Project Layout","type":"project","description":"Compaction lives under internal/codingagent/compaction","body":"Multi-tier compaction is wired in coding/session.go."}]}`, nil
	})

	res, err := s.ExtractProjectMemories(t.Context(), completer)
	if err != nil {
		t.Fatalf("ExtractProjectMemories: %v", err)
	}
	if res.Skipped || len(res.WrittenFiles) != 1 {
		t.Fatalf("expected 1 memory file written, got %+v", res)
	}

	ep, ok, err := s.ProjectMemoryStore().ReadEntrypoint()
	if err != nil || !ok || !strings.Contains(ep.Content, "project_layout.md") {
		t.Fatalf("expected MEMORY.md updated with project_layout.md, got ok=%v err=%v content=%q", ok, err, ep.Content)
	}
}
