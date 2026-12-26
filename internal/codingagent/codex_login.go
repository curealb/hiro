package codingagent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Pi-in-Go/PiG/ai"
)

// Only the choice of credential source is persistent. Codex owns token
// rotation, and the user's independent Hiro login stays in auth.json.
const codexLoginMarker = "use-local-codex"

func LocalCodexEnabled(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, codexLoginMarker))
	return err == nil && info.Mode().IsRegular()
}

func SetLocalCodexEnabled(dir string, enabled bool) error {
	path := filepath.Join(dir, codexLoginMarker)
	if !enabled {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.New("无法取消复用，请检查 Hiro 配置目录的写入权限。")
		}
		return nil
	}
	if _, err := localCodexCredential(); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		if errors.Is(err, os.ErrExist) && LocalCodexEnabled(dir) {
			return nil
		}
		return errors.New("无法保存登录选择，请检查 Hiro 配置目录的写入权限。")
	}
	return file.Close()
}

func localCodexCredential() (*ai.Credential, error) {
	dir := os.Getenv("CODEX_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, errors.New("无法定位运行 Hiro 的用户主目录。")
		}
		dir = filepath.Join(home, ".codex")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err != nil {
		return nil, errors.New("无法读取本机 Codex 的 auth.json。请在运行 Hiro 的主机登录 Codex，或使用独立登录。")
	}
	var login struct {
		Mode   string `json:"auth_mode"`
		Tokens struct {
			Access string `json:"access_token"`
		} `json:"tokens"`
	}
	if json.Unmarshal(raw, &login) != nil || login.Tokens.Access == "" || (login.Mode != "" && login.Mode != "chatgpt") {
		return nil, errors.New("未找到 Codex 的 ChatGPT 登录。请使用 ChatGPT 账号登录 Codex。")
	}
	access := login.Tokens.Access
	account := ai.CodexAccountID(access)
	if account == "" {
		return nil, errors.New("无法识别 Codex 账号，请重新登录 Codex。")
	}
	// The Codex transport also requires CodexAccountID, which checks JWT shape.
	payload, err := base64.RawURLEncoding.DecodeString(strings.Split(access, ".")[1])
	var claims struct {
		Expires int64 `json:"exp"`
	}
	// Hiro starts refreshing stored OAuth credentials five minutes early.
	if err != nil || json.Unmarshal(payload, &claims) != nil || claims.Expires <= time.Now().Add(5*time.Minute).Unix() {
		return nil, errors.New("本机 Codex 登录已过期或即将过期，请打开 Codex 刷新登录后重试。")
	}
	return &ai.Credential{Type: ai.CredentialOAuth, Access: access, AccountID: account, Expires: claims.Expires * 1000}, nil
}

type codexLoginStore struct {
	ai.CredentialStore
	dir string
}

func (s codexLoginStore) Read(ctx context.Context, id string) (*ai.Credential, error) {
	if id != "openai-codex" || !LocalCodexEnabled(s.dir) {
		return s.CredentialStore.Read(ctx, id)
	}
	// A signed-out Codex must neither break other providers' availability
	// checks nor silently switch to the independent Hiro account.
	cred, _ := localCodexCredential()
	return cred, nil
}

func (s codexLoginStore) List(ctx context.Context) ([]ai.CredentialInfo, error) {
	list, err := s.CredentialStore.List(ctx)
	if err != nil || !LocalCodexEnabled(s.dir) {
		return list, err
	}
	list = slices.DeleteFunc(list, func(c ai.CredentialInfo) bool { return c.ProviderID == "openai-codex" })
	if _, err := localCodexCredential(); err == nil {
		list = append(list, ai.CredentialInfo{ProviderID: "openai-codex", Type: ai.CredentialOAuth})
	}
	return list, nil
}

func (s codexLoginStore) Modify(ctx context.Context, id string, fn func(*ai.Credential) (*ai.Credential, error)) (*ai.Credential, error) {
	if id == "openai-codex" && LocalCodexEnabled(s.dir) {
		return nil, errors.New("正在复用本机 Codex 登录，请先取消复用。")
	}
	return s.CredentialStore.Modify(ctx, id, fn)
}

func (s codexLoginStore) Delete(ctx context.Context, id string) error {
	if id == "openai-codex" && LocalCodexEnabled(s.dir) {
		return SetLocalCodexEnabled(s.dir, false)
	}
	return s.CredentialStore.Delete(ctx, id)
}
