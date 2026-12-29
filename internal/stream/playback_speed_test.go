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

func TestPlaybackSpeedMeterNoBurstSpikeAndDecay(t *testing.T) {
	var meter playbackSpeedMeter
	base := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)

	if got := meter.SpeedBytes(base); got != 0 {
		t.Fatalf("initial speed = %d, want 0", got)
	}

	// 50ms 内突发写入 2 MiB，按最小 1 秒分母计算，不会放大成 40 MB/s。
	meter.AddAt(base, 2<<20)
	got := meter.SpeedBytes(base.Add(50 * time.Millisecond))
	if got < 1_900_000 || got > 2_200_000 {
		t.Fatalf("burst speed = %d, want around 2 MiB/s", got)
	}

	// 连续 2 秒每秒写入 4 MiB，窗口速率稳定在约 4 MiB/s。
	for i := 1; i <= 8; i++ {
		meter.AddAt(base.Add(time.Duration(i*250)*time.Millisecond), 1<<20)
	}
	got = meter.SpeedBytes(base.Add(2 * time.Second))
	if got < 3_500_000 || got > 5_500_000 {
		t.Fatalf("steady speed = %d, want around 4 MiB/s", got)
	}

	// 空闲超过 2 秒窗口后自然归零。
	if got := meter.SpeedBytes(base.Add(4500 * time.Millisecond)); got != 0 {
		t.Fatalf("idle speed = %d, want 0", got)
	}
}

func TestRangeProxyCountsPlaybackNotDownload(t *testing.T) {
	payload := bytes.Repeat([]byte("a"), 512<<10)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "video.mp4", time.Unix(1_700_000_000, 0), bytes.NewReader(payload))
	}))
	defer upstream.Close()

	srv, err := Start(nil, t.TempDir())
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer srv.Close()

	// 离线下载代理不应计入播放网速。
	dlURL := srv.RegisterDownloadProxyWithHeaders(upstream.URL+"/video.mp4", 1, model.MediaSource{}, nil)
	resp, err := http.Get(dlURL)
	if err != nil {
		t.Fatalf("download proxy GET failed: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if got := srv.playbackSpeed.total.Load(); got != 0 {
		t.Fatalf("download proxy bytes counted into playback = %d, want 0", got)
	}

	// 播放代理应实时计入回源字节数。
	playURL := srv.RegisterRangeProxy(upstream.URL+"/video.mp4", 2, model.MediaSource{})
	resp, err = http.Get(playURL)
	if err != nil {
		t.Fatalf("playback proxy GET failed: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if got := srv.playbackSpeed.total.Load(); got < int64(len(payload)) {
		t.Fatalf("playback proxy bytes = %d, want >= %d", got, len(payload))
	}
}
