package player

import (
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type mkvLivePlayback struct {
	playlist                      string
	origin, duration, sourceStart float64
	done                          chan struct{}
	err                           error // 子进程结束后通过 done 发布。
	cancel                        context.CancelFunc
	unmount                       func()
}

// SetPlaybackHLSHost 连接应用回环服务，为 AVPlayer 提供本机 MKV 分片地址。
func (m *Manager) SetPlaybackHLSHost(mount func(string) (string, func())) {
	m.mu.Lock()
	m.mountPlaybackHLS = mount
	m.mu.Unlock()
}

// streamableMKVTracks 判断现有分片和增量字幕路径能否完整保留这个 MKV 的轨道。
func streamableMKVTracks(tracks []mkvTrack) bool {
	for _, track := range tracks {
		if track.Type == "subtitle" && track.Codec != "ass" && track.Codec != "ssa" {
			return false
		}
	}
	return true
}

// startMKVLive 用 FFmpeg 持续写入分片，从首批可播放的数据开始加载同一个事件清单。
func startMKVLive(ctx context.Context, ffmpeg, ffprobe string, input []string, tracks []mkvTrack,
	cacheDir string, startSec, duration, sourceStart float64, mount func(string) (string, func()),
) (mkvPlaybackFiles, error) {
	if startSec < 0 || math.IsNaN(startSec) || math.IsInf(startSec, 0) {
		startSec = 0
	}
	if math.IsNaN(sourceStart) || math.IsInf(sourceStart, 0) {
		sourceStart = 0
	}
	dir, err := os.MkdirTemp(cacheDir, "avplayer-mkv-hls-")
	if err != nil {
		return mkvPlaybackFiles{}, errors.New("无法创建 MKV 分片缓存")
	}
	files := mkvPlaybackFiles{dir: dir}
	ready := false
	defer func() {
		if !ready {
			files.close()
		}
	}()
	args, err := mkvLiveArgs(&files, input, tracks, startSec)
	if err != nil {
		return mkvPlaybackFiles{}, err
	}
	worker, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(worker, ffmpeg, args...)
	if err := cmd.Start(); err != nil {
		cancel()
		return mkvPlaybackFiles{}, errors.New("无法启动 MKV 分片转封装")
	}
	live := &mkvLivePlayback{
		playlist: filepath.Join(dir, "index.m3u8"), duration: duration, sourceStart: sourceStart,
		done: make(chan struct{}), cancel: cancel,
	}
	files.live = live
	go func() {
		live.err = cmd.Wait()
		close(live.done)
	}()
	if err := live.waitForStartup(ctx, ffprobe, startSec, sourceStart); err != nil {
		return mkvPlaybackFiles{}, err
	}
	files.video, live.unmount = mount(dir)
	ready = true
	return files, nil
}

// mkvLiveArgs 复制兼容的视频码流，同时按时间追加内封 ASS 和字体附件。
func mkvLiveArgs(files *mkvPlaybackFiles, input []string, tracks []mkvTrack, startSec float64) ([]string, error) {
	audiovisual := make([]mkvTrack, 0, len(tracks))
	hasASS := false
	for _, track := range tracks {
		if track.Type == "subtitle" {
			hasASS = true
		} else {
			audiovisual = append(audiovisual, track)
		}
	}
	output, err := mkvOutputArgs(audiovisual, false)
	if err != nil {
		return nil, err
	}
	args := []string{"-nostdin", "-v", "error", "-y", "-copyts", "-readrate", "2", "-rw_timeout", "12000000"}
	if startSec > 2 {
		args = append(args, "-ss", strconv.FormatFloat(startSec-2, 'f', 3, 64))
	}
	var subs []string
	if hasASS {
		fonts, subtitles, err := mkvEffectArgs(files, tracks, true)
		if err != nil {
			return nil, err
		}
		args, subs = append(args, fonts...), subtitles
	}
	args = append(args, input...)
	args = append(args, output...)
	args = append(args, "-f", "hls", "-hls_time", "2", "-hls_segment_type", "fmp4",
		"-hls_playlist_type", "event", "-hls_flags", "temp_file+independent_segments",
		"-hls_segment_filename", filepath.Join(files.dir, "part-%06d.m4s"), filepath.Join(files.dir, "index.m3u8"))
	return append(args, subs...), nil
}

// waitForStartup 等到包含续播位置的初始分片，并从实际首分片得到源时间轴原点。
func (s *mkvLivePlayback) waitForStartup(ctx context.Context, ffprobe string, startSec, sourceStart float64) error {
	ticker := time.NewTicker(60 * time.Millisecond)
	defer ticker.Stop()
	originReady := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.failed() {
			return errors.New("远端 MKV 分片转封装失败")
		}
		generated, ended := s.available()
		if generated == 0 {
			select {
			case <-s.done:
				return errors.New("远端 MKV 未生成视频分片")
			default:
			}
		}
		if generated > 0 && !originReady {
			origin, err := mkvFragmentOrigin(ctx, ffprobe, filepath.Dir(s.playlist))
			if err != nil {
				return err
			}
			s.origin = max(0, origin-sourceStart)
			originReady = true
		}
		needed := max(2, startSec-s.origin+0.5)
		if originReady && (generated >= needed || ended) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// mkvFragmentOrigin 读取首视频包的 PTS，避免把 FFmpeg 实际回退的关键帧误当成精确的请求起点。
func mkvFragmentOrigin(ctx context.Context, ffprobe, dir string) (float64, error) {
	cmd := exec.CommandContext(ctx, ffprobe, "-v", "error", "-protocol_whitelist", "file,concat",
		"-select_streams", "V:0", "-read_intervals", "%+#1", "-show_entries", "packet=pts_time",
		"-of", "default=nokey=1:noprint_wrappers=1", "concat:init.mp4|part-000000.m4s")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return 0, errors.New("无法读取 MKV 首分片的时间戳")
	}
	stamp, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || math.IsNaN(stamp) || math.IsInf(stamp, 0) {
		return 0, errors.New("MKV 首分片时间戳无效")
	}
	return stamp, nil
}

// available 返回已发布的分片时间范围及完整清单状态，忽略尚未写完的临时文件。
func (s *mkvLivePlayback) available() (duration float64, ended bool) {
	raw, err := os.ReadFile(s.playlist)
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if value, ok := strings.CutPrefix(line, "#EXTINF:"); ok {
			field, _, _ := strings.Cut(value, ",")
			sec, err := strconv.ParseFloat(field, 64)
			if err == nil && sec > 0 && !math.IsInf(sec, 0) {
				duration += sec
			}
		} else if line == "#EXT-X-ENDLIST" {
			ended = true
		}
	}
	return duration, ended
}

// failed 检测转封装子进程已经异常结束。
func (s *mkvLivePlayback) failed() bool {
	select {
	case <-s.done:
		return s.err != nil
	default:
		return false
	}
}

// close 停止子进程并撤销分片服务，再清理本次会话的缓存。
func (files mkvPlaybackFiles) close() {
	if files.live != nil {
		live := files.live
		if live.unmount != nil {
			live.unmount()
		}
		live.cancel()
		<-live.done
	}
	removeRemuxDir(files.dir)
}

// seekable 检查目标是不是已经发布的时间范围，播放器只能在此范围内直接跳转。
func (s *mkvLivePlayback) seekable(position float64) bool {
	duration, _ := s.available()
	return position >= s.origin && position <= s.origin+duration
}
