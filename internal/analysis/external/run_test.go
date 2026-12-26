package external

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Pi-in-Go/PiG/internal/analysis"
	"github.com/Pi-in-Go/PiG/mcp"
)

func TestAnalysisExternal(t *testing.T) {
	for _, bad := range []string{"http://example.com/search", "file:///tmp", "http://localhost@untrusted.test", "https://user:pass@example.org/", "https://example.org/?key=bad", "https://example.org/#bad", "http://127.0.0.1.example.com", "https:///path"} {
		if (analysis.ExternalConfig{SearchURL: bad}).Validate() == nil {
			t.Errorf("accepted endpoint %s", bad)
		}
	}
	for _, good := range []string{"https://search.example.org/search", "http://[::1]:8080/mcp", "http://localhost:8080/search"} {
		if err := (analysis.ExternalConfig{SearchURL: good}).Validate(); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	var calls atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("forwarded credentials")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/unexpected", http.StatusFound)
		case "/search":
			if r.Method != "GET" || r.URL.Query().Get("q") != "词 & q=2" || r.URL.Query().Get("format") != "json" || len(r.URL.Query()) != 2 {
				t.Errorf("search: %s %s", r.Method, r.URL)
			}
			_, _ = w.Write([]byte(`{"results":[{"title":"示例","url":"https://example.org/","content":"中文片段，中文片段","unknown":"unused"}]}`))
		case "/too-large":
			_, _ = w.Write([]byte(strings.Repeat("a", responseLimit+1)))
		case "/mcp":
			var req struct {
				ID     any
				Method string
				Params map[string]any
			}
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil {
				t.Error("expected MCP POST")
				return
			}
			var result any
			switch req.Method {
			case "initialize":
				result = map[string]any{"protocolVersion": mcp.LatestProtocolVersion, "serverInfo": map[string]any{"name": "fixture", "version": "1"}, "capabilities": map[string]any{"resources": map[string]any{}}, "instructions": "unused"}
			case "notifications/initialized":
				w.WriteHeader(202)
				return
			case "resources/list":
				if req.Params["cursor"] != "p2" {
					t.Errorf("wrong cursor: %v", req.Params)
				}
				result = json.RawMessage(`{"resources":[{"name":"one","uri":"docs://one","_meta":{"unused":1}}],"nextCursor":"p3"}`)
			case "resources/templates/list":
				result = json.RawMessage(`{"resourceTemplates":[{"name":"by-id","uriTemplate":"docs://{id}"}]}`)
			case "resources/read":
				if req.Params["uri"] == "docs://blob" {
					result = json.RawMessage(`{"contents":[{"uri":"docs://blob","blob":"QUJD"}]}`)
				} else {
					if req.Params["uri"] != "docs://one" {
						t.Error("wrong URI")
					}
					result = json.RawMessage(`{"contents":[{"uri":"docs://one","text":"resource text","_meta":{"unused":1}}]}`)
				}
			default:
				t.Errorf("unexpected MCP method %q", req.Method)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		default:
			t.Errorf("unexpected destination %s", r.URL)
		}
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()
	cfg := analysis.ExternalConfig{SearchURL: srv.URL + "/search", MCPServers: []analysis.MCPServer{{Name: "local", URL: srv.URL + "/mcp"}}}
	deny := errors.New("declined")
	var confirmed int
	approve := func(_ context.Context, title, detail string) error {
		if !strings.Contains(detail, srv.URL) || !strings.Contains(detail, "模型") {
			t.Error("missing destination or disclosure")
		}
		confirmed++
		return nil
	}
	reject := func(_ context.Context, _, detail string) error {
		if !strings.Contains(detail, "docs://one") {
			t.Error("missing outbound arguments")
		}
		return deny
	}
	ctx := t.Context()
	if got, err := Run(ctx, cfg, "list_mcp_resources", Args{}, nil, 2*time.Second, 500); err != nil || !strings.Contains(got, "local") || strings.Contains(got, srv.URL) {
		t.Fatalf("discovery: %s, %v", got, err)
	}
	if _, err := Run(ctx, cfg, "read_mcp_resource", Args{Server: "local", URI: "docs://one"}, reject, 2*time.Second, 500); !errors.Is(err, deny) {
		t.Fatal("confirmation bypassed")
	}
	for _, args := range []Args{{Server: "unknown", URI: "docs://one"}, {Server: "local", URI: "file:///tmp/secret"}} {
		if _, err := Run(ctx, cfg, "read_mcp_resource", args, approve, time.Second, 500); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	if calls.Load() != 0 || confirmed != 0 {
		t.Fatal("requests sent before approval")
	}
	for _, tc := range []struct {
		name string
		args Args
		want string
	}{
		{"list_mcp_resources", Args{Server: "local", Cursor: "p2"}, `"nextCursor":"p3"`},
		{"list_mcp_resource_templates", Args{Server: "local"}, "docs://{id}"},
		{"read_mcp_resource", Args{Server: "local", URI: "docs://one"}, "resource text"},
		{"web_search", Args{Query: "词 & q=2"}, "中文片段"},
	} {
		out, err := Run(ctx, cfg, tc.name, tc.args, approve, 3*time.Second, 512)
		if err != nil || !strings.Contains(out, tc.want) || strings.Contains(out, "unused") {
			t.Errorf("%s: %q / %v", tc.name, out, err)
		}
	}
	if confirmed != 4 {
		t.Fatalf("confirmations %d", confirmed)
	}
	if _, err := Run(ctx, cfg, "read_mcp_resource", Args{Server: "local", URI: "docs://blob"}, approve, 2*time.Second, 512); err == nil {
		t.Error("accepted blob")
	}
	if out, err := Run(ctx, cfg, "web_search", Args{Query: "词 & q=2"}, approve, 2*time.Second, 83); err != nil || len(out) > 83 || !utf8.ValidString(out) || !strings.Contains(out, "truncated") {
		t.Fatalf("bad clipping: %q %v", out, err)
	}
	for _, path := range []string{"/redirect", "/too-large"} {
		cfg.SearchURL = srv.URL + path
		if _, err := Run(ctx, cfg, "web_search", Args{Query: "test"}, approve, 2*time.Second, 512); err == nil {
			t.Errorf("accepted %s", path)
		}
	}
}
