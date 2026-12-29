package player

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestMKVSingleAudioPlaylistWaitsForStartupBuffer 覆盖单轨首片过短时延迟交付 AVPlayer。
func TestMKVSingleAudioPlaylistWaitsForStartupBuffer(t *testing.T) {
	ffmpeg, ffprobe := findMKVTool("ffmpeg"), findMKVTool("ffprobe")
	if ffmpeg == "" || ffprobe == "" {
		t.Skip("本机未安装 ffmpeg/ffprobe")
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-v", "error", "-f", "lavfi", "-i",
		"testsrc2=duration=10:size=160x90:rate=24", "-c:v", "libx264", "-g", "24",
		"-f", "hls", "-hls_time", "1", "-hls_segment_type", "fmp4", "-hls_playlist_type", "event",
		"-hls_segment_filename", "part-%06d.m4s", "index.m3u8")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("生成分片失败：%v (%s)", err, out)
	}
	live := &mkvLivePlayback{playlist: filepath.Join(dir, "index.m3u8"), done: make(chan struct{}), fastSingleAudio: true}
	complete, err := os.ReadFile(live.playlist)
	if err != nil {
		t.Fatal(err)
	}
	first := "#EXTM3U\n#EXTINF:1.0,\npart-000000.m4s\n"
	if err := os.WriteFile(live.playlist, []byte(first), 0o600); err != nil {
		t.Fatal(err)
	}
	firstSeen := make(chan struct{}, 1)
	opened := make(chan int, 1)
	finished := make(chan error, 1)
	go func() {
		finished <- live.waitForStartup(ctx, ffprobe, 0, 0, func(_ string, progress int) {
			if progress < 75 {
				select {
				case firstSeen <- struct{}{}:
				default:
				}
			}
		}, func() error {
			_, segments, _ := live.available()
			opened <- segments
			return nil
		})
	}()
	select {
	case <-firstSeen:
	case err := <-finished:
		t.Fatalf("首片还未准备就结束等待：%v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case segments := <-opened:
		t.Fatalf("单轨缓冲未就绪便交付清单，分片数=%d", segments)
	case <-time.After(100 * time.Millisecond):
	}
	if err := os.WriteFile(live.playlist, []byte(strings.ReplaceAll(string(complete), "#EXT-X-ENDLIST", "")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if segments := <-opened; segments != 10 {
		t.Fatalf("交付清单时应已有十个分片，实际为 %d", segments)
	}
	// 单分片即可起播时，统计仍应能从视频样本数和清单时长得到帧率。
	initData, err := os.ReadFile(filepath.Join(dir, "init.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	videoTrack, ok := parseFMP4VideoTrack(initData)
	if !ok {
		t.Fatal("初始化分片缺少视频轨")
	}
	if fps := fmp4StartupFrameRate(dir, "part-", videoTrack, 1); math.Abs(fps-24) > 0.01 {
		t.Fatalf("单分片帧率为 %.2f，应为 24", fps)
	}
}

// TestMKVLongFirstSegmentStartsWithoutWaiting 验证长分片按续播点后的缓冲放行。
func TestMKVLongFirstSegmentStartsWithoutWaiting(t *testing.T) {
	live := &mkvLivePlayback{origin: 20, fastSingleAudio: true}
	if !live.startupBufferReady(9, 1, false, 25) {
		t.Fatal("续播点后已有 4 秒，单轨首片应允许起播")
	}
	if live.startupBufferReady(9, 2, false, 26) {
		t.Fatal("续播点后只有 3 秒，即使已有两片也应继续等待")
	}
	if !live.startupBufferReady(8, 1, true, 25) {
		t.Fatal("片尾剩余不足缓冲门槛且全部生成时应允许起播")
	}
	live.multiAudio = true
	if live.startupBufferReady(15, 1, false, 25) {
		t.Fatal("独立音频变体应保留双分片门槛")
	}
}

func TestParseFMP4FirstVideoPTSMatchesFFprobe(t *testing.T) {
	ffmpeg := findMKVTool("ffmpeg")
	ffprobe := findMKVTool("ffprobe")
	if ffmpeg == "" || ffprobe == "" {
		t.Skip("本机未安装 ffmpeg/ffprobe，跳过 fMP4 对照测试")
	}

	assertMatchesFFprobe := func(t *testing.T, dir string) {
		t.Helper()
		got, ok := parseFMP4FirstVideoPTS(dir)
		if !ok {
			t.Fatalf("parseFMP4FirstVideoPTS 返回失败")
		}
		probe := exec.CommandContext(context.Background(), ffprobe,
			"-v", "error", "-protocol_whitelist", "file,concat",
			"-select_streams", "V:0", "-read_intervals", "%+#1",
			"-show_entries", "packet=pts_time",
			"-of", "default=nokey=1:noprint_wrappers=1",
			"concat:init.mp4|part-000000.m4s",
		)
		probe.Dir = dir
		raw, err := probe.Output()
		if err != nil {
			t.Fatalf("ffprobe 读取对照 PTS 失败: %v", err)
		}
		want, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
		if err != nil {
			t.Fatalf("解析 ffprobe 输出失败: %v (%q)", err, string(raw))
		}
		if math.Abs(got-want) > 0.001 {
			t.Fatalf("parseFMP4FirstVideoPTS = %.6f, ffprobe = %.6f", got, want)
		}
	}

	t.Run("带B帧与片头偏移", func(t *testing.T) {
		dir := t.TempDir()
		cmd := exec.Command(ffmpeg,
			"-nostdin", "-v", "error", "-y",
			"-f", "lavfi", "-i", "testsrc=duration=3:size=320x240:rate=24",
			"-vf", "setpts=PTS+5.25/TB",
			"-c:v", "libx264", "-bf", "2",
			"-f", "hls", "-hls_init_time", "1", "-hls_time", "2",
			"-hls_segment_type", "fmp4", "-hls_playlist_type", "event",
			"-hls_flags", "temp_file+independent_segments",
			"-hls_segment_filename", filepath.Join(dir, "part-%06d.m4s"),
			filepath.Join(dir, "index.m3u8"),
		)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("生成测试 fMP4 失败: %v (%s)", err, string(out))
		}
		assertMatchesFFprobe(t, dir)
	})

	t.Run("MKV续播copyts与ss", func(t *testing.T) {
		dir := t.TempDir()
		srcMKV := filepath.Join(dir, "sample.mkv")
		gen := exec.Command(ffmpeg,
			"-nostdin", "-v", "error", "-y",
			"-f", "lavfi", "-i", "testsrc=duration=8:size=320x240:rate=24",
			"-c:v", "libx264", "-g", "24", "-bf", "2",
			srcMKV,
		)
		if out, err := gen.CombinedOutput(); err != nil {
			t.Fatalf("生成测试 MKV 失败: %v (%s)", err, string(out))
		}
		outDir := t.TempDir()
		remux := exec.Command(ffmpeg,
			"-nostdin", "-v", "error", "-y", "-copyts", "-ss", "3.500",
			"-i", srcMKV, "-c", "copy",
			"-f", "hls", "-hls_init_time", "1", "-hls_time", "2",
			"-hls_segment_type", "fmp4", "-hls_playlist_type", "event",
			"-hls_flags", "temp_file+independent_segments",
			"-hls_segment_filename", filepath.Join(outDir, "part-%06d.m4s"),
			filepath.Join(outDir, "index.m3u8"),
		)
		remux.Dir = outDir
		if out, err := remux.CombinedOutput(); err != nil {
			t.Fatalf("MKV 转封装 fMP4 失败: %v (%s)", err, string(out))
		}
		assertMatchesFFprobe(t, outDir)
	})
}

// TestMKVLiveASSMuxerOptions 验证续播所需的 ReadOrder 选项只作用于流式 ASS/SSA 输出。
func TestMKVLiveASSMuxerOptions(t *testing.T) {
	tracks := []mkvTrack{
		{Index: 2, Type: "subtitle", Codec: "ass"},
		{Index: 3, Type: "subtitle", Codec: "ssa"},
		{Index: 4, Type: "subtitle", Codec: "subrip"},
	}
	files := mkvPlaybackFiles{dir: t.TempDir()}
	_, args, err := mkvEffectArgs(&files, tracks, "", true)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"-map", "0:2", "-c:s", "copy", "-f", "ass", "-ignore_readorder", "1", "-flush_packets", "1", filepath.Join(files.dir, "subtitle-2.ass"),
		"-map", "0:3", "-c:s", "copy", "-f", "ass", "-ignore_readorder", "1", "-flush_packets", "1", filepath.Join(files.dir, "subtitle-3.ass"),
		"-map", "0:4", "-c:s", "webvtt", "-f", "webvtt", "-flush_packets", "1", filepath.Join(files.dir, "subtitle-4.vtt"),
	}
	if !slices.Equal(args, want) {
		t.Fatalf("流式字幕输出参数有误：%v", args)
	}

	files = mkvPlaybackFiles{dir: t.TempDir()}
	_, args, err = mkvEffectArgs(&files, tracks, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(args, "-ignore_readorder") {
		t.Fatalf("完整字幕提取应保留默认事件顺序：%v", args)
	}
}

func TestMKVLiveArgsStartupAcceleration(t *testing.T) {
	tracks := []mkvTrack{
		{Index: 0, Type: "video", Codec: "h264", PixelFormat: "yuv420p"},
		{Index: 1, Type: "audio", Codec: "aac", Channels: 2},
	}
	files := mkvPlaybackFiles{dir: t.TempDir()}

	remoteArgs, multi, err := mkvLiveArgs(&files, []string{"-i", "https://example.com/a.mkv"}, tracks, "", 0, 1, 1, true, true, true)
	if err != nil || multi {
		t.Fatalf("remote mkvLiveArgs failed: multi=%v err=%v", multi, err)
	}
	if !slices.Contains(remoteArgs, "-readrate_initial_burst") {
		t.Fatalf("remote args missing -readrate_initial_burst: %v", remoteArgs)
	}
	if !slices.Contains(remoteArgs, "-hls_time") {
		t.Fatalf("remote args missing -hls_time: %v", remoteArgs)
	}

	localArgs, _, err := mkvLiveArgs(&files, []string{"-i", "/tmp/a.mkv"}, tracks, "", 0, 1, 1, false, true, true)
	if err != nil {
		t.Fatalf("local mkvLiveArgs failed: %v", err)
	}
	if slices.Contains(localArgs, "-readrate") {
		t.Fatalf("local args should not throttle with -readrate: %v", localArgs)
	}
	if !slices.Contains(localArgs, "-probesize") {
		t.Fatalf("mkv args should keep -probesize acceleration: %v", localArgs)
	}

	blurayArgs, _, err := mkvLiveArgs(&files, []string{"-protocol_whitelist", "http,tcp", "-f", "mpegts", "-i", "http://127.0.0.1:9999/stream/bluray-iso"}, tracks, "", 0, 1, 1, false, false, false)
	if err != nil {
		t.Fatalf("bluray mkvLiveArgs failed: %v", err)
	}
	if slices.Contains(blurayArgs, "-probesize") || slices.Contains(blurayArgs, "-analyzeduration") {
		t.Fatalf("bluray mpegts args must not clamp probesize/analyzeduration: %v", blurayArgs)
	}

	// 验证多音轨（含 7.1 DTS 多声道与内封 SRT 字幕）自动生成 HLS 多音频变体组、EAC3 5.1 640k 与增量 WebVTT
	var multiTracks []mkvTrack
	v := mkvTrack{Index: 0, Type: "video", Codec: "hevc", PixelFormat: "yuv420p10le"}
	a1 := mkvTrack{Index: 1, Type: "audio", Codec: "dts", Channels: 8}
	a1.Tags.Language = "jpn"
	a2 := mkvTrack{Index: 2, Type: "audio", Codec: "flac", Channels: 6}
	a2.Tags.Language = "chi"
	s1 := mkvTrack{Index: 3, Type: "subtitle", Codec: "subrip"}
	multiTracks = append(multiTracks, v, a1, a2, s1)
	withExtras := append(slices.Clone(multiTracks), mkvTrack{Type: "subtitle", Codec: "ass"}, mkvTrack{Type: "subtitle", Codec: "sami"})
	if got := filterRemuxSubtitleTracks(withExtras, false); !slices.EqualFunc(got, multiTracks, func(a, b mkvTrack) bool {
		return a.Index == b.Index && a.Type == b.Type && a.Codec == b.Codec
	}) {
		t.Fatalf("unsupported subtitles should be skipped without affecting compatible tracks: %+v", got)
	}
	multiFiles := mkvPlaybackFiles{dir: t.TempDir()}
	mArgs, isMulti, err := mkvLiveArgs(&multiFiles, []string{"-i", "/tmp/multi.mkv"}, multiTracks, "", 0, 2, 2, false, false, true)
	if err != nil || !isMulti {
		t.Fatalf("multi-audio mkvLiveArgs failed: isMulti=%v err=%v", isMulti, err)
	}
	if !slices.Contains(mArgs, "-var_stream_map") || !slices.Contains(mArgs, "eac3") || !slices.Contains(mArgs, "640k") || !slices.Contains(mArgs, "alac") || !slices.Contains(mArgs, "webvtt") {
		t.Fatalf("unexpected multi-audio/surround/srt args: %v", mArgs)
	}
	if len(multiFiles.effects) != 1 || multiFiles.effects[0].Format != "vtt" {
		t.Fatalf("expected incremental vtt effect track, got %+v", multiFiles.effects)
	}
}

func TestDolbyVisionConfigAndRemuxArgs(t *testing.T) {
	// 1. 测试标准 DOVIDecoderConfigurationRecord 位域解析（Profile 5 / 8.1 / 8.4 / 7）。
	makeRec := func(profile, compatID int) []byte {
		w := uint16((profile&0x7F)<<9 | (6 << 3) | 0x05)
		return []byte{1, 0, byte(w >> 8), byte(w), byte((compatID & 0x0F) << 4)}
	}
	for _, tc := range []struct {
		prof, compat int
	}{{5, 0}, {8, 1}, {8, 4}, {7, 6}} {
		p, c, ok := parseDOVIConfigRecord(makeRec(tc.prof, tc.compat))
		if !ok || p != tc.prof || c != tc.compat {
			t.Fatalf("parseDOVIConfigRecord(%d.%d) = (%d, %d, %v)", tc.prof, tc.compat, p, c, ok)
		}
	}

	// 2. Profile 8.1 MKV 应生成 -tag:v:0 dvh1 和 -strict unofficial 保留真杜比视界元数据。
	p8Tracks := []mkvTrack{
		{Index: 0, Type: "video", Codec: "hevc", PixelFormat: "yuv420p10le", DVProfile: 8, DVCompatID: 1},
		{Index: 1, Type: "audio", Codec: "aac"},
	}
	args8, err := mkvOutputArgs(p8Tracks, false, 1, true)
	if err != nil {
		t.Fatalf("p8 mkvOutputArgs failed: %v", err)
	}
	if !slices.Contains(args8, "dvh1") || !slices.Contains(args8, "unofficial") {
		t.Fatalf("p8 args should contain dvh1 and unofficial: %v", args8)
	}
	if got := formatMKVDolbyVisionLabel(p8Tracks); got != "Dolby Vision (Profile 8.1)" {
		t.Fatalf("p8 label = %q", got)
	}

	// 3. Profile 7 双层 MKV 在支持 dovi_split 时应使用 hvc1 + dovi_split=mode=bl 安全剥离 EL。
	p7Tracks := []mkvTrack{
		{Index: 0, Type: "video", Codec: "hevc", PixelFormat: "yuv420p10le", DVProfile: 7, DVCompatID: 6},
	}
	args7, err := mkvOutputArgs(p7Tracks, false, -1, true)
	if err != nil {
		t.Fatalf("p7 mkvOutputArgs failed: %v", err)
	}
	if !slices.Contains(args7, "hvc1") || !slices.Contains(args7, "dovi_split=mode=bl") {
		t.Fatalf("p7 args should contain hvc1 and dovi_split=mode=bl: %v", args7)
	}
	if got := formatMKVDolbyVisionLabel(p7Tracks); got != "Dolby Vision P7 → HDR10" {
		t.Fatalf("p7 label = %q", got)
	}

	// 同一输出规则保留 MP4 的 Annex B 转换、P8.4 HLG 兼容以及 P5 的强制杜比视界信令。
	for _, tt := range []struct {
		name    string
		profile int
		compat  int
		mp4     bool
		want    avPlayerVideoOutput
	}{
		{"P7 MP4", 7, 6, true, avPlayerVideoOutput{tag: "hvc1", filter: "hevc_mp4toannexb,dovi_split=mode=bl"}},
		{"P8.4 MP4", 8, 4, true, avPlayerVideoOutput{tag: "hvc1", filter: "filter_units=remove_types=62|63"}},
		{"P5 HDR10 setting", 5, 0, true, avPlayerVideoOutput{tag: "dvh1", dolbyVision: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			track := mkvTrack{Codec: "hevc", CodecTag: "hev1", DVProfile: tt.profile, DVCompatID: tt.compat}
			if got := avPlayerVideoPolicy(track, "hdr10", tt.mp4, true); got != tt.want {
				t.Fatalf("video policy = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestAVPlayerLosslessSurround verifies that lossless mode keeps the source channel count.
func TestAVPlayerLosslessSurround(t *testing.T) {
	for _, codec := range []string{"truehd", "dts"} {
		track := mkvTrack{Codec: codec, Channels: 8}
		opts := mkvRemuxOptionsFromSettings(model.AppSettings{AVSurroundMode: "lossless"})
		if got := mkvAudioCodecArgs(":a:0", track, opts); !slices.Equal(got, []string{"-c:a:0", "alac", "-ac:a:0", "8"}) {
			t.Fatalf("%s lossless output = %v", codec, got)
		}
		if got := mkvAudioCodecArgs(":a:0", track, mkvRemuxOptionsFromSettings(model.DefaultSettings())); !slices.Contains(got, "eac3") || !slices.Contains(got, "6") {
			t.Fatalf("%s spatial output = %v", codec, got)
		}
	}
}
