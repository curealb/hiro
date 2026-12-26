package cli

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func TestWebArgs(t *testing.T) {
	var out, stderr bytes.Buffer
	opts, args, code := parseWebArgs(nil, &out, &stderr)
	if code != 0 || opts == nil || opts.port != 3080 || opts.noOpen || opts.requireToken || !slices.Equal(args, []string{"--mode", "rpc"}) {
		t.Fatalf("defaults: %+v, args %q, code %d", opts, args, code)
	}
	opts, args, code = parseWebArgs([]string{"--require-token"}, &out, &stderr)
	if code != 0 || opts == nil || !opts.requireToken || !slices.Equal(args, []string{"--mode", "rpc"}) {
		t.Fatalf("private link: %+v, args %q, code %d", opts, args, code)
	}
	opts, args, code = parseWebArgs([]string{"--offline", "--port=0", "--model", "test-faux/faux-1", "--no-open", "-e", "test.mjs"}, &out, &stderr)
	want := []string{"--mode", "rpc", "--offline", "--model", "test-faux/faux-1", "-e", "test.mjs"}
	if code != 0 || opts == nil || opts.port != 0 || !opts.noOpen || !slices.Equal(args, want) {
		t.Fatalf("options: %+v, args %q, code %d", opts, args, code)
	}
	for _, bad := range [][]string{{"--port", "-1"}, {"--port=65536"}, {"--port"}, {"--host", "0.0.0.0"}, {"--mode", "rpc"}, {"prompt"}} {
		stderr.Reset()
		if opts, _, code := parseWebArgs(bad, &out, &stderr); opts != nil || code == 0 || stderr.Len() == 0 {
			t.Errorf("accepted %q", bad)
		}
	}
	if opts, _, code := parseWebArgs([]string{"--help"}, &out, &stderr); opts != nil || code != 0 || !strings.Contains(out.String(), "hiro web") {
		t.Errorf("help: %q", out.String())
	}
}
