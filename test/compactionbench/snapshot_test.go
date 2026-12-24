// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotReplay(t *testing.T) {
	opts := fauxOptions(t)
	opts.strategy, opts.window = "layered", 65536
	opts.cwd, opts.snapshotDir = t.TempDir(), filepath.Join(t.TempDir(), "private")
	payload := strings.Repeat(strings.Repeat("a", 109)+"\n", 400)
	if err := os.WriteFile(filepath.Join(opts.cwd, "parity-read-target.txt"), []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	input := strings.Repeat("{\"prompt\":\"Run: read parity-read-target.txt\"}\n", 5)
	if err := run(t.Context(), opts, strings.NewReader(input), io.Discard); err != nil {
		t.Fatal(err)
	}
	paths, _ := filepath.Glob(filepath.Join(opts.snapshotDir, "*.json"))
	if len(paths) != 1 {
		t.Fatalf("got snapshots %v", paths)
	}
	info, err := os.Stat(paths[0])
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("snapshot permissions: %v %v", info, err)
	}
	opts.snapshotDir, opts.replay, opts.cwd = "", paths[0], ""
	var buf bytes.Buffer
	if err := run(t.Context(), opts, nil, &buf); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(&buf)
	var id string
	for i, method := range []string{"llm_summary", "micro", "micro"} {
		var r replayResult
		if err := dec.Decode(&r); err != nil {
			t.Fatal(err)
		}
		if r.Turn != 5 || r.Before < 49152 || r.After >= r.Before || len(r.Compactions) != 1 || r.Compactions[0].Method != method || r.SnapshotID == "" || (i > 0 && (r.SnapshotID != id || r.Usage.Total != 0)) {
			t.Fatalf("replay %d: %+v", i, r)
		}
		id = r.SnapshotID
	}
}

func TestReplayFrozenNotesAndIsolation(t *testing.T) {
	opts := fauxOptions(t)
	opts.window = 65536
	opts.cwd = t.TempDir()
	opts.snapshotDir = filepath.Join(t.TempDir(), "private")
	content := strings.Repeat(strings.Repeat("a", 109)+"\n", 400)
	if err := os.WriteFile(filepath.Join(opts.cwd, "parity-read-target.txt"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	input := strings.Repeat("{\"prompt\":\"Run: read parity-read-target.txt\"}\n", 5)
	if err := run(t.Context(), opts, strings.NewReader(input), io.Discard); err != nil {
		t.Fatal(err)
	}
	// Inject known notes into an overflow fixture. Overflow bypasses micro,
	// so both the summary fallback and reuse path must execute.
	path := filepath.Join(opts.snapshotDir, "0001.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var data snapshot
	if err = json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	data.Notes = "## Task\nImplementing a sparse solver.\n"
	data.Reason, data.Retry = "overflow", true
	opts.replay, opts.snapshotDir, opts.cwd = path, "", ""
	for _, variant := range []string{"layered_frozen_notes", "layered_without_notes", "summary"} {
		r, err := replayOne(t.Context(), opts, filepath.Join(t.TempDir(), "replay"), data, variant)
		if err != nil {
			t.Fatal(err)
		}
		method := "llm_summary"
		if variant == "layered_frozen_notes" {
			method = "session_memory"
		}
		if len(r.Compactions) != 1 || r.Compactions[0].Method != method || (method == "session_memory" && r.Usage.Total != 0) {
			t.Fatalf("unexpected attribution: %+v", r)
		}
	}
}
