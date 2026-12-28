package stream

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

func TestCacheStatsAndClearCoversAllCacheSubdirs(t *testing.T) {
	dir := t.TempDir()
	s := &Server{cacheDir: dir}

	files := map[string]int{
		filepath.Join(dir, "remote.img"):                  1024,
		filepath.Join(dir, "tmdb", "poster.jpg"):          2048,
		filepath.Join(dir, "seek-thumbs", "thumb_01.jpg"): 512,
		filepath.Join(dir, "subtitles", "a1b2.sc.ass"):    256,
	}
	for p, sz := range files {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, bytes.Repeat([]byte("a"), sz), 0o600); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}

	cnt, total := s.CacheStats()
	if cnt != 4 || total != 1024+2048+512+256 {
		t.Fatalf("CacheStats() = (%d, %d), want (4, %d)", cnt, total, 1024+2048+512+256)
	}

	if err := s.ClearCache(); err != nil {
		t.Fatalf("ClearCache() error: %v", err)
	}
	cnt, total = s.CacheStats()
	if cnt != 0 || total != 0 {
		t.Fatalf("after ClearCache() = (%d, %d), want (0, 0)", cnt, total)
	}
}

// 远端商店图标经全局代理下载，首次响应和磁盘命中都能按 SVG 渲染。
func TestRemoteSVGIconUsesGlobalProxyAndCache(t *testing.T) {
	const svg = `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0h1"/></svg>`
	var hits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "icons.example.com" || r.URL.Path != "/plugin.svg" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, svg)
	}))
	defer proxy.Close()
	netproxy.Configure(model.AppSettings{ProxyEnabled: true, ProxyURL: proxy.URL})
	defer netproxy.Configure(model.AppSettings{})

	srv, err := Start(nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	target := srv.RemoteImageURL("", "http://icons.example.com/plugin.svg")
	for i := 0; i < 2; i++ {
		resp, err := http.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/svg+xml" || string(body) != svg {
			t.Fatalf("icon request %d returned status=%d type=%q body=%q err=%v",
				i, resp.StatusCode, resp.Header.Get("Content-Type"), body, err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("proxy received %d requests, want one upstream fetch and one cache hit", hits.Load())
	}
}

func TestEnforceCacheLimitEvictsOldestToLowWatermark(t *testing.T) {
	dir := t.TempDir()
	s := &Server{cacheDir: dir}
	// 上限设为 1 MB（目标低水位 85% ≈ 870 KB）
	s.SetMaxCacheMB(1)

	now := time.Now()
	makeFile := func(rel string, size int, age time.Duration) string {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(p, bytes.Repeat([]byte("x"), size), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		mt := now.Add(-age)
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatalf("chtimes: %v", err)
		}
		return p
	}

	// 写入 4 个 400 KB 文件（总计 1.6 MB > 1 MB）
	oldest := makeFile("old.img", 400<<10, 4*time.Hour)
	secondOld := makeFile(filepath.Join("seek-thumbs", "old_thumb.jpg"), 400<<10, 3*time.Hour)
	newer := makeFile(filepath.Join("tmdb", "fresh.jpg"), 400<<10, 2*time.Hour)
	newest := makeFile("newest.img", 400<<10, 1*time.Hour)

	removed, freed := s.EnforceCacheLimit()
	if removed != 2 || freed != 800<<10 {
		t.Fatalf("EnforceCacheLimit() = (%d, %d), want (2, %d)", removed, freed, 800<<10)
	}

	// 最旧的两个文件应被删除，最新的两个文件应保留（剩余 800 KB <= 85% 水位 870 KB）
	for _, gone := range []string{oldest, secondOld} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected evicted file to be removed: %s", gone)
		}
	}
	for _, kept := range []string{newer, newest} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("expected newer file to be kept: %s (%v)", kept, err)
		}
	}

	// 上限设为 0（不限制）时不应删除任何文件
	s.SetMaxCacheMB(0)
	removed, freed = s.EnforceCacheLimit()
	if removed != 0 || freed != 0 {
		t.Fatalf("unlimited EnforceCacheLimit() = (%d, %d), want (0, 0)", removed, freed)
	}
}

func TestTMDBImageAutoRedownloadAfterEvict(t *testing.T) {
	var hits atomic.Int32
	mockTMDB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/w500/demoPoster123.jpg" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("fake-jpeg-payload"))
	}))
	defer mockTMDB.Close()

	dir := t.TempDir()
	srv, err := Start(nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	srv.tmdbImageBase = mockTMDB.URL

	// 模拟已被清理的 TMDB 缓存图片路径（<size>_<remoteFile> 可逆命名）
	target := filepath.Join(dir, "tmdb", "w500_demoPoster123.jpg")

	// 第一次请求应触发自动回源下载并落盘
	resp, err := http.Get(srv.FileURL(target))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "fake-jpeg-payload" {
		t.Fatalf("first fetch got (%d, %q), want (200, fake-jpeg-payload)", resp.StatusCode, string(body))
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 upstream hit, got %d", hits.Load())
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("expected restored file on disk: %v", err)
	}

	// 第二次请求应直接命中本地缓存，不再请求上游
	resp2, err := http.Get(srv.FileURL(target))
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || hits.Load() != 1 {
		t.Fatalf("second fetch status=%d hits=%d, want 200 and 1", resp2.StatusCode, hits.Load())
	}

	// 清理缓存后再次访问，应能再次自动回源下载
	if err := srv.ClearCache(); err != nil {
		t.Fatal(err)
	}
	resp3, err := http.Get(srv.FileURL(target))
	if err != nil {
		t.Fatal(err)
	}
	body3, _ := io.ReadAll(resp3.Body)
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK || string(body3) != "fake-jpeg-payload" || hits.Load() != 2 {
		t.Fatalf("post-clear fetch got (%d, %q, hits=%d), want (200, fake-jpeg-payload, 2)", resp3.StatusCode, string(body3), hits.Load())
	}
}

func TestServeLocalFile_ImgCacheSniffsRealImageMIME(t *testing.T) {
	dir := t.TempDir()
	// 写入最小合法 PNG 头到 .img 缓存文件，模拟 Linux /etc/mime.types 存在 .img 映射的场景
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0x0d}
	imgPath := filepath.Join(dir, "sample.img")
	if err := os.WriteFile(imgPath, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/stream/remote-image", nil)
	rec := httptest.NewRecorder()
	serveLocalFile(rec, req, imgPath)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("Content-Type=%q, want image/png", ct)
	}

	// 校验 WebP 魔数识别
	webpBytes := []byte{'R', 'I', 'F', 'F', 0x24, 0, 0, 0, 'W', 'E', 'B', 'P', 'V', 'P', '8', ' '}
	webpPath := filepath.Join(dir, "sample-webp.img")
	if err := os.WriteFile(webpPath, webpBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	rec2 := httptest.NewRecorder()
	serveLocalFile(rec2, req, webpPath)
	if ct := rec2.Header().Get("Content-Type"); ct != "image/webp" {
		t.Fatalf("Content-Type=%q, want image/webp", ct)
	}
}

func TestHandleRemoteImage_Singleflight(t *testing.T) {
	var hits atomic.Int32
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(60 * time.Millisecond)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer upstream.Close()

	srv, err := Start(nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	imgURL := srv.RemoteImageURL("", upstream.URL+"/poster.png")
	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Get(imgURL)
			if err != nil {
				errs <- err
				return
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK || !bytes.Equal(body, pngBytes) {
				errs <- io.ErrUnexpectedEOF
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent fetch error: %v", e)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("upstream hits=%d, want 1 (singleflight deduplication)", got)
	}
}
