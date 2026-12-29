package player

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAVByteRateMeterNoSpikeAndSmoothDecay(t *testing.T) {
	var meter avByteRateMeter
	base := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	meter.Reset(base)

	// 50ms 内突发批量记账 2 MiB，分母至少按 1 秒钳制，绝不能放大成 40 MB/s。
	got := meter.UpdateTotal(base.Add(50*time.Millisecond), 2<<20)
	if got < 1_900_000 || got > 2_200_000 {
		t.Fatalf("burst speed = %d, want around 2 MiB/s (no spike)", got)
	}

	// 持续 3 秒每秒 2 MiB，窗口速率稳定在约 2 MiB/s。
	for i := 1; i <= 6; i++ {
		ts := base.Add(time.Duration(i*500) * time.Millisecond)
		got = meter.UpdateTotal(ts, int64(2+i)<<20)
	}
	if got < 1_800_000 || got > 2_800_000 {
		t.Fatalf("steady speed = %d, want around 2 MiB/s", got)
	}

	// 停止传输 3.5 秒后所有桶滚出 3 秒窗口，自动归零。
	if idle := meter.SpeedBytes(base.Add(6500 * time.Millisecond)); idle != 0 {
		t.Fatalf("idle speed = %d, want 0", idle)
	}

	// 日志重置导致累计字节回退时不应出现负值。
	if reset := meter.UpdateTotal(base.Add(7*time.Second), 512<<10); reset < 0 {
		t.Fatalf("reset speed = %d, want >= 0", reset)
	}
}

func TestIsLoopbackStreamURL(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{"http://127.0.0.1:54321/stream/proxy-range?id=abc", true},
		{"http://localhost:54321/stream/playback-hls/k/index.m3u8", true},
		{"http://[::1]:54321/stream/video/1", true},
		{"https://cdn.example.com/anime.mp4", false},
		{"/Users/demo/video.mkv", false},
	}
	for _, tc := range cases {
		if got := isLoopbackStreamURL(tc.raw); got != tc.want {
			t.Errorf("isLoopbackStreamURL(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestMKVMediaDirBytes(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "init.mp4"), make([]byte, 1024), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "part-000000.m4s"), make([]byte, 4096), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "part-000001.m4s.tmp"), make([]byte, 2048), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "index.m3u8"), make([]byte, 512), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "subtitle-2.ass"), make([]byte, 512), 0o600)

	if got, want := mkvMediaDirBytes(dir), int64(1024+4096+2048); got != want {
		t.Fatalf("mkvMediaDirBytes() = %d, want %d", got, want)
	}
}

func TestGetPlaybackStateAVPlayerSpeedIsolation(t *testing.T) {
	m := NewManager("", "", "", "", "")

	var proxySpeed int64
	m.SetPlaybackSpeedProvider(func() int64 { return proxySpeed })

	// 1. 经过本机代理的片源，即便代理暂时空闲为 0，也绝不回退到回环 accessLog 的假高速度。
	m.mu.Lock()
	m.playing = true
	m.activeNative = &nativePlayback{
		remote:         true,
		viaStreamProxy: true,
		state: nativePlaybackSnapshot{
			ready:           true,
			cacheSpeedBytes: 125 << 20, // 模拟回环假速度
		},
	}
	m.mu.Unlock()

	if st := m.GetPlaybackState(); st.CacheSpeedBytes != 0 {
		t.Fatalf("proxy idle speed leaked loopback speed = %d, want 0", st.CacheSpeedBytes)
	}
	proxySpeed = 3 << 20
	if st := m.GetPlaybackState(); st.CacheSpeedBytes != 3<<20 {
		t.Fatalf("proxy active speed = %d, want %d", st.CacheSpeedBytes, 3<<20)
	}

	// 2. 直连远端 MP4/HLS（非代理、非 MKV 转封装）使用 accessLog 测速，不受代理影响。
	m.mu.Lock()
	m.activeNative.viaStreamProxy = false
	m.activeNative.state.cacheSpeedBytes = 2 << 20
	m.mu.Unlock()
	if st := m.GetPlaybackState(); st.CacheSpeedBytes != 2<<20 {
		t.Fatalf("direct remote speed = %d, want %d", st.CacheSpeedBytes, 2<<20)
	}

	// 3. 本地文件恒为 0。
	m.mu.Lock()
	m.activeNative.remote = false
	m.mu.Unlock()
	if st := m.GetPlaybackState(); st.CacheSpeedBytes != 0 {
		t.Fatalf("local file speed = %d, want 0", st.CacheSpeedBytes)
	}

	// 4. 首次起播阶段（active=false 但 startingSpeed 已登记）也应上报实时起播速度。
	m.mu.Lock()
	m.activeNative = nil
	m.playing = false
	m.transitioning = false
	m.startingSpeed = func() int64 { return 5 << 20 }
	m.mu.Unlock()
	if st := m.GetPlaybackState(); st.CacheSpeedBytes != 5<<20 {
		t.Fatalf("initial startup speed = %d, want %d", st.CacheSpeedBytes, 5<<20)
	}
}
