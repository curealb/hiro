package tools

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/internal/codingagent/editguard"
)

// Simulate a path replacement between opening the stream and returning its
// bytes. The cache must continue to describe what the reader actually saw.
func TestGuardObservesStream(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.txt")
	before := strings.Repeat("observed\n", 12000)
	if err := os.WriteFile(path, []byte(before), 0600); err != nil {
		t.Fatal(err)
	}
	cache := editguard.NewFileStateCache(dir)
	history := editguard.NewLiveHistory(dir)
	defer history.Close()
	ctx := WithFileGuard(t.Context(), cache, history)
	read := ReadTool{CWD: dir, Operations: &ReadOperations{
		Access: func(string) error { return nil },
		CreateReadStream: func(_ context.Context, path string) (*ReadStream, error) {
			if err := os.WriteFile(path, []byte("new contents"), 0600); err != nil {
				return nil, err
			}
			return NewReadStream(io.NopCloser(strings.NewReader(before))), nil
		},
	}}
	out, err := read.Execute(ctx, "read", json.RawMessage(`{"path":"sample.txt","limit":1}`), nil)
	if err != nil || out.IsError {
		t.Fatal(out, err)
	}
	if snap, ok := cache.Get(path); !ok || snap.Size != int64(len(before)) {
		t.Fatal("lost observed version", snap)
	}
	if err := cache.ValidateBeforeEdit(path, false); !errors.Is(err, editguard.ErrFileModifiedExternally) {
		t.Fatal("trusted replacement", err)
	}
	write := WriteTool{CWD: dir}
	out, err = write.Execute(ctx, "write", json.RawMessage(`{"path":"sample.txt","content":"overwrite"}`), nil)
	if err != nil || !out.IsError {
		t.Fatal(out, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "new contents" || len(history.Checkpoints()) != 0 {
		t.Fatal(string(data), err)
	}
}
