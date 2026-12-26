package analysis

import (
	"fmt"
	"net/netip"
	"net/url"
	"strings"
	"unicode"
)

// ExternalConfig contains only destinations provided in user settings. It never
// imports stdio commands, headers or credentials from the coding session.
type ExternalConfig struct {
	MCPServers []MCPServer `json:"mcpServers"`
	SearchURL  string      `json:"searchUrl"`
}

type MCPServer struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

func (c ExternalConfig) Validate() error {
	if len(c.MCPServers) > 16 {
		return fmt.Errorf("analysis.external.mcpServers supports up to 16 servers")
	}
	if c.SearchURL != "" && !validEndpoint(c.SearchURL) {
		return fmt.Errorf("analysis.external.searchUrl requires HTTPS or loopback HTTP without credentials, query or fragment")
	}
	seen := make(map[string]bool)
	for i, server := range c.MCPServers {
		if server.Name == "" || len(server.Name) > 64 || seen[server.Name] ||
			strings.IndexFunc(server.Name, func(r rune) bool {
				return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("-_.", r)
			}) >= 0 {
			return fmt.Errorf("analysis.external.mcpServers[%d] requires a unique name of letters, digits, '-', '_' or '.'", i)
		}
		seen[server.Name] = true
		if !validEndpoint(server.URL) {
			return fmt.Errorf("analysis.external.mcpServers[%d] requires HTTPS or loopback HTTP without credentials, query or fragment", i)
		}
	}
	return nil
}

func validEndpoint(raw string) bool {
	if len(raw) > 2048 || strings.ContainsAny(raw, "?#\\ ") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return false
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || ip.IsLoopback())
}
