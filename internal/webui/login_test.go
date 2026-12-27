package webui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/Pi-in-Go/PiG/ai"
)

func TestLogoutUnregisteredStoredProvider(t *testing.T) {
	a, s := analysisTestApp(t)
	auth := s.Services().Auth()
	const provider = "removed-provider"
	credential := ai.Credential{Type: ai.CredentialAPIKey, Key: "only-for-this-test"}
	if err := auth.Set(provider, credential); err != nil {
		t.Fatal(err)
	}
	findAccount := func() *account {
		t.Helper()
		w := httptest.NewRecorder()
		a.accounts(w, httptest.NewRequest(http.MethodGet, "/api/accounts", nil))
		var rows []account
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &rows) != nil || bytes.Contains(w.Body.Bytes(), []byte(credential.Key)) {
			t.Fatal("invalid account list or exposed credential")
		}
		idx := slices.IndexFunc(rows, func(row account) bool { return row.ID == provider })
		if idx < 0 {
			return nil
		}
		return &rows[idx]
	}
	row := findAccount()
	if row == nil || row.OAuth || row.APIKey || row.Version == "" || row.Stored != credential.Type {
		t.Fatal("expected an unregistered provider with a logout option only")
	}
	payload, err := json.Marshal(map[string]any{
		"provider": row.ID, "kind": row.Stored, "version": row.Version, "confirmed": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/logout", bytes.NewReader(payload))
	r.Header.Set("X-Hiro-Session", s.ID())
	w := httptest.NewRecorder()
	a.logout(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("logout failed: %d %s", w.Code, w.Body)
	}
	if _, ok, err := auth.GetRaw(provider); err != nil || ok || findAccount() != nil {
		t.Fatal("unregistered credential still present after logout")
	}
}

func TestLogoutDoesNotDeleteOverriddenCredential(t *testing.T) {
	a, s := analysisTestApp(t)
	auth := s.Services().Auth()
	original := ai.Credential{Type: ai.CredentialAPIKey, Key: "stored-test-key"}
	if err := auth.Set("openai", original); err != nil {
		t.Fatal(err)
	}
	credential, ok, err := auth.GetRaw("openai")
	if err != nil || !ok {
		t.Fatal("missing credential", err)
	}
	payload, err := json.Marshal(map[string]any{
		"provider": "openai", "kind": original.Type, "version": a.credentialVersion("openai", credential), "confirmed": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.ModelRegistry().SetRuntimeAPIKey("openai", "temporary-test-key")
	r := httptest.NewRequest(http.MethodPost, "/api/logout", bytes.NewReader(payload))
	r.Header.Set("X-Hiro-Session", s.ID())
	w := httptest.NewRecorder()
	a.logout(w, r)
	if w.Code != http.StatusConflict {
		t.Fatalf("logout accepted a shadowed credential: %d", w.Code)
	}
	if stored, ok, err := auth.GetRaw("openai"); err != nil || !ok || stored.Key != original.Key {
		t.Error("stored credential changed")
	}
	if key, ok := s.ModelRegistry().RuntimeAPIKey("openai"); !ok || key != "temporary-test-key" {
		t.Error("temporary credential changed")
	}
}
