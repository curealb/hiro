package codingagent

import (
	"net/url"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/internal/coding/pigidentity"
)

// Hiro hosts its issue form on GitHub. Explicit session sharing still uses
// the PiG gateway disclosed to the user before upload.
func TestHostedEndpointsUseTheIdentityOrigin(t *testing.T) {
	if BugReportIssueURL != pigidentity.HostedOrigin+"/issues/new" {
		t.Errorf("unexpected issue form %q", BugReportIssueURL)
	}
	gateway, err := url.Parse(defaultShareGatewayURL)
	if err != nil {
		t.Fatal(err)
	}
	if gateway.Scheme != "https" || gateway.Host != "pi-in-go.dev" || gateway.User != nil ||
		gateway.Path != "/v1/artifacts" || gateway.Query().Get("visibility") != "unlisted" {
		t.Errorf("unexpected share endpoint %q", defaultShareGatewayURL)
	}
	if !strings.Contains(sharePrivacyNotice, "uploads the current session to "+gateway.Host+",") {
		t.Errorf("share notice does not disclose the gateway %q", gateway.Host)
	}
}
