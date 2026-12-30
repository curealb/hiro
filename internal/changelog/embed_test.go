package changelog

import (
	"bytes"
	"io"
	"os"
	"testing"
)

func TestBundledChangelogFrameMatchesSource(t *testing.T) {
	want, err := os.ReadFile("../../docs/upstream/CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	if Text() != string(want) {
		t.Fatal("embedded changelog differs from docs/upstream/CHANGELOG.md")
	}
	got, err := io.ReadAll(Reader())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("streamed changelog differs from docs/upstream/CHANGELOG.md")
	}
}
