package player

import (
	"context"
	"errors"
	"fmt"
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

const (
	avPlayerFallbackBudget = 8 * time.Second // 有备用内核时，远端读取和首帧共同使用此时限。
	avPlayerFirstFrameWait = 10 * time.Second
)

// avPlayerStartError 标记可以尝试备用内核的起播阶段，以及适合展示的原始原因。
type avPlayerStartError struct {
	stage string
	cause error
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
	control(nativePlayerControl, float64) (nativeControlState, error)
	selectSubtitle(int, *avASSInput, *bitmapSubtitle) error
	close()
}

type nativePlaybackSnapshot struct {
	nativeControlState
	position, duration, cacheEnd float64
	width, height                int
	ready, buffering             bool
	seeked, ended, failed        bool
	tracks                       []model.PlayerTrack
}

type nativeControlState struct {
	revision      uint64 // 防止命令发出前的原生采样覆盖刚更新的控制状态。
	speed         float64
	volume        int
	paused, muted bool
}

type nativePlayback struct {
	driver                   nativePlayer
	stop                     chan struct{}
	state                    nativePlaybackSnapshot // 由 Manager.mu 保护，供前端轮询直接读取。
	files                    mkvPlaybackFiles       // AVPlayer 释放资源后关闭分片服务并清理。
	captions                 nativeCaptionSession
	handoff, handoffFinished bool // 受 Manager.mu 保护，切换字幕内核时保留逻辑播放会话。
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

// activeEngineLocked 返回实际持有原生播放对象的内核，调用方持有 mu。
func (m *Manager) activeEngineLocked() string {
	if m.activeNative != nil {
		return model.PlaybackEngineAVPlayer
	}
	if m.activeCtx != 0 {
		return model.PlaybackEngineMPV
	}
	return ""
}

// applyEpisodeMarkers 为两个内核生成同一套服务端片头和片尾跳过提示。
func applyEpisodeMarkers(st *model.PlayerPlaybackState, markers []model.EpisodeMarker) {
	for _, marker := range markers {
		if st.PositionSec < marker.StartSec || st.PositionSec >= marker.EndSec-0.5 {
			continue
		}
		switch marker.Type {
		case "intro":
			st.SkipKind, st.SkipLabel = "op", "跳过片头"
		case "credits":
			st.SkipKind, st.SkipLabel = "ed", "跳过片尾"
		default:
			continue
		}
		st.SkipTargetSec = marker.EndSec
		return
	}
}

// requiresMPV 保留只能使用 libmpv 的传输、容器和字幕工作流。
func requiresMPV(req PlayRequest) bool {
	selection := req.TrackSelection
	if selection != nil && selection.Audio != nil {
		return true
	}
	for _, sub := range req.Subtitles {
		if subtitleSource(sub) != "" && !isNativeTextSubtitle(sub) && !isASSSubtitle(sub) && !isBitmapSubtitle(nativeSubtitleFormat(sub)) {
			return true
		}
	}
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
		if target == "/stream/bluray-iso" || strings.HasPrefix(target, "/stream/proxy-range/dash/") {
			return true
		}
	}
	ext := path.Ext(target)
	if ext == "" {
		ext = req.FormatHint
	}
	switch strings.ToLower(ext) {
	case ".mk3d", ".iso", ".avi", ".flv", ".wmv", ".rmvb", ".webm", ".mpd":
		return true
	}
	return false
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

// playAVPlayer 确认媒体和首帧均就绪后发布会话，失败时只清理尚未发布的实例。
// 调用方持有 playMu。
func (m *Manager) playAVPlayer(ctx context.Context, req PlayRequest) error {
	nativeReq := req
	var mkv mkvPlaybackFiles
	published := false
	defer func() {
		if !published {
			mkv.close()
		}
	}()
	assPath := m.findSubtitleRenderer(req.Settings.LibmpvPath)
	for _, sub := range req.Subtitles {
		if isASSSubtitle(sub) && !canRenderASS(assPath) {
			return fmt.Errorf("%w：ASS/SSA 字幕需要 libass", errAVPlayerUnsupported)
		}
		if isBitmapSubtitle(nativeSubtitleFormat(sub)) {
			if err := checkBitmapTrack(sub); err != nil {
				return err
			}
		}
	}
	if strings.EqualFold(TargetFormatHint(req.TargetURL, req.FormatHint), ".mkv") {
		m.mu.Lock()
		mount := m.mountPlaybackHLS
		m.mu.Unlock()
		var err error
		mkv, err = remuxMKV(ctx, req.TargetURL, m.cacheDir, assPath, req.StartSec, mount)
		if err != nil {
			return &avPlayerStartError{stage: "remux", cause: err}
		}
		nativeReq.TargetURL = mkv.video
		nativeReq.streamTimeline = mkv.live
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	driver, err := openAVPlayer(nativeReq)
	if err != nil {
		return &avPlayerStartError{stage: "create", cause: err}
	}
	defer func() {
		if !published {
			driver.close()
		}
	}()

	if err := waitForAVPlayerItem(ctx, driver); err != nil {
		return &avPlayerStartError{stage: "item", cause: err}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := m.stopAndWait(6 * time.Second); err != nil {
		return err
	}
	if !m.IsCurrent(req.Session) {
		return context.Canceled
	}
	if err := driver.attachAndStart(); err != nil {
		return &avPlayerStartError{stage: "surface", cause: err}
	}

	state, err := waitForAVPlayerFirstFrame(ctx, driver)
	if err != nil {
		return &avPlayerStartError{stage: "first_frame", cause: err}
	}
	active := &nativePlayback{driver: driver, stop: make(chan struct{}), state: state, files: mkv}
	done := make(chan struct{})
	m.mu.Lock()
	if m.windowClosing || m.session != req.Session {
		m.mu.Unlock()
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		m.mu.Unlock()
		return err
	}
	active.captions.init(req.Subtitles, mkv.effects, assPath, []string{m.fontDir, mkv.fonts})
	m.activeNative = active
	m.activeDone = done
	m.registerLoadLocked(req, "original", model.VideoQualityOptions{}, model.SubtitleStyleOptions{})
	if state.seeked {
		m.seekSerial++
	}
	m.mu.Unlock()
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
	ticker := time.NewTicker(100 * time.Millisecond)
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
	ticker := time.NewTicker(50 * time.Millisecond)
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
			m.mu.Unlock()
			if s.ended || s.failed {
				m.finishAVPlayer(active, done, req, s)
				return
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

// finishAVPlayer 先移除视频层，再落盘旧集进度，最后释放下一次起播的等待。
func (m *Manager) finishAVPlayer(active *nativePlayback, done chan struct{}, req PlayRequest, s nativePlaybackSnapshot) {
	m.mu.Lock()
	manual := m.stoppedManually
	handoff := active.handoff && m.session == req.Session
	active.handoffFinished = handoff
	naturalEnd := s.ended && !s.failed && !manual
	streamFailed := s.failed && !manual
	m.activeNative = nil
	m.activeReqFinished = true
	m.playing = false
	m.currentTitle = ""
	if m.session == req.Session {
		m.transitioning = handoff || (naturalEnd && req.WillAutoPlayNext) || (streamFailed && req.OnStreamFailure != nil)
	}
	m.mu.Unlock()

	active.driver.close()
	active.captions.cancel()
	active.files.close()
	if !s.ready && s.position == 0 && req.StartSec > 0 && !math.IsInf(req.StartSec, 0) {
		s.position = req.StartSec
	}
	if req.OnFinished != nil && !handoff {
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

// playSelectedAVPlayer 在 AVPlayer 起播失败时尝试一次已安装的 libmpv，正常取消直接结束。
func (m *Manager) playSelectedAVPlayer(ctx context.Context, req PlayRequest) (handled bool, err error) {
	if PreferredEngine(req.Settings.PlaybackEngine) != model.PlaybackEngineAVPlayer {
		return false, nil
	}
	libmpvReady := m.discoverLibmpv(req.Settings.LibmpvPath) != ""
	if requiresMPV(req) {
		if !libmpvReady {
			return true, errors.New("此片源或字幕需要 libmpv，请在「内核与画质」安装 libmpv")
		}
		return false, nil
	}
	attempt := ctx
	if libmpvReady {
		if target, parseErr := url.Parse(req.TargetURL); parseErr == nil && (target.Scheme == "http" || target.Scheme == "https") {
			var cancel context.CancelFunc
			attempt, cancel = context.WithTimeout(ctx, avPlayerFallbackBudget)
			defer cancel()
		}
	}
	started := time.Now()
	err = m.playAVPlayer(attempt, req)
	if err == nil {
		log.Printf("[AniKino][Player] AVPlayer 首帧就绪：session=%d elapsedMs=%d", req.Session, time.Since(started).Milliseconds())
		return true, nil
	}
	if ctx.Err() != nil {
		return true, ctx.Err()
	}

	var startup *avPlayerStartError
	if !errors.As(err, &startup) && !errors.Is(err, errAVPlayerUnsupported) && !errors.Is(err, context.DeadlineExceeded) {
		return true, err
	}
	stage := "prepare"
	if startup != nil {
		stage = startup.stage
	}
	if errors.Is(err, context.DeadlineExceeded) {
		err = errors.New("AVPlayer 起播超时")
	}
	log.Printf("[AniKino][Player] AVPlayer 起播未完成：session=%d stage=%s elapsedMs=%d fallback=%t reason=%q",
		req.Session, stage, time.Since(started).Milliseconds(), libmpvReady, err.Error())
	if !libmpvReady {
		return true, fmt.Errorf("%w，请在「内核与画质」安装 libmpv 后重试", err)
	}
	return false, nil
}
