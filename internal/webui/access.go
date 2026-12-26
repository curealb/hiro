package webui

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/Pi-in-Go/PiG/internal/ownerfile"
)

var webToken = regexp.MustCompile(`^[A-Z2-7]{26,}$`) // crypto/rand.Text

// The CLI binds the loopback port before opening its private link file.
func (a *app) accessToken(port int) (string, error) {
	if port == 0 {
		return rand.Text(), nil
	}
	name := fmt.Sprintf("access-%d.json", port)
	path := filepath.Join(a.agentDir, "web", name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		token := rand.Text()
		return token, a.saveWebData(name, token)
	}
	if err != nil {
		return "", err
	}
	private, err := ownerfile.OwnerOnly(path, info)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || !private {
		return "", fmt.Errorf("Web 令牌须保存在仅当前用户可读写的普通文件中，请检查 %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var token string
	if json.Unmarshal(data, &token) != nil || !webToken.MatchString(token) {
		return "", fmt.Errorf("Web 令牌无效，删除 %s 后重新启动可生成新链接", path)
	}
	return token, nil
}
