package netproxy

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/wushuo894/ani-kino/internal/model"
)

type runtimeConfig struct {
	proxy        *url.URL
	err          error
	noProxy      []string
	allowLAN     bool
	bypassPlayer bool
}

type playbackContextKey struct{}

// PlaybackContext 标记播放器回源请求，重定向时会沿用这一策略。
func PlaybackContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, playbackContextKey{}, true)
}

// BypassesProxyForPlayback 判断播放请求是否使用与普通请求不同的代理策略。
func BypassesProxyForPlayback(ctx context.Context) bool {
	mu.RLock()
	c := cfg
	mu.RUnlock()
	return (c.proxy != nil || c.err != nil) && c.bypassesPlaybackProxy(ctx)
}

// bypassesPlaybackProxy 同时检查播放器开关与请求用途。
func (c runtimeConfig) bypassesPlaybackProxy(ctx context.Context) bool {
	return c.bypassPlayer && ctx.Value(playbackContextKey{}) == true
}

var (
	mu               sync.RWMutex
	cfg              runtimeConfig
	defaultTransport = http.DefaultTransport.(*http.Transport)
	sharedTransports = map[bool]*http.Transport{
		false: newTransport(false),
		true:  newTransport(true),
	}
)

// init 为使用 Go 默认客户端的请求安装动态代理策略，避免在保存设置时改写正在使用的 Transport。
func init() {
	defaultTransport.Proxy = Proxy
}

// ValidateSettings 校验启用时所需的代理地址。
func ValidateSettings(s model.AppSettings) error {
	if !s.ProxyEnabled {
		return nil
	}
	_, err := parseProxyURL(s.ProxyURL)
	if err != nil {
		return fmt.Errorf("代理地址格式无效：%w", err)
	}
	return nil
}

// Configure 发布全局代理配置，已有客户端的后续请求也会读取新规则。
func Configure(s model.AppSettings) {
	next := runtimeConfig{
		noProxy:      parseNoProxyList(s.ProxyNoProxy),
		allowLAN:     s.ProxyAllowLAN,
		bypassPlayer: s.ProxyBypassPlayer,
	}
	if s.ProxyEnabled {
		next.proxy, next.err = parseProxyURL(s.ProxyURL)
	}
	mu.Lock()
	cfg = next
	mu.Unlock()

	defaultTransport.CloseIdleConnections()
	for _, tr := range sharedTransports {
		tr.CloseIdleConnections()
	}
}

// newTransport 创建共享连接池，按证书校验策略隔离连接。
func newTransport(skipTLSVerify bool) *http.Transport {
	return &http.Transport{
		Proxy: Proxy,
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          128,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: skipTLSVerify, //nolint:gosec // 仅在用户显式允许自签名证书时生效
		},
	}
}

// SharedTransport 返回采用全局代理策略的共享连接池。
func SharedTransport(skipTLSVerify bool) *http.Transport {
	return sharedTransports[skipTLSVerify]
}

// SharedHTTPClient 构造复用共享连接池的轻量 HTTP 客户端。
func SharedHTTPClient(skipTLSVerify bool, timeout time.Duration) *http.Client {
	return &http.Client{Transport: SharedTransport(skipTLSVerify), Timeout: timeout}
}

// Proxy 针对每个 HTTP 请求（含重定向）应用统一的代理与直连规则。
func Proxy(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	mu.RLock()
	c := cfg
	mu.RUnlock()

	// 先按本次请求的目标判断直连名单，播放器开关只影响其余地址。
	if shouldBypassWithRules(req.URL.Hostname(), c.noProxy, c.allowLAN) {
		return nil, nil
	}
	if c.bypassesPlaybackProxy(req.Context()) {
		return nil, nil
	}
	return c.proxy, c.err
}

// TestConnectivity 测试指定代理地址的连通性并返回耗时（毫秒）。
func TestConnectivity(ctx context.Context, rawProxy string) (int64, error) {
	parsed, err := parseProxyURL(rawProxy)
	if err != nil {
		return 0, fmt.Errorf("代理地址格式无效：%w", err)
	}
	tr := &http.Transport{
		Proxy:                 http.ProxyURL(parsed),
		ResponseHeaderTimeout: 8 * time.Second,
	}
	defer tr.CloseIdleConnections()
	cli := &http.Client{Transport: tr, Timeout: 10 * time.Second}

	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://api.github.com", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	resp, err := cli.Do(req)
	if err != nil {
		return 0, fmt.Errorf("代理连接失败：%w", err)
	}
	defer resp.Body.Close()
	return time.Since(start).Milliseconds(), nil
}

func parseProxyURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("代理地址为空")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("请填写代理服务器的主机和端口")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
		return u, nil
	default:
		return nil, fmt.Errorf("不支持的代理协议 %q（仅支持 http / https / socks5）", u.Scheme)
	}
}

// parseNoProxyList 接受逗号、分号或空白分隔的直连名单。
func parseNoProxyList(raw string) []string {
	return strings.FieldsFunc(strings.ToLower(raw), func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(",;，；、", r)
	})
}

// shouldBypassWithRules 先判断回环和局域网，再匹配自定义 IP、CIDR 与域名规则。
func shouldBypassWithRules(host string, rules []string, allowLAN bool) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if !allowLAN && (strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".lan")) {
		return true
	}
	ip, _ := netip.ParseAddr(strings.Trim(h, "[]"))
	if ip.IsValid() {
		ip = ip.WithZone("").Unmap()
		// 回环始终直连。私网和链路本地地址受局域网开关控制。
		if ip.IsLoopback() || (!allowLAN && (ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast())) {
			return true
		}
	}
	for _, rule := range rules {
		if rule == "*" {
			return true
		}
		if ip.IsValid() {
			if exact, err := netip.ParseAddr(strings.Trim(rule, "[]")); err == nil && exact.WithZone("").Unmap() == ip {
				return true
			}
			if prefix, err := netip.ParsePrefix(rule); err == nil && prefix.Contains(ip) {
				return true
			}
			continue
		}
		domain := strings.Trim(strings.TrimPrefix(rule, "*."), ".")
		if domain != "" && (h == domain || strings.HasSuffix(h, "."+domain)) {
			return true
		}
	}
	return false
}
