package player

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strconv"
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
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "18",
		"-c:v", "libx264", "-g", "24", "-pix_fmt", "yuv420p", "-c:a", "aac", "-mpegts_m2ts_mode", "1", file)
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
	// 单片段 AAC 直拷贝生成的 HLS 必须能由解码器读出音频。
	if out, err := exec.CommandContext(ctx, ffmpeg, "-v", "error", "-i", files.video, "-map", "0:a:0", "-t", "1", "-f", "null", "-").CombinedOutput(); err != nil {
		t.Fatalf("解码蓝光 HLS 音频失败：%v %s", err, out)
	}
}

// TestRemuxBlurayCutsAndCrossClipResume 验证裁剪后跨片段的画面与正片续播坐标。
func TestRemuxBlurayCutsAndCrossClipResume(t *testing.T) {
	ffmpeg, ffprobe := findMKVTool("ffmpeg"), findMKVTool("ffprobe")
	if ffmpeg == "" || ffprobe == "" {
		t.Skip("需要 FFmpeg 和 ffprobe")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	dir := t.TempDir()
	clips := []string{filepath.Join(dir, "first.m2ts"), filepath.Join(dir, "second.m2ts")}
	for i, color := range []string{"red", "blue"} {
		cmd := exec.CommandContext(ctx, ffmpeg, "-v", "error", "-f", "lavfi", "-i", "color="+color+":s=128x72:r=24:d=10",
			"-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo", "-t", "10",
			"-c:v", "libx264", "-g", "48", "-pix_fmt", "yuv420p", "-c:a", "aac",
			"-mpegts_m2ts_mode", "1", clips[i])
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("生成片段失败：%v %s", err, out)
		}
	}
	// 两段长度都为 6 秒，各自丢弃片头和片尾，其中入点位于 GOP 中间。
	playlist := &bluray.Playlist{
		Items: []bluray.PlayItem{
			{InTime: 112500, OutTime: 382500, DurationSec: 6},
			{InTime: 139500, OutTime: 409500, DurationSec: 6},
		},
		DurationSec: 12, ChapterTimes: []float64{0, 6},
	}
	for _, tc := range []struct {
		name   string
		start  float64
		single bool
	}{
		{name: "裁剪单片段", single: true},
		{name: "跨越分段"},
		{name: "第二段续播", start: 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := tc.start
			edition := playlist
			if tc.single {
				edition = &bluray.Playlist{Items: playlist.Items[:1], DurationSec: 6, ChapterTimes: []float64{0}}
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Query().Has("concat"):
					start, _ := strconv.ParseFloat(r.URL.Query().Get("concat"), 64)
					_, _ = w.Write([]byte(bluray.ConcatManifest(edition.ReadWindows(start), func(index int) string {
						return "http://" + r.Host + "/clip/" + strconv.Itoa(index)
					})))
				case r.URL.Path == "/clip/1" || r.URL.Query().Get("clip") == "1":
					http.ServeFile(w, r, clips[1])
				default:
					http.ServeFile(w, r, clips[0])
				}
			}))
			defer server.Close()
			read := func(context.Context, string) (*bluray.Playlist, error) { return edition, nil }
			mount := func(dir string) (string, func()) { return filepath.Join(dir, "index.m3u8"), func() {} }
			files, err := remuxBluray(ctx, PlayRequest{TargetURL: server.URL + "/stream/bluray-iso", StartSec: start},
				t.TempDir(), read, mount, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer files.close()
			if !files.live.seekable(start+0.2) || len(files.chapters) != len(edition.ChapterTimes) || files.live.duration != edition.DurationSec {
				t.Fatalf("正片时间轴有误：origin=%f chapters=%v", files.live.origin, files.chapters)
			}
			// 从头观看先看到第一段红色，跨过第 6 秒或直接从第二段续播时都看到蓝色。
			checkFrame := func(at float64, channel int) {
				t.Helper()
				out, err := exec.CommandContext(ctx, ffmpeg, "-v", "error", "-i", files.video,
					"-ss", strconv.FormatFloat(at-files.live.origin, 'f', 3, 64),
					"-frames:v", "1", "-vf", "scale=2:2", "-pix_fmt", "rgb24", "-f", "rawvideo", "-").Output()
				if err != nil || len(out) < 3 || out[channel] < 180 {
					t.Fatalf("正片 %.2fs 帧颜色错误：%v (%v)", at, out, err)
				}
			}
			if start == 0 {
				checkFrame(5.8, 0)
				if tc.single {
					return
				}
				checkFrame(6.2, 2)
			}
			checkFrame(max(7, start+0.25), 2)
		})
	}
}
