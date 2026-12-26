package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/internal/analysis"
)

func TestAnalysisReportPatch(t *testing.T) {
	cfg := analysis.DefaultConfig()
	cfg.Tools = []string{"save_report", "apply_patch"}
	s, err := New(Options{Config: cfg, Root: t.TempDir(), Skills: analysis.SkillCatalog{AgentDir: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const body = "first\r\nrepeat\r\ncontext\r\nrepeat\r\nlast"
	id, err := s.workspace.Save("old.md", body)
	if err != nil {
		t.Fatal(err)
	}
	const patch = "*** Begin Patch\n*** Update File: old.md\n@@\n-first\n+updated\n@@\n context\n-repeat\n+revised\n@@\n-last\n+final\n*** End Patch\n"
	raw, err := json.Marshal(map[string]string{"id": id, "name": "new.txt", "patch": patch})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := s.Local(t.Context(), "apply_patch", raw); err != nil || !strings.Contains(out, "new.txt") {
		t.Fatalf("patch: %q %v", out, err)
	}
	for name, want := range map[string]string{"old.md": body, "new.txt": "updated\r\nrepeat\r\ncontext\r\nrevised\r\nfinal"} {
		got, err := os.ReadFile(filepath.Join(s.Reports, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s: %q %v", name, got, err)
		}
	}
	if got, err := patchReport("alpha\n", "doc.txt", "@@\n alpha\n+beta"); err != nil || got != "alpha\nbeta\n" {
		t.Errorf("raw insertion: %q %v", got, err)
	}
	temp, err := s.workspace.Save("", body)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []arguments{
		{ID: id, Name: "old.md", Patch: patch},
		{ID: id, Name: "../outside.md", Patch: patch},
		{ID: temp, Name: "invalid.md", Patch: patch},
		{ID: "old.md", Name: "invalid.md", Patch: patch},
		{ID: id, Name: "invalid.md", Patch: "@@\n-repeat\n+ambiguous"},
		{ID: id, Name: "invalid.md", Patch: "@@\n-firs\n+prefix"},
		{ID: id, Name: "invalid.md", Patch: "@@\n-first\n+changed\n@@\n-missing\n+no"},
		{ID: id, Name: "invalid.md", Patch: "@@\n-first\n+x\n@@\n-first\n+y"},
		{ID: id, Name: "invalid.md", Patch: "@@\n+unanchored"},
		{ID: id, Name: "invalid.md", Patch: strings.Replace(patch, "old.md", "different.md", 1)},
		{ID: id, Name: "invalid.md", Patch: strings.Replace(patch, "*** End Patch", "*** Delete File: old.md\n*** End Patch", 1)},
	} {
		if _, err := s.reviseReport(a); err == nil {
			t.Errorf("accepted invalid patch %+v", a)
		}
	}
	cfg.Tools = []string{}
	if err := s.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := s.reviseReport(arguments{ID: id, Name: "invalid.md", Patch: patch}); err == nil {
		t.Fatal("patch bypassed disabled save_report")
	}
	if entries, err := os.ReadDir(s.Reports); err != nil || len(entries) != 3 {
		t.Errorf("failed patches left artifacts: %v %v", entries, err)
	}
}
