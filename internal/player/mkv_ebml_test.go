package player

import (
	"bytes"
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestProbeMKVEBMLMatchesFFprobe(t *testing.T) {
	ffmpeg := findMKVTool("ffmpeg")
	ffprobe := findMKVTool("ffprobe")
	if ffmpeg == "" || ffprobe == "" {
		t.Skip("本机未安装 ffmpeg/ffprobe，跳过 MKV EBML 对照测试")
	}

	t.Run("H264_AAC_ASS", func(t *testing.T) {
		dir := t.TempDir()
		assPath := filepath.Join(dir, "sub.ass")
		_ = os.WriteFile(assPath, []byte("[Script Info]\nScriptType: v4.00+\n\n[V4+ Styles]\nFormat: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\nStyle: Default,Arial,20,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,2,2,2,10,10,10,1\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:00.00,0:00:02.00,Default,,0,0,0,,测试字幕\n"), 0o600)
		mkvPath := filepath.Join(dir, "test.mkv")
		cmd := exec.Command(ffmpeg,
			"-nostdin", "-v", "error", "-y",
			"-f", "lavfi", "-i", "testsrc=duration=4:size=320x240:rate=24",
			"-f", "lavfi", "-i", "sine=frequency=440:duration=4",
			"-i", assPath,
			"-map", "0:v", "-map", "1:a", "-map", "2:s",
			"-c:v", "libx264", "-pix_fmt", "yuv420p",
			"-c:a", "aac", "-c:s", "ass",
			"-metadata:s:s:0", "language=chi",
			mkvPath,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("生成测试 MKV 失败: %v (%s)", err, string(out))
		}

		got, ok := probeMKVEBML(context.Background(), mkvPath, false)
		if !ok {
			t.Fatalf("probeMKVEBML 应成功解析标准 H264+AAC+ASS MKV")
		}
		if math.Abs(got.Duration-4.0) > 0.25 {
			t.Fatalf("duration = %.3f, want ~4.0", got.Duration)
		}
		if len(got.Tracks) != 3 {
			t.Fatalf("tracks len = %d, want 3: %+v", len(got.Tracks), got.Tracks)
		}
		if got.Tracks[0].Type != "video" || got.Tracks[0].Codec != "h264" || got.Tracks[0].PixelFormat != "yuv420p" {
			t.Fatalf("video track mismatch: %+v", got.Tracks[0])
		}
		if got.Tracks[1].Type != "audio" || got.Tracks[1].Codec != "aac" {
			t.Fatalf("audio track mismatch: %+v", got.Tracks[1])
		}
		if got.Tracks[2].Type != "subtitle" || got.Tracks[2].Codec != "ass" || got.Tracks[2].Tags.Language != "chi" {
			t.Fatalf("subtitle track mismatch: %+v", got.Tracks[2])
		}
	})

	t.Run("HEVC_10bit", func(t *testing.T) {
		dir := t.TempDir()
		mkvPath := filepath.Join(dir, "hevc10.mkv")
		cmd := exec.Command(ffmpeg,
			"-nostdin", "-v", "error", "-y",
			"-f", "lavfi", "-i", "testsrc=duration=3:size=320x240:rate=24",
			"-c:v", "libx265", "-pix_fmt", "yuv420p10le",
			mkvPath,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("生成 10-bit HEVC MKV 失败: %v (%s)", err, string(out))
		}
		got, ok := probeMKVEBML(context.Background(), mkvPath, false)
		if !ok {
			t.Fatalf("probeMKVEBML 应成功解析 10-bit HEVC MKV")
		}
		if len(got.Tracks) != 1 || got.Tracks[0].Codec != "hevc" || got.Tracks[0].PixelFormat != "yuv420p10le" {
			t.Fatalf("hevc10 track mismatch: %+v", got.Tracks)
		}
	})

	t.Run("大附件超出256KB应通过SeekHead跳过正文直接枚举", func(t *testing.T) {
		dir := t.TempDir()
		fontPath := filepath.Join(dir, "bigfont.ttf")
		_ = os.WriteFile(fontPath, bytes.Repeat([]byte("F"), 320<<10), 0o600)
		mkvPath := filepath.Join(dir, "attached.mkv")
		cmd := exec.Command(ffmpeg,
			"-nostdin", "-v", "error", "-y",
			"-f", "lavfi", "-i", "testsrc=duration=2:size=320x240:rate=24",
			"-c:v", "libx264", "-pix_fmt", "yuv420p",
			"-attach", fontPath, "-metadata:s:t", "mimetype=application/x-truetype-font",
			mkvPath,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("生成带大附件 MKV 失败: %v (%s)", err, string(out))
		}
		got, ok := probeMKVEBML(context.Background(), mkvPath, false)
		if !ok {
			t.Fatalf("带大附件 MKV 应通过 SeekHead 跳过 FileData 正文成功枚举")
		}
		hasAtt := false
		for _, tr := range got.Tracks {
			if tr.Type == "attachment" && tr.Tags.Filename == "bigfont.ttf" {
				hasAtt = true
			}
		}
		if !hasAtt {
			t.Fatalf("ebml should discover bigfont.ttf attachment: %+v", got.Tracks)
		}
		// 验证 probeMKVManifest 首次命中 ebml，二次命中 cache。
		ctx := context.Background()
		inputArgs := []string{"-protocol_whitelist", "file", "-f", "matroska", "-i", mkvPath}
		_, src1, err := probeMKVManifest(ctx, ctx, ffprobe, mkvPath, inputArgs, false)
		if err != nil || src1 != "ebml" {
			t.Fatalf("first probe = (src=%q, err=%v), want ebml", src1, err)
		}
		_, src2, err := probeMKVManifest(ctx, ctx, ffprobe, mkvPath, inputArgs, false)
		if err != nil || src2 != "cache" {
			t.Fatalf("second probe = (src=%q, err=%v), want cache", src2, err)
		}
	})

	t.Run("AV1_与多音轨选择及字体复用", func(t *testing.T) {
		dir := t.TempDir()
		mkvPath := filepath.Join(dir, "av1.mkv")
		cmd := exec.Command(ffmpeg,
			"-nostdin", "-v", "error", "-y",
			"-f", "lavfi", "-i", "testsrc=duration=2:size=320x240:rate=24",
			"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
			"-f", "lavfi", "-i", "sine=frequency=880:duration=2",
			"-map", "0:v", "-map", "1:a", "-map", "2:a",
			"-c:v", "libsvtav1", "-preset", "12", "-pix_fmt", "yuv420p",
			"-c:a", "aac",
			"-metadata:s:a:0", "language=jpn", "-metadata:s:a:1", "language=chi",
			mkvPath,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("本机 FFmpeg 生成 AV1 测试流失败（跳过）: %v (%s)", err, string(out))
		}
		got, ok := probeMKVEBML(context.Background(), mkvPath, false)
		if !ok {
			t.Fatalf("probeMKVEBML 应支持 AV1 MKV")
		}
		if got.Tracks[0].Codec != "av1" || !supportsMKVVideo(got.Tracks[0]) {
			t.Fatalf("AV1 track mismatch: %+v", got.Tracks[0])
		}
		audioIdx, chosenOrdinal, audioList := selectMKVAudioTrack(got.Tracks, "chi", nil)
		if audioIdx != 2 || chosenOrdinal != 2 || len(audioList) != 2 || !audioList[1].Selected {
			t.Fatalf("selectMKVAudioTrack(chi) = (%d, %d, %+v), want stream 2 selected", audioIdx, chosenOrdinal, audioList)
		}

		// 验证共享字体缓存复用：若字体文件已存在则跳过 -dump_attachment。
		sharedFonts := filepath.Join(dir, "shared-fonts")
		_ = os.MkdirAll(sharedFonts, 0o700)
		_ = os.WriteFile(filepath.Join(sharedFonts, "font-3.ttf"), []byte("cached-font"), 0o600)
		files := mkvPlaybackFiles{dir: t.TempDir()}
		attTrack := mkvTrack{Index: 3, Type: "attachment"}
		attTrack.Tags.Filename = "demo.ttf"
		fontArgs, _, err := mkvEffectArgs(&files, []mkvTrack{attTrack}, sharedFonts, true)
		if err != nil {
			t.Fatalf("mkvEffectArgs failed: %v", err)
		}
		if len(fontArgs) != 0 {
			t.Fatalf("expected cached font to skip -dump_attachment, got %v", fontArgs)
		}
	})
}
