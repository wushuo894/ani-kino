package netproxy

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestGlobalProxyAndBypass(t *testing.T) {
	Configure(model.AppSettings{
		ProxyEnabled: true,
		ProxyURL:     "http://127.0.0.1:7890",
		ProxyNoProxy: "example.internal, .my-nas.org, 100.64.0.0/10",
		ProxyForMPV:  true,
	})
	t.Cleanup(func() { Configure(model.AppSettings{}) })

	// 局域网与自定义绕过均应直连
	for _, h := range []string{"127.0.0.1", "localhost", "192.168.1.10", "10.0.0.5", "172.16.8.1", "nas.local", "example.internal", "emby.my-nas.org", "100.64.1.2"} {
		if !ShouldBypass(h) {
			t.Fatalf("expected host %s to bypass proxy", h)
		}
	}

	// 外网地址应命中全局代理
	if ShouldBypass("api.bgm.tv") {
		t.Fatal("expected api.bgm.tv not to bypass proxy")
	}

	pf := ProxyFunc("")
	u, _ := url.Parse("https://api.bgm.tv/v0/me")
	got, err := pf(&http.Request{URL: u})
	if err != nil || got == nil || got.String() != "http://127.0.0.1:7890" {
		t.Fatalf("expected global proxy, got %v err=%v", got, err)
	}

	// 内网请求应返回 nil（直连）
	lanU, _ := url.Parse("http://192.168.1.50:8096/Items")
	if gotLan, _ := pf(&http.Request{URL: lanU}); gotLan != nil {
		t.Fatalf("expected LAN request to bypass proxy, got %v", gotLan)
	}

	// ResolveForStream 识别 HTTP 与 SOCKS5
	pURL, isSocks := ResolveForStream("https://cdn.example.com/video.mkv", "")
	if pURL != "http://127.0.0.1:7890" || isSocks {
		t.Fatalf("unexpected stream proxy: url=%q socks=%v", pURL, isSocks)
	}
	pURL2, isSocks2 := ResolveForStream("https://cdn.example.com/video.mkv", "socks5://127.0.0.1:7891")
	if pURL2 != "socks5://127.0.0.1:7891" || !isSocks2 {
		t.Fatalf("expected socks5 override, got url=%q socks=%v", pURL2, isSocks2)
	}
	if pLan, _ := ResolveForStream("http://192.168.1.50:8096/Videos/1/stream", ""); pLan != "" {
		t.Fatalf("expected LAN stream to bypass proxy, got %q", pLan)
	}

	// 单源配置 direct 时应强制直连，绕过全局代理
	pfDirect := ProxyFunc(DirectSentinel)
	if gotDirect, err := pfDirect(&http.Request{URL: u}); err != nil || gotDirect != nil {
		t.Fatalf("expected direct override to bypass global proxy, got %v err=%v", gotDirect, err)
	}
	if pDirect, _ := ResolveForStream("https://cdn.example.com/video.mkv", DirectSentinel); pDirect != "" {
		t.Fatalf("expected direct stream override to bypass global proxy, got %q", pDirect)
	}
}
