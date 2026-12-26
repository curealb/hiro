package coding

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodingRewindCommand(t *testing.T) {
	s, err := NewSession(newTestServices(t), SessionOptions{Model: fakeModel()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.EnableCodingEditGuard()
	write := func(raw string) {
		t.Helper()
		if text, bad := codingCall(t, s, "write", raw); bad {
			t.Fatal(text)
		}
	}
	write(`{"path":"first","content":"a"}`)
	stale := s.RewindPoints()[0]
	write(`{"path":"second","content":"b"}`)
	if _, err := s.RewindCommand(stale.Token); err == nil {
		t.Fatal("accepted stale preview")
	}
	preview, err := s.RewindCommand("")
	if err != nil || !strings.Contains(preview, s.RewindPoints()[1].Token) {
		t.Fatal(preview, err)
	}
	if _, err := s.RewindCommand(s.RewindPoints()[1].Token); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(s.CWD(), "first")); string(data) != "a" {
		t.Fatal("changed first")
	}
	if _, err := os.Stat(filepath.Join(s.CWD(), "second")); !os.IsNotExist(err) {
		t.Fatal("did not remove second")
	}
}
