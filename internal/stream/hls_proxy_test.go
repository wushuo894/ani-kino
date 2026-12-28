package stream

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

// 验证局域网清单直连，而它引用的公网分片经过同一个全局代理策略。
func TestHLSPlaylistRoutesSegmentsViaGlobalProxy(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host == "cdn.example.com" && r.URL.Path == "/part.ts" {
			_, _ = io.WriteString(w, "segment")
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(proxy.Close)
	netproxy.Configure(model.AppSettings{ProxyEnabled: true, ProxyURL: proxy.URL})
	t.Cleanup(func() { netproxy.Configure(model.AppSettings{}) })

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		_, _ = io.WriteString(w, "#EXTM3U\n#EXTINF:5,\nhttp://cdn.example.com/part.ts\n")
	}))
	t.Cleanup(origin.Close)

	srv, err := Start(nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	target := srv.RegisterRangeProxy(origin.URL+"/live.m3u8", 1, model.MediaSource{})
	playlist := readProxyResponse(t, target)
	for _, entry := range strings.Split(playlist, "\n") {
		if strings.HasPrefix(entry, "/stream/proxy-range/part.ts?") {
			if got := readProxyResponse(t, srv.BaseURL()+entry); got != "segment" {
				t.Fatalf("unexpected segment body %q", got)
			}
			return
		}
	}
	t.Fatalf("segment was not rewritten: %q", playlist)
}

// readProxyResponse 读取本地代理返回的成功响应。
func readProxyResponse(t *testing.T, target string) string {
	t.Helper()
	resp, err := http.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected response %s", resp.Status)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
