package player

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/bluray"
	"github.com/wushuo894/ani-kino/internal/model"
)

// isBlurayPlaybackURL 仅识别回环蓝光入口，实际来源还须由本进程的流服务验证。
func isBlurayPlaybackURL(target string) bool {
	u, err := url.Parse(target)
	return err == nil && u.Path == "/stream/bluray-iso" && isLoopbackStreamURL(target)
}

// remuxBluray 为整段单片保留直拷贝，对裁剪或多片段正片按 MPLS 时间轴生成 HLS。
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
	var manifest mkvManifest
	opts := mkvRemuxOptionsFromSettings(req.Settings)
	opts.multiAudioMode = "single"
	timed := len(playlist.Items) != 1
	if !timed {
		manifest, err = probeRemuxManifest(ctx, prepare, ffprobe, input, false)
		if err != nil {
			return mkvPlaybackFiles{}, err
		}
		timed = !matchesBlurayTimeline(playlist, manifest)
	}
	if timed {
		target, err := url.Parse(req.TargetURL)
		if err != nil {
			return mkvPlaybackFiles{}, err
		}
		query := target.Query()
		start := min(max(0, req.StartSec), max(0, playlist.DurationSec-0.1))
		start = math.Round(start*1e6) / 1e6
		req.StartSec = start
		windows := playlist.ReadWindows(start)
		if len(windows) == 0 {
			return mkvPlaybackFiles{}, errors.New("蓝光播放列表没有覆盖目标进度的片段")
		}
		query.Set("concat", strconv.FormatFloat(start, 'f', 6, 64))
		target.RawQuery = query.Encode()
		opts.bluraySelect, opts.blurayPTS = blurayTrimFilters(windows, start)
		input = []string{"-protocol_whitelist", "http,tcp", "-f", "concat", "-safe", "0", "-segment_time_metadata", "1", "-i", target.String()}
		if len(playlist.Items) > 1 {
			// 从目标剪辑的文件头探测轨道，避免预卷恰好从 GOP 中间开始而错过编码参数。
			query.Del("concat")
			query.Set("clip", strconv.Itoa(windows[0].Clip))
			target.RawQuery = query.Encode()
			manifest, err = probeRemuxManifest(ctx, prepare, ffprobe, []string{"-f", "mpegts", "-i", target.String()}, false)
			if err != nil {
				return mkvPlaybackFiles{}, err
			}
		}
		// concat 根据各 PlayItem 的时长从零累计，探测读到的首个包可能仍是入点前用于解码的帧。
		manifest.Duration, manifest.SourceStart = playlist.DurationSec, 0
	}
	var tracks []mkvTrack
	for _, track := range manifest.Tracks {
		if track.Type == "video" || track.Type == "audio" {
			tracks = append(tracks, track)
		}
	}
	selected, ordinal, audioTracks := selectMKVAudioTrack(tracks, req.Settings.PreferAudioLang, req.TrackSelection)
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

// blurayTrimFilters 丢弃每段的解码预卷，再扣除累积预卷时长并还原正片时间戳。
func blurayTrimFilters(windows []bluray.ReadWindow, start float64) (string, string) {
	var selectParts []string
	var shift strings.Builder
	fmt.Fprintf(&shift, "PTS+(%.6f", start)
	for _, w := range windows {
		from := w.InputStart + w.Preroll
		to := w.InputStart + w.Out - w.In
		selectParts = append(selectParts, fmt.Sprintf("gte(t,%.6f)*lt(t,%.6f)", from, to))
		fmt.Fprintf(&shift, "-%.6f*gte(T,%.6f)", w.Preroll, from)
	}
	shift.WriteString(")/TB")
	return "concatdec_select*(" + strings.Join(selectParts, "+") + ")", shift.String()
}

// timedBlurayOutputArgs 重编码裁剪后的帧，以便在切点生成可独立解码的 HLS 分片。
func timedBlurayOutputArgs(tracks []mkvTrack, selectedAudio int, opts mkvRemuxOptions) ([]string, error) {
	var args []string
	for _, track := range tracks {
		if track.Type != "video" || track.Disposition.AttachedPicture != 0 {
			continue
		}
		if track.DVProfile != 0 || (track.PixelFormat != "yuv420p" && track.PixelFormat != "yuvj420p") {
			return nil, errors.New("此蓝光正片的裁剪转码暂不支持高位深或杜比视界视频")
		}
		args = []string{"-map", "0:" + strconv.Itoa(track.Index),
			"-vf", "select='" + opts.bluraySelect + "',setpts='" + opts.blurayPTS + "'",
			"-fps_mode", "passthrough", "-c:v", "libx264", "-preset", "veryfast", "-crf", "18", "-pix_fmt", "yuv420p",
			"-force_key_frames", "expr:if(isnan(prev_forced_t),1,gte(t,prev_forced_t+1))"}
		break
	}
	if len(args) == 0 {
		return nil, errors.New("蓝光播放列表没有可转码的视频轨")
	}
	if selectedAudio >= 0 {
		args = append(args, "-map", "0:"+strconv.Itoa(selectedAudio),
			"-af", "aselect='"+opts.bluraySelect+"',asetpts='"+opts.blurayPTS+"'",
			"-c:a", "aac", "-b:a", "384k")
	}
	return args, nil
}

// matchesBlurayTimeline 允许封装探测的轻微音视频起点与尾帧偏差。
func matchesBlurayTimeline(playlist *bluray.Playlist, manifest mkvManifest) bool {
	return playlist != nil && len(playlist.Items) == 1 && manifest.Duration > 0 &&
		math.Abs(float64(playlist.Items[0].InTime)/45000-manifest.SourceStart) <= 0.12 &&
		math.Abs(playlist.DurationSec-manifest.Duration) <= 0.12
}
