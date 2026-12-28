package plex

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

const plexAccountURL = "https://plex.tv/api/v2/user"

// FetchAccountAvatar 用网页授权的账号令牌读取 Plex 头像，失败时保留来源图标。
func FetchAccountAvatar(ctx context.Context, accountToken string) string {
	client := netproxy.SharedHTTPClient(false, 2*time.Second)
	// 账号令牌只发送到固定的 Plex 账号接口。
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return fetchAccountAvatar(ctx, client, plexAccountURL, accountToken)
}

func fetchAccountAvatar(ctx context.Context, client *http.Client, endpoint, accountToken string) string {
	if strings.TrimSpace(accountToken) == "" {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("X-Plex-Product", model.AppName)
	req.Header.Set("X-Plex-Client-Identifier", plexClientIdentifier)
	req.Header.Set("X-Plex-Token", strings.TrimSpace(accountToken))
	res, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return ""
	}
	var profile struct {
		Thumb string `json:"thumb"`
	}
	if err := json.NewDecoder(res.Body).Decode(&profile); err != nil {
		return ""
	}
	return NormalizeAccountAvatarURL(profile.Thumb)
}

// NormalizeAccountAvatarURL 只接受 Plex 的 HTTPS 头像地址，仅保留缓存版本参数。
func NormalizeAccountAvatarURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Path == "" || u.Path == "/" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host != "plex.tv" && !strings.HasSuffix(host, ".plex.tv") {
		return ""
	}
	u.Host = host
	u.RawQuery = url.Values{"v": u.Query()["v"]}.Encode()
	u.ForceQuery = false
	u.Fragment = ""
	return u.String()
}

// BuildAvatarURL 复用播放源的图片缓存，头像请求不需要账号令牌。
func (c *Client) BuildAvatarURL(src model.MediaSource) string {
	if raw := NormalizeAccountAvatarURL(src.PlexAvatarURL); raw != "" {
		return c.wrapImage(src, raw)
	}
	return ""
}
