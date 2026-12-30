package emby

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

// 使用独立入口和落点模拟 302 改写、目标失效及服务器身份变化。
func TestDynamicEndpointLoginAndRefresh(t *testing.T) {
	var destination atomic.Value
	var probes atomic.Int32
	entry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/entry/System/Info/Public" ||
			r.Header.Get("Authorization") != "" || r.Header.Get("X-Emby-Token") != "" || r.URL.RawQuery != "" {
			t.Errorf("入口收到非公开探测请求：%s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, destination.Load().(string)+"/emby/System/Info/Public", http.StatusFound)
	}))
	defer entry.Close()

	newServer := func(id string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/emby/System/Info/Public":
				_, _ = fmt.Fprintf(w, `{"Id":%q,"Version":"4.9.0.0"}`, id)
			case "/emby/Users/AuthenticateByName":
				var body struct{ Username, Pw string }
				if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil ||
					body.Username != "viewer" || body.Pw != "test-password" {
					t.Error("落点未收到完整登录 POST")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				_, _ = io.WriteString(w, `{"AccessToken":"test-token","User":{"Id":"viewer-id"}}`)
			case "/emby/Items/library":
				if id != "original-server" || r.Header.Get("X-Emby-Token") != "test-token" {
					t.Error("应用凭据被发往错误服务器或未保留")
				}
				w.WriteHeader(http.StatusNoContent)
			default:
				t.Errorf("落点收到意外请求：%s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusNotFound)
			}
		}))
	}
	first := newServer("original-server")
	defer first.Close()
	second := newServer("original-server")
	defer second.Close()
	third := newServer("original-server")
	defer third.Close()
	replacement := newServer("other-server")
	defer replacement.Close()
	destination.Store(first.URL)

	src := model.MediaSource{
		Type: model.SourceEmby, URL: entry.URL + "/entry", Username: "viewer", Password: "test-password",
		Extra: map[string]string{"embyDynamicEndpoint": "true"},
	}
	ctx := context.Background()
	if err := NewClient(nil).Authenticate(ctx, &src); err != nil {
		t.Fatal(err)
	}
	if src.URL != entry.URL+"/entry" || src.Token != "test-token" || src.Extra[dynamicServerID] != "original-server" {
		t.Fatal("登录未保留入口、凭据或服务器 ID")
	}

	destination.Store(second.URL)
	first.Close()
	client := BuildHTTPClient(src)
	write, err := http.NewRequest(http.MethodPost, src.URL+"/Sessions/Playing", nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := client.Do(write); err == nil {
		resp.Body.Close()
		t.Fatal("失败的写请求被重新发送")
	}
	if got := probes.Load(); got != 1 {
		t.Fatalf("失败的写请求触发了地址刷新，探测次数 %d", got)
	}

	read, err := http.NewRequest(http.MethodGet, src.URL+"/Items/library", nil)
	if err != nil {
		t.Fatal(err)
	}
	read.Header.Set("X-Emby-Token", src.Token)
	resp, err := client.Do(read)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || probes.Load() != 2 {
		t.Fatalf("只读请求未在一次刷新后恢复，HTTP %d，探测次数 %d", resp.StatusCode, probes.Load())
	}

	// 保持作品信息缓存不变，让起播成为端口变化后的首个请求。
	destination.Store(third.URL)
	second.Close()
	subs := []model.SubtitleTrack{
		{URL: src.URL + "/Videos/sub.ass?api_key=test-token"},
		{URL: "https://example.com/sub.srt"},
	}
	path := "/Videos/item%2Fversion/stream?api_key=test-token"
	playbackURL, err := ResolveDynamicPlaybackURL(ctx, src, src.URL+path, subs)
	if err != nil || probes.Load() != 3 || playbackURL != third.URL+"/emby"+path ||
		subs[0].URL != third.URL+"/emby/Videos/sub.ass?api_key=test-token" || subs[1].URL != "https://example.com/sub.srt" {
		t.Fatalf("视频或字幕地址未正确转换，error=%v，url=%s，subtitles=%v", err, playbackURL, subs)
	}

	destination.Store(replacement.URL)
	third.Close()
	if resp, err := client.Do(read.Clone(ctx)); err == nil {
		resp.Body.Close()
		t.Fatal("接受了不同服务器 ID 的落点")
	} else if !strings.Contains(err.Error(), "另一台服务器") {
		t.Fatal(err)
	}
}

// 播放器直连时单独解析，普通请求和播放请求分别复用各自的落点。
func TestDynamicEndpointPartitionsPlaybackBypass(t *testing.T) {
	var probes atomic.Int32
	entry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		_, _ = io.WriteString(w, `{"Id":"test-server","Version":"4.9.0.0"}`)
	}))
	defer entry.Close()
	netproxy.Configure(model.AppSettings{ProxyEnabled: true, ProxyURL: "http://127.0.0.1:1", ProxyBypassPlayer: true})
	defer netproxy.Configure(model.AppSettings{})

	src := model.MediaSource{Type: model.SourceEmby, URL: entry.URL}
	standard := context.Background()
	playback := netproxy.PlaybackContext(standard)
	for _, ctx := range []context.Context{standard, standard, playback, playback} {
		if _, err := resolveDynamicEndpoint(ctx, src, nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := probes.Load(); got != 2 {
		t.Fatalf("普通请求和直连播放应各探测一次，实际 %d 次", got)
	}
}

// HTTPS 入口默认拒绝降级，只有显式选择后才访问 HTTP 落点。
func TestDynamicEndpointHTTPDowngradeRequiresOptIn(t *testing.T) {
	var requests atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, `{"Id":"test-server","Version":"4.9.0.0"}`)
	}))
	defer target.Close()
	entry := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusMovedPermanently)
	}))
	defer entry.Close()

	src := model.MediaSource{
		Type: model.SourceEmby, URL: entry.URL, SkipTLSVerify: true,
		Extra: map[string]string{"embyDynamicEndpoint": "true"},
	}
	if _, err := resolveDynamicEndpoint(context.Background(), src, nil); err == nil || requests.Load() != 0 {
		t.Fatalf("未明确允许时访问了 HTTP 落点，error=%v", err)
	}
	src.Extra["embyDynamicAllowHTTP"] = "true"
	resolved, err := resolveDynamicEndpoint(context.Background(), src, nil)
	if err != nil || resolved.base.String() != target.URL || requests.Load() != 1 {
		t.Fatalf("明确允许后未解析到 HTTP 落点，error=%v", err)
	}
}
