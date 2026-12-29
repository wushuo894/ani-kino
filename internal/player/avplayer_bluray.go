package player

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"time"

	"github.com/wushuo894/ani-kino/internal/bluray"
	"github.com/wushuo894/ani-kino/internal/model"
)

// isBlurayPlaybackURL 仅识别回环蓝光入口，实际来源还须由本进程的流服务验证。
func isBlurayPlaybackURL(target string) bool {
	u, err := url.Parse(target)
	return err == nil && u.Path == "/stream/bluray-iso" && isLoopbackStreamURL(target)
}

// remuxBluray 将时间轴连续的蓝光正片转封装到与 MKV 共用的 HLS 会话。
func remuxBluray(ctx context.Context, req PlayRequest, cacheDir string,
	readPlaylist func(context.Context, string) (*bluray.Playlist, error), mount func(string) (string, func()),
	onProgress func(string, int), onPlaylistReady func(string, *mkvLivePlayback) error,
) (mkvPlaybackFiles, error) {
	if readPlaylist == nil || mount == nil {
		return mkvPlaybackFiles{}, errors.New("蓝光正片流服务尚未就绪")
	}
	ffmpeg, ffprobe := findMKVTool("ffmpeg"), findMKVTool("ffprobe")
	if ffmpeg == "" || ffprobe == "" {
		return mkvPlaybackFiles{}, errors.New("蓝光 ISO 转封装需要 FFmpeg 和 ffprobe")
	}
	prepare, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if onProgress != nil {
		onProgress("正在读取蓝光正片", 20)
	}
	playlist, err := readPlaylist(prepare, req.TargetURL)
	if err != nil {
		return mkvPlaybackFiles{}, err
	}
	input := []string{"-protocol_whitelist", "http,tcp", "-f", "mpegts", "-i", req.TargetURL}
	manifest, err := probeRemuxManifest(ctx, prepare, ffprobe, input, false)
	if err != nil {
		return mkvPlaybackFiles{}, err
	}
	// 现有蓝光读取器交付完整 M2TS。遇到明显截取过的播放列表，避免把错误时间轴写入续播进度。
	if !matchesBlurayTimeline(playlist, manifest) {
		return mkvPlaybackFiles{}, errors.New("该蓝光正片包含裁剪时间轴，请使用 libmpv 播放")
	}
	var tracks []mkvTrack
	for _, track := range manifest.Tracks {
		if track.Type == "video" || track.Type == "audio" {
			tracks = append(tracks, track)
		}
	}
	selected, ordinal, audioTracks := selectMKVAudioTrack(tracks, req.Settings.PreferAudioLang, req.TrackSelection)
	opts := mkvRemuxOptionsFromSettings(req.Settings)
	opts.multiAudioMode = "single"
	files, err := startMKVLive(prepare, ffmpeg, ffprobe, input, tracks, cacheDir, "", req.StartSec,
		manifest.Duration, manifest.SourceStart, selected, ordinal, false, opts, mount, nil, onProgress, onPlaylistReady)
	if err != nil {
		return mkvPlaybackFiles{}, err
	}
	files.audioTracks = audioTracks
	for i, seconds := range playlist.ChapterTimes {
		files.chapters = append(files.chapters, model.PlayerChapter{Title: fmt.Sprintf("第 %d 章", i+1), Time: seconds})
	}
	return files, nil
}

// matchesBlurayTimeline 允许封装探测的轻微音视频起点与尾帧偏差。
func matchesBlurayTimeline(playlist *bluray.Playlist, manifest mkvManifest) bool {
	return playlist != nil && len(playlist.Items) == 1 && manifest.Duration > 0 &&
		math.Abs(float64(playlist.Items[0].InTime)/45000-manifest.SourceStart) <= 1 &&
		math.Abs(playlist.DurationSec-manifest.Duration) <= 2
}
