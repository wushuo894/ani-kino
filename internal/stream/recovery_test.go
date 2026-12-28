package stream

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// 验证 TMDB 普通图片可访问，非图片不进入统计或清理范围。
func TestTMDBImageLifecycle(t *testing.T) {
	dir := t.TempDir()
	srv, err := Start(nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	images := filepath.Join(dir, "tmdb")
	if err := os.Mkdir(images, 0700); err != nil {
		t.Fatal(err)
	}
	for name, status := range map[string]int{"poster.jpg": 200, "file.tmp": 403} {
		path := filepath.Join(images, name)
		if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
		resp, err := http.Get(srv.FileURL(path))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != status {
			t.Fatalf("%s HTTP %d", name, resp.StatusCode)
		}
	}
	if n, size := srv.CacheStats(); n != 1 || size != 4 {
		t.Fatalf("缓存统计错误 %d %d", n, size)
	}
	if err := srv.ClearCache(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(images, "file.tmp")); err != nil {
		t.Fatal(err)
	}
	if n, _ := srv.CacheStats(); n != 0 {
		t.Fatal("缓存未清空")
	}
}

// 模拟首次探测失败、后续请求忽略区间、区间不匹配及短读。
func TestRetryAndValidateChunk(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.WriteHeader(503)
		case 2:
			w.Header().Set("Content-Range", "bytes 0-0/5")
			w.WriteHeader(206)
			io.WriteString(w, "a")
		case 3:
			io.WriteString(w, "abcde")
		case 4:
			w.Header().Set("Content-Range", "bytes 0-4/5")
			w.WriteHeader(206)
			io.WriteString(w, "abcde")
		case 5:
			w.Header().Set("Content-Range", "bytes 1-4/5")
			w.WriteHeader(206)
			io.WriteString(w, "bc")
		case 6:
			// 探测已返回 a，后续请求只能拉取 bcde。
			if r.Header.Get("Range") != "bytes=1-4" {
				t.Error("重复请求了文件头")
			}
			w.Header().Set("Content-Range", "bytes 1-4/5")
			w.WriteHeader(206)
			io.WriteString(w, "bcde")
		}
	}))
	defer srv.Close()
	s := &rangeProxySession{rawURL: srv.URL, client: srv.Client(), sem: make(chan struct{}, 1)}
	ctx := context.Background()
	if s.ensureProbed(ctx) == nil {
		t.Fatal("探测失败未返回错误")
	}
	if err := s.ensureProbed(ctx); err != nil || !s.rangeOK {
		t.Fatalf("重试失败 %v", err)
	}
	for range 3 {
		if _, err := s.fetchChunk(ctx, 0); err == nil {
			t.Fatal("接受了错误分片")
		}
	}
	if data, err := s.fetchChunk(ctx, 0); err != nil || string(data) != "abcde" {
		t.Fatalf("首片拼接错误 %q: %v", data, err)
	}
}

// 缩短分片时限，验证长流透传不被整体超时中断。
func TestLongPassthrough(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "a")
		w.(http.Flusher).Flush()
		time.Sleep(80 * time.Millisecond)
		io.WriteString(w, "b")
	}))
	defer srv.Close()
	s := &rangeProxySession{rawURL: srv.URL, client: srv.Client()}
	s.client.Timeout = 30 * time.Millisecond
	w := httptest.NewRecorder()
	s.passthrough(w, httptest.NewRequest("GET", "/", nil), s.rawURL)
	if w.Body.String() != "ab" {
		t.Fatal(w.Body.String())
	}
}
