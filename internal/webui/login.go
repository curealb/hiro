package webui

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

type account struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	OAuth      bool   `json:"oauth"`
	APIKey     bool   `json:"apiKey"`
	Configured bool   `json:"configured"`
	LocalCodex bool   `json:"localCodex,omitempty"`
}

func (a *app) accounts(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	runtime := a.session.ModelRuntime()
	a.mu.Unlock()
	list := []account{}
	for _, p := range runtime.GetProviders() {
		oauth := p.Auth.OAuth != nil && p.Auth.OAuth.Login != nil
		key := p.Auth.APIKey != nil && p.Auth.APIKey.Login != nil
		if oauth || key {
			local := p.ID == "openai-codex" && codingagent.LocalCodexEnabled(a.agentDir)
			configured := runtime.HasConfiguredAuth(p.ID)
			if local && configured {
				// The CLI can log out or rotate its token between model refreshes.
				check, err := runtime.CheckAuth(r.Context(), p.ID)
				configured = err == nil && check != nil
			}
			list = append(list, account{
				ID: p.ID, Name: p.Name, OAuth: oauth, APIKey: key, Configured: configured, LocalCodex: local,
			})
		}
	}
	writeJSON(w, list)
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
