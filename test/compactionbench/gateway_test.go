// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBudgetGateway(t *testing.T) {
	// Exercise the actual provider binding, including the native window.
	dir, err := os.MkdirTemp("", "pig-socket-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "api.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if _, err := io.Copy(io.Discard, req.Body); err != nil {
			t.Error(err)
		}
		if req.URL.Path != "/chat/completions" || req.Header.Get("Authorization") != "" {
			t.Errorf("bad request %s", req.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"gateway-ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	})}
	go server.Serve(l)
	defer server.Close()
	t.Setenv("DEEPSEEK_API_KEY", "dummy")
	for _, spec := range []string{"deepseek/deepseek-flash", "deepseek/deepseek-v4-pro"} {
		for _, win := range []int{0, 65536} {
			opts := fauxOptions(t)
			opts.model, opts.window, opts.gateway = spec, win, socket
			var out strings.Builder
			if err := run(t.Context(), opts, strings.NewReader("{\"prompt\":\"test\"}\n"), &out); err != nil || !strings.Contains(out.String(), "gateway-ok") {
				t.Fatalf("model did not use socket: %v %s", err, out.String())
			}
		}
	}
}
