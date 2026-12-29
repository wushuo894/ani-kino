package player

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMKVCacheCleanupAndFontQuota(t *testing.T) {
	cacheDir := t.TempDir()

	// 1. 构造孤立临时目录与图片/字体目录
	staleHLS := filepath.Join(cacheDir, "avplayer-mkv-hls-12345")
	staleBitmap := filepath.Join(cacheDir, "avplayer-bitmap-67890")
	keepImgs := filepath.Join(cacheDir, "tmdb")
	for _, d := range []string{staleHLS, staleBitmap, keepImgs} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(d, "dummy.bin"), []byte("1234"), 0o600)
	}

	now := time.Now()
	makeFontDir := func(name string, size int, age time.Duration) string {
		d := filepath.Join(cacheDir, name)
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "font-0.ttf"), bytes.Repeat([]byte("A"), size), 0o600); err != nil {
			t.Fatal(err)
		}
		ts := now.Add(-age)
		_ = os.Chtimes(d, ts, ts)
		return d
	}

	expiredFont := makeFontDir("mkv-fonts-expired", 1024, 9*24*time.Hour)
	oldFont := makeFontDir("mkv-fonts-old", 600*1024, 2*time.Hour)
	midFont := makeFontDir("mkv-fonts-mid", 600*1024, 1*time.Hour)
	newFont := makeFontDir("mkv-fonts-new", 600*1024, 5*time.Minute)

	cleanStaleMKVTempDirs(cacheDir)

	for _, removed := range []string{staleHLS, staleBitmap, expiredFont} {
		if _, err := os.Stat(removed); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be cleaned, err=%v", removed, err)
		}
	}
	if _, err := os.Stat(keepImgs); err != nil {
		t.Fatalf("tmdb image cache dir should be preserved: %v", err)
	}

	// 2. 验证按容量配额 LRU 淘汰（总计 ~1.8 MiB，配额限制 1 MiB -> 淘汰最旧目录降至 ~0.8 MiB 内）
	pruneMKVFontCache(cacheDir, 1024*1024, 7*24*time.Hour, now)
	if _, err := os.Stat(oldFont); !os.IsNotExist(err) {
		t.Fatalf("oldest font dir should be evicted first")
	}
	if _, err := os.Stat(midFont); !os.IsNotExist(err) {
		t.Fatalf("second oldest font dir should be evicted to reach 80%% low watermark")
	}
	if _, err := os.Stat(newFont); err != nil {
		t.Fatalf("newest font dir should be retained: %v", err)
	}
}

func TestTrimLiveHLSSegmentsAndSeekableWindow(t *testing.T) {
	dir := t.TempDir()
	initPath := filepath.Join(dir, "init.mp4")
	_ = os.WriteFile(initPath, bytes.Repeat([]byte("I"), 1024), 0o600)

	var sb strings.Builder
	sb.WriteString("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:10\n#EXT-X-MAP:URI=\"init.mp4\"\n")
	// 20 个分片，每片 10 秒（0..200s），每片 100 KiB（共 ~2000 KiB）
	for i := 0; i < 20; i++ {
		name := fmt.Sprintf("part-%06d.m4s", i)
		if err := os.WriteFile(filepath.Join(dir, name), bytes.Repeat([]byte("S"), 100<<10), 0o600); err != nil {
			t.Fatal(err)
		}
		sb.WriteString("#EXTINF:10.000,\n")
		sb.WriteString(name + "\n")
	}
	playlist := filepath.Join(dir, "index.m3u8")
	if err := os.WriteFile(playlist, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	// 当前播放到 160s，保留回退窗口 90s（即 <= 70s 的分片可被回收），预算上限 1500 KiB（低水位 1200 KiB）
	evictedUntil := trimLiveHLSSegments(playlist, 0, 160, 0, 90, 1500<<10)
	if evictedUntil < 60 || evictedUntil > 70 {
		t.Fatalf("unexpected evictedUntil = %.1f, want within [60, 70]", evictedUntil)
	}
	if _, err := os.Stat(initPath); err != nil {
		t.Fatalf("init.mp4 must never be deleted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "part-000000.m4s")); !os.IsNotExist(err) {
		t.Fatalf("earliest segment part-000000.m4s should have been evicted")
	}
	if _, err := os.Stat(filepath.Join(dir, "part-000008.m4s")); err != nil {
		t.Fatalf("segment within keep-behind window (80..90s) must be kept: %v", err)
	}

	live := &mkvLivePlayback{playlist: playlist, origin: 0, duration: 200}
	live.evictedUntilBits.Store(math.Float64bits(evictedUntil))
	if live.seekable(20) {
		t.Fatalf("evicted timestamp 20s should report seekable=false so MKV session relaunches cleanly")
	}
	if !live.seekable(120) {
		t.Fatalf("retained timestamp 120s should remain natively seekable")
	}
}
