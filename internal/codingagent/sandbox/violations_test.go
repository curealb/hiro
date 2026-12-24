package sandbox

import (
	"strings"
	"testing"
	"time"
)

func TestViolationStoreBoundsAndSince(t *testing.T) {
	store := NewViolationStore(2)
	t1 := time.Now().Add(-2 * time.Second)
	t2 := time.Now().Add(-1 * time.Second)
	t3 := time.Now()

	store.Record(Violation{Timestamp: t1, Kind: ViolationNetwork, Target: "a.com", Reason: "domain_not_allowed"})
	store.Record(Violation{Timestamp: t2, Kind: ViolationNetwork, Target: "b.com", Reason: "domain_not_allowed"})
	store.Record(Violation{Timestamp: t3, Kind: ViolationNetwork, Target: "c.com", Reason: "domain_not_allowed"})

	all := store.List()
	if len(all) != 2 || all[0].Target != "b.com" || all[1].Target != "c.com" {
		t.Fatalf("expected bounded 2 entries [b.com c.com], got %+v", all)
	}

	recent := store.Since(t3)
	if len(recent) != 1 || recent[0].Target != "c.com" {
		t.Fatalf("Since(t3) = %+v, want [c.com]", recent)
	}
}

func TestAnnotateStderrCombinesExplicitAndDetectedViolations(t *testing.T) {
	// No violations -> unchanged output.
	if got := AnnotateStderr("go test ./...", "PASS\n", nil); got != "PASS\n" {
		t.Fatalf("expected unchanged output, got %q", got)
	}

	// Read-only filesystem stderr -> annotated with filesystem hint.
	fsOut := AnnotateStderr("touch /etc/foo", "touch: cannot touch '/etc/foo': Read-only file system", nil)
	if !strings.Contains(fsOut, "<sandbox_violations>") || !strings.Contains(fsOut, "read-only root filesystem") {
		t.Fatalf("expected filesystem violation annotation, got:\n%s", fsOut)
	}

	// Explicit proxy network violation takes precedence over generic network stderr hint.
	netOut := AnnotateStderr(
		"curl http://evil.com",
		"curl: (56) Received HTTP code 403; Could not resolve host",
		[]Violation{{Kind: ViolationNetwork, Target: "evil.com", Reason: "domain_not_allowed"}},
	)
	if !strings.Contains(netOut, "[network] evil.com: domain_not_allowed") {
		t.Fatalf("expected explicit proxy domain in annotation, got:\n%s", netOut)
	}
	if strings.Contains(netOut, "--unshare-net") {
		t.Fatalf("should not duplicate generic network hint when explicit network violation exists:\n%s", netOut)
	}
}
