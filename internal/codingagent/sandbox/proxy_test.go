package sandbox

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

func TestMatchDomain(t *testing.T) {
	patterns := []string{"github.com", "*.golang.org"}

	cases := []struct {
		host string
		want bool
	}{
		{"github.com", true},
		{"GITHUB.COM:443", true},
		{"proxy.golang.org:443", true},
		{"a.b.golang.org", true},
		{"golang.org", false},
		{"evilgithub.com", false},
		{"example.com", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := MatchDomain(tc.host, patterns); got != tc.want {
			t.Errorf("MatchDomain(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}

	if MatchDomain("github.com", nil) {
		t.Fatal("empty allowlist must deny all hosts")
	}
}

func TestProxyAllowsAndBlocksHTTPAndConnect(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, "hello-from-backend")
	}))
	defer backend.Close()

	var mu sync.Mutex
	var blocked []string
	proxy, err := StartProxy([]string{"127.0.0.1"}, func(host, reason string) {
		mu.Lock()
		blocked = append(blocked, host+":"+reason)
		mu.Unlock()
	})
	if err != nil {
		t.Fatalf("StartProxy: %v", err)
	}
	defer func() { _ = proxy.Close() }()

	proxyURL, err := url.Parse(proxy.URL())
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
	}

	// 1. Allowed HTTP request succeeds.
	resp, err := client.Get(backend.URL)
	if err != nil {
		t.Fatalf("allowed HTTP request failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "hello-from-backend" {
		t.Fatalf("unexpected allowed response: status=%d body=%q", resp.StatusCode, string(body))
	}

	// 2. Blocked HTTP request returns 403 and triggers onBlock.
	resp, err = client.Get("http://blocked.example.com/secret")
	if err != nil {
		t.Fatalf("blocked HTTP request transport error: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for blocked HTTP domain, got %d", resp.StatusCode)
	}

	// 3. Blocked CONNECT request returns 403 and triggers onBlock.
	conn, err := net.Dial("tcp", proxy.Addr())
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	defer conn.Close()
	_, _ = fmt.Fprintf(conn, "CONNECT evil.example.com:443 HTTP/1.1\r\nHost: evil.example.com:443\r\n\r\n")
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("read CONNECT response: %v", err)
	}
	if !strings.Contains(statusLine, "403") {
		t.Fatalf("expected 403 for blocked CONNECT, got %q", statusLine)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(blocked) != 2 || blocked[0] != "blocked.example.com:domain_not_allowed" || blocked[1] != "evil.example.com:domain_not_allowed" {
		t.Fatalf("unexpected blocked log: %v", blocked)
	}
}
