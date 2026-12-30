package emby

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"golang.org/x/sync/singleflight"
)

const (
	dynamicPublicInfo = "/System/Info/Public"
	dynamicServerID   = "embyDynamicServerId"
)

type dynamicEndpoint struct {
	base      *url.URL
	serverID  string
	expiresAt time.Time
}

type dynamicEndpointKey struct {
	entry               string
	allowHTTP           bool
	skipTLS             bool
	bypassPlaybackProxy bool
}

var dynamicEndpoints struct {
	sync.Mutex
	entries map[dynamicEndpointKey]dynamicEndpoint
	flights singleflight.Group
}

// DynamicEndpointEnabled 仅在用户为 Emby 显式开启时解析动态入口。
func DynamicEndpointEnabled(src model.MediaSource) bool {
	return src.Type == model.SourceEmby && src.Extra["embyDynamicEndpoint"] == "true"
}

// resolveDynamicEndpoint 按入口和代理策略缓存落点，并合并同一策略下的刷新。
func resolveDynamicEndpoint(ctx context.Context, src model.MediaSource, failed *url.URL) (dynamicEndpoint, error) {
	key := dynamicEndpointKey{
		entry:               normalizeBaseURL(src.URL),
		allowHTTP:           src.Extra["embyDynamicAllowHTTP"] == "true",
		skipTLS:             src.SkipTLSVerifyForActiveLine(),
		bypassPlaybackProxy: netproxy.BypassesProxyForPlayback(ctx),
	}
	loadCached := func() (dynamicEndpoint, bool) {
		dynamicEndpoints.Lock()
		defer dynamicEndpoints.Unlock()
		entry := dynamicEndpoints.entries[key]
		ok := entry.base != nil && time.Now().Before(entry.expiresAt) &&
			(failed == nil || entry.base.String() != failed.String())
		return entry, ok
	}
	checkIdentity := func(entry dynamicEndpoint) (dynamicEndpoint, error) {
		if expected := src.Extra[dynamicServerID]; expected != "" && entry.serverID != expected {
			return dynamicEndpoint{}, errors.New("Emby 动态地址指向了另一台服务器，请检查入口配置")
		}
		return entry, nil
	}
	if entry, ok := loadCached(); ok {
		return checkIdentity(entry)
	}
	result := dynamicEndpoints.flights.DoChan(fmt.Sprintf("%+v", key), func() (any, error) {
		if entry, ok := loadCached(); ok {
			return entry, nil
		}
		probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
		defer cancel()
		entry, err := probeDynamicEndpoint(probeCtx, key)
		if err != nil {
			return nil, err
		}
		dynamicEndpoints.Lock()
		if dynamicEndpoints.entries == nil {
			dynamicEndpoints.entries = make(map[dynamicEndpointKey]dynamicEndpoint)
		}
		dynamicEndpoints.entries[key] = entry
		dynamicEndpoints.Unlock()
		return entry, nil
	})
	select {
	case resolved := <-result:
		if resolved.Err != nil {
			return dynamicEndpoint{}, resolved.Err
		}
		return checkIdentity(resolved.Val.(dynamicEndpoint))
	case <-ctx.Done():
		return dynamicEndpoint{}, ctx.Err()
	}
}

// probeDynamicEndpoint 只读取公开服务器信息，重定向链中不发送登录凭据。
func probeDynamicEndpoint(ctx context.Context, key dynamicEndpointKey) (dynamicEndpoint, error) {
	entry, err := url.Parse(key.entry)
	if err != nil || entry.Host == "" || entry.User != nil || entry.RawQuery != "" ||
		(entry.Scheme != "https" && entry.Scheme != "http") {
		return dynamicEndpoint{}, errors.New("Emby 动态入口须为不含凭据或查询参数的 HTTP(S) 服务器地址")
	}
	client := netproxy.SharedHTTPClient(key.skipTLS, 0)
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 8 {
			return errors.New("Emby 动态入口重定向次数过多")
		}
		if req.URL.User != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
			return errors.New("Emby 动态入口重定向地址无效")
		}
		if entry.Scheme == "https" && req.URL.Scheme == "http" && !key.allowHTTP {
			return errors.New("Emby 动态入口跳转到 HTTP，请使用 HTTPS 落点或明确允许 HTTP")
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, key.entry+dynamicPublicInfo, nil)
	if err != nil {
		return dynamicEndpoint{}, err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	resp, err := client.Do(req)
	if err != nil {
		return dynamicEndpoint{}, fmt.Errorf("解析 Emby 动态地址失败：%w", err)
	}
	defer resp.Body.Close()
	id, err := readDynamicServerID(resp)
	if err != nil {
		return dynamicEndpoint{}, err
	}
	base, err := dynamicBaseFromProbe(resp.Request.URL)
	if err != nil {
		return dynamicEndpoint{}, err
	}
	return dynamicEndpoint{base, id, time.Now().Add(time.Minute)}, nil
}

// readDynamicServerID 验证落点返回的是 Emby 的公开服务器信息。
func readDynamicServerID(resp *http.Response) (string, error) {
	if resp.StatusCode != http.StatusOK {
		return "", netproxy.HTTPStatusError{
			Code:    resp.StatusCode,
			Message: fmt.Sprintf("Emby 动态地址的公开信息请求失败（HTTP %d）", resp.StatusCode),
		}
	}
	var info struct {
		ID, Version, ProductName string
	}
	// Emby 的公开接口文档定义了 Id 和 Version，部分版本还会返回 ProductName。
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&info); err != nil ||
		strings.TrimSpace(info.ID) == "" || strings.TrimSpace(info.Version) == "" ||
		(info.ProductName != "" && !strings.HasPrefix(strings.ToLower(info.ProductName), "emby")) {
		return "", errors.New("动态地址未返回有效的 Emby 服务器标识")
	}
	return info.ID, nil
}

// dynamicBaseFromProbe 保留公开接口之前的服务端路径前缀。
func dynamicBaseFromProbe(raw *url.URL) (*url.URL, error) {
	prefix, ok := strings.CutSuffix(raw.EscapedPath(), dynamicPublicInfo)
	if !ok {
		return nil, errors.New("Emby 动态入口须在跳转目标保留公开信息接口路径")
	}
	base := *raw
	base.Path, _ = url.PathUnescape(prefix)
	base.RawPath, base.RawQuery, base.Fragment, base.RawFragment = prefix, "", "", ""
	base.ForceQuery = false
	return &base, nil
}

type dynamicTransport struct {
	base  http.RoundTripper
	src   model.MediaSource
	entry *url.URL
}

// RoundTrip 仅改写属于入口的请求。只读请求遇到连接故障时刷新落点并重试一次。
func (t dynamicTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if _, ok := rebaseDynamicURL(req.URL, t.entry, t.entry); !ok {
		return t.base.RoundTrip(req)
	}
	target, err := resolveDynamicEndpoint(req.Context(), t.src, nil)
	if err != nil {
		return nil, err
	}
	send := func(endpoint dynamicEndpoint) (*http.Response, error) {
		next := req.Clone(req.Context())
		next.URL, _ = rebaseDynamicURL(req.URL, t.entry, endpoint.base)
		next.Host = next.URL.Host
		resp, err := t.base.RoundTrip(next)
		if resp != nil {
			resp.Request = next
		}
		return resp, err
	}
	resp, err := send(target)
	gatewayFailure := resp != nil && (resp.StatusCode == http.StatusBadGateway ||
		resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusGatewayTimeout)
	if (req.Method != http.MethodGet && req.Method != http.MethodHead) ||
		req.Context().Err() != nil || (!gatewayFailure && !netproxy.IsConnectionFailure(err)) {
		return resp, err
	}
	refreshed, refreshErr := resolveDynamicEndpoint(req.Context(), t.src, target.base)
	if refreshErr == nil && refreshed.base.String() == target.base.String() {
		return resp, err
	}
	if resp != nil {
		_ = resp.Body.Close()
	}
	if refreshErr != nil {
		return nil, refreshErr
	}
	return send(refreshed)
}

// rebaseDynamicURL 保留同一入口下的 API 路径和查询，不改写外部图片地址。
func rebaseDynamicURL(raw, entry, target *url.URL) (*url.URL, bool) {
	suffix, ok := strings.CutPrefix(raw.EscapedPath(), strings.TrimRight(entry.EscapedPath(), "/"))
	if !ok || (suffix != "" && !strings.HasPrefix(suffix, "/")) ||
		raw.Scheme != entry.Scheme || !strings.EqualFold(raw.Host, entry.Host) {
		return raw, false
	}
	next := *raw
	next.Scheme, next.Host = target.Scheme, target.Host
	next.RawPath = strings.TrimRight(target.EscapedPath(), "/") + suffix
	next.Path, _ = url.PathUnescape(next.RawPath)
	return &next, true
}

// ResolveDynamicPlaybackURL 在起播前检查落点，再换用同源视频和外挂字幕的直连地址。
func ResolveDynamicPlaybackURL(ctx context.Context, src model.MediaSource, raw string, subs []model.SubtitleTrack) (string, error) {
	entry, err := url.Parse(normalizeBaseURL(src.URL))
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, normalizeBaseURL(src.URL)+dynamicPublicInfo, nil)
	if err != nil {
		return "", err
	}
	resp, err := BuildHTTPClient(src).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	id, err := readDynamicServerID(resp)
	if err != nil {
		return "", err
	}
	if expected := src.Extra[dynamicServerID]; expected != "" && id != expected {
		return "", errors.New("Emby 动态地址指向了另一台服务器，请检查入口配置")
	}
	base, err := dynamicBaseFromProbe(resp.Request.URL)
	if err != nil {
		return "", err
	}
	rebase := func(raw string) string {
		parsed, err := url.Parse(raw)
		if err == nil {
			if resolved, ok := rebaseDynamicURL(parsed, entry, base); ok {
				return resolved.String()
			}
		}
		return raw
	}
	for i := range subs {
		subs[i].URL = rebase(subs[i].URL)
		subs[i].CompanionURL = rebase(subs[i].CompanionURL)
	}
	return rebase(raw), nil
}
