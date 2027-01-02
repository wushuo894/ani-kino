package player

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log"
	"math"
	"net/url"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

var errAVPlayerUnsupported = errors.New("AVPlayer 不支持此片源的格式或解码器")
var errAVPlayerHDRHLSNeedsSingleAudio = errors.New("当前显示环境需要 HDR 单音轨分片")

// avPlayerHDRHLSNeedsSDR 保留转换前识别到的 HDR 传输曲线，供重试后的统计面板显示。
type avPlayerHDRHLSNeedsSDR struct{ videoRange string }

func (*avPlayerHDRHLSNeedsSDR) Error() string { return "当前显示环境需要 SDR HLS" }

const (
	avPlayerFirstFrameWait = 10 * time.Second
)

// avPlayerStartError 保留起播阶段、原始原因和可重试的 MKV 时长。
type avPlayerStartError struct {
	stage         string
	cause         error
	multiAudioMKV *mkvLivePlayback // 只在自建多音轨 MKV 清单加载或首帧失败时设置。
}

func (e *avPlayerStartError) Error() string { return e.cause.Error() }
func (e *avPlayerStartError) Unwrap() error { return e.cause }

type nativePlayerControl int

const (
	nativeTogglePause nativePlayerControl = iota
	nativeSetPaused
	nativeSeek
	nativeSeekRelative
	nativeSetVolume
	nativeToggleMute
	nativeSetSpeed
)

// nativePlayer 驱动原生播放对象，Manager 负责会话、进度及跨内核切换。
type nativePlayer interface {
	prepareState() (bool, error)
	attachAndStart() error
	snapshot() nativePlaybackSnapshot
	networkSpeed() int64
	control(nativePlayerControl, float64) (nativeControlState, error)
	setAspectMode(string) error
	setVideoTransform(int, bool) error
	setVideoEnhancements(bool, int, int, int, int) error
	stepFrame(int) (nativeControlState, error)
	setSubDelay(float64)
	setSubStyle(float64, int)
	setSubtitleInset(int)
	applyRuntimeSettings(bool, int)
	captureFrame() (*image.RGBA, error)
	selectAudio(int) (*model.PlaybackTrackChoice, error)
	togglePiP() (bool, error)
	selectSubtitle(int, *avASSInput, *bitmapSubtitle) error
	close()
}

// nativeMediaStats 保存原生渲染层采样的媒体规格和访问日志指标。
type nativeMediaStats struct {
	videoCodec    string
	fps           float64
	colorInfo     string
	displayOutput string
	audioInfo     string
	videoBitrate  float64
	accessMetrics model.AVPlayerPlaybackMetrics
}

type nativePlaybackSnapshot struct {
	nativeControlState
	position, duration, cacheEnd float64
	cacheSpeedBytes              int64
	width, height                int
	ready, buffering             bool
	seeked, ended, failed        bool
	pipActive                    bool
	stats                        nativeMediaStats
	tracks                       []model.PlayerTrack
	audioTracks                  []model.PlayerTrack
	chapters                     []model.PlayerChapter
}

type nativeControlState struct {
	revision      uint64 // 防止命令发出前的原生采样覆盖刚更新的控制状态。
	speed         float64
	volume        int
	paused, muted bool
}

type nativePlayback struct {
	startupMs                int64 // 本次打开到首帧就绪的耗时。
	driver                   nativePlayer
	stop                     chan struct{}
	state                    nativePlaybackSnapshot // 由 Manager.mu 保护，供前端轮询直接读取。
	files                    mkvPlaybackFiles       // AVPlayer 释放资源后关闭分片服务并清理。
	captions                 nativeCaptionSession
	chapters                 []model.PlayerChapter // MKV 探测阶段得到的章节列表。
	mkvAudioTracks           []model.PlayerTrack   // MKV 原始音频轨列表，供 AVPlayer 切音轨展示与重映射。
	dvLabel                  string                // MKV 探测阶段识别到的杜比视界 Profile 标签。
	remote                   bool                  // 标记当前播放是否为网络流，本地文件不上报网速。
	viaStreamProxy           bool                  // 标记原始片源是否经由本机回环流服务拉取。
	handoff, handoffFinished bool                  // 受 Manager.mu 保护，切换同内核重定位时保留逻辑播放会话。
}

// SetPlaybackSpeedProvider 连接本地流服务，为原生内核及起播阶段提供实时回源网速（bytes/s）。
func (m *Manager) SetPlaybackSpeedProvider(provider func() int64) {
	m.mu.Lock()
	m.playbackSpeedProvider = provider
	m.mu.Unlock()
}

// ApplyAVRuntimeSettings 在用户保存设置时，将 AirPlay 与前置缓冲时长热生效至当前活跃的 AVPlayer 实例。
func (m *Manager) ApplyAVRuntimeSettings(cfg model.AppSettings) {
	m.mu.Lock()
	native := m.activeNative
	if native != nil {
		m.activeReq.Settings.AVAllowAirPlay = cfg.AVAllowAirPlay
		m.activeReq.Settings.AVForwardBufferSec = cfg.AVForwardBufferSec
		m.activeReq.Settings.AVDolbyVisionMode = cfg.AVDolbyVisionMode
		m.activeReq.Settings.AVMetalFXUpscale = cfg.AVMetalFXUpscale
		m.activeReq.Settings.AVMultiAudioMode = cfg.AVMultiAudioMode
		m.activeReq.Settings.AVSurroundMode = cfg.AVSurroundMode
		m.activeReq.Settings.AVFlacMode = cfg.AVFlacMode
		m.activeReq.Settings.AVLiveCacheLimitMB = cfg.AVLiveCacheLimitMB
		m.activeReq.Settings.VideoBrightness = clampInt(cfg.VideoBrightness, -50, 50)
		m.activeReq.Settings.VideoContrast = clampInt(cfg.VideoContrast, -50, 50)
		m.activeReq.Settings.VideoSaturation = clampInt(cfg.VideoSaturation, -50, 50)
		m.activeReq.Settings.VideoGamma = clampInt(cfg.VideoGamma, -50, 50)
		m.currentVideoOpts.AVMetalFXUpscale = cfg.AVMetalFXUpscale
		m.currentVideoOpts.VideoBrightness = clampInt(cfg.VideoBrightness, -50, 50)
		m.currentVideoOpts.VideoContrast = clampInt(cfg.VideoContrast, -50, 50)
		m.currentVideoOpts.VideoSaturation = clampInt(cfg.VideoSaturation, -50, 50)
		m.currentVideoOpts.VideoGamma = clampInt(cfg.VideoGamma, -50, 50)
	}
	m.mu.Unlock()
	if native != nil {
		native.driver.applyRuntimeSettings(cfg.AVAllowAirPlay, cfg.AVForwardBufferSec)
		_ = native.driver.setVideoEnhancements(
			cfg.AVMetalFXUpscale,
			clampInt(cfg.VideoBrightness, -50, 50),
			clampInt(cfg.VideoContrast, -50, 50),
			clampInt(cfg.VideoSaturation, -50, 50),
			clampInt(cfg.VideoGamma, -50, 50),
		)
	}
}

// AVPlayerAvailable 返回当前平台是否提供原生内核。
func AVPlayerAvailable() bool { return runtime.GOOS == "darwin" }

// PreferredEngine 返回当前平台可用的首选内核。
func PreferredEngine(setting string) string {
	if AVPlayerAvailable() {
		return model.NormalizePlaybackEngine(setting)
	}
	return model.PlaybackEngineMPV
}

// activeEngineLocked 返回当前播放或起播中的内核（不做自动回退，过渡阶段直接以配置为准），调用方持有 mu。
func (m *Manager) activeEngineLocked() string {
	if m.activeNative != nil {
		return model.PlaybackEngineAVPlayer
	}
	if m.activeCtx != 0 {
		return model.PlaybackEngineMPV
	}
	if m.transitioning {
		return PreferredEngine(m.activeReq.Settings.PlaybackEngine)
	}
	return ""
}

// offerChapterSkip 统一校验服务端标记和文件章节，避免把整段正片当成片头或片尾。
// 按标记起点判断，不能在错误的长章节播放到后半段时再次触发跳过。
func offerChapterSkip(st *model.PlayerPlaybackState, kind string, start, end float64) bool {
	duration := st.DurationSec
	if !(duration > 0 && start >= 0 && start <= st.PositionSec && st.PositionSec < end-0.5 && end <= duration+1) {
		return false
	}
	// 容忍服务端与播放器的时长取整误差，拒绝超长或覆盖大半集的标记。
	end = math.Min(end, duration)
	if end-start > math.Min(300, duration*0.35) || st.PositionSec >= end-0.5 {
		return false
	}
	switch kind {
	case "op":
		if end >= duration-0.5 {
			return false
		}
		st.SkipLabel = "跳过片头"
	case "ed":
		// 片尾至少应在全片六成之后开始，末章保留半秒交给内核正常结束。
		if start < duration*0.6 {
			return false
		}
		end = math.Min(end, duration-0.5)
		st.SkipLabel = "跳过片尾"
	default:
		return false
	}
	st.SkipKind, st.SkipTargetSec = kind, end
	return true
}

// applyEpisodeMarkers 为两个内核生成同一套服务端片头和片尾跳过提示。
func applyEpisodeMarkers(st *model.PlayerPlaybackState, markers []model.EpisodeMarker) {
	for _, marker := range markers {
		switch marker.Type {
		case "intro":
			if offerChapterSkip(st, "op", marker.StartSec, marker.EndSec) {
				return
			}
		case "credits":
			if offerChapterSkip(st, "ed", marker.StartSec, marker.EndSec) {
				return
			}
		}
	}
}

// requiresMPV 只判断视频的传输与容器，字幕能力由选轨流程独立处理。
func requiresMPV(req PlayRequest) bool {
	target := req.TargetURL
	if !filepath.IsAbs(target) {
		parsed, err := url.Parse(target)
		if err != nil {
			return true
		}
		switch parsed.Scheme {
		case "file", "http", "https":
			target = parsed.Path
		default:
			return true
		}
		if isBlurayPlaybackURL(req.TargetURL) {
			return false
		}
		if target == "/stream/bluray-iso" || strings.HasPrefix(target, "/stream/proxy-range/dash/") {
			return true
		}
	}
	ext := path.Ext(target)
	if ext == "" {
		ext = req.FormatHint
	}
	format := ClassifyAVPlayerFormat(ext)
	return format == AVPlayerISO || format == AVPlayerRequiresMPV
}

// TargetFormatHint 优先使用视频地址里的扩展名，给隐藏文件名的代理入口保留容器线索。
func TargetFormatHint(target, fileName string) string {
	if !filepath.IsAbs(target) {
		if parsed, err := url.Parse(target); err == nil {
			target = parsed.Path
		}
	}
	if ext := path.Ext(target); ext != "" {
		return ext
	}
	return path.Ext(fileName)
}

// setStartingSpeed 登记当前起播准备阶段的实时测速来源，防止首帧出现前一直显示 0。
func (m *Manager) setStartingSpeed(fn func() int64) {
	m.mu.Lock()
	m.startingSpeed = fn
	m.mu.Unlock()
}

// setStartupProgress 更新起播阶段文案与百分比进度（0~100），供前端起播幕布实时展示。
func (m *Manager) setStartupProgress(stage string, pct int) {
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	m.mu.Lock()
	if !m.hasPendingSeek {
		m.startupStage = stage
		m.startupProgress = pct
	}
	m.mu.Unlock()
}

// playAVPlayer 确认媒体和首帧均就绪后发布会话，失败时只清理尚未发布的实例。
// 调用方持有 playMu。
func (m *Manager) playAVPlayer(ctx context.Context, req PlayRequest, remuxOpts mkvRemuxOptions, started time.Time) error {
	nativeReq := req
	isRemote := !filepath.IsAbs(req.TargetURL)
	viaStreamProxy := isLoopbackStreamURL(req.TargetURL)
	defer m.setStartingSpeed(nil)
	if isRemote && viaStreamProxy {
		m.mu.Lock()
		m.startingSpeed = m.playbackSpeedProvider
		m.mu.Unlock()
	}
	var mkv mkvPlaybackFiles
	var driver nativePlayer
	published := false
	defer func() {
		if !published {
			if driver != nil {
				driver.close()
			}
			mkv.close()
		}
	}()
	assPath := m.findSubtitleRenderer(req.Settings.LibmpvPath)
	startAt := time.Now()
	var remuxMs, itemMs, firstFrameMs int64
	isBluray := isBlurayPlaybackURL(req.TargetURL)
	format := ClassifyAVPlayerFormat(TargetFormatHint(req.TargetURL, req.FormatHint))
	if isBluray || format.UsesRangeProxy() {
		remuxStarted := time.Now()
		m.mu.Lock()
		mount := m.mountPlaybackHLS
		readPlaylist := m.blurayPlaylist
		m.mu.Unlock()
		var onMKVSpeed func(func() int64)
		if isRemote && !viaStreamProxy {
			onMKVSpeed = m.setStartingSpeed
		}
		var err error
		// 起播缓冲达到门槛后，AVPlayerItem 开始异步加载清单和初始化片。
		openPlaylist := func(target string, timeline *mkvLivePlayback) error {
			nativeReq.TargetURL = target
			nativeReq.streamTimeline = timeline
			var openErr error
			driver, openErr = openAVPlayer(nativeReq)
			return openErr
		}
		switch {
		case isBluray:
			mkv, err = remuxBluray(ctx, req, m.cacheDir, readPlaylist, mount, m.setStartupProgress, openPlaylist)
		case format == AVPlayerMP4:
			mkv, err = prepareAVPlayerMP4(ctx, req, m.cacheDir, mount, onMKVSpeed, m.setStartupProgress, openPlaylist)
		default:
			mkv, err = remuxMKV(ctx, req.TargetURL, format, m.cacheDir, assPath, req.StartSec,
				req.Settings.PreferAudioLang, req.TrackSelection, remuxOpts, mount, onMKVSpeed, m.setStartupProgress, openPlaylist)
		}
		if err != nil {
			return &avPlayerStartError{stage: "remux", cause: err}
		}
		if mkv.video != "" {
			nativeReq.TargetURL = mkv.video
			nativeReq.streamTimeline = mkv.live
			remuxMs = time.Since(remuxStarted).Milliseconds()
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if mkv.video != "" {
		m.setStartupProgress("正在加载媒体信息", 80)
	} else {
		m.setStartupProgress("正在加载媒体信息", 35)
	}
	if driver == nil {
		var err error
		driver, err = openAVPlayer(nativeReq)
		if err != nil {
			return &avPlayerStartError{stage: "create", cause: err}
		}
	}
	if isRemote && !viaStreamProxy && mkv.live == nil {
		m.setStartingSpeed(driver.networkSpeed)
	}

	m.mu.Lock()
	hasActive := m.activeNative != nil || m.activeCtx != 0
	m.mu.Unlock()
	needsInitialSeek := mkv.live != nil || (req.StartSec > 0 && !math.IsInf(req.StartSec, 0))
	var multiAudioMKV *mkvLivePlayback
	if format == AVPlayerMatroska && mkv.live != nil && mkv.live.multiAudio {
		multiAudioMKV = mkv.live
	}
	// 首次从头起播且无旧播放器需保底时，跳过串行等待 item 就绪，直接挂载图层并行解码首帧。
	if hasActive || needsInitialSeek {
		itemStarted := time.Now()
		if err := waitForAVPlayerItem(ctx, driver); err != nil {
			return &avPlayerStartError{stage: "item", cause: err, multiAudioMKV: multiAudioMKV}
		}
		itemMs = time.Since(itemStarted).Milliseconds()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if hasActive {
		if err := m.stopAndWait(6 * time.Second); err != nil {
			return err
		}
	}
	if !m.IsCurrent(req.Session) {
		return context.Canceled
	}
	if mkv.video != "" {
		m.setStartupProgress("正在解码首帧画面", 92)
	} else {
		m.setStartupProgress("正在解码首帧画面", 75)
	}
	if err := driver.attachAndStart(); err != nil {
		return &avPlayerStartError{stage: "surface", cause: err}
	}

	firstFrameStarted := time.Now()
	state, err := waitForAVPlayerFirstFrame(ctx, driver)
	if err != nil {
		return &avPlayerStartError{stage: "first_frame", cause: err, multiAudioMKV: multiAudioMKV}
	}
	firstFrameMs = time.Since(firstFrameStarted).Milliseconds()
	log.Printf("[AniKino][Player] AVPlayer 起播分解：session=%d remuxMs=%d itemMs=%d firstFrameMs=%d totalMs=%d",
		req.Session, remuxMs, itemMs, firstFrameMs, time.Since(startAt).Milliseconds())
	// 首次播放包含应用侧片源解析，重定位从本次打开开始计时。
	if req.captionHandoff == nil && !req.StartupStartedAt.IsZero() {
		started = req.StartupStartedAt
	}
	startupMs := time.Since(started).Milliseconds()
	if req.captionHandoff == nil {
		log.Printf("[AniKino][Playback] avplayer_first_frame session=%d pipeline_ms=%d", req.Session, startupMs)
	}
	active := &nativePlayback{
		startupMs:      startupMs,
		driver:         driver,
		stop:           make(chan struct{}),
		state:          state,
		files:          mkv,
		chapters:       mkv.chapters,
		mkvAudioTracks: mkv.audioTracks,
		dvLabel:        mkv.dvLabel,
		remote:         isRemote,
		viaStreamProxy: viaStreamProxy,
	}
	done := make(chan struct{})
	m.mu.Lock()
	if m.windowClosing || m.session != req.Session ||
		(req.captionHandoff != nil && req.captionHandoff.seekSeq != m.pendingSeekSeq) {
		m.mu.Unlock()
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		m.mu.Unlock()
		return err
	}
	active.captions.init(req.Subtitles, mkv.effects, assPath, []string{m.fontDir, mkv.fonts})
	if m.nativeSubDelay != 0 {
		driver.setSubDelay(m.nativeSubDelay)
	}
	m.activeNative = active
	m.activeDone = done
	initRotate, initMirror := 0, false
	if handoff := req.captionHandoff; handoff != nil {
		initRotate = normalizeVideoRotate(handoff.rotate)
		initMirror = handoff.mirror
	}
	initSubScale := clampFloat(req.Settings.SubScale, 0.5, 2.0, 1.0)
	initSubPos := clampInt(req.Settings.SubPos, 0, 100)
	// 仅为未初始化的旧设置回退到底部，0% 是有效的位置。
	if req.Settings.SubPos == 0 && req.Settings.SubScale == 0 {
		initSubPos = 100
	}
	m.registerLoadLocked(req, "original", model.VideoQualityOptions{
		AVMetalFXUpscale: req.Settings.AVMetalFXUpscale,
		AspectMode:       normalizeAspectMode(req.Settings.AspectMode),
		VideoRotate:      initRotate,
		VideoMirror:      initMirror,
		VideoBrightness:  clampInt(req.Settings.VideoBrightness, -50, 50),
		VideoContrast:    clampInt(req.Settings.VideoContrast, -50, 50),
		VideoSaturation:  clampInt(req.Settings.VideoSaturation, -50, 50),
		VideoGamma:       clampInt(req.Settings.VideoGamma, -50, 50),
	}, model.SubtitleStyleOptions{
		SubScale: initSubScale,
		SubPos:   initSubPos,
		// 播放器会回传整组字幕样式，保留 libmpv 专属字段以免调整 AVPlayer 字幕时被覆盖。
		SubASSOverride: req.Settings.SubASSOverride,
		SubUseMargins:  req.Settings.SubUseMargins,
	})
	if state.seeked {
		m.seekSerial++
	}
	m.mu.Unlock()
	driver.setSubStyle(initSubScale, initSubPos)
	if initRotate != 0 || initMirror {
		_ = driver.setVideoTransform(initRotate, initMirror)
	}
	published = true

	if req.OnStarted != nil {
		req.OnStarted()
	}
	go m.autoSelectNativeCaption(active, req)
	go m.runAVPlayer(active, done, req)
	return nil
}

// waitForAVPlayerItem 等待系统加载媒体属性，同时允许停止或下一次起播取消等待。
func waitForAVPlayerItem(ctx context.Context, driver nativePlayer) error {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(15 * time.Second)
	defer timeout.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if ready, err := driver.prepareState(); ready || err != nil {
			return err
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout.C:
			return errors.New("AVPlayer 等待片源就绪超时")
		}
	}
}

// waitForAVPlayerFirstFrame 区分媒体打开成功和实际出画，也覆盖首次 seek 卡住的情况。
func waitForAVPlayerFirstFrame(ctx context.Context, driver nativePlayer) (nativePlaybackSnapshot, error) {
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(avPlayerFirstFrameWait)
	defer timeout.Stop()
	seeked := false
	for {
		if err := ctx.Err(); err != nil {
			return nativePlaybackSnapshot{}, err
		}
		state := driver.snapshot()
		seeked = seeked || state.seeked
		if state.failed {
			if _, err := driver.prepareState(); err != nil {
				return nativePlaybackSnapshot{}, err
			}
			return nativePlaybackSnapshot{}, errors.New("AVPlayer 在首帧前停止解码")
		}
		if state.ready {
			state.seeked = seeked
			return state, nil
		}
		if state.ended {
			return nativePlaybackSnapshot{}, errors.New("AVPlayer 未显示首帧，片源已结束")
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return nativePlaybackSnapshot{}, ctx.Err()
		case <-timeout.C:
			return nativePlaybackSnapshot{}, errors.New("AVPlayer 等待视频首帧超时")
		}
	}
}

// runAVPlayer 发布原生快照并统一处理正常播完、停止及线路失败。
func (m *Manager) runAVPlayer(active *nativePlayback, done chan struct{}, req PlayRequest) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var lastSample time.Time
	var lastABJump time.Time
	var waitingSince time.Time
	bufferLogged := false
	for {
		select {
		case <-active.stop:
			m.finishAVPlayer(active, done, req, active.driver.snapshot())
			return
		case now := <-ticker.C:
			s := active.driver.snapshot()
			m.mu.Lock()
			if s.revision < active.state.revision {
				s.nativeControlState = active.state.nativeControlState
			}
			active.state = s
			if s.seeked {
				m.seekSerial++
			}
			abA, abB := m.nativeABLoopA, m.nativeABLoopB
			m.mu.Unlock()
			if active.files.live != nil && s.ready {
				active.files.live.updatePlaybackPosition(s.position)
			}
			// 只记录持续缓冲，区分分片未生成与 AVPlayer 尚未读到已生成的分片。
			if active.remote && s.ready && s.buffering && !s.paused && !s.ended && !s.failed {
				if waitingSince.IsZero() {
					waitingSince = now
				}
				if !bufferLogged && now.Sub(waitingSince) >= time.Second {
					bufferLogged = true
					generatedAhead := -1.0
					if live := active.files.live; live != nil {
						duration, _, _ := live.available()
						generatedAhead = max(0, live.origin+duration-s.position)
					}
					log.Printf("[AniKino][Player] AVPlayer 持续缓冲：session=%d positionSec=%.2f loadedAheadSec=%.2f generatedAheadSec=%.2f",
						req.Session, s.position, max(0, s.cacheEnd-s.position), generatedAhead)
				}
			} else if !waitingSince.IsZero() {
				if bufferLogged && !s.failed && !s.ended && !s.paused {
					log.Printf("[AniKino][Player] AVPlayer 缓冲结束：session=%d elapsedMs=%d", req.Session, now.Sub(waitingSince).Milliseconds())
				}
				waitingSince = time.Time{}
				bufferLogged = false
			}
			if s.ended || s.failed {
				m.finishAVPlayer(active, done, req, s)
				return
			}
			if s.ready && !s.paused && abA >= 0 && abB > abA && s.position >= abB && now.Sub(lastABJump) >= 400*time.Millisecond {
				lastABJump = now
				go func(target float64) { _ = m.Seek(target, false) }(abA)
			}
			// 防止续播 seek 尚未完成时写入零进度。
			if s.ready && (s.seeked || now.Sub(lastSample) >= time.Second) {
				lastSample = now
				if req.OnPlaybackSample != nil {
					req.OnPlaybackSample(PlaybackSample{
						PositionSec: s.position, DurationSec: s.duration, Paused: s.paused, Seeked: s.seeked,
					})
				} else if req.OnProgress != nil {
					req.OnProgress(s.position, s.duration)
				}
			}
		}
	}
}

// finishAVPlayer 清理会话状态与原生视频层；自然播完且无后续连播时先通知前端遮盖背景再释放视频层，避免窗口短暂透明。
func (m *Manager) finishAVPlayer(active *nativePlayback, done chan struct{}, req PlayRequest, s nativePlaybackSnapshot) {
	m.mu.Lock()
	manual := m.stoppedManually
	handoff := active.handoff && m.session == req.Session
	active.handoffFinished = handoff
	naturalEnd := s.ended && !s.failed && !manual
	streamFailed := s.failed && !manual
	holdLayerForExit := naturalEnd && !req.WillAutoPlayNext && !handoff
	var wakeClose chan struct{}
	if holdLayerForExit {
		wakeClose = make(chan struct{})
		m.closingStop = wakeClose
	}
	m.activeNative = nil
	m.activeReqFinished = true
	m.playing = false
	m.currentTitle = ""
	if m.session == req.Session {
		m.transitioning = handoff || (naturalEnd && req.WillAutoPlayNext) || (streamFailed && req.OnStreamFailure != nil)
	}
	m.mu.Unlock()

	if !s.ready && s.position == 0 && req.StartSec > 0 && !math.IsInf(req.StartSec, 0) {
		s.position = req.StartSec
	}
	if holdLayerForExit {
		// 先通知前端关闭播放页并绘出不透明退出底色，等待前端调用 StopPlayback（或最多 250ms）后再卸载底层视频视图。
		if req.OnFinished != nil {
			req.OnFinished(s.position, s.duration, naturalEnd, streamFailed)
		}
		timer := time.NewTimer(250 * time.Millisecond)
		select {
		case <-wakeClose:
		case <-timer.C:
		}
		timer.Stop()
		m.mu.Lock()
		if m.closingStop == wakeClose {
			m.closingStop = nil
		}
		m.mu.Unlock()
	}

	active.driver.close()
	active.captions.cancel()
	active.files.close()
	if m.cacheDir != "" {
		cacheDir := m.cacheDir
		go pruneMKVFontCache(cacheDir, mkvFontCacheMaxBytes, mkvFontCacheMaxAge, time.Now())
	}
	if !holdLayerForExit && req.OnFinished != nil && !handoff {
		req.OnFinished(s.position, s.duration, naturalEnd, streamFailed)
	}
	m.mu.Lock()
	m.activeDone = nil
	close(done)
	m.mu.Unlock()
	if streamFailed && !handoff && req.OnStreamFailure != nil && m.IsCurrent(req.Session) {
		go req.OnStreamFailure(s.position)
	}
}

// playSelectedAVPlayer 在首选内核为 AVPlayer 时始终由 AVPlayer 处理，不再自动回退到 libmpv。
func (m *Manager) playSelectedAVPlayer(ctx context.Context, req PlayRequest) (handled bool, err error) {
	if PreferredEngine(req.Settings.PlaybackEngine) != model.PlaybackEngineAVPlayer {
		return false, nil
	}
	if requiresMPV(req) {
		return true, errors.New("当前视频容器或传输方式需要 libmpv，请手动切换内核后重试")
	}
	started := time.Now()
	opts := mkvRemuxOptionsFromSettings(req.Settings)
	err = m.playAVPlayer(ctx, req, opts, started)
	var startup *avPlayerStartError
	var needsSDR *avPlayerHDRHLSNeedsSDR
	if err != nil && !errors.Is(err, context.Canceled) && ctx.Err() == nil && m.IsCurrent(req.Session) {
		retrySingle := errors.Is(err, errAVPlayerHDRHLSNeedsSingleAudio) || errors.Is(err, errMKVAudioGroupMissing)
		switch {
		case errors.As(err, &needsSDR):
			// 在 SDR 显示环境保留 HLS 起播和原生切轨；视频转换只作用于本次播放。
			log.Printf("[AniKino][Player] 当前显示环境使用 SDR 多音轨 HLS：session=%d", req.Session)
			opts.sdrMultiAudio = true
			opts.sourceVideoRange = needsSDR.videoRange
			retrySingle = true
			err = m.playAVPlayer(ctx, req, opts, started)
		case errors.As(err, &startup) && startup.multiAudioMKV != nil:
			// 依据自建封装的起播阶段重试，系统错误码仅用于诊断。
			retrySingle = true
			if canCacheMultiAudioMP4(startup.multiAudioMKV.duration) {
				log.Printf("[AniKino][Player] AVPlayer 多音轨 HLS 起播失败，尝试多音轨 MP4：session=%d reason=%q", req.Session, err.Error())
				opts.multiAudioMP4 = true
				err = m.playAVPlayer(ctx, req, opts, started)
			}
		}
		if err != nil && retrySingle && !errors.Is(err, context.Canceled) &&
			ctx.Err() == nil && m.IsCurrent(req.Session) {
			// 长视频或多轨兼容路径失败时，仅封装当前音轨并继续使用原视频流。
			log.Printf("[AniKino][Player] AVPlayer 改用单音轨 HLS：session=%d reason=%q", req.Session, err.Error())
			opts.sdrMultiAudio, opts.multiAudioMP4, opts.multiAudioMode = false, false, "single"
			err = m.playAVPlayer(ctx, req, opts, started)
		}
	}
	if err == nil {
		log.Printf("[AniKino][Player] AVPlayer 首帧就绪：session=%d elapsedMs=%d", req.Session, time.Since(started).Milliseconds())
		return true, nil
	}
	if ctx.Err() != nil {
		return true, ctx.Err()
	}

	stage := "prepare"
	if errors.As(err, &startup) && startup != nil {
		stage = startup.stage
	}
	if errors.Is(err, context.DeadlineExceeded) {
		err = errors.New("AVPlayer 起播超时")
	}
	log.Printf("[AniKino][Player] AVPlayer 起播未完成：session=%d stage=%s elapsedMs=%d reason=%q",
		req.Session, stage, time.Since(started).Milliseconds(), err.Error())
	return true, fmt.Errorf("%w，如需播放可手动切换内核为 libmpv", err)
}
