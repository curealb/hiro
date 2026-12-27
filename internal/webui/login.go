package webui

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

type account struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	OAuth      bool              `json:"oauth"`
	APIKey     bool              `json:"apiKey"`
	Configured bool              `json:"configured"`
	LocalCodex bool              `json:"localCodex,omitempty"`
	Stored     ai.CredentialType `json:"stored,omitempty"`
	Version    string            `json:"version,omitempty"`
}

// An opaque version binds confirmation to one stored credential, including
// changes made outside the Web process. Never resolve a configured command.
func (a *app) credentialVersion(provider string, c ai.Credential) string {
	raw, err := c.MarshalJSON()
	if err != nil {
		return ""
	}
	mac := hmac.New(sha256.New, a.logoutKey)
	mac.Write([]byte(provider + "\x00"))
	mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil))
}

func (a *app) accounts(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	s := a.session
	a.mu.Unlock()
	runtime := s.ModelRuntime()
	auth := s.Services().Auth()
	stored := make(map[string]bool)
	if auth != nil {
		credentials, _ := auth.List(r.Context())
		for _, item := range credentials {
			stored[item.ProviderID] = true
		}
	}
	list := []account{}
	addStored := func(row *account) {
		if !stored[row.ID] || row.LocalCodex {
			return
		}
		if _, overridden := s.ModelRegistry().RuntimeAPIKey(row.ID); overridden {
			return
		}
		if c, ok, err := auth.GetRaw(row.ID); err == nil && ok {
			row.Stored, row.Version = c.Type, a.credentialVersion(row.ID, c)
		}
	}
	for _, p := range runtime.GetProviders() {
		oauth := p.Auth.OAuth != nil && p.Auth.OAuth.Login != nil
		key := p.Auth.APIKey != nil && p.Auth.APIKey.Login != nil
		if oauth || key || stored[p.ID] {
			local := p.ID == "openai-codex" && codingagent.LocalCodexEnabled(a.agentDir)
			configured := runtime.HasConfiguredAuth(p.ID)
			if local && configured {
				// The CLI can log out or rotate its token between model refreshes.
				check, err := runtime.CheckAuth(r.Context(), p.ID)
				configured = err == nil && check != nil
			}
			row := account{ID: p.ID, Name: p.Name, OAuth: oauth, APIKey: key, Configured: configured, LocalCodex: local}
			addStored(&row)
			delete(stored, p.ID)
			list = append(list, row)
		}
	}
	// Removing a provider or extension does not remove its auth.json entry.
	// Keep logout available without advertising unsupported login methods.
	for _, id := range slices.Sorted(maps.Keys(stored)) {
		row := account{ID: id, Name: id, LocalCodex: id == "openai-codex" && codingagent.LocalCodexEnabled(a.agentDir)}
		addStored(&row)
		if row.Stored != "" && row.Version != "" {
			list = append(list, row)
		}
	}
	writeJSON(w, list)
}

func (a *app) logout(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Provider  string            `json:"provider"`
		Kind      ai.CredentialType `json:"kind"`
		Version   string            `json:"version"`
		Confirmed bool              `json:"confirmed"`
	}
	if !decode(w, r, &in) {
		return
	}
	id := r.Header.Get("X-Hiro-Session")
	if id == "" || !in.Confirmed || in.Provider == "" || in.Kind == "" {
		http.Error(w, "请先确认要移除的账号凭据", http.StatusBadRequest)
		return
	}
	done := make(chan error, 1)
	err := a.startOperation(id, "logout", func(ctx context.Context, s *coding.Session) error {
		_, override := s.ModelRegistry().RuntimeAPIKey(in.Provider)
		if override || in.Version == "" || in.Provider == "openai-codex" && codingagent.LocalCodexEnabled(a.agentDir) {
			return errBusy
		}
		err := s.ModelRegistry().LogoutStoredProvider(ctx, in.Provider, func(current *ai.Credential) error {
			if current == nil || current.Type != in.Kind || !hmac.Equal([]byte(in.Version), []byte(a.credentialVersion(in.Provider, *current))) {
				return errBusy
			}
			return nil
		})
		a.mu.Lock()
		a.refreshSessionInfo(s)
		a.mu.Unlock()
		return err
	}, done)
	if err == nil {
		err = <-done
	}
	if errors.Is(err, errBusy) {
		http.Error(w, errBusy.Error(), http.StatusConflict)
	} else if err != nil {
		http.Error(w, "退出未完成，请核对凭据和模型列表", http.StatusBadRequest)
	} else {
		w.WriteHeader(http.StatusNoContent)
	}
}

type loginStep struct {
	ID     string        `json:"id,omitempty"`
	Prompt ai.AuthPrompt `json:"prompt,omitempty"`
	Event  ai.AuthEvent  `json:"event,omitempty"`
	Done   bool          `json:"done,omitempty"`
	Error  string        `json:"error,omitempty"`
}

// Only the initiating tab receives authorization URLs, device codes and
// prompt IDs. Closing its stream cancels login without aborting a chat turn.
func (a *app) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Provider string      `json:"provider"`
		Kind     ai.AuthType `json:"kind"`
	}
	if !decode(w, r, &in) {
		return
	}
	local := in.Provider == "openai-codex" && (in.Kind == "codex_local" || in.Kind == "codex_unlink")
	if in.Provider == "" || (!local && in.Kind != ai.CredentialOAuth && in.Kind != ai.CredentialAPIKey) {
		http.Error(w, "不支持的登录方式", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	steps := make(chan loginStep)
	send := func(step loginStep) {
		select {
		case steps <- step:
		case <-ctx.Done():
		}
	}
	err := a.start(r.Header.Get("X-Hiro-Session"), "login", func(_ context.Context, s *coding.Session) error {
		if local {
			step := loginStep{Done: true}
			if err := codingagent.SetLocalCodexEnabled(a.agentDir, in.Kind == "codex_local"); err != nil {
				step.Error = err.Error()
			} else {
				result := s.ModelRuntime().Refresh(ctx, ai.ModelsRefreshOptions{Providers: []string{in.Provider}, AllowNetwork: new(false)})
				if result.Aborted || result.Errors[in.Provider] != nil {
					step.Error = "登录选择已保存，模型列表同步失败。请重启 Hiro。"
				}
			}
			send(step)
			return nil
		}
		interaction := ai.AuthInteraction{
			Notify: func(event ai.AuthEvent) { send(loginStep{Event: event}) },
			Prompt: func(promptCtx context.Context, prompt ai.AuthPrompt) (string, error) {
				return a.askLogin(promptCtx, prompt, send)
			},
		}
		_, err := s.ModelRuntime().Login(ctx, in.Provider, in.Kind, interaction, ai.LoginOptions{
			GetDeviceID: s.SettingsManager().GetOrCreateDeviceID,
		})
		if err == nil && in.Provider == "deepseek" {
			// Capability discovery is optional. A failed lookup still leaves a usable login.
			s.ModelRuntime().Refresh(ctx, ai.ModelsRefreshOptions{Providers: []string{in.Provider}})
		}
		// Provider errors can include response bodies or credential details.
		result := loginStep{Done: true}
		var syncErr *coding.CredentialSynchronizationError
		if errors.As(err, &syncErr) {
			result.Error = "凭据已保存，但模型列表同步失败。请重启 Hiro 后重试。"
		} else if err != nil {
			result.Error = "登录未完成，请检查授权或网络连接后重试。"
		}
		send(result)
		return nil
	})
	if err != nil {
		accepted(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	for {
		select {
		case step := <-steps:
			if !writeEvent(w, step) || step.Done {
				return
			}
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				writeEvent(w, loginStep{Done: true, Error: "授权已超时，请重新登录。"})
			}
			return
		}
	}
}

func (a *app) askLogin(ctx context.Context, prompt ai.AuthPrompt, send func(loginStep)) (string, error) {
	d := &dialog{ID: rand.Text(), reply: make(chan answer, 1)}
	a.mu.Lock()
	a.loginPrompt = d
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if a.loginPrompt == d {
			a.loginPrompt = nil
		}
		a.mu.Unlock()
	}()
	send(loginStep{ID: d.ID, Prompt: prompt})
	select {
	case reply := <-d.reply:
		if choices, ok := prompt.(ai.AuthSelectPrompt); ok && !slices.ContainsFunc(choices.Options, func(o ai.AuthSelectOption) bool { return o.ID == reply.Value }) {
			return "", errors.New("invalid login option")
		}
		if !reply.Cancelled {
			return reply.Value, nil
		}
	case <-ctx.Done():
	}
	return "", context.Canceled
}
