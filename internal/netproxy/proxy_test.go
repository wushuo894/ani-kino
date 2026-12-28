package netproxy

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// 覆盖全局开关、局域网地址和用户配置的三种直连规则。
func TestGlobalProxyAndBypass(t *testing.T) {
	const address = "socks5://127.0.0.1:7890"
	settings := model.AppSettings{
		ProxyEnabled: true,
		ProxyURL:     address,
		ProxyNoProxy: "example.internal，.my-nas.org\n100.64.0.0/10, 203.0.113.8; 2001:db8::1",
	}
	Configure(settings)
	t.Cleanup(func() { Configure(model.AppSettings{}) })

	transport := SharedTransport(false)
	for _, host := range []string{
		"127.0.0.1", "localhost.", "192.168.1.10:8096", "10.0.0.5",
		"172.16.8.1", "nas.local", "[fe80::1%25en0]", "[fd00::1]",
		"example.internal", "Emby.My-Nas.Org.", "100.64.1.2", "203.0.113.8", "[2001:0db8::1]",
	} {
		req, err := http.NewRequest(http.MethodGet, "http://"+host, nil)
		if err != nil {
			t.Fatal(err)
		}
		if result, err := transport.Proxy(req); result != nil || err != nil {
			t.Errorf("%s should go direct, got %v, %v", host, result, err)
		}
	}
	for _, host := range []string{"api.bgm.tv", "notmy-nas.org", "203.0.113.9"} {
		req, err := http.NewRequest(http.MethodGet, "https://"+host, nil)
		if err != nil {
			t.Fatal(err)
		}
		if result, err := transport.Proxy(req); err != nil || result == nil || result.String() != address {
			t.Errorf("%s should use the global proxy, got %v, %v", host, result, err)
		}
	}

	// 允许局域网走代理后，回环和直连名单仍可绕过代理。
	settings.ProxyAllowLAN = true
	Configure(settings)
	for _, host := range []string{"192.168.1.10", "nas.local", "[fd00::1]", "[fe80::1%25en0]"} {
		req, _ := http.NewRequest(http.MethodGet, "http://"+host, nil)
		if result, err := transport.Proxy(req); err != nil || result == nil || result.String() != address {
			t.Errorf("%s should use the global proxy with LAN proxying allowed, got %v, %v", host, result, err)
		}
	}
	for _, host := range []string{"127.0.0.2", "[::1]", "[::ffff:127.0.0.1]", "localhost.", "example.internal", "100.64.1.2"} {
		req, _ := http.NewRequest(http.MethodGet, "http://"+host, nil)
		if result, err := transport.Proxy(req); result != nil || err != nil {
			t.Errorf("%s should still go direct with LAN proxying allowed, got %v, %v", host, result, err)
		}
	}

	Configure(model.AppSettings{ProxyURL: address})
	req, _ := http.NewRequest(http.MethodGet, "https://api.bgm.tv", nil)
	if result, err := transport.Proxy(req); result != nil || err != nil {
		t.Errorf("existing clients should go direct after disabling the proxy, got %v, %v", result, err)
	}
}

// 播放器开启代理时，先直连名单中的源，再为名单外的重定向目标使用代理。
func TestPlaybackNoProxyOnRedirect(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host == "cdn.example.com" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Error(w, "unexpected proxy target", http.StatusBadGateway)
	}))
	defer proxy.Close()
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://cdn.example.com/video.mkv", http.StatusFound)
	}))
	defer direct.Close()

	Configure(model.AppSettings{ProxyEnabled: true, ProxyURL: proxy.URL, ProxyNoProxy: "nas.example.com", ProxyAllowLAN: true})
	defer Configure(model.AppSettings{})
	transport := SharedTransport(false).Clone()
	defer transport.CloseIdleConnections()
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		// 把名单中的测试域名映射到回环测试服务，其他连接使用原地址。
		if addr == "nas.example.com:80" {
			addr = direct.Listener.Addr().String()
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	client := &http.Client{Transport: transport}
	req, err := http.NewRequestWithContext(PlaybackContext(context.Background()), http.MethodGet, "http://nas.example.com/video.mkv", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("playback did not follow the expected direct and proxy routes: %s", resp.Status)
	}
}

// 播放器开关只影响标记为播放的回源请求，已有客户端也会读取新设置。
func TestPlaybackCanBypassGlobalProxy(t *testing.T) {
	const address = "http://127.0.0.1:7890"
	t.Cleanup(func() { Configure(model.AppSettings{}) })
	settings := model.AppSettings{ProxyEnabled: true, ProxyURL: address}
	req, err := http.NewRequest(http.MethodGet, "https://cdn.example.com/video.mkv", nil)
	if err != nil {
		t.Fatal(err)
	}
	playback := req.WithContext(PlaybackContext(req.Context()))
	transport := SharedTransport(false)
	Configure(settings)
	if proxy, err := transport.Proxy(playback); proxy == nil || proxy.String() != address || err != nil {
		t.Fatalf("playback should use the global proxy by default, got %v, %v", proxy, err)
	}

	settings.ProxyBypassPlayer = true
	Configure(settings)
	if proxy, err := transport.Proxy(playback); proxy != nil || err != nil {
		t.Fatalf("playback should go direct, got %v, %v", proxy, err)
	}
	if proxy, err := transport.Proxy(req); proxy == nil || proxy.String() != address || err != nil {
		t.Fatalf("other traffic should still use the global proxy, got %v, %v", proxy, err)
	}
}
