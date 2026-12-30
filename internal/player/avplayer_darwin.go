//go:build darwin

package player

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/wushuo894/ani-kino/internal/model"
)

// avTime 和 avTimeRange 保持 CoreMedia 的 CMTime / CMTimeRange ABI。
type avTime struct {
	value int64
	scale int32
	flags uint32
	epoch int64
}

type avTimeRange struct {
	start, duration avTime
}

const avLayerSizeMask = 1<<1 | 1<<4 // kCALayerWidthSizable | kCALayerHeightSizable

var avRuntime struct {
	once         sync.Once
	err          error
	viewClass    objc.Class
	endNotice    objc.ID
	failedNotice objc.ID
	legible      objc.ID
}

type avSeek struct {
	target  float64
	result  atomic.Int32 // 0 等待，1 成功，-1 被取消或跳转失败。
	startup bool
	resumed bool // 仅主线程读写，完成回调与快照共享一次恢复机会。
}

// darwinAVPlayer 的 Objective-C 对象只在 AppKit 主线程访问，通知回调只写入原子标记。
type darwinAVPlayer struct {
	item, player, view, layer objc.ID
	center                    objc.ID
	observers                 [2]objc.ID
	window                    objc.ID
	startSec, speed           float64
	paused, startingSeek      bool
	startupMayPlayImmediately bool // 本地转封装 HLS 首次定位后可以使用已读入的缓冲起播。
	controlRevision           uint64
	pendingSeek               *avSeek
	ended, failed             atomic.Bool
	useAccessLogSpeed         bool
	speedMeter                avByteRateMeter
	aspectMode                string
	rotateDeg                 int
	mirror                    bool
	metalFXUpscale            bool
	videoBrightness           int
	videoContrast             int
	videoSaturation           int
	videoGamma                int
	metalFXSession            metalFXHandle
	videoContainer            objc.ID // 承载原生和 Metal 视频层，几何与 AppKit 的 backing layer 独立。
	lastViewBounds            nsRect
	subDelayMs                atomic.Int64
	subScaleBits              atomic.Uint64
	subPosVal                 atomic.Int32
	subtitleInset             atomic.Int64
	videoOutput               objc.ID
	pipController             objc.ID
	audioOpts                 avAudioOptions
	cachedStats               nativeMediaStats
	statsSampledAt            time.Time
	accessMetricsAt           time.Time
	accessMetrics             model.AVPlayerPlaybackMetrics
	accessBitrate             float64
	cachedChapters            []model.PlayerChapter
	chaptersLoaded            bool
	captions                  avCaptionOptions
	subtitleOverlay           *avSubtitleOverlay
	streamTimeline            *mkvLivePlayback
}

// initAVRuntime 加载系统框架和原生宿主视图，通知常量直接取自 AVFoundation。
// PrewarmAVPlayer 提前装载播放器框架，实际起播复用同一份初始化结果。
func PrewarmAVPlayer(metalFX bool) error {
	if err := initAVRuntime(); err != nil {
		return err
	}
	if metalFX {
		initAVMetalFXRuntime()
	}
	return nil
}

func initAVRuntime() error {
	avRuntime.once.Do(func() {
		avRuntime.err = initDarwinMainQueue()
		if avRuntime.err != nil {
			return
		}
		lib, err := purego.Dlopen("/System/Library/Frameworks/AVFoundation.framework/AVFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			avRuntime.err = fmt.Errorf("加载 AVFoundation 失败：%w", err)
			return
		}
		end, err := purego.Dlsym(lib, "AVPlayerItemDidPlayToEndTimeNotification")
		if err != nil {
			avRuntime.err = err
			return
		}
		failed, err := purego.Dlsym(lib, "AVPlayerItemFailedToPlayToEndTimeNotification")
		if err != nil {
			avRuntime.err = err
			return
		}
		avRuntime.endNotice = readObjCGlobalID(end)
		avRuntime.failedNotice = readObjCGlobalID(failed)
		legible, err := purego.Dlsym(lib, "AVMediaCharacteristicLegible")
		if err != nil {
			avRuntime.err = err
			return
		}
		avRuntime.legible = readObjCGlobalID(legible)
		initAVExtrasRuntime(lib)
		// 继续由上层 WKWebView 接收鼠标事件。
		avRuntime.viewClass, avRuntime.err = objc.RegisterClass("AniKinoAVPlayerView", objc.GetClass("NSView"), nil, nil, []objc.MethodDef{
			{Cmd: objc.RegisterName("hitTest:"), Fn: func(_ objc.ID, _ objc.SEL, _ nsPoint) objc.ID { return 0 }},
		})
	})
	return avRuntime.err
}

// readObjCGlobalID 读取 purego.Dlsym 返回的 Objective-C 全局符号（NSString* / CFStringRef）值。
func readObjCGlobalID(symAddr uintptr) objc.ID {
	if symAddr == 0 {
		return 0
	}
	ptr := *(*unsafe.Pointer)(unsafe.Pointer(&symAddr))
	return *(*objc.ID)(ptr)
}

// avSend 发送 AVFoundation 和 AppKit 使用的 Objective-C 消息。
func avSend[T any](object objc.ID, selector string, args ...any) T {
	return objc.Send[T](object, objc.RegisterName(selector), args...)
}

// onAVMain 串行化原生对象访问并回收每次调用产生的临时 Objective-C 对象。
func onAVMain(fn func()) {
	runOnMainSync(func() {
		pool := avSend[objc.ID](objc.ID(objc.GetClass("NSAutoreleasePool")), "new")
		defer avSend[struct{}](pool, "drain")
		fn()
	})
}

// avPlayerEligibleForHDR 查询 AVFoundation 对当前显示环境的 HDR 输出资格。
func avPlayerEligibleForHDR() bool {
	if initAVRuntime() != nil {
		return false
	}
	var eligible bool
	onAVMain(func() {
		eligible = avSend[bool](objc.ID(objc.GetClass("AVPlayer")), "eligibleForHDRPlayback")
	})
	return eligible
}

// openAVPlayer 创建待加载的媒体，保留 URL 原有的转义与鉴权参数。
func openAVPlayer(req PlayRequest) (nativePlayer, error) {
	if req.WindowHandle == 0 {
		return nil, errors.New("主窗口尚未就绪")
	}
	if err := initAVRuntime(); err != nil {
		return nil, err
	}
	p := &darwinAVPlayer{
		window:            objc.ID(req.WindowHandle),
		startSec:          req.StartSec,
		speed:             clampFloat(req.Settings.DefaultSpeed, 0.25, 8.0, 1.0),
		paused:            req.startPaused,
		aspectMode:        normalizeAspectMode(req.Settings.AspectMode),
		metalFXUpscale:    req.Settings.AVMetalFXUpscale,
		videoBrightness:   clampInt(req.Settings.VideoBrightness, -50, 50),
		videoContrast:     clampInt(req.Settings.VideoContrast, -50, 50),
		videoSaturation:   clampInt(req.Settings.VideoSaturation, -50, 50),
		videoGamma:        clampInt(req.Settings.VideoGamma, -50, 50),
		useAccessLogSpeed: !filepath.IsAbs(req.TargetURL) && !isLoopbackStreamURL(req.TargetURL) && req.streamTimeline == nil,
		streamTimeline:    req.streamTimeline,
	}
	p.subScaleBits.Store(math.Float64bits(clampFloat(req.Settings.SubScale, 0.5, 2.0, 1.0)))
	p.subPosVal.Store(int32(clampInt(req.Settings.SubPos, 0, 100)))
	if p.useAccessLogSpeed {
		p.speedMeter.Reset(time.Now())
	}
	if p.streamTimeline != nil {
		p.startSec = max(0, p.startSec-p.streamTimeline.origin)
	}
	p.captions.requested = -1
	p.captions.preferLanguage = req.Settings.PreferSubtitleLang
	p.captions.startSelection = req.TrackSelection
	p.audioOpts.requested = -1
	if p.streamTimeline != nil && p.streamTimeline.multiAudio && p.streamTimeline.initialAudioID > 0 {
		p.audioOpts.requested = p.streamTimeline.initialAudioID
	}
	p.audioOpts.preferLanguage = req.Settings.PreferAudioLang
	p.audioOpts.startSelection = req.TrackSelection
	onAVMain(func() {
		text := avSend[objc.ID](objc.ID(objc.GetClass("NSString")), "stringWithUTF8String:", req.TargetURL)
		selector := "URLWithString:"
		if filepath.IsAbs(req.TargetURL) {
			selector = "fileURLWithPath:"
		}
		target := avSend[objc.ID](objc.ID(objc.GetClass("NSURL")), selector, text)
		if target == 0 {
			return
		}
		p.item = avSend[objc.ID](avSend[objc.ID](objc.ID(objc.GetClass("AVPlayerItem")), "alloc"), "initWithURL:", target)
		if p.item == 0 {
			return
		}
		// 高倍速（>2x）下使用 TimeDomain 保持清晰人声，关闭音调校正时使用 Varispeed。
		pitchAlgo := avExtrasRuntime.pitchVarispeed
		if req.Settings.AudioPitchCorrection {
			pitchAlgo = avExtrasRuntime.pitchTimeDomain
		}
		if pitchAlgo != 0 {
			avSend[struct{}](p.item, "setAudioTimePitchAlgorithm:", pitchAlgo)
		}
		if req.Settings.AVForwardBufferSec > 0 {
			bufSec := float64(clampInt(req.Settings.AVForwardBufferSec, 5, 300))
			avSend[struct{}](p.item, "setPreferredForwardBufferDuration:", bufSec)
		}
		p.player = avSend[objc.ID](avSend[objc.ID](objc.ID(objc.GetClass("AVPlayer")), "alloc"), "initWithPlayerItem:", p.item)
		if p.player != 0 {
			// 按用户设置控制 macOS 原生 AirPlay 2 隔空播放输出。
			avSend[struct{}](p.player, "setAllowsExternalPlayback:", req.Settings.AVAllowAirPlay)
			if req.Settings.RememberVolume {
				avSend[struct{}](p.player, "setVolume:", float32(clampInt(req.Settings.LastVolume, 0, 100))/100)
				avSend[struct{}](p.player, "setMuted:", req.Settings.LastMuted)
			}
		}
	})
	if p.player == 0 {
		p.close()
		return nil, errors.New("无法创建 AVPlayer 播放实例")
	}
	return p, nil
}

// prepareState 返回 AVPlayerItem 的异步装载结果，并按 AVFoundation 错误分类。
func (p *darwinAVPlayer) prepareState() (ready bool, err error) {
	onAVMain(func() {
		if p.useAccessLogSpeed {
			p.sampleAccessLogSpeed()
		}
		status := avSend[int](p.item, "status")
		if status == 2 {
			err = avItemError(avSend[objc.ID](p.item, "error"))
		} else if avSend[int](p.player, "status") == 2 {
			err = avItemError(avSend[objc.ID](p.player, "error"))
		}
		ready = status == 1
	})
	return ready, err
}

// avItemError 保留兼容性错误与普通加载错误的区别，避免把签名 URL 写进日志或界面。
func avItemError(nativeError objc.ID) error {
	code := avSend[int](nativeError, "code")
	domain := avSend[objc.ID](nativeError, "domain")
	name := avSend[string](domain, "UTF8String")
	if name == "AVFoundationErrorDomain" {
		switch code {
		case -11821, -11822, -11828, -11833, -11838, -11855:
			return fmt.Errorf("%w（%d）", errAVPlayerUnsupported, code)
		}
	}
	return fmt.Errorf("AVPlayer 无法加载片源（错误码 %d）", code)
}

// attachAndStart 将 AVPlayerLayer 挂在透明 WKWebView 底部，复用主窗口的布局和全屏。
func (p *darwinAVPlayer) attachAndStart() error {
	onAVMain(func() {
		content := avSend[objc.ID](p.window, "contentView")
		if content == 0 {
			return
		}
		frame := avSend[nsRect](content, "bounds")
		view := avSend[objc.ID](avSend[objc.ID](objc.ID(avRuntime.viewClass), "alloc"), "initWithFrame:", frame)
		if view == 0 {
			return
		}
		layer := avSend[objc.ID](objc.ID(objc.GetClass("AVPlayerLayer")), "playerLayerWithPlayer:", p.player)
		if layer == 0 {
			avSend[struct{}](view, "release")
			return
		}
		// AppKit 管理 backing layer，播放变换仅作用于自行管理的视频容器。
		avSend[struct{}](view, "setWantsLayer:", true)
		backing := avSend[objc.ID](view, "layer")
		if backing == 0 {
			avSend[struct{}](view, "release")
			return
		}
		black := avSend[objc.ID](objc.ID(objc.GetClass("NSColor")), "blackColor")
		avSend[struct{}](layer, "setBackgroundColor:", avSend[uintptr](black, "CGColor"))
		container := avSend[objc.ID](objc.ID(objc.GetClass("CALayer")), "layer")
		avSend[struct{}](container, "setAutoresizingMask:", uint32(avLayerSizeMask))
		avSend[struct{}](backing, "addSublayer:", container)
		avSend[struct{}](container, "addSublayer:", layer)
		avSend[struct{}](view, "setAutoresizingMask:", nsViewWidthSizable|nsViewHeightSizable)
		avSend[struct{}](content, "addSubview:positioned:relativeTo:", view, nsWindowBelow, objc.ID(0))
		p.view, p.layer, p.videoContainer = view, layer, container
		p.applyAspectModeLocked()
		p.applyTransformLocked()
		p.syncMetalFXLocked()
		p.initPiPLocked()
		p.observeEnd()
		p.loadSubtitleGroup()
		p.loadAudioGroupLocked()
		if p.streamTimeline != nil || (p.startSec > 0 && !math.IsInf(p.startSec, 0)) {
			p.startingSeek = true
			p.seek(p.startSec, 0.1)
		} else {
			p.applyRate()
		}
	})
	if p.view == 0 {
		return errors.New("无法挂载 AVPlayerLayer 视频层")
	}
	return nil
}

// observeEnd 订阅精确的播完和播放失败事件，直播与缓冲状态由播放器快照读取。
func (p *darwinAVPlayer) observeEnd() {
	p.center = avSend[objc.ID](objc.ID(objc.GetClass("NSNotificationCenter")), "defaultCenter")
	for i, notice := range []objc.ID{avRuntime.endNotice, avRuntime.failedNotice} {
		flag := &p.ended
		if i == 1 {
			flag = &p.failed
		}
		block := objc.NewBlock(func(_ objc.Block, _ objc.ID) { flag.Store(true) })
		p.observers[i] = avSend[objc.ID](p.center, "addObserverForName:object:queue:usingBlock:", notice, p.item, objc.ID(0), block)
		block.Release()
	}
}

// seconds 把无效、未知或无限时长（例如直播）归一化为前端可序列化的零值。
func (t avTime) seconds() float64 {
	if t.flags&1 == 0 || t.flags&28 != 0 || t.scale <= 0 {
		return 0
	}
	return float64(t.value) / float64(t.scale)
}

// snapshot 读取原生进度。首次续播跳转完成后，才开始出画和上报进度。
func (p *darwinAVPlayer) snapshot() (s nativePlaybackSnapshot) {
	onAVMain(func() {
		if p.player == 0 {
			return
		}
		if p.view != 0 && (p.rotateDeg != 0 || p.mirror) {
			vb := avSend[nsRect](p.view, "bounds")
			if vb != p.lastViewBounds {
				p.applyTransformLocked()
			}
		}
		if pending := p.pendingSeek; pending != nil {
			if result := pending.result.Load(); result != 0 {
				s.seeked = result > 0
				p.pendingSeek = nil
				if p.startingSeek {
					p.startingSeek = false
					p.startupMayPlayImmediately = s.seeked && p.streamTimeline != nil
				}
				p.resumeAfterSeek(pending)
			}
		}
		if p.pendingSeek != nil {
			// 异步跳转尚未完成前保持上报目标时间，防止界面进度条短暂弹回旧位置。
			s.position = p.pendingSeek.target
		} else {
			s.position = avSend[avTime](p.player, "currentTime").seconds()
		}
		s.duration = avSend[avTime](p.item, "duration").seconds()
		s.ready = !p.startingSeek && avSend[bool](p.layer, "isReadyForDisplay")
		s.nativeControlState = p.controlState()
		size := avSend[nsSize](p.item, "presentationSize")
		s.width, s.height = int(size.Width), int(size.Height)
		s.cacheEnd = p.loadedRangeEnd(s.position)
		status := avSend[int](p.player, "timeControlStatus")
		p.startBufferedResume(s.ready, s.cacheEnd-s.position, status)
		status = avSend[int](p.player, "timeControlStatus")
		s.buffering = !p.paused && (p.pendingSeek != nil || status == 1)
		if p.useAccessLogSpeed {
			s.cacheSpeedBytes = p.sampleAccessLogSpeed()
		}
		s.ended = p.ended.Load()
		s.failed = p.failed.Load() || avSend[int](p.item, "status") == 2 || avSend[int](p.player, "status") == 2
		if timeline := p.streamTimeline; timeline != nil {
			s.position += timeline.origin
			if s.cacheEnd > 0 {
				s.cacheEnd += timeline.origin
			}
			s.duration = timeline.duration
			s.failed = s.failed || timeline.failed()
		}
		s.tracks = p.subtitleSnapshot()
		s.audioTracks = p.audioSnapshotLocked()
		s.stats = p.sampleMediaStatsLocked()
		s.chapters = p.readAssetChaptersLocked()
		s.pipActive = p.pipActiveLocked()
	})
	return s
}

// startBufferedResume 在续播已经出帧且 AVPlayer 自己读入足够数据时，跳过首次自动等待。
// 只尝试一次，后续缓冲继续交由 AVPlayer 管理。
func (p *darwinAVPlayer) startBufferedResume(ready bool, buffered float64, status int) {
	if !p.startupMayPlayImmediately {
		return
	}
	if p.paused || p.pendingSeek != nil || status == 2 {
		p.startupMayPlayImmediately = false
		return
	}
	if !ready || status != 1 || buffered < max(2, 1.5*p.speed) {
		return
	}
	p.startupMayPlayImmediately = false
	avSend[struct{}](p.player, "playImmediatelyAtRate:", float32(p.speed))
}

// networkSpeed 返回直连远端流当前的平滑拉流速度（bytes/s），供起播阶段无锁读取。
func (p *darwinAVPlayer) networkSpeed() int64 {
	if !p.useAccessLogSpeed {
		return 0
	}
	return p.speedMeter.SpeedBytes(time.Now())
}

// sampleAccessLogSpeed 仅对直连远端 HTTP/HLS 读取 AVPlayerItemAccessLog 真实累计传输字节。
func (p *darwinAVPlayer) sampleAccessLogSpeed() int64 {
	if !p.useAccessLogSpeed || p.item == 0 {
		return 0
	}
	accessLog := avSend[objc.ID](p.item, "accessLog")
	var totalBytes int64
	if accessLog != 0 {
		events := avSend[objc.ID](accessLog, "events")
		if events != 0 {
			for i, count := uintptr(0), avSend[uintptr](events, "count"); i < count; i++ {
				ev := avSend[objc.ID](events, "objectAtIndex:", i)
				if ev == 0 {
					continue
				}
				if transferred := avSend[int64](ev, "numberOfBytesTransferred"); transferred > 0 {
					totalBytes += transferred
				}
			}
		}
	}
	return p.speedMeter.UpdateTotal(time.Now(), totalBytes)
}

// loadedRangeEnd 返回播放头所在连续缓冲区的结束位置，避免把不相邻的分片算进缓冲条。
func (p *darwinAVPlayer) loadedRangeEnd(position float64) float64 {
	ranges := avSend[objc.ID](p.item, "loadedTimeRanges")
	for i, count := uintptr(0), avSend[uintptr](ranges, "count"); i < count; i++ {
		item := avSend[objc.ID](ranges, "objectAtIndex:", i)
		span := avSend[avTimeRange](item, "CMTimeRangeValue")
		start := span.start.seconds()
		end := start + span.duration.seconds()
		if position >= start && position <= end {
			return end
		}
	}
	return 0
}

// control 在主线程执行播放操作，实例释放后拒绝迟到的命令。
func (p *darwinAVPlayer) control(op nativePlayerControl, value float64) (state nativeControlState, err error) {
	onAVMain(func() {
		if p.player == 0 {
			err = errors.New("AVPlayer 播放已结束")
			return
		}
		switch op {
		case nativeTogglePause:
			p.paused = !p.paused
			p.applyRate()
		case nativeSetPaused:
			p.paused = value != 0
			p.applyRate()
		case nativeSeek:
			if p.streamTimeline != nil {
				value -= p.streamTimeline.origin
			}
			p.seek(value, 0.1)
		case nativeSeekRelative:
			position := avSend[avTime](p.player, "currentTime").seconds()
			if p.pendingSeek != nil && p.pendingSeek.result.Load() == 0 {
				position = p.pendingSeek.target
			}
			// 固定步长跳转允许系统就近定位，留出比进度条拖动更大的关键帧容差。
			p.seek(position+value, min(0.5, math.Abs(value)/4))
		case nativeSetVolume:
			avSend[struct{}](p.player, "setVolume:", float32(clampInt(int(value), 0, 100))/100)
		case nativeToggleMute:
			avSend[struct{}](p.player, "setMuted:", !avSend[bool](p.player, "isMuted"))
		case nativeSetSpeed:
			p.speed = value
			p.applyRate()
		}
		p.controlRevision++
		state = p.controlState()
	})
	return state, err
}

// controlState 读取当前控制值，命令返回时可直接同步到前端和记忆音量。
func (p *darwinAVPlayer) controlState() nativeControlState {
	return nativeControlState{
		revision: p.controlRevision,
		speed:    p.speed,
		paused:   p.paused,
		volume:   int(math.Round(float64(avSend[float32](p.player, "volume")) * 100)),
		muted:    avSend[bool](p.player, "isMuted"),
	}
}

// applyRate 保留用户设定的倍速，暂停和系统等待缓冲期间仍使用独立的暂停意图。
func (p *darwinAVPlayer) applyRate() {
	if p.paused || p.startingSeek {
		avSend[struct{}](p.player, "pause")
		return
	}
	avSend[struct{}](p.player, "setRate:", float32(p.speed))
}

// resumeAfterSeek 在主线程恢复最新跳转；已有足够连续缓冲时可直接播放。
func (p *darwinAVPlayer) resumeAfterSeek(pending *avSeek) {
	if pending.resumed {
		return
	}
	pending.resumed = true
	if !p.paused && !pending.startup && pending.result.Load() > 0 {
		position := avSend[avTime](p.player, "currentTime").seconds()
		if p.loadedRangeEnd(position)-position >= max(2, 1.5*p.speed) {
			avSend[struct{}](p.player, "playImmediatelyAtRate:", float32(p.speed))
			return
		}
	}
	p.applyRate()
}

// seek 按指定容差异步定位，完成后在主线程立即恢复播放，不等待下一次状态轮询。
func (p *darwinAVPlayer) seek(sec, toleranceSec float64) {
	sec = max(0, sec)
	if duration := avSend[avTime](p.item, "duration").seconds(); duration > 0 {
		sec = min(sec, duration)
	}
	// 保证未知时长的直播也不会将超出 CMTime 表示范围的跳转值传给系统。
	sec = min(sec, float64(1<<50))
	// 跳转发起瞬间暂停底层输出，防止目标帧尚未就绪前旧画面和音频继续播放拖尾。
	if !p.paused {
		avSend[struct{}](p.player, "pause")
	}
	pending := &avSeek{target: sec, startup: p.startingSeek}
	p.pendingSeek = pending
	block := objc.NewBlock(func(_ objc.Block, finished bool) {
		if finished {
			pending.result.Store(1)
			if !pending.startup {
				// 回调线程不直接访问 AVPlayer；排队后再检查跳转是否已被替换。
				go onAVMain(func() {
					if p.player != 0 && p.pendingSeek == pending {
						p.resumeAfterSeek(pending)
					}
				})
			}
		} else {
			pending.result.Store(-1)
		}
	})
	defer block.Release()
	at := avTime{value: int64(math.Round(sec * 1000)), scale: 1000, flags: 1}
	tolerance := avTime{value: int64(math.Round(toleranceSec * 1000)), scale: 1000, flags: 1}
	avSend[struct{}](p.player, "seekToTime:toleranceBefore:toleranceAfter:completionHandler:", at, tolerance, tolerance, block)
}

// close 取消原生回调并释放所有持有的对象，兼容未挂载即被取消的起播。
func (p *darwinAVPlayer) close() {
	onAVMain(func() {
		p.destroyMetalFXLocked()
		p.replaceSubtitleOverlay(nil)
		p.closeSubtitleGroup()
		p.closeAudioGroupLocked()
		p.releasePiPLocked()
		p.releaseVideoOutputLocked()
		for i, observer := range p.observers {
			if observer != 0 {
				avSend[struct{}](p.center, "removeObserver:", observer)
				p.observers[i] = 0
			}
		}
		if p.player != 0 {
			avSend[struct{}](p.player, "pause")
			avSend[struct{}](p.item, "cancelPendingSeeks")
			avSend[struct{}](p.player, "replaceCurrentItemWithPlayerItem:", objc.ID(0))
		}
		if p.view != 0 {
			avSend[struct{}](p.layer, "setPlayer:", objc.ID(0))
			avSend[struct{}](p.layer, "removeFromSuperlayer")
			avSend[struct{}](p.view, "removeFromSuperview")
			avSend[struct{}](p.view, "release")
			p.view, p.layer, p.videoContainer = 0, 0, 0
		}
		avSend[struct{}](p.player, "release")
		avSend[struct{}](p.item, "release")
		p.player, p.item = 0, 0
	})
}
