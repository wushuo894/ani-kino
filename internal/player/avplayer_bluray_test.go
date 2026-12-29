package player

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/bluray"
)

// TestRemuxBlurayResume 用合成 M2TS 验证蓝光 Range 输入、续播坐标和章节交接。
func TestRemuxBlurayResume(t *testing.T) {
	ffmpeg, ffprobe := findMKVTool("ffmpeg"), findMKVTool("ffprobe")
	if ffmpeg == "" || ffprobe == "" {
		t.Skip("需要 FFmpeg 和 ffprobe")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	file := filepath.Join(t.TempDir(), "clip.m2ts")
	cmd := exec.CommandContext(ctx, ffmpeg, "-v", "error", "-f", "lavfi", "-i", "color=s=128x72:r=24:d=18",
		"-c:v", "libx264", "-g", "24", "-pix_fmt", "yuv420p", "-mpegts_m2ts_mode", "1", file)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("生成合成 M2TS 失败：%v %s", err, output)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, file)
	}))
	defer server.Close()
	target := server.URL + "/stream/bluray-iso"
	manifest, err := probeRemuxManifest(ctx, ctx, ffprobe, []string{"-f", "mpegts", "-i", target}, false)
	if err != nil {
		t.Fatal(err)
	}
	playlist := &bluray.Playlist{
		Items:        []bluray.PlayItem{{InTime: uint32(math.Round(manifest.SourceStart * 45000))}},
		DurationSec:  18,
		ChapterTimes: []float64{0, 9},
	}
	files, err := remuxBluray(ctx, PlayRequest{TargetURL: target, StartSec: 5}, t.TempDir(),
		func(context.Context, string) (*bluray.Playlist, error) { return playlist, nil },
		func(dir string) (string, func()) { return filepath.Join(dir, "index.m3u8"), func() {} }, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer files.close()
	if math.Abs(files.live.origin-5) > 0.1 || !files.live.seekable(5.1) {
		t.Fatalf("续播位置附近未落入已发布分片：origin=%.6f", files.live.origin)
	}
	if len(files.chapters) != 2 || files.chapters[1].Time != 9 {
		t.Fatalf("章节未保留：%+v", files.chapters)
	}
}
