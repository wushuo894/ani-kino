package stream

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestRangeProxy_MultiThreadPrefetchAndServe(t *testing.T) {
	// 构造 5 MiB 伪造视频数据（跨越 3 个 2 MiB 分片）
	payload := make([]byte, 5<<20)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "test.mkv", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer upstream.Close()

	srv, err := Start(nil, t.TempDir())
	if err != nil {
		t.Fatalf("Start stream server failed: %v", err)
	}
	defer srv.Close()

	proxyURL := srv.RegisterRangeProxy(upstream.URL+"/video.mkv", 4, model.MediaSource{})
	if proxyURL == "" || proxyURL == upstream.URL+"/video.mkv" {
		t.Fatalf("expected proxy URL, got %q", proxyURL)
	}

	// 验证跨分片 Range 读取（跨越 chunk 0 和 chunk 1 边界）
	req, err := http.NewRequest(http.MethodGet, proxyURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	start := (2 << 20) - 1024
	end := (2 << 20) + 4095
	req.Header.Set("Range", "bytes=2096128-2101247")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("proxy GET failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected 206, got %d", resp.StatusCode)
	}
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	want := payload[start : end+1]
	if !bytes.Equal(got, want) {
		t.Fatalf("range bytes mismatch: got %d bytes, want %d bytes", len(got), len(want))
	}
}

func TestRangeProxy_SingleConnEdgeCache(t *testing.T) {
	payload := make([]byte, 3<<20) // 3 MiB
	for i := range payload {
		payload[i] = byte((i*7 + 3) % 253)
	}
	var headHits, tailHits atomic.Int32
	var rejectContinuation atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng := r.Header.Get("Range")
		if rng == "bytes=0-524287" || rng == "bytes=0-262143" {
			headHits.Add(1)
		}
		if rng == "bytes=3129344-3145727" {
			tailHits.Add(1)
		}
		if rng == "bytes=2097152-3145727" {
			t.Error("读取 16 KiB 索引时不应拉取整个 1 MiB 尾块")
		}
		if rng == "bytes=524288-1048575" && rejectContinuation.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		http.ServeContent(w, r, "episode.mkv", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer upstream.Close()

	srv, err := Start(nil, t.TempDir())
	if err != nil {
		t.Fatalf("Start stream server failed: %v", err)
	}
	defer srv.Close()

	// conns=1 单连接模式（AVPlayer MKV 默认路径）
	proxyURL := srv.RegisterRangeProxy(upstream.URL+"/episode.mkv", 1, model.MediaSource{})

	fetchRange := func(hdr string) []byte {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, proxyURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Range", hdr)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusPartialContent {
			t.Fatalf("Range %s: expected 206, got %d", hdr, resp.StatusCode)
		}
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	// 连续两次读取首块与尾块（模拟 probeMKVEBML + FFmpeg 起播 + FFmpeg Seek 重启）
	if got := fetchRange("bytes=0-65535"); !bytes.Equal(got, payload[:65536]) {
		t.Fatalf("head slice 1 mismatch")
	}
	if got := fetchRange("bytes=1024-262143"); !bytes.Equal(got, payload[1024:262144]) {
		t.Fatalf("head slice 2 mismatch")
	}
	if headHits.Load() != 1 {
		t.Fatalf("head should only hit upstream once, got %d", headHits.Load())
	}

	tailStart := len(payload) - 16384
	if got := fetchRange("bytes=3129344-"); !bytes.Equal(got, payload[tailStart:]) {
		t.Fatalf("tail slice 1 mismatch")
	}
	if got := fetchRange("bytes=3129344-3145727"); !bytes.Equal(got, payload[tailStart:]) {
		t.Fatalf("tail slice 2 mismatch")
	}
	if tailHits.Load() != 1 {
		t.Fatalf("tail should only hit upstream once, got %d", tailHits.Load())
	}

	// 验证从 0 开始跨过 512 KiB 首块边界的流式无缝拼接
	if got := fetchRange("bytes=0-1048575"); !bytes.Equal(got, payload[:1048576]) {
		t.Fatalf("stitched prefix+stream bytes mismatch")
	}
	// 上游拒绝续传时应重新取完整请求区间，不能返回只有缓存头块的 206。
	rejectContinuation.Store(true)
	if got := fetchRange("bytes=0-1048575"); !bytes.Equal(got, payload[:1048576]) {
		t.Fatal("fallback range bytes mismatch")
	}
	// 多线程模式也要直接取精确的尾部索引区间。
	proxyURL = srv.RegisterRangeProxy(upstream.URL+"/episode.mkv", 8, model.MediaSource{})
	if got := fetchRange("bytes=3129344-"); !bytes.Equal(got, payload[tailStart:]) || tailHits.Load() != 2 {
		t.Fatal("multi-thread tail range should hit the exact upstream index")
	}
}

// TestRangeHeadWarmup 验证详情预热只读探测头，同一会话反复选中时不重复请求。
func TestRangeHeadWarmup(t *testing.T) {
	var hits atomic.Int32
	payload := make([]byte, 5<<20)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if got := r.Header.Get("Range"); got != "bytes=0-524287" {
			t.Errorf("详情预热范围超出探测头 %q", got)
		}
		http.ServeContent(w, r, "test.mkv", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer upstream.Close()
	srv, err := Start(nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	for range 2 {
		target := srv.RegisterRangeProxy(upstream.URL+"/test.mkv", 4, model.MediaSource{})
		srv.WarmupRangeHead(t.Context(), target)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("预热命中上游 %d 次，期望 1 次", got)
	}
}
