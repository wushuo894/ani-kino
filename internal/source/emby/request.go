package emby

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
)

// setRequestAuth selects the server's authentication header, including for username/password login.
func setRequestAuth(req *http.Request, sourceType, token string) {
	auth := authHeader(sourceType, token)
	if sourceType == model.SourceJellyfin {
		req.Header.Set("Authorization", auth)
		return
	}
	req.Header.Set("X-Emby-Authorization", auth)
	if token != "" {
		req.Header.Set("X-Emby-Token", token)
	}
}

// ApplyDownloadAuth keeps the distinct download identity and authenticates media and subtitle requests.
func ApplyDownloadAuth(req *http.Request, src model.MediaSource, subtitle bool) {
	token := effectiveToken(src)
	if src.Type == model.SourceJellyfin {
		req.Header.Set("Authorization", downloadAuthHeader(token))
		return
	}
	if !subtitle {
		req.Header.Set("X-Emby-Authorization", downloadAuthHeader(token))
	}
	if token != "" {
		req.Header.Set("X-Emby-Token", token)
	}
}

// mediaAuthQuery supports consumers such as libmpv that open the URL directly.
func mediaAuthQuery(src model.MediaSource) string {
	name := "api_key"
	if src.Type == model.SourceJellyfin {
		name = "ApiKey"
	}
	return name + "=" + url.QueryEscape(effectiveToken(src))
}

// newAPIRequest maps user-scoped Emby routes to their current Jellyfin counterparts.
func newAPIRequest(ctx context.Context, method string, src model.MediaSource, path string, body io.Reader) (*http.Request, error) {
	if src.Type == model.SourceJellyfin {
		path = jellyfinUserPath(path)
	}
	req, err := http.NewRequestWithContext(ctx, method, normalizeBaseURL(src.URL)+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	setRequestAuth(req, src.Type, effectiveToken(src))
	// 桌面图片代理使用带登录凭据的 URL，要求固定图片版本，避免临时标签轮换导致重复缓存。
	if src.Type == model.SourceEmby && effectiveToken(src) != "" {
		req.Header.Set("X-AniKino-Image-Tags", "version")
	}
	return req, nil
}

// jellyfinUserPath preserves escaped path components and the caller's existing query string.
func jellyfinUserPath(path string) string {
	route, query, _ := strings.Cut(path, "?")
	userPath, ok := strings.CutPrefix(route, "/Users/")
	if !ok {
		return path
	}
	userID, rest, ok := strings.Cut(userPath, "/")
	if !ok || userID == "" {
		return path
	}
	switch {
	case rest == "Views":
		route = "/UserViews"
	case rest == "Items/Resume":
		route = "/UserItems/Resume"
	case rest == "Items" || rest == "Items/Latest":
		route = "/" + rest
	case strings.HasPrefix(rest, "Items/") && strings.HasSuffix(rest, "/UserData"):
		route = "/User" + rest
	case strings.HasPrefix(rest, "Items/") && strings.Count(rest, "/") == 1:
		route = "/" + rest
	case strings.HasPrefix(rest, "FavoriteItems/"), strings.HasPrefix(rest, "PlayedItems/"):
		route = "/User" + rest
	default:
		return path
	}
	if query != "" {
		query += "&"
	}
	// The user ID was escaped as a path segment by the original caller.
	return route + "?" + query + "userId=" + userID
}
