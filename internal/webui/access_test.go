package webui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Pi-in-Go/PiG/internal/ownerfile"
)

func TestWebLinkSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	link := func(dir string, port int) string {
		t.Helper()
		a := &app{agentDir: dir}
		token, err := a.accessToken(port)
		if err != nil || token == "" {
			t.Fatalf("accessToken(%d): %v", port, err)
		}
		return token
	}
	token := link(dir, 3080)
	if link(dir, 3080) != token {
		t.Fatal("restart changed the access token")
	}
	if link(dir, 3081) == token || link(t.TempDir(), 3080) == token {
		t.Fatal("access token shared across ports or agent directories")
	}
	path := filepath.Join(dir, "web", "access-3080.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if private, err := ownerfile.OwnerOnly(path, info); err != nil || !private {
		t.Fatalf("access file permissions: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if link(dir, 3080) == token {
		t.Fatal("removing the access file did not reset the link")
	}
	if err := os.WriteFile(path, []byte(`""`), 0600); err != nil {
		t.Fatal(err)
	}
	a := &app{agentDir: dir}
	if _, err := a.accessToken(3080); err == nil {
		t.Fatal("accepted an empty saved token")
	}
}

func TestWebRandomPortKeepsNoToken(t *testing.T) {
	a := &app{agentDir: t.TempDir()}
	first, err := a.accessToken(0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.accessToken(0)
	if err != nil || first == second {
		t.Fatalf("expected a fresh temporary link: %v", err)
	}
	if files, err := os.ReadDir(a.agentDir); err != nil || len(files) != 0 {
		t.Fatalf("temporary access left files %v: %v", files, err)
	}
}
