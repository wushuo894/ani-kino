package stream

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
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
