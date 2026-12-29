package player

import (
	"bytes"
	"context"
	"fmt"
	"github.com/wushuo894/ani-kino/internal/bluray"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestISOHDRRepro 用本机提供的 HDR 样片构建两段 HTTP M2TS，验证裁剪输出。
func TestISOHDRRepro(t *testing.T) {
	samples := os.Getenv("ANIKINO_HDR_TEST_DIR")
	if samples == "" {
		t.Skip("设置 ANIKINO_HDR_TEST_DIR 可运行 HDR 样片集成测试")
	}
	for _, tc := range []struct{ name, source, tag, signal string }{
		{"p5", "03_DV-P5_1080p_HEVC_dvh1_10bit_60fps.mp4", "dvh1", "Dolby Vision RPU Data"},
		{"hdr10", "02_HDR10_1080p_HEVC_10bit_60fps.mp4", "hvc1", "smpte2084"},
		{"hlg", "04_DV-P8.4-HLG_1080p_HEVC_10bit_24fps.mp4", "hvc1", "arib-std-b67"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			dir := t.TempDir()
			clip := filepath.Join(dir, "clip.m2ts")
			ff, probe := findMKVTool("ffmpeg"), findMKVTool("ffprobe")
			input := filepath.Join(samples, tc.source)
			args := []string{"-v", "error", "-i", input, "-map", "0:v:0", "-c", "copy", "-t", "6", "-strict", "unofficial", "-mpegts_m2ts_mode", "1"}
			if tc.name == "hlg" {
				args = append(args, "-bsf:v", "filter_units=remove_types=62|63")
			}
			if raw, err := exec.CommandContext(ctx, ff, append(args, clip)...).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, raw)
			}
			pl := &bluray.Playlist{Items: []bluray.PlayItem{{InTime: 90000, OutTime: 202500}, {InTime: 135000, OutTime: 247500}}, DurationSec: 5, ChapterTimes: []float64{0, 2.5}}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if v := r.URL.Query().Get("concat"); v != "" {
					p, _ := strconv.ParseFloat(v, 64)
					fmt.Fprint(w, bluray.ConcatManifest(pl.ReadWindows(p), func(i int) string { return "http://" + r.Host + "/clip?clip=" + strconv.Itoa(i) }))
					return
				}
				http.ServeFile(w, r, clip)
			}))
			defer srv.Close()
			files, err := remuxBluray(ctx, PlayRequest{TargetURL: srv.URL + "/stream/bluray-iso"}, dir, func(context.Context, string) (*bluray.Playlist, error) { return pl, nil }, func(dir string) (string, func()) { return filepath.Join(dir, "index.m3u8"), func() {} }, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer files.close()
			raw, err := exec.CommandContext(ctx, probe, "-v", "error", "-show_entries", "stream=codec_tag_string,pix_fmt,color_transfer:stream_side_data=dv_profile:frame=pts_time:frame_side_data=side_data_type", "-of", "compact", files.video).Output()
			if err != nil {
				if e, ok := err.(*exec.ExitError); ok {
					t.Logf("%s", e.Stderr)
				}
				t.Fatal(err)
			}
			if !bytes.Contains(raw, []byte("codec_tag_string="+tc.tag)) || !bytes.Contains(raw, []byte("pix_fmt=yuv420p10le")) || !bytes.Contains(raw, []byte(tc.signal)) {
				t.Fatalf("missing HDR signal: %s", raw[:min(1200, len(raw))])
			}
			if tc.name == "p5" && !bytes.Contains(raw, []byte("dv_profile=5")) {
				t.Fatal("missing P5 configuration")
			}
			if !files.live.seekable(4) {
				t.Fatal("second clip missing")
			}
			if tc.name == "p5" {
				frames := 0
				for _, line := range strings.Split(string(raw), "\n") {
					if strings.HasPrefix(line, "frame|") {
						frames++
						if !strings.Contains(line, "Dolby Vision RPU Data") {
							t.Fatalf("frame lost RPU: %s", line)
						}
					}
				}
				if frames < 100 {
					t.Fatalf("expected decoded frames from both clips, got %d", frames)
				}
			}
		})
	}
}
