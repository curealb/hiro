package coding

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/internal/codingagent/sandbox"
	"github.com/Pi-in-Go/PiG/internal/codingagent/tools"
)

func bwrapAvailable(t *testing.T) bool {
	t.Helper()
	bwrapPath, err := exec.LookPath("bwrap")
	if err != nil {
		return false
	}
	// Probe whether user namespaces are permitted in the current execution environment.
	out, err := exec.Command(bwrapPath, "--ro-bind", "/", "/", "--", "/bin/true").CombinedOutput()
	if err != nil {
		t.Logf("bwrap probe unavailable in this environment: %v (%s)", err, strings.TrimSpace(string(out)))
		return false
	}
	return true
}

func TestSessionSandboxEndToEndWithBwrap(t *testing.T) {
	if !bwrapAvailable(t) {
		t.Skip("bwrap user-namespace execution is unavailable in this environment")
	}

	root := t.TempDir()
	ws := filepath.Join(root, "workspace")
	outside := filepath.Join(root, "outside")
	secretDir := filepath.Join(root, "secret-ssh")
	for _, d := range []string{ws, outside, secretDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(secretDir, "id_rsa"), []byte("TOP_SECRET_KEY"), 0o600); err != nil {
		t.Fatal(err)
	}

	model := fakeModelWithProvider(&scriptedProvider{})
	sess, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: model, NoSession: true})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	cfg := sandbox.DefaultConfig(ws)
	cfg.DenyReadPaths = []string{secretDir}
	cfg.ExcludedCommands = []string{"echo excluded-ok"}

	mgr, err := sess.EnableSandbox(cfg)
	if err != nil {
		t.Fatalf("EnableSandbox: %v", err)
	}

	bashTool := sess.NewSandboxedBashTool()
	bashTool.CWD = ws

	runBash := func(cmd string) (string, error) {
		raw, _ := json.Marshal(map[string]any{"command": cmd})
		res, err := bashTool.Execute(t.Context(), "tc", raw, nil)
		text := (agent.ToolResultMessage{Content: res.Content}).Text()
		return text, err
	}

	// 1. Writing inside workspace succeeds.
	if out, err := runBash("echo hello-ws > inside.txt && cat inside.txt"); err != nil || !strings.Contains(out, "hello-ws") {
		t.Fatalf("expected workspace write to succeed, got out=%q err=%v", out, err)
	}

	// 2. Writing to read-only root outside workspace fails with EROFS and annotates violation.
	started := time.Now()
	roTarget := "/etc/hiro-sandbox-escape-test"
	out, _ := runBash("touch " + sandbox.ShellQuote(roTarget))
	if !strings.Contains(strings.ToLower(out), "read-only file system") {
		t.Fatalf("expected Read-only file system error on %s, got out=%q", roTarget, out)
	}
	annotated := mgr.AnnotateFailure("touch "+roTarget, out, started)
	if !strings.Contains(annotated, "<sandbox_violations>") {
		t.Fatalf("expected <sandbox_violations> annotation, got:\n%s", annotated)
	}

	// 2b. Host /tmp paths outside workspace are completely isolated by --tmpfs /tmp.
	outsideFile := filepath.Join(outside, "escape.txt")
	_, _ = runBash("touch " + sandbox.ShellQuote(outsideFile))
	if _, statErr := os.Stat(outsideFile); statErr == nil {
		t.Fatal("escape.txt must not exist outside workspace")
	}

	// 3. Masked secret directory appears empty inside sandbox.
	secretOut, _ := runBash("ls -A " + sandbox.ShellQuote(secretDir))
	if strings.Contains(secretOut, "id_rsa") {
		t.Fatalf("secret directory must be masked, got ls output: %q", secretOut)
	}

	// 4. Excluded command runs unsandboxed.
	exOut, err := runBash("echo excluded-ok")
	if err != nil || !strings.Contains(exOut, "excluded-ok") {
		t.Fatalf("expected excluded command to run, got out=%q err=%v", exOut, err)
	}
}

func TestSessionSandboxProxyDomainFiltering(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "proxy-ok")
	}))
	defer backend.Close()

	model := fakeModelWithProvider(&scriptedProvider{})
	sess, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: model, NoSession: true})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	cfg := sandbox.DefaultConfig(t.TempDir())
	cfg.AllowNetwork = true
	cfg.AllowedDomains = []string{"127.0.0.1"}

	mgr, err := sess.EnableSandbox(cfg)
	if err != nil {
		t.Fatalf("EnableSandbox: %v", err)
	}
	if mgr.Proxy() == nil {
		t.Fatal("expected host proxy to start when AllowNetwork && AllowedDomains are set")
	}

	// Verify wrapped command injects HTTP_PROXY pointing to the session's host proxy.
	wrapped, sandboxed, err := mgr.WrapCommand("curl " + backend.URL)
	if err != nil || !sandboxed {
		t.Fatalf("WrapCommand failed: (%q, %v, %v)", wrapped, sandboxed, err)
	}
	if !strings.Contains(wrapped, mgr.Proxy().URL()) {
		t.Fatalf("expected wrapped command to inject proxy URL %q, got:\n%s", mgr.Proxy().URL(), wrapped)
	}
}

func TestSessionSandboxWrapErrorBlocksLaunch(t *testing.T) {
	s, err := NewSession(newTestServicesSmallKeep(t), SessionOptions{Model: fakeModelWithProvider(&scriptedProvider{}), NoSession: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.EnableSandbox(sandbox.DefaultConfig(" ")); err != nil {
		t.Fatal(err)
	}
	spawn := s.SandboxSpawnHook()(tools.BashSpawnContext{Command: "echo test"})
	if spawn.Command == "echo test" {
		t.Fatal("failed sandbox setup left original command executable")
	}
}
