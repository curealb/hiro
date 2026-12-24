package sandbox

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// MatchDomain reports whether host (with optional :port) is permitted by
// allowedPatterns. Empty allowedPatterns denies all hosts (default-deny).
// Supported patterns:
//   - exact host: "github.com"
//   - wildcard subdomain: "*.github.com" (matches api.github.com, not evilgithub.com)
func MatchDomain(host string, allowedPatterns []string) bool {
	if len(allowedPatterns) == 0 {
		return false
	}
	normalized := normalizeHost(host)
	if normalized == "" {
		return false
	}
	for _, raw := range allowedPatterns {
		pattern := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
		if pattern == "" {
			continue
		}
		if pattern == "*" {
			return true
		}
		if strings.HasPrefix(pattern, "*.") {
			suffix := pattern[1:] // ".example.com"
			if len(normalized) > len(suffix) && strings.HasSuffix(normalized, suffix) {
				return true
			}
			continue
		}
		if normalized == pattern {
			return true
		}
	}
	return false
}

func normalizeHost(raw string) string {
	h := strings.TrimSpace(raw)
	if h == "" {
		return ""
	}
	if splitHost, _, err := net.SplitHostPort(h); err == nil {
		h = splitHost
	} else {
		// Strip brackets around bare IPv6 literals if present.
		h = strings.TrimPrefix(strings.TrimSuffix(h, "]"), "[")
	}
	return strings.ToLower(strings.TrimSuffix(h, "."))
}

// Proxy is a lightweight host-side HTTP/HTTPS forward proxy that enforces
// L7 domain allowlisting for sandboxed commands.
// Mirrors the host-side network proxy in @anthropic-ai/sandbox-runtime.
type Proxy struct {
	mu             sync.RWMutex
	allowedDomains []string
	onBlock        func(host, reason string)

	listener  net.Listener
	server    *http.Server
	transport *http.Transport
	dialer    *net.Dialer
}

// StartProxy starts a host-side forward proxy listening on 127.0.0.1:0.
// onBlock, if non-nil, is called whenever a request is rejected by the allowlist.
func StartProxy(allowedDomains []string, onBlock func(host, reason string)) (*Proxy, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("sandbox proxy listen: %w", err)
	}

	p := &Proxy{
		allowedDomains: append([]string(nil), allowedDomains...),
		onBlock:        onBlock,
		listener:       ln,
		dialer: &net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		},
		transport: &http.Transport{
			Proxy:                 nil, // never recurse through env proxy
			ForceAttemptHTTP2:     false,
			MaxIdleConns:          32,
			IdleConnTimeout:       30 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
		},
	}
	p.server = &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		_ = p.server.Serve(ln)
	}()
	return p, nil
}

// Addr returns the host:port the proxy is listening on.
func (p *Proxy) Addr() string {
	if p == nil || p.listener == nil {
		return ""
	}
	return p.listener.Addr().String()
}

// URL returns the http://host:port URL suitable for HTTP_PROXY / HTTPS_PROXY.
func (p *Proxy) URL() string {
	addr := p.Addr()
	if addr == "" {
		return ""
	}
	return "http://" + addr
}

// EnvOverrides returns standard proxy environment variables pointing at this proxy.
func (p *Proxy) EnvOverrides() map[string]string {
	u := p.URL()
	if u == "" {
		return nil
	}
	return map[string]string{
		"HTTP_PROXY":  u,
		"HTTPS_PROXY": u,
		"http_proxy":  u,
		"https_proxy": u,
	}
}

// SetAllowedDomains replaces the live domain allowlist safely.
func (p *Proxy) SetAllowedDomains(domains []string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.allowedDomains = append([]string(nil), domains...)
	p.mu.Unlock()
}

// Close shuts down the proxy server and closes idle upstream connections.
func (p *Proxy) Close() error {
	if p == nil {
		return nil
	}
	p.transport.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return p.server.Shutdown(ctx)
}

func (p *Proxy) isAllowed(host string) bool {
	p.mu.RLock()
	domains := p.allowedDomains
	p.mu.RUnlock()
	return MatchDomain(host, domains)
}

func (p *Proxy) recordBlock(host, reason string) {
	p.mu.RLock()
	cb := p.onBlock
	p.mu.RUnlock()
	if cb != nil {
		cb(normalizeHost(host), reason)
	}
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r)
		return
	}
	p.handleHTTP(w, r)
}

func (p *Proxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	target := r.Host
	if !p.isAllowed(target) {
		p.recordBlock(target, "domain_not_allowed")
		http.Error(w, fmt.Sprintf("sandbox proxy: domain %q is not allowed", normalizeHost(target)), http.StatusForbidden)
		return
	}

	upstream, err := p.dialer.DialContext(r.Context(), "tcp", target)
	if err != nil {
		http.Error(w, fmt.Sprintf("sandbox proxy: dial %s failed: %v", target, err), http.StatusBadGateway)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(w, "sandbox proxy: hijacking unsupported", http.StatusInternalServerError)
		return
	}
	clientConn, buf, err := hj.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}

	if _, err := clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		_ = clientConn.Close()
		_ = upstream.Close()
		return
	}

	// Drain any bytes buffered by the HTTP server before relaying raw TCP.
	if buf.Reader.Buffered() > 0 {
		buffered := make([]byte, buf.Reader.Buffered())
		if n, _ := buf.Read(buffered); n > 0 {
			_, _ = upstream.Write(buffered[:n])
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(upstream, clientConn)
		if tc, ok := upstream.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(clientConn, upstream)
		if tc, ok := clientConn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	wg.Wait()
	_ = clientConn.Close()
	_ = upstream.Close()
}

func (p *Proxy) handleHTTP(w http.ResponseWriter, r *http.Request) {
	host := r.URL.Host
	if host == "" {
		host = r.Host
	}
	if !p.isAllowed(host) {
		p.recordBlock(host, "domain_not_allowed")
		http.Error(w, fmt.Sprintf("sandbox proxy: domain %q is not allowed", normalizeHost(host)), http.StatusForbidden)
		return
	}

	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	if outReq.URL.Scheme == "" {
		outReq.URL.Scheme = "http"
	}
	if outReq.URL.Host == "" {
		outReq.URL.Host = host
	}
	removeHopByHopHeaders(outReq.Header)

	resp, err := p.transport.RoundTrip(outReq)
	if err != nil {
		http.Error(w, fmt.Sprintf("sandbox proxy: upstream error: %v", err), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	removeHopByHopHeaders(resp.Header)
	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func removeHopByHopHeaders(h http.Header) {
	for _, k := range []string{
		"Connection",
		"Keep-Alive",
		"Proxy-Authenticate",
		"Proxy-Authorization",
		"Proxy-Connection",
		"Te",
		"Trailers",
		"Transfer-Encoding",
		"Upgrade",
	} {
		h.Del(k)
	}
}
