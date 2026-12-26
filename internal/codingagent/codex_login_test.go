package codingagent

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/ai"
)

func TestLocalCodexLogin(t *testing.T) {
	dir, home := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", home)
	auth, err := ai.NewAuthStorage(filepath.Join(dir, "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Hour).Unix()
	const provider = "openai-codex"
	if err := auth.Set(provider, ai.Credential{Type: ai.CredentialOAuth, Access: "hiro", Refresh: "private", Expires: expires * 1000}); err != nil {
		t.Fatal(err)
	}
	r := NewModelRegistry(dir)
	r.SetAuthStorage(auth)
	write := func(id string, exp int64) string {
		payload := fmt.Sprintf(`{"exp":%d,"https://api.openai.com/auth":{"chatgpt_account_id":%q}}`, exp, id)
		token := "test." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".test"
		raw := fmt.Sprintf(`{"auth_mode":"chatgpt","tokens":{"access_token":%q,"refresh_token":"codex-private"}}`, token)
		if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		return token
	}
	check := func(want string) {
		t.Helper()
		res, err := r.ResolveRegistryProviderAuth(t.Context(), provider)
		if err != nil || (want == "") != (res == nil) || res != nil && res.Auth.APIKey != want {
			t.Fatalf("unexpected login source or availability: %v", err)
		}
	}
	first := write("first", expires)
	check("hiro")
	if err := SetLocalCodexEnabled(dir, true); err != nil {
		t.Fatal(err)
	}
	check(first)
	check(write("next", expires))
	cred, err := r.ReadCredential(t.Context(), provider)
	if err != nil || cred == nil || cred.Refresh != "" {
		t.Fatal("only the external access token should reach the runtime")
	}
	write("expired", 1)
	check("")
	if err := SetLocalCodexEnabled(dir, false); err != nil {
		t.Fatal(err)
	}
	check("hiro")
}
