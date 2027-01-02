package player

import (
	"context"
	"errors"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wushuo894/ani-kino/internal/bluray"
)

var (
	// 兼容无法生成标准音轨组的 FFmpeg 版本，允许调用方退回单轨。
	errMKVAudioGroupMissing = errors.New("HLS 主清单缺少音轨组")
	ffmpegBurstSupportCache sync.Map // ffmpeg 路径 -> bool（是否支持 -readrate_initial_burst）
	ffmpegDoviSplitCache    sync.Map // ffmpeg 路径 -> bool（是否支持 dovi_split bsf）
)

// ffmpegSupportsReadrateBurst 检测 FFmpeg 是否支持起播全速突发参数并缓存结果，兼容旧版 FFmpeg。
func ffmpegSupportsReadrateBurst(ffmpeg string) bool {
	if cached, ok := ffmpegBurstSupportCache.Load(ffmpeg); ok {
		return cached.(bool)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-h", "full").Output()
	supported := err == nil && strings.Contains(string(out), "-readrate_initial_burst")
	ffmpegBurstSupportCache.Store(ffmpeg, supported)
	return supported
}

// ffmpegSupportsDoviSplit 检测 FFmpeg 是否内置 dovi_split 码流滤镜（用于安全剥离 Profile 7 双层 EL）。
func ffmpegSupportsDoviSplit(ffmpeg string) bool {
	if cached, ok := ffmpegDoviSplitCache.Load(ffmpeg); ok {
		return cached.(bool)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-bsfs").Output()
	supported := err == nil && strings.Contains(string(out), "dovi_split")
	ffmpegDoviSplitCache.Store(ffmpeg, supported)
	return supported
}

const maxLiveMultiAudioTracks = 4 // 2..4 条音轨启用 HLS 多音频变体组原生秒切；超多配音轨保持按需单轨映射节省 CPU

// FFmpeg 在分片和收尾时可能重写主清单。多轨模式下单独保存原稿，index.m3u8 只由播放器生成。
const mkvFFmpegMasterName = "ffmpeg-master.m3u8"

// 转封装仍在原始关键帧处切片。缩短目标间隔可提前发布首批分片，无需重编码视频。
const mkvLiveSegmentTime = "1"
const mkvStartupBufferSeconds = 10.0
const mkvSDRStartupBufferSeconds = 5.0
const mkvSingleAudioStartupBufferSeconds = 4.0

type mkvLivePlayback struct {
	playlist                      string
	masterPlaylist                string
	videoRange                    string  // 主清单使用实际视频输出的动态范围。
	colorInfo                     string  // 初始化分片报告的解码色彩。
	videoCodec                    string  // 初始化分片的视频样本编码 FourCC。
	bitDepth                      int     // 初始化分片的亮度位深。
	fps                           float64 // 首批视频分片的平均帧率。
	canConvertToSDR               bool    // 仅验证过的 HDR HEVC 格式可启用 VideoToolbox 转换。
	checkHDRDisplay               bool
	sdrMultiAudio                 bool
	fastSingleAudio               bool
	multiAudio                    bool
	initialAudioID                int
	initialAudioLang              string
	maxDiskBytes                  int64
	origin, duration, sourceStart float64
	done                          chan struct{}
	stopWindow                    chan struct{}
	err                           error // 子进程结束后通过 done 发布。
	cancel                        context.CancelFunc
	unmount                       func()
	rate                          avByteRateMeter
	currentPosBits                atomic.Uint64
	evictedUntilBits              atomic.Uint64
}

func (s *mkvLivePlayback) updatePlaybackPosition(pos float64) {
	if s == nil || math.IsNaN(pos) || math.IsInf(pos, 0) || pos < 0 {
		return
	}
	s.currentPosBits.Store(math.Float64bits(pos))
}

func (s *mkvLivePlayback) evictedUntil() float64 {
	if s == nil {
		return 0
	}
	return math.Float64frombits(s.evictedUntilBits.Load())
}

// speedBytes 返回 FFmpeg 实时拉流转封装的平滑字节速率（bytes/s）。
func (s *mkvLivePlayback) speedBytes() int64 {
	if s == nil {
		return 0
	}
	return s.rate.SpeedBytes(time.Now())
}

// SetPlaybackHLSHost 连接回环分片服务和蓝光播放列表读取器。
func (m *Manager) SetPlaybackHLSHost(mount func(string) (string, func()), playlist func(context.Context, string) (*bluray.Playlist, error)) {
	m.mu.Lock()
	m.mountPlaybackHLS = mount
	m.blurayPlaylist = playlist
	m.mu.Unlock()
}

// isMKVStreamTextSubtitle 判断 MKV 内封文本字幕是否可在流式播放中实时转为增量 WebVTT。
func isMKVStreamTextSubtitle(codec string) bool {
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "subrip", "srt", "text", "webvtt", "vtt", "mov_text":
		return true
	default:
		return false
	}
}

// startMKVLive 用 FFmpeg 持续写入分片，从首批可播放的数据开始加载同一个事件清单。
func startMKVLive(ctx context.Context, ffmpeg, ffprobe string, input []string, tracks []mkvTrack,
	cacheDir, sharedFontDir string, startSec, duration, sourceStart float64, selectedAudioIdx, chosenAudioID int,
	remote bool, opts mkvRemuxOptions, mount func(string) (string, func()),
	onSpeedReady func(func() int64), onProgress func(stage string, pct int),
	onPlaylistReady func(string, *mkvLivePlayback) error,
) (mkvPlaybackFiles, error) {
	if startSec < 0 || math.IsNaN(startSec) || math.IsInf(startSec, 0) {
		startSec = 0
	}
	if math.IsNaN(sourceStart) || math.IsInf(sourceStart, 0) {
		sourceStart = 0
	}
	dir, err := os.MkdirTemp(cacheDir, "avplayer-mkv-hls-")
	if err != nil {
		return mkvPlaybackFiles{}, errors.New("无法创建视频分片缓存")
	}
	files := mkvPlaybackFiles{dir: dir}
	ready := false
	defer func() {
		if !ready {
			files.close()
		}
	}()
	burst := remote && ffmpegSupportsReadrateBurst(ffmpeg)
	doviSplit := mkvNeedsDoviSplit(tracks) && ffmpegSupportsDoviSplit(ffmpeg)
	args, multiAudio, err := mkvLiveArgs(&files, input, tracks, sharedFontDir, startSec, selectedAudioIdx, chosenAudioID, remote, burst, doviSplit, opts)
	if err != nil {
		return mkvPlaybackFiles{}, err
	}
	worker, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(worker, ffmpeg, args...)
	var stderrBuf limitedBytesBuffer
	stderrBuf.limit = 4096
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		cancel()
		return mkvPlaybackFiles{}, errors.New("无法启动视频分片转封装")
	}
	mediaPlaylist := filepath.Join(dir, "index.m3u8")
	masterPlaylist := mediaPlaylist
	if multiAudio {
		mediaPlaylist = filepath.Join(dir, "stream-vid.m3u8")
	}
	live := &mkvLivePlayback{
		playlist:        mediaPlaylist,
		masterPlaylist:  masterPlaylist,
		multiAudio:      multiAudio,
		checkHDRDisplay: opts.checkHDRDisplay,
		sdrMultiAudio:   opts.sdrMultiAudio,
		fastSingleAudio: opts.fastSingleAudio,
		initialAudioID:  chosenAudioID,
		maxDiskBytes:    opts.liveCacheMaxBytes,
		duration:        duration,
		sourceStart:     sourceStart,
		done:            make(chan struct{}),
		stopWindow:      make(chan struct{}),
		cancel:          cancel,
	}
	// 与视频同封装的音轨没有单独的清单，保留其原始序号和语言供主清单使用。
	if multiAudio {
		live.initialAudioID = max(1, chosenAudioID)
		for _, track := range tracks {
			if track.Type == "audio" && track.Index == selectedAudioIdx {
				live.initialAudioLang = sanitizeHLSLangTag(track.Tags.Language)
				break
			}
		}
	}
	live.updatePlaybackPosition(startSec)
	live.rate.Reset(time.Now())
	if remote && onSpeedReady != nil {
		onSpeedReady(live.speedBytes)
	}
	files.live = live
	go func() {
		live.err = cmd.Wait()
		if live.err != nil && worker.Err() == nil {
			if msg := strings.TrimSpace(stderrBuf.String()); msg != "" {
				log.Printf("[AniKino][Player] FFmpeg 分片转封装异常退出：%v | %s", live.err, strings.ReplaceAll(msg, "\n", " ; "))
			} else {
				log.Printf("[AniKino][Player] FFmpeg 分片转封装异常退出：%v", live.err)
			}
		}
		close(live.done)
	}()
	if remote {
		go live.trackOutputBytes(dir)
	}
	if onProgress != nil {
		onProgress("正在准备视频分片", 35)
	}
	files.video, live.unmount = mount(dir)
	if err := live.waitForStartup(ctx, ffprobe, startSec, sourceStart, onProgress, func() error {
		if onPlaylistReady == nil {
			return nil
		}
		return onPlaylistReady(files.video, live)
	}); err != nil {
		return mkvPlaybackFiles{}, err
	}
	go live.maintainDiskWindow(dir)
	ready = true
	return files, nil
}

// trackOutputBytes 定期统计 FFmpeg 正在写入的 fMP4 分片累计字节数，估算直连远端 MKV 的实时拉流速度。
func (s *mkvLivePlayback) trackOutputBytes(dir string) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var highWater int64
	sample := func() {
		if total := mkvMediaDirBytes(dir); total > highWater {
			highWater = total
			s.rate.UpdateTotal(time.Now(), highWater)
		}
	}
	for {
		select {
		case <-s.done:
			sample()
			return
		case <-ticker.C:
			sample()
		}
	}
}

// mkvMediaDirBytes 统计分片目录中音视频分片（含写入中的 .tmp）的总字节数。
func mkvMediaDirBytes(dir string) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, "part-") && !strings.HasPrefix(name, "init") {
			continue
		}
		if info, err := entry.Info(); err == nil && info.Size() > 0 {
			total += info.Size()
		}
	}
	return total
}

// sanitizeHLSLangTag 过滤音轨语言标签中的非安全字符，防止污染 FFmpeg -var_stream_map 语法。
func sanitizeHLSLangTag(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(raw) && b.Len() < 16; i++ {
		c := raw[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// mkvLiveArgs 复制兼容的视频码流，支持 2~4 条音轨封装为 HLS 多音频变体组原生秒切，并按时间追加内封字幕和字体附件。
func mkvLiveArgs(files *mkvPlaybackFiles, input []string, tracks []mkvTrack, sharedFontDir string, startSec float64, selectedAudioIdx, chosenAudioID int, remote, readrateBurst, allowDoviSplit bool, remuxOpts ...mkvRemuxOptions) ([]string, bool, error) {
	var opts mkvRemuxOptions
	if len(remuxOpts) > 0 {
		opts = remuxOpts[0]
	}
	isBlurayInput := isBlurayStreamInput(input)
	opts.mpegTSInput = opts.mpegTSInput || isBlurayInput
	audiovisual := make([]mkvTrack, 0, len(tracks))
	var audioTracks []mkvTrack
	hasStreamSubs := false
	for _, track := range tracks {
		if track.Type == "subtitle" {
			hasStreamSubs = true
		} else {
			audiovisual = append(audiovisual, track)
			if track.Type == "audio" {
				audioTracks = append(audioTracks, track)
			}
		}
	}
	multiAudio := opts.multiAudioMode != "single" && len(audioTracks) >= 2 && len(audioTracks) <= maxLiveMultiAudioTracks
	mapAudioIdx := selectedAudioIdx
	if multiAudio {
		mapAudioIdx = -1 // 映射全部音轨到 HLS 多音频变体组
	}
	var output []string
	var err error
	if opts.bluraySelect != "" {
		output, err = timedBlurayOutputArgs(audiovisual, mapAudioIdx, opts)
	} else {
		output, err = mkvOutputArgs(audiovisual, false, mapAudioIdx, allowDoviSplit, opts)
	}
	if err != nil {
		return nil, false, err
	}
	// MKV 轨道信息集中在文件头且已在前置探测确认，收紧 probesize / analyzeduration 避免默认缓冲 5MB/5s 才吐首帧；
	// 蓝光 MPEG-TS / concat 流无集中轨头，256KB 常不足以读出高码率音视频参数，保留 FFmpeg 默认探测窗口。
	args := []string{"-nostdin", "-v", "error", "-y", "-copyts"}
	if !isBlurayInput {
		args = append(args, "-probesize", "262144", "-analyzeduration", "200000")
	}
	if remote {
		// 远端拉流允许前 8 秒全速突发以秒出首片，随后按 8 倍速拉取以覆盖最高 8.0x 倍速播放。
		args = append(args, "-readrate", "8")
		if readrateBurst {
			burstSeconds := "8"
			if startSec > 0.5 && opts.fastSingleAudio {
				// 续播经常从较远的关键帧开始，允许首批分片越过长 GOP 后再限速。
				burstSeconds = "30"
			}
			args = append(args, "-readrate_initial_burst", burstSeconds)
		}
		args = append(args, "-rw_timeout", "12000000")
	}
	if startSec > 0.5 && opts.bluraySelect == "" {
		args = append(args, "-ss", strconv.FormatFloat(startSec, 'f', 3, 64))
	}
	var subs []string
	if hasStreamSubs {
		fonts, subtitles, err := mkvEffectArgs(files, tracks, sharedFontDir, true)
		if err != nil {
			return nil, false, err
		}
		args, subs = append(args, fonts...), subtitles
	}
	if multiAudio && opts.sdrMultiAudio {
		// 让 VideoToolbox 在 HDR 解码后转换至 BT.709，再输出有独立音轨组的 SDR HLS。
		args = append(args, "-hwaccel", "videotoolbox", "-hwaccel_output_format", "videotoolbox_vld")
		output = append(output,
			"-vf", "scale_vt=color_primaries=bt709:color_transfer=bt709:color_matrix=bt709,hwdownload,format=p010le",
			"-c:v:0", "hevc_videotoolbox", "-b:v:0", "20000k", "-g:v:0", "24",
			"-color_primaries:v:0", "bt709", "-color_trc:v:0", "bt709", "-colorspace:v:0", "bt709",
		)
	}
	args = append(args, input...)
	args = append(args, output...)
	if multiAudio {
		var streamMaps []string
		defaultIdx := 0
		if chosenAudioID >= 1 && chosenAudioID <= len(audioTracks) {
			defaultIdx = chosenAudioID - 1
		}
		for i, atr := range audioTracks {
			// 当前音轨随视频一起发布，避免 AVPlayer 为对齐两份 EVENT 清单等到下一次轮询。
			if i == defaultIdx {
				continue
			}
			entry := "a:" + strconv.Itoa(i) + ",agroup:aud,name:aud" + strconv.Itoa(i) + ",default:no"
			if lang := sanitizeHLSLangTag(atr.Tags.Language); lang != "" {
				entry += ",language:" + lang
			}
			streamMaps = append(streamMaps, entry)
		}
		streamMaps = append(streamMaps, "v:0,a:"+strconv.Itoa(defaultIdx)+",agroup:aud,name:vid,default:yes")
		args = append(args,
			"-var_stream_map", strings.Join(streamMaps, " "),
			"-master_pl_name", mkvFFmpegMasterName,
			"-f", "hls", "-hls_time", mkvLiveSegmentTime, "-hls_segment_type", "fmp4",
			"-hls_playlist_type", "event", "-hls_flags", "temp_file+independent_segments",
			"-hls_fmp4_init_filename", "init-%v.mp4",
			"-hls_segment_filename", filepath.Join(files.dir, "part-%v-%06d.m4s"),
			filepath.Join(files.dir, "stream-%v.m3u8"),
		)
	} else {
		args = append(args, "-f", "hls", "-hls_time", mkvLiveSegmentTime, "-hls_segment_type", "fmp4",
			"-hls_playlist_type", "event", "-hls_flags", "temp_file+independent_segments",
			"-hls_segment_filename", filepath.Join(files.dir, "part-%06d.m4s"), filepath.Join(files.dir, "index.m3u8"))
	}
	return append(args, subs...), multiAudio, nil
}

// waitForStartup 等到包含续播位置的初始分片，并从实际首分片得到源时间轴原点。
func (s *mkvLivePlayback) waitForStartup(ctx context.Context, ffprobe string, startSec, sourceStart float64,
	onProgress func(stage string, pct int), onPlaylistReady func() error,
) error {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	originReady := false
	playlistOpened := false
	masterPrepared := false
	var videoTrack fmp4VideoTrack
	waitStarted := time.Now()
	var firstPublished time.Time
	lastPct := 35
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.failed() {
			return errors.New("视频分片转封装失败")
		}
		generated, segCount, ended := s.available()
		if generated == 0 {
			select {
			case <-s.done:
				return errors.New("转封装未生成视频分片")
			default:
			}
		}
		if generated > 0 && !originReady {
			firstPublished = time.Now()
			origin, err := mkvFragmentOrigin(ctx, ffprobe, filepath.Dir(s.playlist))
			if err != nil {
				return err
			}
			s.origin = max(0, origin-sourceStart)
			// 单轨和多轨都在 AVPlayer 打开媒体前读取实际转封装后的色彩。
			initName := "init.mp4"
			if s.multiAudio {
				initName = "init-vid.mp4"
			}
			if data, err := os.ReadFile(filepath.Join(filepath.Dir(s.playlist), initName)); err == nil {
				s.videoRange, s.canConvertToSDR, s.colorInfo, s.videoCodec, s.bitDepth = fmp4HLSVideoColor(data)
				videoTrack, _ = parseFMP4VideoTrack(data)
			}
			originReady = true
		}
		// 进度与交付条件共用起播缓冲门槛，续播时从目标时间计算可播长度。
		offset := max(0, startSec-s.origin)
		needed := offset + s.startupBufferSeconds()
		bufferReady := s.startupBufferReady(generated, segCount, ended, startSec)
		if onProgress != nil && needed > 0 {
			ratio := min(1.0, max(0.0, generated/needed))
			if !bufferReady && ratio > 0.85 {
				ratio = 0.85
			}
			pct := 35 + int(math.Round(ratio*38))
			if pct > lastPct {
				lastPct = pct
				onProgress("正在准备视频分片", pct)
			}
		}
		// 先检查多轨主清单的 HDR 信令，显示不兼容时无需等齐缓冲就可重建 SDR 流。
		if s.multiAudio && originReady && !masterPrepared {
			prepared, err := s.prepareMasterPlaylist()
			if err != nil {
				return err
			}
			masterPrepared = prepared
			if masterPrepared && s.checkHDRDisplay && (s.videoRange == "PQ" || s.videoRange == "HLG") && !avPlayerEligibleForHDR() {
				if s.canConvertToSDR {
					return &avPlayerHDRHLSNeedsSDR{videoRange: s.videoRange}
				}
				// 单轨媒体清单可绕开 AVPlayer 对 HDR 主清单的选流限制。
				return errAVPlayerHDRHLSNeedsSingleAudio
			}
		}
		// AVPlayer 可能在过短的 EVENT 清单上停止刷新，单轨和多轨都等缓冲就绪。
		if originReady && (!s.multiAudio || masterPrepared) && bufferReady && !playlistOpened {
			if videoTrack.trackID != 0 && segCount > 0 {
				prefix := "part-"
				if s.multiAudio {
					prefix = "part-vid-"
				}
				var singleFragmentDuration float64
				if segCount == 1 {
					// 清单只有首片时，已发布时长就是该片的时长。
					singleFragmentDuration = generated
				}
				s.fps = fmp4StartupFrameRate(filepath.Dir(s.playlist), prefix, videoTrack, singleFragmentDuration)
			}
			if err := onPlaylistReady(); err != nil {
				return err
			}
			playlistOpened = true
		}
		if playlistOpened && bufferReady {
			log.Printf("[AniKino][Player] MKV 分片就绪：firstMs=%d additionalMs=%d segments=%d bufferedSec=%.2f resumeOffsetSec=%.2f",
				firstPublished.Sub(waitStarted).Milliseconds(), time.Since(firstPublished).Milliseconds(), segCount, generated, max(0, startSec-s.origin))
			if onProgress != nil && lastPct < 75 {
				onProgress("正在准备视频分片", 75)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// prepareMasterPlaylist 从 FFmpeg 原稿生成带默认音轨和 HDR 信令的播放清单，原稿未写完时等待下轮轮询。
func (s *mkvLivePlayback) prepareMasterPlaylist() (bool, error) {
	// 先记录进程状态，避免把读取期间刚好完成的写入误判为最终文件损坏。
	finished := false
	select {
	case <-s.done:
		finished = true
	default:
	}
	source := filepath.Join(filepath.Dir(s.masterPlaylist), mkvFFmpegMasterName)
	master, err := os.ReadFile(source)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, errors.New("无法读取 HLS 主清单")
	}
	const variant = "#EXT-X-STREAM-INF:"
	const audio = "#EXT-X-MEDIA:TYPE=AUDIO,"
	lines := strings.Split(string(master), "\n")
	hasVideo := false
	var group string
	slot, count := -1, 0
	for i, line := range lines {
		if strings.HasPrefix(line, audio) {
			if _, tail, ok := strings.Cut(line, `GROUP-ID="`); ok {
				group, _, _ = strings.Cut(tail, `"`)
			}
			count++
			if count == s.initialAudioID {
				slot = i
			}
		}
		if attributes, ok := strings.CutPrefix(line, variant); ok {
			// 视频清单地址位于变体声明的下一行，读到它才能确认主清单已写完整。
			hasVideo = i+1 < len(lines) && strings.TrimSpace(lines[i+1]) == filepath.Base(s.playlist)
			if slot < 0 && s.initialAudioID == count+1 {
				slot = i
			}
			if s.videoRange != "" && !strings.Contains(attributes, "VIDEO-RANGE=") {
				lines[i] = variant + "VIDEO-RANGE=" + s.videoRange + "," + attributes
			}
		}
	}
	if !hasVideo && !finished {
		return false, nil
	}
	if !hasVideo || group == "" || slot < 0 {
		return false, errMKVAudioGroupMissing
	}
	// 按原片次序插入，避免选中第二条音轨时打乱 AVPlayer 与选轨记忆的对应关系。
	entry := audio + `GROUP-ID="` + group + `",NAME="audio_main",DEFAULT=YES,AUTOSELECT=YES`
	if s.initialAudioLang != "" {
		entry += `,LANGUAGE="` + s.initialAudioLang + `"`
	}
	lines[slot] = entry + "\n" + lines[slot]
	// 此文件只写一次，写完后 waitForStartup 才会通知 AVPlayer 打开它。
	if err := os.WriteFile(s.masterPlaylist, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		return false, err
	}
	return true, nil
}

// startupBufferSeconds 为单轨和 SDR 转码采用较短的缓冲门槛，以减少长 GOP 的起播等待。
func (s *mkvLivePlayback) startupBufferSeconds() float64 {
	if s.sdrMultiAudio {
		return mkvSDRStartupBufferSeconds
	}
	if !s.multiAudio && s.fastSingleAudio {
		return mkvSingleAudioStartupBufferSeconds
	}
	return mkvStartupBufferSeconds
}

// startupBufferReady 按起播位置之后的可播时长放行，片尾不足阈值时允许完整清单起播。
func (s *mkvLivePlayback) startupBufferReady(generated float64, segments int, ended bool, startSec float64) bool {
	offset := max(0, startSec-s.origin)
	return ended || (generated-offset >= s.startupBufferSeconds() &&
		(segments >= 2 || (!s.multiAudio && segments == 1)))
}

// mkvFragmentOrigin 读取首视频包的 PTS，优先使用纯 Go 解析 fMP4 盒子，失败时回退 ffprobe。
func mkvFragmentOrigin(ctx context.Context, ffprobe, dir string) (float64, error) {
	if pts, ok := parseFMP4FirstVideoPTS(dir); ok {
		return pts, nil
	}
	concatSpec := "concat:init.mp4|part-000000.m4s"
	if _, err := os.Stat(filepath.Join(dir, "init-vid.mp4")); err == nil {
		concatSpec = "concat:init-vid.mp4|part-vid-000000.m4s"
	}
	cmd := exec.CommandContext(ctx, ffprobe, "-v", "error", "-protocol_whitelist", "file,concat",
		"-select_streams", "V:0", "-read_intervals", "%+#1", "-show_entries", "packet=pts_time",
		"-of", "default=nokey=1:noprint_wrappers=1", concatSpec)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return 0, errors.New("无法读取首分片的时间戳")
	}
	stamp, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || math.IsNaN(stamp) || math.IsInf(stamp, 0) {
		return 0, errors.New("MKV 首分片时间戳无效")
	}
	return stamp, nil
}

// available 返回已发布的分片时间范围、分片数量及完整清单状态，忽略尚未写完的临时文件。
func (s *mkvLivePlayback) available() (duration float64, segCount int, ended bool) {
	raw, err := os.ReadFile(s.playlist)
	if err != nil {
		return 0, 0, false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if value, ok := strings.CutPrefix(line, "#EXTINF:"); ok {
			field, _, _ := strings.Cut(value, ",")
			sec, err := strconv.ParseFloat(field, 64)
			if err == nil && sec > 0 && !math.IsInf(sec, 0) {
				duration += sec
				segCount++
			}
		} else if line == "#EXT-X-ENDLIST" {
			ended = true
		}
	}
	return duration, segCount, ended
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

// maintainDiskWindow 在长播大码率 4K 原盘或低磁盘余量时自动滑窗清理早于当前播放位置 90s 的旧分片。
func (s *mkvLivePlayback) maintainDiskWindow(dir string) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopWindow:
			return
		case <-ticker.C:
			budget := s.maxDiskBytes
			if budget <= 0 {
				budget = mkvLiveDefaultMaxBytes
			}
			if free := queryDiskFreeBytes(dir); free > 0 && free < mkvLiveLowDiskGuard && budget > mkvLiveLowDiskMaxBytes {
				budget = mkvLiveLowDiskMaxBytes
			}
			curPos := math.Float64frombits(s.currentPosBits.Load())
			prevEvicted := s.evictedUntil()
			nextEvicted := trimLiveHLSSegments(s.playlist, s.origin, curPos, prevEvicted, mkvLiveKeepBehindSec, budget)
			if nextEvicted > prevEvicted {
				s.evictedUntilBits.Store(math.Float64bits(nextEvicted))
			}
		}
	}
}

// close 停止子进程并撤销分片服务，再清理本次会话的缓存。
func (files mkvPlaybackFiles) close() {
	if files.live != nil {
		live := files.live
		if live.stopWindow != nil {
			close(live.stopWindow)
		}
		if live.unmount != nil {
			live.unmount()
		}
		live.cancel()
		<-live.done
	}
	removeRemuxDir(files.dir)
}

// seekable 检查目标是否处于当前已发布且未被滑窗回收的分片时间范围内。
func (s *mkvLivePlayback) seekable(position float64) bool {
	duration, _, _ := s.available()
	minPos := max(s.origin, s.evictedUntil())
	return position >= minPos && position <= s.origin+duration
}

// isBlurayStreamInput 判断输入参数是否来自蓝光 MPEG-TS 或 concat 播放列表。
func isBlurayStreamInput(input []string) bool {
	for i := 0; i+1 < len(input); i++ {
		if input[i] == "-f" && (input[i+1] == "mpegts" || input[i+1] == "concat") {
			return true
		}
	}
	return false
}

// limitedBytesBuffer 限制 FFmpeg stderr 缓冲上限，避免异常刷屏占满内存。
type limitedBytesBuffer struct {
	buf   []byte
	limit int
}

func (b *limitedBytesBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		return len(p), nil
	}
	if len(b.buf) < b.limit {
		remain := b.limit - len(b.buf)
		if len(p) > remain {
			b.buf = append(b.buf, p[:remain]...)
		} else {
			b.buf = append(b.buf, p...)
		}
	}
	return len(p), nil
}

func (b *limitedBytesBuffer) String() string {
	return string(b.buf)
}
