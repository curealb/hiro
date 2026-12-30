package ciimages

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRepositoryIgnorePolicyProtectsLocalState(t *testing.T) {
	root := repoRoot(t)
	for _, path := range []string{
		"hiro",
		"hiro.exe",
		"bin/hiro",
		"bin/hiro.exe",
		".hiro/agent/settings.json",
		".pig/auth.json",
		"test/parity/scenarios/footer/testdata/pi-agent/auth.json",
		".env",
		".envrc",
		".direnv/cache",
		".idea/workspace.xml",
		".vscode/settings.json",
		"private.pem",
		"private.key",
		".ruff_cache/state",
		"extensions/example/target/debug/binary",
		"coverage.out",
	} {
		cmd := exec.Command("git", "check-ignore", "--no-index", "-q", path)
		cmd.Dir = root
		if err := cmd.Run(); err != nil {
			t.Errorf("%s is not ignored: %v", path, err)
		}
	}
	for _, path := range []string{
		"cmd/hiro/main.go",
		"internal/changelog/CHANGELOG.md.zst",
		"configs/golangci.yml",
		"configs/gitleaks.toml",
		"coding/extension/host/cellpack/cells/manifest.json",
		"docs/upstream/CHANGELOG.md",
		"docs/upstream/CITATION.cff",
		".upstream/pin",
		"automation/make/maintenance.mk",
		"test/parity/testdata/robust-notes/node/node_modules/robust-words/index.js",
	} {
		cmd := exec.Command("git", "check-ignore", "--no-index", "-q", filepath.FromSlash(path))
		cmd.Dir = root
		if err := cmd.Run(); err == nil {
			t.Errorf("required source %s is ignored", path)
		}
	}
}
