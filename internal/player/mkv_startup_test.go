package player

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMKVSelectedAudioSharesVideo 验证默认轨真实进入视频分片，另一轨可切换，原音轨次序不变。
func TestMKVSelectedAudioSharesVideo(t *testing.T) {
	ffmpeg, probe := findMKVTool("ffmpeg"), findMKVTool("ffprobe")
	if ffmpeg == "" || probe == "" {
		t.Skip("未安装 FFmpeg")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	dir := t.TempDir()
	input := filepath.Join(dir, "two.mkv")
	cmd := exec.CommandContext(ctx, ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=duration=5:size=160x90:rate=24", "-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo:d=5", "-map", "0:v", "-map", "1:a", "-map", "1:a", "-c:v", "libx264", "-g", "24", "-c:a", "aac", input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("创建测试片: %v %s", err, out)
	}
	tracks := []mkvTrack{{Index: 0, Type: "video", Codec: "h264", PixelFormat: "yuv420p"}, {Index: 1, Type: "audio", Codec: "aac", Channels: 2}, {Index: 2, Type: "audio", Codec: "aac", Channels: 2}}
	tracks[1].Tags.Language = "eng"
	tracks[2].Tags.Language = "jpn"
	for _, id := range []int{1, 2} {
		// 使用产品代码实际生成清单，避免只检查参数而遗漏 FFmpeg 多轨映射错误。
		files, err := startMKVLive(ctx, ffmpeg, probe, []string{"-i", input}, tracks, dir, "", 0, 5, 0, id, id, false, mkvRemuxOptions{}, func(d string) (string, func()) { return filepath.Join(d, "index.m3u8"), func() {} }, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer files.close()
		data, err := os.ReadFile(files.live.masterPlaylist)
		if err != nil {
			t.Fatal(err)
		}
		var audio []string
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "#EXT-X-MEDIA:TYPE=AUDIO,") {
				audio = append(audio, line)
			}
		}
		if len(audio) != 2 || !strings.Contains(audio[id-1], "DEFAULT=YES") || strings.Contains(audio[id-1], "URI=") || !strings.Contains(audio[2-id], "URI=") || !strings.Contains(audio[0], "eng") || !strings.Contains(audio[1], "jpn") {
			t.Fatalf("首选音轨 %d 的清单错误: %s", id, data)
		}
		stream := exec.CommandContext(ctx, probe, "-v", "error", "-show_entries", "stream=codec_type", "-of", "csv=p=0", filepath.Join(files.dir, "init-vid.mp4"))
		if out, err := stream.CombinedOutput(); err != nil || !strings.Contains(string(out), "audio") || !strings.Contains(string(out), "video") {
			t.Fatalf("首选音轨未随视频封装: %v %s", err, out)
		}
	}
}

// TestMKVMasterVideoRange 验证 FFmpeg 覆写原稿时，已发布的默认音轨和动态范围仍然保留。
func TestMKVMasterVideoRange(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, mkvFFmpegMasterName)
	path := filepath.Join(dir, "index.m3u8")
	live := mkvLivePlayback{playlist: filepath.Join(dir, "vid.m3u8"), masterPlaylist: path, initialAudioID: 2, videoRange: "PQ"}
	const variant = "#EXT-X-STREAM-INF:BANDWIDTH=1000000\nvid.m3u8\n"
	const audio = "#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"audio\",NAME=\"alt\",URI=\"alt.m3u8\"\n"
	if err := os.WriteFile(source, []byte(audio+variant), 0o600); err != nil {
		t.Fatal(err)
	}
	if ready, err := live.prepareMasterPlaylist(); err != nil || !ready {
		t.Fatalf("未生成播放清单：%v", err)
	}
	// 模拟 FFmpeg 在收尾时重新生成主清单，不能改写 AVPlayer 已经拿到的文件。
	if err := os.WriteFile(source, []byte(variant), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "VIDEO-RANGE=PQ,") || strings.Count(string(data), "DEFAULT=YES") != 1 {
		t.Fatalf("默认音轨或 PQ 声明丢失 %s %v", data, err)
	}
	// 完整的原稿缺少音轨组时仍应走单轨兼容路径。
	if _, err := live.prepareMasterPlaylist(); !errors.Is(err, errMKVAudioGroupMissing) {
		t.Fatalf("未触发单轨回退 %v", err)
	}
}

// TestMKVMasterWaitsForVideoURI 验证原稿暂缺、正在写入以及进程退出后清单仍不完整的处理。
func TestMKVMasterWaitsForVideoURI(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, mkvFFmpegMasterName)
	live := mkvLivePlayback{
		playlist: filepath.Join(dir, "stream-vid.m3u8"), masterPlaylist: filepath.Join(dir, "index.m3u8"),
		initialAudioID: 1, done: make(chan struct{}),
	}
	if ready, err := live.prepareMasterPlaylist(); ready || err != nil {
		t.Fatalf("FFmpeg 尚未生成清单时应等待：%v", err)
	}
	// 音轨和变体声明虽然齐全，视频地址却只写了一部分。
	const partial = "#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"aud\",URI=\"alt.m3u8\"\n#EXT-X-STREAM-INF:BANDWIDTH=1000000\nstream-vi"
	if err := os.WriteFile(source, []byte(partial), 0o600); err != nil {
		t.Fatal(err)
	}
	if ready, err := live.prepareMasterPlaylist(); ready || err != nil {
		t.Fatalf("主清单尚未写完时应等待：%v", err)
	}
	if _, err := os.Stat(live.masterPlaylist); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("不应发布残缺的清单：%v", err)
	}
	close(live.done)
	if ready, err := live.prepareMasterPlaylist(); ready || !errors.Is(err, errMKVAudioGroupMissing) {
		t.Fatalf("FFmpeg 结束后不能无限等待：%v", err)
	}
}
