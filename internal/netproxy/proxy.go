package netproxy

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

type runtimeConfig struct {
	enabled  bool
	proxyURL string
	noProxy  []string
	forMPV   bool
}

type transportKey struct {
	proxyOverride string
	skipTLSVerify bool
}

var (
	mu            sync.RWMutex
	cfg           runtimeConfig
	transportMu   sync.RWMutex
	transportPool = make(map[transportKey]*http.Transport)
)

// Configure 根据应用设置更新全局运行时代理状态。
func Configure(s model.AppSettings) {
	proxyStr := strings.TrimSpace(s.ProxyURL)
	enabled := s.ProxyEnabled && proxyStr != ""
	// 兼容旧版仅填写 DownloadProxy 的用户：未显式启用全局代理时不强行接管全局流量
	rules := parseNoProxyList(s.ProxyNoProxy)

	mu.Lock()
	cfg = runtimeConfig{
		enabled:  enabled,
		proxyURL: proxyStr,
		noProxy:  rules,
		forMPV:   s.ProxyForMPV,
	}
	mu.Unlock()

	// 同步刷新 Go 默认 HTTP Transport，覆盖未自定义 Transport 的网络请求
	if dt, ok := http.DefaultTransport.(*http.Transport); ok {
		dt.Proxy = ProxyFunc("")
		dt.CloseIdleConnections()
	}

	// 全局代理变更后关闭共享池中的旧空闲连接，确保后续请求立即按新代理策略建连
	transportMu.RLock()
	for _, tr := range transportPool {
		tr.CloseIdleConnections()
	}
	transportMu.RUnlock()
}

// SharedTransport 按 (代理覆盖地址, 是否跳过 TLS 校验) 复用全局 *http.Transport 连接池，
// 避免每次 API 或图片请求都新建连接池导致 TCP/TLS 反复握手与 goroutine/FD 暴涨。
func SharedTransport(proxyOverride string, skipTLSVerify bool) *http.Transport {
	key := transportKey{
		proxyOverride: strings.TrimSpace(proxyOverride),
		skipTLSVerify: skipTLSVerify,
	}
	transportMu.RLock()
	if tr, ok := transportPool[key]; ok {
		transportMu.RUnlock()
		return tr
	}
	transportMu.RUnlock()

	transportMu.Lock()
	defer transportMu.Unlock()
	if tr, ok := transportPool[key]; ok {
		return tr
	}
	// 防止极端情况下不同代理字符串堆积导致池无限增长
	if len(transportPool) >= 32 {
		for k, old := range transportPool {
			old.CloseIdleConnections()
			delete(transportPool, k)
		}
	}
	tr := &http.Transport{
		Proxy: ProxyFunc(key.proxyOverride),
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
			InsecureSkipVerify: key.skipTLSVerify, //nolint:gosec // 仅在用户显式勾选允许内网自签名证书时生效
		},
	}
	transportPool[key] = tr
	return tr
}

// SharedHTTPClient 构造复用全局共享 Transport 的轻量 *http.Client。
func SharedHTTPClient(proxyOverride string, skipTLSVerify bool, timeout time.Duration) *http.Client {
	return &http.Client{
		Transport: SharedTransport(proxyOverride, skipTLSVerify),
		Timeout:   timeout,
	}
}

// EffectiveDownloadProxy 返回资源下载（libmpv/着色器/字体）应使用的代理地址：
// 优先采用全局代理（启用时），其次回退到专用 DownloadProxy。
func EffectiveDownloadProxy(s model.AppSettings) string {
	if s.ProxyEnabled && strings.TrimSpace(s.ProxyURL) != "" {
		return strings.TrimSpace(s.ProxyURL)
	}
	return strings.TrimSpace(s.DownloadProxy)
}

// DirectSentinel 表示单播放源显式配置的「强制直连」标记，用于绕过全局代理与系统环境变量代理。
const DirectSentinel = "direct"

// IsDirectProxy 判断代理配置是否为「强制直连」哨兵值。
func IsDirectProxy(raw string) bool {
	return strings.EqualFold(strings.TrimSpace(raw), DirectSentinel)
}

// ProxyFunc 返回带局域网自动直连与自定义 NoProxy 绕过的标准 http.Transport.Proxy 函数。
// 当 overrideURL 为 "direct" 时强制直连；当 overrideURL 为其他非空地址时优先使用该独立代理；否则遵循全局代理或系统环境变量。
func ProxyFunc(overrideURL string) func(*http.Request) (*url.URL, error) {
	overrideURL = strings.TrimSpace(overrideURL)
	return func(req *http.Request) (*url.URL, error) {
		if req == nil || req.URL == nil {
			return nil, nil
		}
		if IsDirectProxy(overrideURL) {
			return nil, nil
		}
		host := req.URL.Hostname()
		if overrideURL != "" {
			if isLoopbackHost(host) {
				return nil, nil
			}
			u, err := parseProxyURL(overrideURL)
			if err != nil {
				return nil, nil
			}
			return u, nil
		}

		mu.RLock()
		c := cfg
		mu.RUnlock()

		if c.enabled && c.proxyURL != "" {
			if shouldBypassWithRules(host, c.noProxy) {
				return nil, nil
			}
			u, err := parseProxyURL(c.proxyURL)
			if err != nil {
				return nil, nil
			}
			return u, nil
		}
		return http.ProxyFromEnvironment(req)
	}
}

// ResolveForStream 为视频播放流解析应使用的代理地址及协议类型。
// 当 sourceProxy 非空时优先遵循单源配置；否则仅在开启全局代理与「mpv 使用代理」开关且目标不在绕过列表时生效。
func ResolveForStream(rawURL, sourceProxy string) (proxyURL string, isSocks bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	host := u.Hostname()
	if isLoopbackHost(host) {
		return "", false
	}

	sourceProxy = strings.TrimSpace(sourceProxy)
	if IsDirectProxy(sourceProxy) {
		return "", false
	}
	if sourceProxy != "" {
		if parsed, pErr := parseProxyURL(sourceProxy); pErr == nil {
			return parsed.String(), isSocksScheme(parsed.Scheme)
		}
		return "", false
	}

	mu.RLock()
	c := cfg
	mu.RUnlock()

	if !c.enabled || !c.forMPV || c.proxyURL == "" {
		return "", false
	}
	if shouldBypassWithRules(host, c.noProxy) {
		return "", false
	}
	parsed, err := parseProxyURL(c.proxyURL)
	if err != nil {
		return "", false
	}
	return parsed.String(), isSocksScheme(parsed.Scheme)
}

// ShouldBypass 判断给定主机名或 IP 是否应直连绕过全局代理（内置局域网/回环地址 + 自定义规则）。
func ShouldBypass(host string) bool {
	mu.RLock()
	rules := cfg.noProxy
	mu.RUnlock()
	return shouldBypassWithRules(host, rules)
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
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("无法解析代理地址 %q", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
		return u, nil
	default:
		return nil, fmt.Errorf("不支持的代理协议 %q（仅支持 http / https / socks5）", u.Scheme)
	}
}

func isSocksScheme(scheme string) bool {
	s := strings.ToLower(scheme)
	return s == "socks5" || s == "socks5h"
}

func parseNoProxyList(raw string) []string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, ";", ",")
	raw = strings.ReplaceAll(raw, "\n", ",")
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.ToLower(strings.TrimSpace(p))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func shouldBypassWithRules(host string, rules []string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return true
	}
	if isLoopbackHost(h) || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".lan") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		if ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			return true
		}
		for _, r := range rules {
			if r == "*" {
				return true
			}
			if strings.Contains(r, "/") {
				if _, ipNet, err := net.ParseCIDR(r); err == nil && ipNet.Contains(ip) {
					return true
				}
			} else if r == h {
				return true
			}
		}
		return false
	}

	for _, r := range rules {
		if r == "*" {
			return true
		}
		clean := strings.TrimPrefix(r, "*.")
		clean = strings.TrimPrefix(clean, ".")
		if clean == "" {
			continue
		}
		if h == clean || strings.HasSuffix(h, "."+clean) {
			return true
		}
	}
	return false
}
