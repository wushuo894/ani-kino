package player

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/wushuo894/ani-kino/internal/logger"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/paths"
)

const (
	mpvEventNone            = 0
	mpvEventShutdown        = 1
	mpvEventLogMessage      = 2
	mpvEventEndFile         = 7
	mpvEventFileLoaded      = 8
	mpvEventVideoReconfig   = 17
	mpvEventSeek            = 20
	mpvEventPlaybackRestart = 21

	mpvEndFileReasonError = 4
	mpvEndFileReasonEOF   = 0 // 仅正常到达文件末尾 EOF 才判定为自然播完
)

type mpvEndFileData struct {
	Reason int32
	Error  int32
}

type mpvEvent struct {
	EventID       int32
	Error         int32
	ReplyUserdata uint64
	Data          unsafe.Pointer
}

// mpvLogMessage 对应 libmpv 的 mpv_event_log_message，字符串只在本次事件内有效。
type mpvLogMessage struct {
	Prefix *byte
	Level  *byte
	Text   *byte
}

type libmpvAPI struct {
	handle             uintptr
	libPath            string
	clientAPIVersion   func() uint64
	create             func() uintptr
	initialize         func(ctx uintptr) int32
	setOptionString    func(ctx uintptr, name, data string) int32
	setPropertyString  func(ctx uintptr, name, data string) int32
	commandString      func(ctx uintptr, args string) int32
	getPropertyString  func(ctx uintptr, name string) *byte
	free               func(data *byte)
	waitEvent          func(ctx uintptr, timeout float64) *mpvEvent
	requestLogMessages func(ctx uintptr, level string) int32
	terminateDestroy   func(ctx uintptr)
}

// PlayRequest 描述一次单窗口同进程内嵌播放请求。
type PlayRequest struct {
	Session          uint64 // 自动连播沿用原会话，手动起播和停止使旧会话失效。
	OnStarted        func() // 注册成功后、启动事件循环前写入初始记录。
	Title            string
	SourceID         string
	SourceType       string // 用于记录起播来源类型，不包含地址或凭据。
	ItemID           string
	EpisodeID        string
	TargetURL        string                // 本地文件路径或直链 URL
	FormatHint       string                // 代理入口省略文件名时保留原始容器扩展名。
	Subtitles        []model.SubtitleTrack // 外挂字幕列表（保留标题与语言元数据）
	TrackSelection   *model.PlaybackTrackSelection
	TrackVersion     model.PlaybackTrackVersion
	Markers          []model.EpisodeMarker // 服务端片头/片尾跳过时间段（Plex Marker / Intro Skipper）
	DanmakuCount     int                   // 本地弹幕条数（可选）
	DanmakuVersion   int64                 // 初始弹幕版本号（可选）
	StartSec         float64
	PresetID         string
	Settings         model.AppSettings
	WindowHandle     uintptr // 主窗口原生句柄（macOS NSWindow* / Windows HWND）
	WillAutoPlayNext bool    // 自然播完后是否即将自动衔接下一集（避免过渡期间轮询误关播放页）
	OnProgress       func(posSec, durSec float64)
	OnPlaybackSample func(PlaybackSample)
	OnFinished       func(posSec, durSec float64, naturalEnd, streamFailed bool)
	OnStreamFailure  func(posSec float64)

	startPaused    bool
	startSubtitle  string
	captionHandoff *captionHandoff
	streamTimeline *mkvLivePlayback
}

// PlaybackSample 是当前片源的进度及播放状态，Seeked 表示本次跳转已经完成。
type PlaybackSample struct {
	PositionSec float64
	DurationSec float64
	Paused      bool
	Seeked      bool
}

// Manager 管理单窗口原生播放会话及 libmpv 运行资源。
type Manager struct {
	runtimeDir       string
	shaderDir        string
	fontDir          string
	cacheDir         string
	logDir                string
	mountPlaybackHLS      func(dir string) (url string, unmount func())
	playbackSpeedProvider func() int64
	startingSpeed         func() int64 // 起播准备阶段实时网速来源，受 mu 保护。
	startupStage          string       // 起播准备阶段文案，受 mu 保护。
	startupProgress       int          // 起播准备阶段百分比（0~100），受 mu 保护。
	hasPendingSeek        bool         // 同内核重定位跳转进行中标记，受 mu 保护。
	pendingSeekSeq        uint64       // 连续点击进度条时用于取消并让位给最新跳转，受 mu 保护。
	pendingSeekTarget     float64
	pendingSeekDuration   float64
	pendingSeekPaused     bool    // 记录跳转前用户真实的暂停意图，避免跳转中途暂停旧实例后丢失播放态。
	nativeSubDelay        float64 // AVPlayer 字幕时间轴偏移（秒），受 mu 保护。
	nativeABLoopA         float64 // AVPlayer A-B 循环起点（-1 表示未设置），受 mu 保护。
	nativeABLoopB         float64 // AVPlayer A-B 循环终点（-1 表示未设置），受 mu 保护。

	starting       chan struct{}      // 起播完成或已清理尚未注册的资源，受 mu 保护。
	cancelStarting context.CancelFunc // 停止或切集时取消起播准备，受 mu 保护。
	windowClosing  bool               // 关闭窗口期间阻止新的原生视频层挂载，受 mu 保护。

	session                uint64     // 受 mu 保护，与实例注册、停止操作同步。
	playMu                 sync.Mutex // 串行化 Play 生命周期，杜绝并发起播导致渲染层重叠
	mu                     sync.Mutex
	ctxMu                  sync.RWMutex // 保护 activeCtx 并发读写与销毁，杜绝悬空指针崩溃
	api                    *libmpvAPI
	activeCtx              uintptr
	activeNative           *nativePlayback
	activeSurface          *embeddedSurface
	activeDone             chan struct{}
	activeLoadGen          uint64      // 同一 mpv_handle 内每次 loadfile 递增的世代号（用于复用切集防串集）
	seekSerial             uint64      // 已完成跳转的序号，受 mu 保护。
	subtitleRevision       uint64      // 外挂文本字幕版本，受 mu 保护。
	readyLoadGen           uint64      // 已收到起播完成事件的媒体世代
	activeReq              PlayRequest // 当前世代对应的播放请求
	activeReqFinished      bool        // 当前世代 OnFinished 是否已执行，防止重复上报
	activeWindowHandle     uintptr
	activeCacheMode        string
	activeAudioPassthrough bool
	activeDemuxerCacheMB   int
	stoppedManually        bool
	playing                bool
	currentTitle           string
	currentPreset          string
	currentVideoOpts       model.VideoQualityOptions
	anime4kShaderList      string // 当前选中的着色器，可在 4K 片源播放期间保留。
	activeAnime4KShaders   string // 当前实际写入 libmpv 的着色器。
	currentSubOpts         model.SubtitleStyleOptions
	currentSourceID        string
	currentItemID          string
	currentEpisodeID       string
	danmakuLoaded          bool
	danmakuVisible         bool
	danmakuCount           int
	danmakuStatus          string
	danmakuVersion         int64
	danmakuMatch           *model.DanmakuMatchInfo
	handoffDanmakuToken    <-chan struct{}
	currentMarkers         []model.EpisodeMarker
	secondarySubID         int
	seekStepSec            int
	holdSpeed              float64
	screenshotFmt          string
	screenshotSub          bool
	transitioning          bool // 自动连播切集过渡态：保持 GetPlaybackState.Active=true，避免前端误关播放页
	userPickedSub          atomic.Bool

	downloading   bool
	downloadStage string
	downloadPct   int
	downloadErr   string
	cancelDL      context.CancelFunc

	// 播放态低频属性缓存（按 session + loadGen 自动随切集/停止失效，减少 500ms 轮询时的 FFI 与 JSON 反序列化开销）
	stateCacheSession uint64
	stateCacheLoadGen uint64
	cachedMediaInfoAt time.Time
	cachedVideoCodec  string
	cachedHwdec       string
	cachedWidth       int
	cachedHeight      int
	cachedFPS         float64
	cachedColorInfo   string
	cachedAudioInfo   string
	cachedTracksAt    time.Time
	cachedTrackCount  int
	cachedTrackAID    int
	cachedTrackSID    int
	cachedTrackSecSID int
	cachedTracks      []model.PlayerTrack
	cachedChaptersAt  time.Time
	cachedChapters    []model.PlayerChapter
}

// NewManager 创建播放器管理器。
func NewManager(runtimeDir, shaderDir, fontDir, cacheDir, logDir string) *Manager {
	if runtimeDir != "" {
		SetBundledFFmpegDir(filepath.Join(runtimeDir, "ffmpeg"))
	}
	if cacheDir != "" {
		go cleanStaleMKVTempDirs(cacheDir)
	}
	return &Manager{
		runtimeDir:    runtimeDir,
		shaderDir:     shaderDir,
		fontDir:       fontDir,
		cacheDir:      cacheDir,
		logDir:        logDir,
		currentPreset: "anime4k",
		nativeABLoopA: -1,
		nativeABLoopB: -1,
	}
}

// Status 返回当前 libmpv 动态库、着色器与播放状态快照。
func (m *Manager) Status(customPath string) model.PlayerRuntimeStatus {
	m.mu.Lock()
	defer m.mu.Unlock()

	libPath := m.discoverLibmpv(customPath)
	version := ""
	ready := libPath != ""
	if ready {
		if m.api != nil && m.api.libPath == libPath && m.api.clientAPIVersion != nil {
			v := m.api.clientAPIVersion()
			version = fmt.Sprintf("libmpv %d.%d", v>>16, v&0xffff)
		} else {
			version = "libmpv 内嵌内核"
		}
	}
	shaderCount := CountInstalledShaders(m.shaderDir)
	ffmpegPath := FindFFmpegBinary()
	ffprobePath := FindFFprobeBinary()
	ffmpegReady := ffmpegPath != "" && ffprobePath != ""
	bundledDir := filepath.Join(m.runtimeDir, "ffmpeg")
	ffmpegBundled := ffmpegPath != "" && strings.HasPrefix(filepath.Clean(ffmpegPath), filepath.Clean(bundledDir)+string(filepath.Separator))
	libassReady := AVPlayerAvailable() && canRenderASS(m.findSubtitleRenderer(customPath))

	return model.PlayerRuntimeStatus{
		AVPlayerAvailable: AVPlayerAvailable(),
		ActiveEngine:      m.activeEngineLocked(),
		LibmpvReady:       ready,
		LibmpvPath:        libPath,
		LibmpvVersion:     version,
		FFmpegReady:       ffmpegReady,
		FFmpegPath:        ffmpegPath,
		FFmpegBundled:     ffmpegBundled,
		LibassReady:       libassReady,
		ShadersReady:      shaderCount > 0,
		ShaderCount:       shaderCount,
		FontReady:         HasFallbackFont(m.fontDir),
		Downloading:       m.downloading,
		DownloadStage:     m.downloadStage,
		DownloadProgress:  m.downloadPct,
		DownloadError:     m.downloadErr,
		Playing:           m.playing,
		CurrentTitle:      m.currentTitle,
		CurrentPreset:     m.currentPreset,
	}
}

// DownloadAssets 一键下载应用内置同进程 libmpv 动态库、FFmpeg 媒体组件、Anime4K 超分着色器包与思源黑体兜底字体。
func (m *Manager) DownloadAssets() error {
	return m.startAssetDownload(true)
}

// DownloadAVPlayerAssets 专为 AVPlayer 模式一键补齐 FFmpeg/ffprobe 媒体组件与思源黑体兜底字体，不冗余下载 libmpv 与着色器。
func (m *Manager) DownloadAVPlayerAssets() error {
	return m.startAssetDownload(false)
}

func (m *Manager) startAssetDownload(includeMPV bool) error {
	m.mu.Lock()
	if m.downloading {
		m.mu.Unlock()
		return errors.New("已有下载任务正在进行")
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.downloading = true
	m.downloadStage = "正在准备下载..."
	m.downloadPct = 0
	m.downloadErr = ""
	m.cancelDL = cancel
	m.mu.Unlock()

	go func() {
		defer func() {
			m.mu.Lock()
			m.downloading = false
			m.cancelDL = nil
			m.mu.Unlock()
		}()

		if includeMPV && m.discoverLibmpv("") == "" {
			if err := DownloadMPVRuntime(ctx, m.runtimeDir, func(stage string, pct int) {
				m.mu.Lock()
				m.downloadStage = stage
				m.downloadPct = pct * 45 / 100
				m.mu.Unlock()
			}); err != nil {
				m.mu.Lock()
				m.downloadErr = err.Error()
				m.mu.Unlock()
				return
			}
			if m.discoverLibmpv("") == "" {
				m.mu.Lock()
				m.downloadErr = "安装完成后仍未检测到 libmpv 动态库，请确认系统已安装 libmpv2 或在设置中手动指定 libmpv.so 路径"
				m.mu.Unlock()
				return
			}
		}

		if FindFFmpegBinary() == "" || FindFFprobeBinary() == "" {
			basePct, spanPct := 45, 25
			if !includeMPV {
				basePct, spanPct = 5, 75
			}
			if err := DownloadFFmpeg(ctx, m.runtimeDir, func(stage string, pct int) {
				m.mu.Lock()
				m.downloadStage = stage
				m.downloadPct = basePct + pct*spanPct/100
				m.mu.Unlock()
			}); err != nil {
				m.mu.Lock()
				m.downloadErr = err.Error()
				m.mu.Unlock()
				return
			}
		}

		if includeMPV && CountInstalledShaders(m.shaderDir) == 0 {
			if _, err := DownloadShaders(ctx, m.shaderDir, func(stage string, pct int) {
				m.mu.Lock()
				m.downloadStage = stage
				m.downloadPct = 70 + pct*15/100
				m.mu.Unlock()
			}); err != nil {
				m.mu.Lock()
				m.downloadErr = err.Error()
				m.mu.Unlock()
				return
			}
		}

		if !HasFallbackFont(m.fontDir) {
			basePct, spanPct := 85, 15
			if !includeMPV {
				basePct, spanPct = 80, 20
			}
			if err := DownloadFallbackFont(ctx, m.fontDir, func(stage string, pct int) {
				m.mu.Lock()
				m.downloadStage = stage
				m.downloadPct = basePct + pct*spanPct/100
				m.mu.Unlock()
			}); err != nil {
				m.mu.Lock()
				m.downloadErr = err.Error()
				m.mu.Unlock()
				return
			}
		}

		m.mu.Lock()
		if includeMPV {
			m.downloadStage = "libmpv 内核、FFmpeg、超分着色器与兜底字体已全部就绪"
		} else {
			m.downloadStage = "FFmpeg 媒体组件与兜底字体已全部就绪"
		}
		m.downloadPct = 100
		m.mu.Unlock()
	}()
	return nil
}

// CancelDownload 取消正在进行的下载任务。
func (m *Manager) CancelDownload() {
	m.mu.Lock()
	cancel := m.cancelDL
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// ClearDownloadedAssets 删除应用内置下载的 libmpv 动态库、超分着色器与兜底字体。
func (m *Manager) ClearDownloadedAssets() error {
	m.CancelDownload()
	if err := m.Stop(); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.downloading {
		return errors.New("正在下载中，请稍候再试")
	}

	for _, name := range []string{"libmpv", "ffmpeg", "mpv.app", "mpv", "mpv.exe", "mpv.tar.gz", "build-details.md", "anikino.lua"} {
		_ = os.RemoveAll(filepath.Join(m.runtimeDir, name))
	}
	if entries, err := os.ReadDir(m.shaderDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				_ = os.Remove(filepath.Join(m.shaderDir, e.Name()))
			}
		}
	}
	if entries, err := os.ReadDir(m.fontDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() && isFontFileName(e.Name()) {
				_ = os.Remove(filepath.Join(m.fontDir, e.Name()))
			}
		}
	}

	m.downloadStage = ""
	m.downloadPct = 0
	m.downloadErr = ""
	return nil
}

// GetAssetGuide 返回当前平台的播放内核、超分着色器与兜底字体手动下载指引。
func (m *Manager) GetAssetGuide() model.PlayerAssetGuide {
	return GetAssetGuide(m.runtimeDir)
}

// ImportLibmpv 导入用户手动下载的 libmpv 压缩包或动态库文件。
func (m *Manager) ImportLibmpv(filePath string) (string, error) {
	m.mu.Lock()
	if m.downloading {
		m.mu.Unlock()
		return "", errors.New("正在下载中，请稍候再试")
	}
	m.mu.Unlock()

	if err := ImportMPVRuntime(filePath, m.runtimeDir); err != nil {
		return "", err
	}
	libPath := m.discoverLibmpv("")
	if libPath == "" {
		return "", errors.New("导入完成但未在安装包中检测到适配当前平台的 libmpv 动态库，请核对文件架构与平台是否匹配")
	}
	return libPath, nil
}

// ImportShaders 导入用户手动下载的 Anime4K 压缩包或 GLSL 着色器文件。
func (m *Manager) ImportShaders(filePaths []string) (int, error) {
	return ImportShaders(filePaths, m.shaderDir)
}

// ImportFallbackFont 导入用户手动下载的兜底字幕字体文件。
func (m *Manager) ImportFallbackFont(filePath string) (string, error) {
	return ImportFallbackFont(filePath, m.fontDir)
}

// Preload 在后台空闲时静默预加载 libmpv 动态库，消除首次点击播放时的 dlopen 冷启动耗时。
func (m *Manager) Preload(customPath string) {
	if m.discoverLibmpv(customPath) == "" {
		return
	}
	if api, err := m.ensureLoaded(customPath); err == nil && api != nil {
		log.Printf("[AniKino][Player] 已后台预加载 libmpv：%s", api.libPath)
	}
}

// logPlaybackConfiguration 记录实际交给播放器的选项，仅用类别描述媒体路径和代理。
func logPlaybackConfiguration(req PlayRequest, presetID string, video model.VideoQualityOptions) {
	transport := "file-or-device"
	if strings.HasPrefix(req.TargetURL, "http://") || strings.HasPrefix(req.TargetURL, "https://") {
		transport = "http-direct"
		switch {
		case strings.HasPrefix(req.TargetURL, "http://127.0.0.1:") && strings.Contains(req.TargetURL, "/stream/proxy-range?"):
			transport = "local-range-proxy"
		case strings.HasPrefix(req.TargetURL, "http://127.0.0.1:"):
			transport = "local-http"
		}
	}
	log.Printf("[AniKino][Player] 起播配置：session=%d source=%s sourceType=%q transport=%s preset=%q hwdec=%q anime4k=%q hdrMode=%q deband=%t highQualityScale=%t interpolation=%t cacheMode=%q demuxerCacheMB=%d startSec=%.2f subtitles=%d danmakuCount=%d",
		req.Session, req.SourceID, req.SourceType, transport, presetID, resolveEffectiveHwdec(video.HwdecMode),
		video.Anime4KMode, video.HDRMode, video.Deband, video.HighQualityScale, video.Interpolation,
		req.Settings.CacheMode, req.Settings.DemuxerCacheMB, req.StartSec, len(req.Subtitles), req.DanmakuCount)
}

// Play 在主窗口底部选择内核并启动原生播放。
func (m *Manager) Play(req PlayRequest) error {
	m.playMu.Lock()
	defer m.playMu.Unlock()
	return m.playLocked(req)
}

// playLocked 准备并注册播放，调用方持有 playMu，以便字幕兼容切换沿用同一会话。
func (m *Manager) playLocked(req PlayRequest) error {
	// 排队期间可能已退出或切换到了其他播放请求。
	m.mu.Lock()
	if m.windowClosing || m.session != req.Session {
		m.mu.Unlock()
		return context.Canceled
	}
	m.starting = make(chan struct{})
	startCtx, cancel := context.WithCancel(context.Background())
	m.cancelStarting = cancel
	if !m.hasPendingSeek {
		m.startupStage = "正在连接播放源"
		m.startupProgress = 10
	}
	m.mu.Unlock()
	defer func() {
		cancel()
		m.mu.Lock()
		close(m.starting)
		m.starting = nil
		m.cancelStarting = nil
		m.startupStage = ""
		m.startupProgress = 0
		m.mu.Unlock()
	}()

	if handled, err := m.playSelectedAVPlayer(startCtx, req); handled {
		return err
	}
	if !m.IsCurrent(req.Session) {
		return context.Canceled
	}

	preset := ResolvePreset(req.PresetID)
	hwMode := normalizeHwdecMode(req.Settings.HwdecMode)
	hdrMode := model.NormalizeHDRMode(req.Settings.HDRMode, req.Settings.HDRToneMapping)
	videoOpts := model.VideoQualityOptions{
		Anime4KMode:      req.Settings.Anime4KMode,
		Deband:           req.Settings.Deband,
		HDRMode:          hdrMode,
		HDRToneMapping:   hdrMode == model.HDRModeToneMap,
		HighQualityScale: req.Settings.HighQualityScale,
		HwdecMode:        hwMode,
		Interpolation:    req.Settings.Interpolation,
		ICCProfileAuto:   req.Settings.ICCProfileAuto,
		AspectMode:       normalizeAspectMode(req.Settings.AspectMode),
		VideoBrightness:  clampInt(req.Settings.VideoBrightness, -50, 50),
		VideoContrast:    clampInt(req.Settings.VideoContrast, -50, 50),
		VideoSaturation:  clampInt(req.Settings.VideoSaturation, -50, 50),
		VideoGamma:       clampInt(req.Settings.VideoGamma, -50, 50),
	}
	subOpts := model.SubtitleStyleOptions{
		SubScale:       clampFloat(req.Settings.SubScale, 0.5, 2.0, 1.0),
		SubPos:         clampInt(req.Settings.SubPos, 0, 100),
		SubASSOverride: normalizeASSOverride(req.Settings.SubASSOverride),
		SubUseMargins:  req.Settings.SubUseMargins,
	}
	if req.Settings.SubPos == 0 && req.Settings.SubScale == 0 {
		subOpts.SubPos = 100
	}

	api, err := m.ensureLoaded(req.Settings.LibmpvPath)
	if err != nil {
		log.Printf("[AniKino][Player] 加载 libmpv 失败：%v", err)
		return err
	}

	logPlaybackConfiguration(req, preset.ID, videoOpts)

	// 优先尝试复用当前活跃的 mpv_handle 与原生视频视图（切集/自动连播可省去 300~800ms 销毁重建与黑屏闪烁）
	if reused, reuseErr := m.tryReuseActiveInstance(api, req, preset, videoOpts, subOpts); reused {
		return reuseErr
	}

	// 若当前已有播放但无法复用（如缓存模式/音频直通/窗口变化），先等待旧上下文彻底卸载完成
	if err := m.stopAndWait(6 * time.Second); err != nil {
		log.Printf("[AniKino][Player] 等待旧播放实例释放超时：%v", err)
		return err
	}
	if !m.IsCurrent(req.Session) {
		return context.Canceled
	}
	log.Printf("[AniKino][Player] 开始起播：title=%q source=%s hwnd=0x%x", req.Title, req.SourceID, req.WindowHandle)
	log.Printf("[AniKino][Player] 已加载 libmpv：%s", api.libPath)

	m.userPickedSub.Store(req.TrackSelection != nil && req.TrackSelection.SubtitlesOff)

	// Linux 下 GTK 初始化会修改 LC_NUMERIC，需在 mpv_create 前恢复为 "C"
	preparePlatformForMPVCreate()

	ctx := api.create()
	if ctx == 0 {
		log.Printf("[AniKino][Player] mpv_create 返回空句柄（lib=%s）", api.libPath)
		return errors.New("创建 libmpv 实例失败")
	}
	// 平台预处理：Windows 下创建紧贴透明主窗口正下方的 D3D11 视频宿主窗口并返回 wid；
	// macOS / Linux 返回 wid=0，继续走 vo=libmpv Render API 同窗口挂载。
	wid, preSurface, err := prepareEmbeddedSurface(req.WindowHandle)
	if err != nil {
		log.Printf("[AniKino][Player] 准备原生视频宿主失败：%v", err)
		api.terminateDestroy(ctx)
		return err
	}

	m.applyOptions(api, ctx, req, videoOpts, subOpts, wid)

	if code := api.initialize(ctx); code < 0 {
		log.Printf("[AniKino][Player] mpv_initialize 失败（错误码 %d）", code)
		api.terminateDestroy(ctx)
		if preSurface != nil {
			preSurface.Detach()
		}
		return fmt.Errorf("初始化 libmpv 失败（错误码 %d）", code)
	}

	// 由宿主接收日志事件并限制文件大小；禁用原生 log-file 后切集也不会重开或覆盖文件。
	if m.logDir != "" {
		if code := api.requestLogMessages(ctx, "debug"); code < 0 {
			log.Printf("[AniKino][Player] 订阅 libmpv 日志失败（错误码 %d）", code)
		}
	}

	surface := preSurface
	if wid == 0 {
		// 将 libmpv Render API 挂载到 AniKino 主窗口的底层原生 OpenGL 视图（透明 WKWebView/WebKitGTK 正下方）
		surface, err = attachEmbeddedSurface(req.WindowHandle, api.libPath, ctx)
		if err != nil {
			log.Printf("[AniKino][Player] 挂载原生视频视图失败：%v", err)
			api.terminateDestroy(ctx)
			return err
		}
	}

	// 初始化和挂载可能耗时，取消后只销毁本次未发布的实例。
	discard := func() {
		if wid != 0 {
			api.terminateDestroy(ctx)
			surface.Detach()
		} else {
			surface.Detach()
			api.terminateDestroy(ctx)
		}
	}
	if !m.IsCurrent(req.Session) {
		discard()
		return context.Canceled
	}
	if code := api.commandString(ctx, fmt.Sprintf("loadfile %s replace", quoteMPV(req.TargetURL))); code < 0 {
		log.Printf("[AniKino][Player] loadfile 失败（错误码 %d）", code)
		discard()
		return fmt.Errorf("加载视频失败（错误码 %d）", code)
	}

	doneCh := make(chan struct{})
	m.ctxMu.Lock()
	m.mu.Lock()
	// 最后一次校验与发布处于同一个临界区，避免退出与起播交错。
	if m.session != req.Session {
		m.mu.Unlock()
		m.ctxMu.Unlock()
		discard()
		return context.Canceled
	}
	m.activeCtx = ctx
	m.activeSurface = surface
	m.activeDone = doneCh
	m.activeWindowHandle = req.WindowHandle
	m.activeCacheMode = req.Settings.CacheMode
	m.activeAudioPassthrough = req.Settings.AudioPassthrough
	m.activeDemuxerCacheMB = req.Settings.DemuxerCacheMB
	m.activeAnime4KShaders = ""
	m.registerLoadLocked(req, preset.ID, videoOpts, subOpts)
	m.mu.Unlock()
	m.ctxMu.Unlock()

	go m.runEventLoop(api, ctx, surface, wid != 0, doneCh, req)
	if req.OnStarted != nil {
		req.OnStarted()
	}
	return nil
}

// tryReuseActiveInstance 在切集或自动连播时尝试复用活跃的 mpv_handle 与原生视频视图，
// 避免销毁重建上下文与重新编译渲染管线；复用前会同步执行上一集的 OnFinished 确保进度落盘顺序严格不乱。
func (m *Manager) tryReuseActiveInstance(
	api *libmpvAPI,
	req PlayRequest,
	preset model.PlayerPreset,
	videoOpts model.VideoQualityOptions,
	subOpts model.SubtitleStyleOptions,
) (bool, error) {
	m.ctxMu.RLock()
	m.mu.Lock()
	ctx := m.activeCtx
	canReuse := ctx != 0 &&
		m.api != nil &&
		m.api.libPath == api.libPath &&
		(m.playing || m.transitioning) &&
		m.activeWindowHandle == req.WindowHandle &&
		m.activeCacheMode == req.Settings.CacheMode &&
		m.activeAudioPassthrough == req.Settings.AudioPassthrough &&
		m.activeDemuxerCacheMB == req.Settings.DemuxerCacheMB
	if !canReuse {
		m.mu.Unlock()
		m.ctxMu.RUnlock()
		return false, nil
	}

	// 若上一集尚未回调 OnFinished（手动切集场景），先在当前 ctx 上读取最终进度并标记接管，释放锁后同步回调
	var prevFinish func(float64, float64, bool, bool)
	var prevPos, prevDur float64
	if !m.activeReqFinished && m.playing {
		m.activeReqFinished = true
		prevFinish = m.activeReq.OnFinished
		m.mu.Unlock()
		prevPos = readFloatProp(api, ctx, "time-pos")
		prevDur = readFloatProp(api, ctx, "duration")
		m.ctxMu.RUnlock()
	} else {
		m.mu.Unlock()
		m.ctxMu.RUnlock()
	}

	if prevFinish != nil {
		prevFinish(prevPos, prevDur, false, false)
	}
	if !m.IsCurrent(req.Session) {
		return true, context.Canceled
	}

	// 重新持有读锁确认同一实例仍在运行，更新可变属性后无缝 loadfile replace
	m.ctxMu.RLock()
	m.mu.Lock()
	if m.session != req.Session {
		m.mu.Unlock()
		m.ctxMu.RUnlock()
		return true, context.Canceled
	}
	if m.activeCtx != ctx || ctx == 0 {
		// 回调期间旧实例已退出，回退走标准新建流程
		m.mu.Unlock()
		m.ctxMu.RUnlock()
		return false, nil
	}

	prevVideoOpts := m.currentVideoOpts
	prevSubOpts := m.currentSubOpts
	surface := m.activeSurface
	m.mu.Unlock()

	setProp := func(k, v string) {
		_ = api.setPropertyString(ctx, k, v)
	}
	if req.StartSec > 5 {
		setProp("start", fmt.Sprintf("%.1f", req.StartSec))
	} else {
		setProp("start", "none")
	}
	if strings.HasPrefix(req.TargetURL, "http://") || strings.HasPrefix(req.TargetURL, "https://") {
		setProp("force-seekable", "yes")
		setProp("network-timeout", "30")
		setProp("stream-lavf-o", "reconnect=1,reconnect_streamed=1,reconnect_delay_max=5")
		setProp("cache-pause-initial", "no")
		setProp("cache-pause-wait", "0.5")
	}
	// 复用 mpv 时重新按本集语言偏好选轨，避免沿用上一集的音轨 ID。
	setProp("alang", req.Settings.PreferAudioLang)
	setProp("aid", "auto")
	if req.Settings.PreferSubtitleLang != "" && (req.TrackSelection == nil || !req.TrackSelection.SubtitlesOff) {
		setProp("slang", req.Settings.PreferSubtitleLang)
		setProp("sid", "auto")
	} else {
		setProp("sid", "no")
	}
	if len(req.Subtitles) > 0 {
		setProp("sub-auto", "no")
	} else {
		setProp("sub-auto", "fuzzy")
	}
	setProp("secondary-sid", "no")
	setProp("pause", "no")

	// 若画质或字幕外观参数有变化，顺带同步至复用实例
	if videoOpts != prevVideoOpts {
		setProp("hwdec", resolveEffectiveHwdec(videoOpts.HwdecMode))
		applyVideoProperties(videoOpts, runtime.GOOS == "windows", hdrOutputConfigured(surface), setProp)
	}
	if subOpts != prevSubOpts {
		setProp("sub-scale", fmt.Sprintf("%.2f", subOpts.SubScale))
		setProp("sub-pos", strconv.Itoa(subOpts.SubPos))
		setProp("sub-ass-override", subOpts.SubASSOverride)
	}

	m.userPickedSub.Store(req.TrackSelection != nil && req.TrackSelection.SubtitlesOff)

	// 先更新世代与元数据再发 loadfile，确保 runEventLoop 收到旧集 END_FILE 时能精确识别并忽略
	m.mu.Lock()
	if m.session != req.Session || m.activeCtx != ctx {
		m.mu.Unlock()
		m.ctxMu.RUnlock()
		return true, context.Canceled
	}
	// 清除旧集的着色器，等新片源完成起播后再按其分辨率启用。
	if m.activeAnime4KShaders != "" {
		if api.setPropertyString(ctx, "glsl-shaders", "") < 0 {
			m.mu.Unlock()
			m.ctxMu.RUnlock()
			return false, nil
		}
		m.activeAnime4KShaders = ""
	}
	m.registerLoadLocked(req, preset.ID, videoOpts, subOpts)
	m.mu.Unlock()

	code := api.commandString(ctx, fmt.Sprintf("loadfile %s replace", quoteMPV(req.TargetURL)))
	m.ctxMu.RUnlock()
	if code < 0 {
		log.Printf("[AniKino][Player] 复用实例 loadfile 失败（错误码 %d），回退重建", code)
		return false, nil
	}

	log.Printf("[AniKino][Player] 复用活跃 mpv 实例切集成功：title=%q source=%s", req.Title, req.SourceID)
	if req.OnStarted != nil {
		req.OnStarted()
	}
	return true, nil
}

// registerLoadLocked 初始化新片源的可见状态，调用方持有 mu。
func (m *Manager) registerLoadLocked(req PlayRequest, presetID string, videoOpts model.VideoQualityOptions, subOpts model.SubtitleStyleOptions) {
	m.activeLoadGen++
	m.activeReq = req
	m.activeReqFinished = false
	m.stoppedManually = false
	m.playing = true
	m.transitioning = false
	m.hasPendingSeek = false
	m.startupStage = ""
	m.startupProgress = 0
	m.currentTitle = req.Title
	m.currentPreset = presetID
	m.currentVideoOpts = videoOpts
	m.anime4kShaderList = joinShaderPaths(ResolveAnime4KShaders(m.shaderDir, videoOpts.Anime4KMode))
	m.currentSubOpts = subOpts
	m.currentSourceID = req.SourceID
	m.currentItemID = req.ItemID
	m.currentEpisodeID = req.EpisodeID
	m.danmakuLoaded = req.DanmakuCount > 0
	m.danmakuVisible = req.DanmakuCount > 0
	m.danmakuCount = req.DanmakuCount
	m.danmakuVersion = req.DanmakuVersion
	m.danmakuMatch = nil
	if req.DanmakuCount > 0 {
		m.danmakuStatus = "loaded"
	} else {
		m.danmakuStatus = "idle"
	}
	m.handoffDanmakuToken = nil
	if handoff := req.captionHandoff; handoff != nil {
		m.handoffDanmakuToken = handoff.token
		m.danmakuVisible = handoff.visible
		m.danmakuStatus = handoff.status
		m.danmakuMatch = handoff.match
	} else {
		// 非同集重定位（新起播/切集）时重置原生字幕延迟与 A-B 循环点。
		m.nativeSubDelay = 0
		m.nativeABLoopA = -1
		m.nativeABLoopB = -1
	}
	m.currentMarkers = append([]model.EpisodeMarker(nil), req.Markers...)
	m.secondarySubID = 0
	m.seekStepSec = clampInt(req.Settings.SeekStepSec, 1, 60)
	if m.seekStepSec <= 0 {
		m.seekStepSec = 5
	}
	m.holdSpeed = clampFloat(req.Settings.HoldSpeed, 1.5, 8.0, 2.0)
	m.screenshotFmt = normalizeScreenshotFormat(req.Settings.ScreenshotFormat)
	m.screenshotSub = req.Settings.ScreenshotIncludeSub
	m.cachedMediaInfoAt = time.Time{}
	m.cachedTracksAt = time.Time{}
	m.cachedTracks = nil
	m.cachedChaptersAt = time.Time{}
	m.cachedChapters = nil
}

// BeginWindowTransition 通知底层视频视图进入全屏/缩放过渡动画，短暂挂起 OpenGL 重绘以消除主线程争锁卡顿。
func (m *Manager) BeginWindowTransition(maxDur time.Duration) {
	m.mu.Lock()
	surface := m.activeSurface
	m.mu.Unlock()
	if surface != nil {
		surface.BeginTransition(maxDur)
	}
}

// EndWindowTransition 通知底层视频视图过渡动画已结束，立即恢复高清渲染。
func (m *Manager) EndWindowTransition() {
	m.mu.Lock()
	surface := m.activeSurface
	m.mu.Unlock()
	if surface != nil {
		surface.EndTransition()
	}
}

// BeginPlayback 为手动请求分配会话，自动连播不能自行创建新会话。
func (m *Manager) BeginPlayback() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.advanceSessionLocked()
	m.transitioning = m.playing || m.transitioning
	return m.session
}

// CurrentSession 返回当前请求编号，供异步线路验证确认目标视频仍在播放。
func (m *Manager) CurrentSession() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.session
}

// BeginPlaybackIfCurrent 仅在异步验证期间没有新的播放请求时接管播放器。
func (m *Manager) BeginPlaybackIfCurrent(expected uint64) (uint64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.session != expected || !m.playing {
		return 0, false
	}
	m.advanceSessionLocked()
	m.transitioning = true
	return m.session, true
}

// IsCurrent 检查异步请求是否仍属于用户当前选择。
func (m *Manager) IsCurrent(session uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return session == m.session
}

// advanceSessionLocked 使旧会话及其准备中的转封装进程失效，调用方持有 mu。
func (m *Manager) advanceSessionLocked() {
	m.session++
	if m.cancelStarting != nil {
		m.cancelStarting()
	}
}

// EndTransition 仅允许当前请求清理自己的过渡状态。
func (m *Manager) EndTransition(session uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.session == session {
		m.transitioning = false
	}
}

// Stop 同时取消准备中的请求并捕获待停止的实例，避免误停之后的新播放。
func (m *Manager) Stop() error {
	m.mu.Lock()
	m.advanceSessionLocked()
	m.transitioning = false
	done := m.markStoppedLocked()
	m.mu.Unlock()
	return m.waitForStop(done, 6*time.Second)
}

// StopForWindowClose 在窗口仍能处理原生事件时停止播放，并等待在途起播完成清理。
func (m *Manager) StopForWindowClose() error {
	const timeout = 6 * time.Second
	deadline := time.Now().Add(timeout)
	m.mu.Lock()
	m.windowClosing = true
	m.advanceSessionLocked()
	m.transitioning = false
	done, starting := m.markStoppedLocked(), m.starting
	m.mu.Unlock()

	err := m.waitForStop(done, timeout)
	if err == nil && starting != nil {
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		select {
		case <-starting:
		case <-timer.C:
			err = errors.New("等待起播清理超时，请稍后重试")
		}
	}
	if err != nil {
		// 释放失败时保留窗口，允许用户稍后重试关闭。
		m.mu.Lock()
		m.windowClosing = false
		m.mu.Unlock()
	}
	return err
}

// markStoppedLocked 在持有 mu 时标记主动停止，保留结束回调的完成信号。
func (m *Manager) markStoppedLocked() chan struct{} {
	if m.activeNative != nil && !m.stoppedManually {
		close(m.activeNative.stop)
		m.activeNative.captions.cancel()
	}
	if m.activeCtx != 0 || m.activeNative != nil {
		m.stoppedManually = true
	}
	return m.activeDone
}

// stopAndWait 仅停止上一实例，保留正在准备的播放会话。
func (m *Manager) stopAndWait(timeout time.Duration) error {
	m.mu.Lock()
	done := m.markStoppedLocked()
	m.mu.Unlock()
	return m.waitForStop(done, timeout)
}

// waitForStop 让锁等待、原生命令和回调共享时限；超时不会绕过销毁流程。
func (m *Manager) waitForStop(done chan struct{}, timeout time.Duration) error {
	if done == nil {
		return nil
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	// 通过完成通道识别实例，防止迟到的 quit 命中复用相同地址的新句柄。
	quit := func() {
		m.ctxMu.RLock()
		defer m.ctxMu.RUnlock()
		m.mu.Lock()
		api, ctx, same := m.api, m.activeCtx, m.activeDone == done
		m.mu.Unlock()
		if same && ctx != 0 && api != nil {
			_ = api.commandString(ctx, "quit")
		}
	}
	go quit()
	retry := time.NewTimer(2 * time.Second)
	defer retry.Stop()
	for {
		select {
		case <-done:
			return nil
		case <-retry.C:
			go quit()
		case <-timer.C:
			return errors.New("上一播放实例释放超时，请稍后重试")
		}
	}
}

// applyOptions 在初始化前设置播放器和渲染参数。
func (m *Manager) applyOptions(api *libmpvAPI, ctx uintptr, req PlayRequest, opts model.VideoQualityOptions, subOpts model.SubtitleStyleOptions, wid int64) {
	setOpt := func(k, v string) {
		_ = api.setOptionString(ctx, k, v)
	}

	if wid != 0 {
		// Windows 原生 D3D11 wid 模式：满血开启 d3d11va 硬件解码、Anime4K 与 HDR，且避免与透明 WebView2 冲突
		setOpt("vo", "gpu-next")
		setOpt("gpu-api", "d3d11")
		setOpt("wid", strconv.FormatInt(wid, 10))
	} else {
		// macOS / Linux 同进程单窗口内嵌模式：由 libmpv Render API 直接渲染至主窗口底层 OpenGL 视图
		setOpt("vo", "libmpv")
	}
	setOpt("hwdec", resolveEffectiveHwdec(opts.HwdecMode))
	// 启用 idle=yes 以便自动连播/切集直接复用当前 mpv_handle，无需销毁重建渲染管线
	setOpt("idle", "yes")
	setOpt("keep-open", "no")
	setOpt("osc", "no")
	setOpt("osd-bar", "no")
	setOpt("osd-level", "0")
	setOpt("user-agent", model.UserAgent())
	// 显式开启 GPU 着色器与 ICC 3D LUT 磁盘缓存，显著降低二次起播及开启 Anime4K/HDR 时的管线编译耗时
	if m.cacheDir != "" {
		shaderCacheDir := filepath.Join(m.cacheDir, "mpv-shaders")
		if os.MkdirAll(shaderCacheDir, 0o700) == nil {
			setOpt("gpu-shader-cache", "yes")
			setOpt("gpu-shader-cache-dir", shaderCacheDir)
		}
		iccCacheDir := filepath.Join(m.cacheDir, "mpv-icc")
		if os.MkdirAll(iccCacheDir, 0o700) == nil {
			setOpt("icc-cache", "yes")
			setOpt("icc-cache-dir", iccCacheDir)
		}
	}

	// 首次起播与实时热切共用画质属性映射。
	applyVideoProperties(opts, wid != 0, false, setOpt)

	m.mu.Lock()
	m.cachedMediaInfoAt = time.Time{}
	m.mu.Unlock()

	// 音频、倍速与记忆音量
	if req.Settings.AudioNormalize {
		setOpt("audio-normalize-downmix", "yes")
	}
	if req.Settings.AudioPassthrough {
		passthroughCodecs := "ac3,eac3,dts-hd,truehd"
		if runtime.GOOS == "darwin" {
			// macOS 的 E-AC-3 直通路径曾触发 libmpv 闪退，改用 PCM 解码输出。
			passthroughCodecs = "ac3,dts-hd,truehd"
		}
		setOpt("audio-spdif", passthroughCodecs)
	}
	if req.Settings.AudioPitchCorrection {
		setOpt("audio-pitch-correction", "yes")
	} else {
		setOpt("audio-pitch-correction", "no")
	}
	maxVol := req.Settings.MaxVolume
	if maxVol < 100 {
		maxVol = 150
	}
	setOpt("volume-max", strconv.Itoa(maxVol))
	if req.Settings.RememberVolume {
		vol := clampInt(req.Settings.LastVolume, 0, maxVol)
		setOpt("volume", strconv.Itoa(vol))
		if req.Settings.LastMuted {
			setOpt("mute", "yes")
		}
	}
	speed := clampFloat(req.Settings.DefaultSpeed, 0.25, 8.0, 1.0)
	if speed != 1.0 {
		setOpt("speed", fmt.Sprintf("%.2f", speed))
	}
	if req.startPaused {
		setOpt("pause", "yes")
	}

	cacheMB := req.Settings.DemuxerCacheMB
	if cacheMB < 64 {
		cacheMB = 256
	}
	backMB := cacheMB / 3
	if backMB < 64 {
		backMB = 64
	}
	if backMB > 512 {
		backMB = 512
	}
	readAheadSec := req.Settings.CacheReadAheadSec
	if readAheadSec < 30 {
		readAheadSec = 120
	}
	setOpt("cache", "yes")
	if m.logDir != "" {
		setOpt("msg-level", "all=warn,cplayer=info,vo=v,vd=info")
	}
	setOpt("demuxer-max-bytes", fmt.Sprintf("%dMiB", cacheMB))
	setOpt("demuxer-max-back-bytes", fmt.Sprintf("%dMiB", backMB))
	setOpt("cache-secs", strconv.Itoa(readAheadSec))
	setOpt("demuxer-readahead-secs", strconv.Itoa(readAheadSec))
	if req.Settings.CacheMode == "disk" && m.cacheDir != "" {
		mpvCacheDir := filepath.Join(m.cacheDir, "mpv-cache")
		if os.MkdirAll(mpvCacheDir, 0o700) == nil {
			setOpt("cache-on-disk", "yes")
			setOpt("demuxer-cache-dir", mpvCacheDir)
		}
	} else {
		setOpt("cache-on-disk", "no")
	}
	// 远端流弱网/网盘断流自愈、强制可拖动与首帧加速探测参数
	if strings.HasPrefix(req.TargetURL, "http://") || strings.HasPrefix(req.TargetURL, "https://") {
		setOpt("force-seekable", "yes")
		setOpt("network-timeout", "30")
		setOpt("stream-lavf-o", "reconnect=1,reconnect_streamed=1,reconnect_delay_max=5")
		// 拿到可解码首帧立即起播，缩短远端大码率流封装探测与缓冲恢复门槛
		setOpt("cache-pause-initial", "no")
		setOpt("cache-pause-wait", "0.5")
		setOpt("demuxer-lavf-probesize", "2097152")
		setOpt("demuxer-lavf-analyzeduration", "1.5")
	}

	// 字幕字体、语言与外观参数
	if HasFallbackFont(m.fontDir) {
		setOpt("sub-fonts-dir", m.fontDir)
		setOpt("sub-font", "Noto Sans CJK SC")
	}
	if req.Settings.PreferAudioLang != "" {
		setOpt("alang", req.Settings.PreferAudioLang)
	}
	if req.Settings.PreferSubtitleLang != "" && (req.TrackSelection == nil || !req.TrackSelection.SubtitlesOff) {
		setOpt("slang", req.Settings.PreferSubtitleLang)
	} else {
		setOpt("sid", "no")
	}
	if len(req.Subtitles) > 0 {
		// 扫描器已提供带语言与标题元数据的外挂字幕列表，关闭 mpv 自动加载以防同目录字幕重复挂载
		setOpt("sub-auto", "no")
	} else {
		setOpt("sub-auto", "fuzzy")
	}
	// 开启 MKV 内封字幕预读，防止跳进度（seek）落入台词/屏幕字中间时当前字幕丢失
	setOpt("demuxer-mkv-subtitle-preroll", "yes")
	setOpt("demuxer-mkv-subtitle-preroll-secs", "5")
	setOpt("demuxer-mkv-subtitle-preroll-secs-index", "10")
	setOpt("sub-scale", fmt.Sprintf("%.2f", subOpts.SubScale))
	setOpt("sub-pos", strconv.Itoa(subOpts.SubPos))
	setOpt("sub-ass-override", subOpts.SubASSOverride)
	if subOpts.SubUseMargins {
		setOpt("sub-use-margins", "yes")
		setOpt("sub-ass-force-margins", "yes")
	} else {
		setOpt("sub-use-margins", "no")
		setOpt("sub-ass-force-margins", "no")
	}
	setOpt("screenshot-format", normalizeScreenshotFormat(req.Settings.ScreenshotFormat))
	if req.StartSec > 5 || (req.captionHandoff != nil && req.StartSec > 0) {
		setOpt("start", fmt.Sprintf("%.3f", req.StartSec))
	}
}

// logDecoderConfiguration 在媒体起播后记录实际解码器，避免只看到用户配置的硬解偏好。
func logDecoderConfiguration(api *libmpvAPI, ctx uintptr) {
	codec := readStringProp(api, ctx, "video-codec")
	if codec == "" {
		return
	}
	log.Printf("[AniKino][Player] 实际解码：mpv=%q codec=%q hwdec=%q size=%dx%d fps=%.3f format=%q primaries=%q transfer=%q",
		readStringProp(api, ctx, "mpv-version"), codec, readStringProp(api, ctx, "hwdec-current"),
		int(readFloatProp(api, ctx, "width")), int(readFloatProp(api, ctx, "height")),
		readFloatProp(api, ctx, "container-fps"), readStringProp(api, ctx, "video-params/pixelformat"),
		readStringProp(api, ctx, "video-params/primaries"), readStringProp(api, ctx, "video-params/gamma"))
}

func (m *Manager) runEventLoop(api *libmpvAPI, ctx uintptr, surface *embeddedSurface, useWID bool, doneCh chan struct{}, req PlayRequest) {
	var mpvLog *logger.RotatingWriter
	if m.logDir != "" {
		var err error
		mpvLog, err = logger.OpenRotatingWriter(filepath.Join(m.logDir, "mpv.log"))
		if err != nil {
			log.Printf("[AniKino][Player] 打开 mpv 日志失败：%v", err)
		}
	}
	var lastPos, lastDur float64
	naturalEnd := false

	m.mu.Lock()
	curGen := m.activeLoadGen
	curReq := req
	m.mu.Unlock()

	streamFailed := false
	defer func() {
		// 1. 先摘除活动状态并独占 ctxMu，确保所有正在执行的 GetPlaybackState / Command 已全部退出
		m.ctxMu.Lock()
		m.mu.Lock()
		manual := m.stoppedManually
		alreadyFinished := m.activeReqFinished
		m.activeReqFinished = true
		if m.activeCtx == ctx {
			m.activeCtx = 0
			m.activeSurface = nil
			m.playing = false
			// 自动连播或故障重连期间保持过渡态，避免前端轮询提前关闭播放页。
			if !manual && m.session == curReq.Session && ((naturalEnd && curReq.WillAutoPlayNext) || (streamFailed && curReq.OnStreamFailure != nil)) {
				m.transitioning = true
			} else {
				m.transitioning = false
			}
			m.currentTitle = ""
		}
		m.mu.Unlock()

		// 2. wid 模式须先销毁 mpv_handle 再销毁宿主 HWND；Render API 模式须先释放 mpv_render_context 再销毁 mpv_handle
		if useWID {
			api.terminateDestroy(ctx)
			surface.Detach()
		} else {
			surface.Detach()
			api.terminateDestroy(ctx)
		}
		m.ctxMu.Unlock()

		if manual {
			naturalEnd = false
		}
		if !alreadyFinished && curReq.OnFinished != nil {
			curReq.OnFinished(lastPos, lastDur, naturalEnd, streamFailed)
		}
		if mpvLog != nil {
			_ = mpvLog.Close()
		}
		// 旧集的最终进度落盘后，才允许下一集写入同一作品的记录。
		m.mu.Lock()
		if m.activeDone == doneCh {
			m.activeDone = nil
		}
		close(doneCh)
		m.mu.Unlock()
		if !manual && streamFailed && curReq.OnStreamFailure != nil && m.IsCurrent(curReq.Session) {
			go curReq.OnStreamFailure(lastPos)
		}
	}()

	subsMounted := false
	recheckedAfterRestart := false
	seeking := false
	replacedFile := false
	var lastSampleAt time.Time
	var idleDeadline time.Time
	var sourceHDR bool
	var nextEDRCheck time.Time

	// 视频参数就绪后匹配显示器余量；播放期间低频检查亮度和跨屏变化。
	refreshEDR := func() {
		if runtime.GOOS != "darwin" || surface == nil {
			return
		}
		m.mu.Lock()
		iccAuto := m.currentVideoOpts.ICCProfileAuto
		hdrMode := m.currentVideoOpts.HDRMode
		m.mu.Unlock()
		updateEDROutput(surface, sourceHDR && hdrMode == model.HDRModeAuto, iccAuto, func(name, value string) bool {
			return api.setPropertyString(ctx, name, value) >= 0
		})
		nextEDRCheck = time.Now().Add(time.Second)
	}

	syncActiveGen := func() bool {
		m.mu.Lock()
		latestGen := m.activeLoadGen
		latestReq := m.activeReq
		m.mu.Unlock()
		if latestGen > curGen {
			curGen = latestGen
			curReq = latestReq
			subsMounted = false
			recheckedAfterRestart = false
			replacedFile = true
			lastPos = 0
			lastDur = 0
			lastSampleAt = time.Time{}
			seeking = false
			naturalEnd = false
			streamFailed = false
			idleDeadline = time.Time{}
			return true
		}
		return false
	}

	for {
		waitSec := 1.0
		if !idleDeadline.IsZero() || curReq.OnPlaybackSample != nil {
			waitSec = 0.25
		}
		ev := api.waitEvent(ctx, waitSec)
		// 检查是否已有新一集通过 tryReuseActiveInstance 接管当前实例
		if syncActiveGen() && sourceHDR {
			sourceHDR = false
			refreshEDR()
		}
		if replacedFile && ev != nil && ev.EventID == mpvEventEndFile && ev.Data != nil &&
			(*mpvEndFileData)(ev.Data).Reason == 2 {
			// 热切时旧片源的 STOP 可能在切换世代后的下一轮才送达。
			replacedFile = false
			continue
		}
		if !idleDeadline.IsZero() && time.Now().After(idleDeadline) {
			// 自动连播复用等待超时（例如下一集起播失败或被取消），正常销毁退出
			return
		}
		if runtime.GOOS == "darwin" && ev != nil &&
			(ev.EventID == mpvEventVideoReconfig || ev.EventID == mpvEventPlaybackRestart) {
			gamma := readStringProp(api, ctx, "video-out-params/gamma")
			if gamma == "" {
				gamma = readStringProp(api, ctx, "video-params/gamma")
			}
			sourceHDR = hdrTransferLabel(gamma) != ""
			refreshEDR()
		} else if sourceHDR && time.Now().After(nextEDRCheck) {
			refreshEDR()
		}
		if ev != nil && ev.EventID == mpvEventSeek && recheckedAfterRestart {
			seeking = true
		}
		seeked := seeking && (ev != nil && ev.EventID == mpvEventPlaybackRestart ||
			(ev == nil || ev.EventID == mpvEventNone) && readStringProp(api, ctx, "seeking") == "no")
		if seeked {
			seeking = false
			// 区分已完成的跳转和暂停时普通进度采样的迟到。
			m.mu.Lock()
			if m.activeCtx == ctx && m.activeLoadGen == curGen && m.session == curReq.Session {
				m.seekSerial++
			}
			m.mu.Unlock()
		}
		// 无事件超时也采样，普通播放时每 250ms 至多读取一次。
		if curReq.OnPlaybackSample != nil && idleDeadline.IsZero() && recheckedAfterRestart && !seeking &&
			(seeked || time.Since(lastSampleAt) >= 250*time.Millisecond) {
			lastSampleAt = time.Now()
			if pos, err := strconv.ParseFloat(readStringProp(api, ctx, "time-pos"), 64); err == nil && pos >= 0 {
				lastPos = pos
				if dur := readFloatProp(api, ctx, "duration"); dur > 0 {
					lastDur = dur
				}
				curReq.OnPlaybackSample(PlaybackSample{
					PositionSec: lastPos, DurationSec: lastDur,
					Paused: readStringProp(api, ctx, "pause") == "yes", Seeked: seeked,
				})
			}
		}
		if ev == nil || ev.EventID == mpvEventNone {
			continue
		}
		// 日志事件不触发读取播放进度，避免调试输出放大轮询开销。
		if ev.EventID == mpvEventLogMessage {
			if mpvLog != nil && ev.Data != nil {
				entry := (*mpvLogMessage)(ev.Data)
				if _, err := fmt.Fprintf(mpvLog, "%s [%s][%s] %s\n", time.Now().Format(time.RFC3339Nano),
					goStringFromPtr(entry.Level), goStringFromPtr(entry.Prefix),
					strings.TrimRight(goStringFromPtr(entry.Text), "\r\n")); err != nil {
					log.Printf("[AniKino][Player] 写入 mpv 日志失败：%v", err)
					_ = mpvLog.Close()
					mpvLog = nil
				}
			}
			continue
		}
		if idleDeadline.IsZero() && curReq.OnPlaybackSample == nil {
			if pos := readFloatProp(api, ctx, "time-pos"); pos > 0 {
				lastPos = pos
			}
			if dur := readFloatProp(api, ctx, "duration"); dur > 0 {
				lastDur = dur
			}
			if curReq.OnProgress != nil && lastPos > 0 {
				curReq.OnProgress(lastPos, lastDur)
			}
		}
		if ev.EventID == mpvEventFileLoaded && !subsMounted {
			replacedFile = false
			subsMounted = true
			m.applyInitialTrackSelection(api, ctx, curReq)
			// 外挂字幕改为后台异步挂载，并按首选语言优先级排序，避免远端多条字幕并发下载抢占视频首帧带宽
			subsCopy := append([]model.SubtitleTrack(nil), curReq.Subtitles...)
			preferLang := curReq.Settings.PreferSubtitleLang
			mountGen := curGen
			selectedSource := curReq.startSubtitle
			if selectedSource == "" {
				selectedSource = requestedExternalSubtitle(subsCopy, curReq.TrackSelection)
			}
			go m.mountExternalSubtitlesAsync(api, ctx, mountGen, subsCopy, preferLang, selectedSource)
		}
		if ev.EventID == mpvEventPlaybackRestart && subsMounted && !recheckedAfterRestart {
			recheckedAfterRestart = true
			// 时长和分辨率可在黑屏阶段已知，等 mpv 完成起播才开放前端视频叠层。
			m.mu.Lock()
			current := m.activeCtx == ctx && m.activeLoadGen == curGen
			if current {
				m.readyLoadGen = curGen
				// 起播前查询到的临时解码参数不能继续显示为首帧后的实际规格。
				m.cachedMediaInfoAt = time.Time{}
			}
			m.mu.Unlock()
			if current {
				m.refreshAnime4KShaders(ctx, curGen)
				logDecoderConfiguration(api, ctx)
			}
			if curReq.Settings.PreferSubtitleLang != "" && !m.userPickedSub.Load() {
				ensureSubtitleSelected(api, ctx, curReq.Settings.PreferSubtitleLang)
			}
		}
		if ev.EventID == mpvEventVideoReconfig && recheckedAfterRestart {
			// 自适应流在播放中变更片源分辨率时重新判断。
			m.mu.Lock()
			if m.activeCtx == ctx && m.activeLoadGen == curGen {
				m.cachedMediaInfoAt = time.Time{}
			}
			m.mu.Unlock()
			m.refreshAnime4KShaders(ctx, curGen)
		}
		if ev.EventID == mpvEventEndFile {
			// 若已有新一集接管当前实例，本次 END_FILE 属于被 loadfile replace 顶掉的旧文件，直接忽略继续服务新一集
			if syncActiveGen() {
				continue
			}
			// 通过 mpv_event_end_file.reason 精确判断是否为正常 EOF 结束，避免网络断线/异常中断误触发自动连播
			if ev.Data != nil {
				ef := (*mpvEndFileData)(ev.Data)
				streamFailed = ef.Reason == mpvEndFileReasonError
				if ef.Reason == mpvEndFileReasonEOF {
					naturalEnd = true
				} else if ef.Reason != 2 && ef.Reason != 3 {
					log.Printf("[AniKino][Player] 播放非正常结束：reason=%d err=%d pos=%.1f/%.1f", ef.Reason, ef.Error, lastPos, lastDur)
				}
			}

			// 自动连播复用路径：保持 mpv_handle 存活 8 秒等待下一集接管，先落盘本集进度并触发连播回调
			m.mu.Lock()
			manual := m.stoppedManually
			alreadyFinished := m.activeReqFinished
			canHoldForAutoNext := !manual && naturalEnd && curReq.WillAutoPlayNext && m.session == curReq.Session && m.activeLoadGen == curGen
			if canHoldForAutoNext {
				m.activeReqFinished = true
				m.playing = false
				m.transitioning = true
			}
			m.mu.Unlock()

			if canHoldForAutoNext {
				if !alreadyFinished && curReq.OnFinished != nil {
					curReq.OnFinished(lastPos, lastDur, true, false)
				}
				idleDeadline = time.Now().Add(8 * time.Second)
				continue
			}
			return
		}
		if ev.EventID == mpvEventShutdown {
			return
		}
	}
}

// mountExternalSubtitlesAsync 异步按首选语言优先级挂载外挂字幕，避免首帧出画前与视频流争抢网络带宽。
func (m *Manager) mountExternalSubtitlesAsync(
	api *libmpvAPI,
	ctx uintptr,
	gen uint64,
	subs []model.SubtitleTrack,
	preferLang string,
	selectedSource string,
) {
	isStillCurrent := func() bool {
		m.mu.Lock()
		ok := m.activeCtx == ctx && m.activeLoadGen == gen
		m.mu.Unlock()
		return ok
	}

	if len(subs) > 1 && (selectedSource != "" || strings.TrimSpace(preferLang) != "") {
		sort.SliceStable(subs, func(i, j int) bool {
			first := subtitleSource(subs[i]) == selectedSource && selectedSource != ""
			second := subtitleSource(subs[j]) == selectedSource && selectedSource != ""
			if first != second {
				return first
			}
			si := scoreSubtitleTrack(mpvTrackItem{Title: subs[i].Title, Lang: subs[i].Language, External: true}, preferLang)
			sj := scoreSubtitleTrack(mpvTrackItem{Title: subs[j].Title, Lang: subs[j].Language, External: true}, preferLang)
			return si > sj
		})
	}

	if len(subs) > 0 {
		m.ctxMu.RLock()
		if !isStillCurrent() {
			m.ctxMu.RUnlock()
			return
		}
		seenSubs := existingExternalSubtitleKeys(api, ctx)
		m.ctxMu.RUnlock()

		for _, sub := range subs {
			if !isStillCurrent() {
				return
			}
			subSrc := subtitleSource(sub)
			if subSrc == "" {
				continue
			}
			mountPath, err := m.prepareMPVSubtitle(sub)
			if err != nil || !isStillCurrent() {
				continue
			}
			subKey := normalizeSubSourceKey(mountPath)
			if _, exists := seenSubs[subKey]; exists {
				if subSrc == selectedSource {
					m.ctxMu.RLock()
					if isStillCurrent() && !m.userPickedSub.Load() {
						if id := findExternalSubtitleTrackID(api, ctx, mountPath); id > 0 && api.setPropertyString(ctx, "sid", strconv.Itoa(id)) >= 0 {
							m.userPickedSub.Store(true)
						}
					}
					m.ctxMu.RUnlock()
				}
				continue
			}
			seenSubs[subKey] = struct{}{}
			subTitle := strings.TrimSpace(sub.Title)
			subLang := strings.TrimSpace(sub.Language)
			args := ""
			switch {
			case subTitle != "" && subLang != "":
				args = " " + quoteMPV(subTitle) + " " + quoteMPV(subLang)
			case subTitle != "":
				args = " " + quoteMPV(subTitle)
			case subLang != "":
				args = " " + quoteMPV(subLang) + " " + quoteMPV(subLang)
			}
			m.ctxMu.RLock()
			if isStillCurrent() {
				mode := "auto"
				if subSrc == selectedSource && !m.userPickedSub.Load() {
					mode = "select"
				}
				if api.commandString(ctx, "sub-add "+quoteMPV(mountPath)+" "+mode+args) >= 0 && mode == "select" {
					m.userPickedSub.Store(true)
				}
			}
			m.ctxMu.RUnlock()
		}
	}

	// 外挂字幕挂载完成后统一评估所有字幕轨（覆盖内封 default=yes 非首选字幕抢占的情况）
	if preferLang != "" && !m.userPickedSub.Load() {
		m.ctxMu.RLock()
		if isStillCurrent() && !m.userPickedSub.Load() {
			ensureSubtitleSelected(api, ctx, preferLang)
		}
		m.ctxMu.RUnlock()
		// 对远程外挂字幕追加一次延迟兜底复检，避免异步流加载稍慢导致漏选（不覆盖用户手动切轨）
		if len(subs) > 0 {
			time.Sleep(650 * time.Millisecond)
			if m.userPickedSub.Load() {
				return
			}
			m.ctxMu.RLock()
			if isStillCurrent() && !m.userPickedSub.Load() {
				ensureSubtitleSelected(api, ctx, preferLang)
			}
			m.ctxMu.RUnlock()
		}
	}
}

// ---- 同进程实时状态读取与控制接口（供 Vue 自制播放页高频调用） ----

// GetPlaybackState 直接通过同进程 libmpv 读取完整播放状态快照。
func (m *Manager) GetPlaybackState() model.PlayerPlaybackState {
	m.ctxMu.RLock()
	defer m.ctxMu.RUnlock()

	m.mu.Lock()
	api := m.api
	ctx := m.activeCtx
	curSession := m.session
	curLoadGen := m.activeLoadGen
	playingActive := m.playing && api != nil && ctx != 0
	if m.stateCacheSession != curSession || m.stateCacheLoadGen != curLoadGen {
		m.stateCacheSession = curSession
		m.stateCacheLoadGen = curLoadGen
		m.cachedMediaInfoAt = time.Time{}
		m.cachedTracksAt = time.Time{}
		m.cachedTracks = nil
		m.cachedChaptersAt = time.Time{}
		m.cachedChapters = nil
	}
	mediaInfoAt := m.cachedMediaInfoAt
	cachedVideoCodec := m.cachedVideoCodec
	cachedHwdec := m.cachedHwdec
	cachedWidth := m.cachedWidth
	cachedHeight := m.cachedHeight
	cachedFPS := m.cachedFPS
	cachedColorInfo := m.cachedColorInfo
	cachedAudioInfo := m.cachedAudioInfo
	tracksAt := m.cachedTracksAt
	cachedTrackCount := m.cachedTrackCount
	cachedTrackAID := m.cachedTrackAID
	cachedTrackSID := m.cachedTrackSID
	cachedTrackSecSID := m.cachedTrackSecSID
	cachedTracks := m.cachedTracks
	chaptersAt := m.cachedChaptersAt
	cachedChapters := m.cachedChapters
	st := model.PlayerPlaybackState{
		Engine:           m.activeEngineLocked(),
		Active:           playingActive || m.transitioning,
		PlaybackReady:    playingActive && !m.transitioning && m.readyLoadGen == curLoadGen,
		HDREDR:           playingActive && !m.transitioning && m.readyLoadGen == curLoadGen && hdrOutputDisplayed(m.activeSurface),
		SeekSerial:       m.seekSerial,
		Title:            m.currentTitle,
		PresetID:         m.currentPreset,
		Anime4KMode:      m.currentVideoOpts.Anime4KMode,
		Deband:           m.currentVideoOpts.Deband,
		HDRMode:          model.NormalizeHDRMode(m.currentVideoOpts.HDRMode, m.currentVideoOpts.HDRToneMapping),
		HDRToneMapping:   m.currentVideoOpts.HDRToneMapping,
		HighQualityScale: m.currentVideoOpts.HighQualityScale,
		HwdecMode:        m.currentVideoOpts.HwdecMode,
		Interpolation:    m.currentVideoOpts.Interpolation,
		ICCProfileAuto:   m.currentVideoOpts.ICCProfileAuto,
		AspectMode:       m.currentVideoOpts.AspectMode,
		VideoRotate:      m.currentVideoOpts.VideoRotate,
		VideoMirror:      m.currentVideoOpts.VideoMirror,
		VideoBrightness:  m.currentVideoOpts.VideoBrightness,
		VideoContrast:    m.currentVideoOpts.VideoContrast,
		VideoSaturation:  m.currentVideoOpts.VideoSaturation,
		VideoGamma:       m.currentVideoOpts.VideoGamma,
		SubScale:         m.currentSubOpts.SubScale,
		SubPos:           m.currentSubOpts.SubPos,
		SubASSOverride:   m.currentSubOpts.SubASSOverride,
		SubUseMargins:    m.currentSubOpts.SubUseMargins,
		SecondarySubID:   m.secondarySubID,
		SeekStepSec:      m.seekStepSec,
		HoldSpeed:        m.holdSpeed,
		DanmakuLoaded:    m.danmakuLoaded,
		DanmakuVisible:   m.danmakuLoaded && m.danmakuVisible,
		DanmakuCount:     m.danmakuCount,
		DanmakuStatus:    m.danmakuStatus,
		DanmakuVersion:   m.danmakuVersion,
		DanmakuMatch:     cloneDanmakuMatch(m.danmakuMatch),
		SourceID:         m.currentSourceID,
		ItemID:           m.currentItemID,
		EpisodeID:        m.currentEpisodeID,
		Volume:           100,
		Speed:            1.0,
		Tracks:           []model.PlayerTrack{},
		Chapters:         []model.PlayerChapter{},
	}
	if native := m.activeNative; native != nil {
		s := native.state
		speedProvider := m.playbackSpeedProvider
		startingSpeed := m.startingSpeed
		isRemote := native.remote
		viaProxy := native.viaStreamProxy
		live := native.files.live
		pendingSeek := m.hasPendingSeek
		pendingTarget := m.pendingSeekTarget
		pendingPaused := m.pendingSeekPaused
		startupStage := m.startupStage
		startupProgress := m.startupProgress
		st.Active = m.playing || m.transitioning
		st.PlaybackReady = s.ready && (!m.transitioning || pendingSeek)
		st.Paused, st.Buffering, st.Muted = s.paused, (!s.paused && s.buffering) || pendingSeek, s.muted
		st.PositionSec, st.DurationSec, st.CacheEndSec = s.position, s.duration, s.cacheEnd
		st.CacheDurationSec = max(0, s.cacheEnd-s.position)
		if pendingSeek {
			st.Paused = pendingPaused
			st.PositionSec = pendingTarget
			st.CacheEndSec = pendingTarget
			st.CacheDurationSec = 0
		} else if !st.PlaybackReady {
			st.StartupStage = startupStage
			st.StartupProgress = startupProgress
		}
		st.Volume, st.Speed = s.volume, s.speed
		st.VideoWidth, st.VideoHeight = s.width, s.height
		st.VideoCodec = s.stats.videoCodec
		st.FPS = s.stats.fps
		st.ColorInfo = s.stats.colorInfo
		if native.dvLabel != "" {
			if strings.HasPrefix(st.ColorInfo, "Dolby Vision") {
				st.ColorInfo = strings.Replace(st.ColorInfo, "Dolby Vision", native.dvLabel, 1)
			} else if st.ColorInfo != "" {
				st.ColorInfo = native.dvLabel + " · " + st.ColorInfo
			} else {
				st.ColorInfo = native.dvLabel
			}
		}
		st.HDREDR = s.stats.hdrEDR
		st.AudioInfo = s.stats.audioInfo
		st.VideoBitrate = s.stats.videoBitrate
		if s.width > 0 {
			st.HwdecCurrent = "videotoolbox"
		}
		st.SubDelay = m.nativeSubDelay
		st.ABLoopA, st.ABLoopB = m.nativeABLoopA, m.nativeABLoopB
		st.PipActive = s.pipActive
		audioTracks := s.audioTracks
		if len(native.mkvAudioTracks) > 0 {
			copied := make([]model.PlayerTrack, len(native.mkvAudioTracks))
			copy(copied, native.mkvAudioTracks)
			if len(s.audioTracks) == len(copied) {
				hasNativeSel := false
				for _, nt := range s.audioTracks {
					if nt.Selected {
						hasNativeSel = true
						break
					}
				}
				if hasNativeSel {
					for i := range copied {
						copied[i].Selected = s.audioTracks[i].Selected
					}
				}
			}
			audioTracks = copied
		}
		subTracks := native.captions.playbackTracks(s.tracks)
		tracks := make([]model.PlayerTrack, 0, len(audioTracks)+len(subTracks))
		tracks = append(tracks, audioTracks...)
		tracks = append(tracks, subTracks...)
		st.Tracks = tracks
		if len(native.chapters) > 0 {
			st.Chapters = append([]model.PlayerChapter(nil), native.chapters...)
		} else if len(s.chapters) > 0 {
			st.Chapters = append([]model.PlayerChapter(nil), s.chapters...)
		}
		st.SubtitleRevision = native.captions.revision
		applyEpisodeMarkers(&st, m.currentMarkers)
		m.mu.Unlock()
		// 严格按片源传输路径选择唯一真实网速来源，禁止将本机 127.0.0.1 回环读速当作网速。
		if isRemote {
			switch {
			case pendingSeek && startingSpeed != nil:
				st.CacheSpeedBytes = startingSpeed()
			case viaProxy:
				if speedProvider != nil {
					st.CacheSpeedBytes = speedProvider()
				}
			case live != nil:
				st.CacheSpeedBytes = live.speedBytes()
			default:
				st.CacheSpeedBytes = s.cacheSpeedBytes
			}
		}
		return st
	}
	startingSpeed := m.startingSpeed
	speedProvider := m.playbackSpeedProvider
	isStarting := m.starting != nil
	startupStage := m.startupStage
	startupProgress := m.startupProgress
	pendingSeek := m.hasPendingSeek
	pendingTarget := m.pendingSeekTarget
	pendingDuration := m.pendingSeekDuration
	m.mu.Unlock()

	if !playingActive {
		if pendingSeek {
			st.Engine = model.PlaybackEngineAVPlayer
			st.PlaybackReady = true
			st.Buffering = true
			st.PositionSec = pendingTarget
			st.DurationSec = pendingDuration
			st.CacheEndSec = pendingTarget
		} else if isStarting || st.Active {
			st.StartupStage = startupStage
			st.StartupProgress = startupProgress
		}
		if startingSpeed != nil {
			st.CacheSpeedBytes = startingSpeed()
		} else if (st.Active || isStarting) && speedProvider != nil {
			st.CacheSpeedBytes = speedProvider()
		}
		return st
	}

	st.Paused = readStringProp(api, ctx, "pause") == "yes"
	st.Buffering = readStringProp(api, ctx, "paused-for-cache") == "yes"
	st.Muted = readStringProp(api, ctx, "mute") == "yes"
	st.PositionSec = readFloatProp(api, ctx, "time-pos")
	st.DurationSec = readFloatProp(api, ctx, "duration")
	st.CacheEndSec = readFloatProp(api, ctx, "demuxer-cache-time")
	if cd := readFloatProp(api, ctx, "demuxer-cache-duration"); cd > 0 {
		st.CacheDurationSec = cd
	}
	if spd := readFloatProp(api, ctx, "cache-speed"); spd > 0 {
		st.CacheSpeedBytes = int64(spd)
	}
	if vb := readFloatProp(api, ctx, "video-bitrate"); vb > 0 {
		st.VideoBitrate = vb
	}
	if ab := readFloatProp(api, ctx, "audio-bitrate"); ab > 0 {
		st.AudioBitrate = ab
	}
	st.AVSyncSec = readFloatProp(api, ctx, "avsync")
	if v := readFloatProp(api, ctx, "volume"); v >= 0 {
		st.Volume = int(v + 0.5)
	}
	if sp := readFloatProp(api, ctx, "speed"); sp > 0 {
		st.Speed = sp
	}
	st.SubDelay = readFloatProp(api, ctx, "sub-delay")
	st.AudioDelay = readFloatProp(api, ctx, "audio-delay")
	st.ABLoopA = -1
	st.ABLoopB = -1
	if aStr := strings.TrimSpace(readStringProp(api, ctx, "ab-loop-a")); aStr != "" && aStr != "no" {
		if v, err := strconv.ParseFloat(aStr, 64); err == nil && v >= 0 {
			st.ABLoopA = v
		}
	}
	if bStr := strings.TrimSpace(readStringProp(api, ctx, "ab-loop-b")); bStr != "" && bStr != "no" {
		if v, err := strconv.ParseFloat(bStr, 64); err == nil && v >= 0 {
			st.ABLoopB = v
		}
	}
	now := time.Now()
	if cachedWidth > 0 && now.Sub(mediaInfoAt) < 3*time.Second {
		st.VideoCodec = cachedVideoCodec
		st.HwdecCurrent = cachedHwdec
		st.VideoWidth = cachedWidth
		st.VideoHeight = cachedHeight
		st.FPS = cachedFPS
		st.ColorInfo = cachedColorInfo
		st.AudioInfo = cachedAudioInfo
	} else {
		st.VideoCodec = readStringProp(api, ctx, "video-codec")
		st.HwdecCurrent = readStringProp(api, ctx, "hwdec-current")
		st.VideoWidth = int(readFloatProp(api, ctx, "width"))
		st.VideoHeight = int(readFloatProp(api, ctx, "height"))
		st.FPS = readFloatProp(api, ctx, "container-fps")
		st.ColorInfo = formatColorInfo(
			readStringProp(api, ctx, "video-params/pixelformat"),
			readStringProp(api, ctx, "video-params/hw-pixelformat"),
			readStringProp(api, ctx, "video-params/primaries"),
			readStringProp(api, ctx, "video-params/gamma"),
		)
		st.AudioInfo = formatAudioInfo(
			readStringProp(api, ctx, "audio-codec-name"),
			int(readFloatProp(api, ctx, "audio-params/channel-count")),
			int(readFloatProp(api, ctx, "audio-params/samplerate")),
		)
		if st.VideoWidth > 0 {
			m.mu.Lock()
			if m.stateCacheSession == curSession {
				m.cachedMediaInfoAt = now
				m.cachedVideoCodec = st.VideoCodec
				m.cachedHwdec = st.HwdecCurrent
				m.cachedWidth = st.VideoWidth
				m.cachedHeight = st.VideoHeight
				m.cachedFPS = st.FPS
				m.cachedColorInfo = st.ColorInfo
				m.cachedAudioInfo = st.AudioInfo
			}
			m.mu.Unlock()
		}
	}

	activeAID := readTrackIDProp(api, ctx, "aid")
	activeSID := readTrackIDProp(api, ctx, "sid")
	activeSecSID := readTrackIDProp(api, ctx, "secondary-sid")
	trackCount := int(readFloatProp(api, ctx, "track-list/count"))
	st.SecondarySubID = activeSecSID
	m.mu.Lock()
	if m.playing && m.activeCtx == ctx {
		m.secondarySubID = activeSecSID
	}
	m.mu.Unlock()

	if cachedTracks != nil &&
		trackCount == cachedTrackCount &&
		activeAID == cachedTrackAID &&
		activeSID == cachedTrackSID &&
		activeSecSID == cachedTrackSecSID &&
		now.Sub(tracksAt) < 4*time.Second {
		st.Tracks = cachedTracks
	} else if raw := readStringProp(api, ctx, "track-list"); raw != "" {
		var rawTracks []struct {
			ID            int    `json:"id"`
			Type          string `json:"type"`
			Title         string `json:"title"`
			Lang          string `json:"lang"`
			Codec         string `json:"codec"`
			Selected      bool   `json:"selected"`
			MainSelection *int   `json:"main-selection"`
			External      bool   `json:"external"`
		}
		if json.Unmarshal([]byte(raw), &rawTracks) == nil {
			for _, t := range rawTracks {
				if t.Type != "audio" && t.Type != "sub" {
					continue
				}
				if t.Type == "sub" && strings.EqualFold(strings.TrimSpace(t.Title), "Danmaku") {
					continue
				}
				selected := t.Selected
				if t.Type == "sub" {
					// 启用双语副字幕时，mpv 会同时把主/副字幕标记为 selected=true；
					// 此处按主字幕 sid 与 main-selection==0 精确区分，避免主字幕菜单同时高亮两条。
					if activeSID > 0 {
						selected = t.ID == activeSID
					} else if t.MainSelection != nil {
						selected = t.Selected && *t.MainSelection == 0
					} else {
						selected = t.Selected && t.ID != activeSecSID
					}
				}
				st.Tracks = append(st.Tracks, model.PlayerTrack{
					ID:       t.ID,
					Type:     t.Type,
					Title:    t.Title,
					Lang:     t.Lang,
					Codec:    t.Codec,
					Selected: selected,
					External: t.External,
				})
			}
			m.mu.Lock()
			if m.stateCacheSession == curSession {
				m.cachedTracksAt = now
				m.cachedTrackCount = trackCount
				m.cachedTrackAID = activeAID
				m.cachedTrackSID = activeSID
				m.cachedTrackSecSID = activeSecSID
				m.cachedTracks = st.Tracks
			}
			m.mu.Unlock()
		}
	}

	if cachedChapters != nil && now.Sub(chaptersAt) < 5*time.Second {
		st.Chapters = cachedChapters
	} else if raw := readStringProp(api, ctx, "chapter-list"); raw != "" {
		var rawChapters []struct {
			Title string  `json:"title"`
			Time  float64 `json:"time"`
		}
		if json.Unmarshal([]byte(raw), &rawChapters) == nil {
			for _, ch := range rawChapters {
				st.Chapters = append(st.Chapters, model.PlayerChapter{
					Title: ch.Title,
					Time:  ch.Time,
				})
			}
			m.mu.Lock()
			if m.stateCacheSession == curSession {
				m.cachedChaptersAt = now
				m.cachedChapters = st.Chapters
			}
			m.mu.Unlock()
		}
	}

	// 1. 优先匹配服务端精确 OP/ED Markers（Plex Marker / Jellyfin MediaSegments / Intro Skipper）
	m.mu.Lock()
	markers := m.currentMarkers
	m.mu.Unlock()
	applyEpisodeMarkers(&st, markers)

	// 2. 服务端无 Marker 时回退识别本地 MKV 章节标题
	if st.SkipKind == "" {
		if chStr := readStringProp(api, ctx, "chapter"); chStr != "" {
			if idx, err := strconv.Atoi(strings.TrimSpace(chStr)); err == nil && idx >= 0 && idx < len(st.Chapters) {
				kind := detectChapterSkipKind(st.Chapters[idx].Title)
				if kind == "op" && idx+1 < len(st.Chapters) {
					st.SkipKind = "op"
					st.SkipLabel = "跳过片头"
					st.SkipTargetSec = st.Chapters[idx+1].Time
				} else if kind == "ed" {
					st.SkipKind = "ed"
					st.SkipLabel = "跳过片尾"
					if idx+1 < len(st.Chapters) {
						st.SkipTargetSec = st.Chapters[idx+1].Time
					} else if st.DurationSec > 2 {
						st.SkipTargetSec = st.DurationSec - 0.5
					}
				}
			}
		}
	}

	return st
}

// CurrentSubtitleFile 返回当前激活的外挂字幕本地路径或 URL（内封字幕返回空）。
func (m *Manager) CurrentSubtitleFile() string {
	m.ctxMu.RLock()
	defer m.ctxMu.RUnlock()
	m.mu.Lock()
	if native := m.activeNative; native != nil {
		source := native.captions.currentSource()
		m.mu.Unlock()
		return source
	}
	api := m.api
	ctx := m.activeCtx
	m.mu.Unlock()
	if api == nil || ctx == 0 {
		return ""
	}
	raw := readStringProp(api, ctx, "track-list")
	if raw == "" {
		return ""
	}
	var tracks []struct {
		Type             string `json:"type"`
		Selected         bool   `json:"selected"`
		External         bool   `json:"external"`
		ExternalFilename string `json:"external-filename"`
		Title            string `json:"title"`
	}
	if json.Unmarshal([]byte(raw), &tracks) != nil {
		return ""
	}
	for _, t := range tracks {
		if t.Type == "sub" && t.Selected && t.External && !strings.EqualFold(strings.TrimSpace(t.Title), "Danmaku") {
			return t.ExternalFilename
		}
	}
	return ""
}

// CurrentTargetURL 返回当前正在播放的视频文件路径或直链地址。
func (m *Manager) CurrentTargetURL() string {
	m.ctxMu.RLock()
	defer m.ctxMu.RUnlock()
	m.mu.Lock()
	if m.activeNative != nil {
		target := m.activeReq.TargetURL
		m.mu.Unlock()
		return target
	}
	api := m.api
	ctx := m.activeCtx
	m.mu.Unlock()
	if api == nil || ctx == 0 {
		return ""
	}
	return readStringProp(api, ctx, "path")
}

// Command 直接向同进程 libmpv 发送控制命令字符串。
func (m *Manager) Command(cmd string) error {
	m.ctxMu.RLock()
	defer m.ctxMu.RUnlock()

	m.mu.Lock()
	api := m.api
	ctx := m.activeCtx
	m.mu.Unlock()
	if api == nil || ctx == 0 {
		return errors.New("当前没有活动中的播放器")
	}
	if code := api.commandString(ctx, cmd); code < 0 {
		return fmt.Errorf("播放控制命令失败（错误码 %d）", code)
	}
	return nil
}

// SetProperty 直接设置同进程 libmpv 属性。
func (m *Manager) SetProperty(name, value string) error {
	m.ctxMu.RLock()
	defer m.ctxMu.RUnlock()

	m.mu.Lock()
	api := m.api
	ctx := m.activeCtx
	m.mu.Unlock()
	if api == nil || ctx == 0 {
		return errors.New("当前没有活动中的播放器")
	}
	if code := api.setPropertyString(ctx, name, value); code < 0 {
		return fmt.Errorf("设置属性 %s 失败（错误码 %d）", name, code)
	}
	if name == "sid" {
		m.userPickedSub.Store(true)
	}
	return nil
}

// SelectRememberedTrack 切换当前轨道并返回可跨播放会话恢复的轨道标识。
func (m *Manager) SelectRememberedTrack(kind string, id int) (version model.PlaybackTrackVersion, choice *model.PlaybackTrackChoice, err error) {
	m.mu.Lock()
	native, req := m.activeNative, m.activeReq
	m.mu.Unlock()
	if native != nil {
		if kind == "audio" {
			if len(native.mkvAudioTracks) > 0 {
				choice, err = m.switchNativeMKVAudio(native, id)
				return req.TrackVersion, choice, err
			}
			choice, err = native.driver.selectAudio(id)
			return req.TrackVersion, choice, err
		}
		if kind != "subtitle" {
			return version, nil, errors.New("不支持的轨道类型")
		}
		choice, err = m.selectNativeCaption(native, id, false)
		return req.TrackVersion, choice, err
	}
	m.ctxMu.RLock()
	defer m.ctxMu.RUnlock()

	m.mu.Lock()
	api, ctx, gen := m.api, m.activeCtx, m.activeLoadGen
	req = m.activeReq
	m.mu.Unlock()
	if api == nil || ctx == 0 {
		return version, nil, errors.New("当前没有活动中的播放器")
	}
	property, trackType, value := "aid", "audio", strconv.Itoa(id)
	if kind == "subtitle" {
		property, trackType = "sid", "sub"
		if id <= 0 {
			value = "no"
		}
	}
	if code := api.setPropertyString(ctx, property, value); code < 0 {
		return version, nil, fmt.Errorf("切换轨道失败（错误码 %d）", code)
	}
	if id > 0 {
		choice = rememberTrackChoice(readPlaybackTracks(api, ctx), req.Subtitles, trackType, id)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.activeCtx != ctx || m.activeLoadGen != gen {
		return version, nil, context.Canceled
	}
	if kind == "subtitle" {
		m.userPickedSub.Store(true)
	}
	return req.TrackVersion, choice, nil
}

// LoadExternalSubtitle 播放中临时挂载本地外挂字幕文件并立即选中为主字幕（若已加载同路径则直接切换不重复添加）。
func (m *Manager) LoadExternalSubtitle(subPath string) error {
	subPath = resolveVobSubIndex(strings.TrimSpace(subPath))
	if subPath == "" {
		return errors.New("字幕路径为空")
	}
	m.mu.Lock()
	native := m.activeNative
	generation := m.activeLoadGen
	m.mu.Unlock()
	if native != nil {
		return m.loadNativeExternalCaption(native, subPath)
	}
	subPath, err := m.prepareMPVSubtitle(model.SubtitleTrack{URL: subPath})
	if err != nil {
		return err
	}
	m.ctxMu.RLock()
	defer m.ctxMu.RUnlock()

	m.mu.Lock()
	api := m.api
	ctx := m.activeCtx
	active := m.playing && api != nil && ctx != 0 && m.activeLoadGen == generation
	m.mu.Unlock()
	if !active {
		return errors.New("当前未在播放")
	}

	if existingID := findExternalSubtitleTrackID(api, ctx, subPath); existingID > 0 {
		if code := api.setPropertyString(ctx, "sid", strconv.Itoa(existingID)); code < 0 {
			return fmt.Errorf("切换字幕轨失败（错误码 %d）", code)
		}
		m.userPickedSub.Store(true)
		return nil
	}
	if code := api.commandString(ctx, fmt.Sprintf("sub-add %s select", quoteMPV(subPath))); code < 0 {
		return fmt.Errorf("加载外挂字幕失败（错误码 %d）", code)
	}
	m.userPickedSub.Store(true)
	return nil
}

func normalizeSubSourceKey(src string) string {
	s := strings.TrimSpace(src)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return s
	}
	cleaned := filepath.Clean(s)
	if abs, err := filepath.Abs(cleaned); err == nil {
		cleaned = abs
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.ToLower(cleaned)
	}
	return cleaned
}

func existingExternalSubtitleKeys(api *libmpvAPI, ctx uintptr) map[string]struct{} {
	keys := make(map[string]struct{})
	raw := readStringProp(api, ctx, "track-list")
	if raw == "" {
		return keys
	}
	var tracks []struct {
		Type        string `json:"type"`
		External    bool   `json:"external"`
		ExternalSrc string `json:"external-filename"`
	}
	if json.Unmarshal([]byte(raw), &tracks) != nil {
		return keys
	}
	for _, t := range tracks {
		if t.Type == "sub" && t.External {
			if k := normalizeSubSourceKey(t.ExternalSrc); k != "" {
				keys[k] = struct{}{}
			}
		}
	}
	return keys
}

func findExternalSubtitleTrackID(api *libmpvAPI, ctx uintptr, targetSrc string) int {
	targetKey := normalizeSubSourceKey(targetSrc)
	if targetKey == "" {
		return 0
	}
	raw := readStringProp(api, ctx, "track-list")
	if raw == "" {
		return 0
	}
	var tracks []struct {
		ID          int    `json:"id"`
		Type        string `json:"type"`
		External    bool   `json:"external"`
		ExternalSrc string `json:"external-filename"`
	}
	if json.Unmarshal([]byte(raw), &tracks) != nil {
		return 0
	}
	for _, t := range tracks {
		if t.Type == "sub" && t.External && normalizeSubSourceKey(t.ExternalSrc) == targetKey {
			return t.ID
		}
	}
	return 0
}

// SetMarkers 动态更新当前播放集的服务端片头/片尾跳过时间段。
func (m *Manager) SetMarkers(episodeID string, markers []model.EpisodeMarker) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.playing && m.currentEpisodeID == episodeID && len(markers) > 0 {
		m.currentMarkers = append([]model.EpisodeMarker(nil), markers...)
	}
}

// PlaybackToken 每次真正起播都有独立完成信号，包括同一集重播和直链。
func (m *Manager) PlaybackToken() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.playing {
		return nil
	}
	return m.playbackTokenLocked()
}

// playbackTokenLocked 获取逻辑播放的标识，字幕兼容切换保留现有弹幕任务。
func (m *Manager) playbackTokenLocked() <-chan struct{} {
	if m.handoffDanmakuToken != nil {
		return m.handoffDanmakuToken
	}
	return m.activeDone
}

// SetDanmakuStatus 只允许当前播放实例更新弹幕提示。
func (m *Manager) SetDanmakuStatus(token <-chan struct{}, status string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.playing && token != nil && m.playbackTokenLocked() == token && !m.danmakuLoaded {
		m.danmakuStatus = status
	}
}

func cloneDanmakuMatch(in *model.DanmakuMatchInfo) *model.DanmakuMatchInfo {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}

// PublishDanmaku 发布当前播放实例的弹幕状态、匹配信息与版本号，由前端 Canvas 层独立渲染（完全不占用 mpv 主/副字幕轨）。
func (m *Manager) PublishDanmaku(token <-chan struct{}, count int, visible bool, version int64, match *model.DanmakuMatchInfo) error {
	if count <= 0 {
		return errors.New("没有可用弹幕")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.playing || token == nil || m.playbackTokenLocked() != token {
		return context.Canceled
	}
	m.danmakuLoaded = true
	m.danmakuVisible = visible
	m.danmakuCount = count
	m.danmakuStatus = "loaded"
	m.danmakuVersion = version
	m.danmakuMatch = cloneDanmakuMatch(match)
	return nil
}

// BumpDanmakuVersion 通知前端弹幕样式或时间偏移已变更。
func (m *Manager) BumpDanmakuVersion(token <-chan struct{}, version int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.playing || token == nil || m.playbackTokenLocked() != token {
		return context.Canceled
	}
	m.danmakuVersion = version
	return nil
}

// ToggleDanmaku 实时开关当前视频的 Canvas 弹幕层显示（不影响主字幕与双语副字幕）。
func (m *Manager) ToggleDanmaku() (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.playing || !m.danmakuLoaded {
		return false, errors.New("当前视频暂无已加载的弹幕")
	}
	m.danmakuVisible = !m.danmakuVisible
	return m.danmakuVisible, nil
}

// SetSecondarySubtitleTrack 切换双语副字幕轨（<=0 时关闭副字幕；与 Canvas 弹幕层互不干扰）。
func (m *Manager) SetSecondarySubtitleTrack(trackID int) error {
	m.ctxMu.RLock()
	defer m.ctxMu.RUnlock()

	m.mu.Lock()
	api := m.api
	ctx := m.activeCtx
	active := m.playing && api != nil && ctx != 0
	m.mu.Unlock()
	if !active {
		return errors.New("当前未在播放")
	}

	if trackID > 0 {
		if activeSID := readTrackIDProp(api, ctx, "sid"); activeSID > 0 && trackID == activeSID {
			return errors.New("该轨道已作为主字幕显示，请选择其他字幕作为副字幕")
		}
	}

	val := "no"
	if trackID > 0 {
		val = strconv.Itoa(trackID)
	}
	if code := api.setPropertyString(ctx, "secondary-sid", val); code < 0 {
		return fmt.Errorf("切换副字幕失败（错误码 %d）", code)
	}
	// 以 mpv 回读的实际 secondary-sid 为准，防止 mpv 拒绝或自动回退为关闭时状态不一致
	actualSecID := readTrackIDProp(api, ctx, "secondary-sid")
	m.mu.Lock()
	m.secondarySubID = actualSecID
	m.mu.Unlock()
	if trackID > 0 && actualSecID != trackID {
		return errors.New("无法将该轨道设为副字幕")
	}
	return nil
}

func readTrackIDProp(api *libmpvAPI, ctx uintptr, prop string) int {
	raw := strings.TrimSpace(readStringProp(api, ctx, prop))
	if raw == "" || raw == "no" || raw == "auto" {
		return 0
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

// ApplySubtitleStyleLive 播放中实时热调整字幕缩放、位置、ASS 覆盖与黑边显示（双内核通用）。
func (m *Manager) ApplySubtitleStyleLive(opts model.SubtitleStyleOptions) error {
	opts.SubScale = clampFloat(opts.SubScale, 0.5, 2.0, 1.0)
	opts.SubPos = clampInt(opts.SubPos, 0, 100)
	opts.SubASSOverride = normalizeASSOverride(opts.SubASSOverride)

	m.mu.Lock()
	native := m.activeNative
	m.currentSubOpts = opts
	m.mu.Unlock()

	if native != nil {
		native.driver.setSubStyle(opts.SubScale, opts.SubPos)
		return nil
	}

	_ = m.SetProperty("sub-scale", fmt.Sprintf("%.2f", opts.SubScale))
	_ = m.SetProperty("sub-pos", strconv.Itoa(opts.SubPos))
	_ = m.SetProperty("sub-ass-override", opts.SubASSOverride)
	if opts.SubUseMargins {
		_ = m.SetProperty("sub-use-margins", "yes")
		_ = m.SetProperty("sub-ass-force-margins", "yes")
	} else {
		_ = m.SetProperty("sub-use-margins", "no")
		_ = m.SetProperty("sub-ass-force-margins", "no")
	}
	return nil
}

var errSurfaceCaptureUnsupported = errors.New("当前平台不支持渲染表面抓帧")

// TakeScreenshot 对当前播放画面执行一键截图并返回保存后的绝对路径。
// 当 includeSub 为 true 且提供了前端弹幕 overlayBase64 时，会将弹幕图层透明合成到截图中；
// 当 includeSub 为 false 时，仅截取纯净无字幕无弹幕视频画面。
func (m *Manager) TakeScreenshot(screenshotDir, formatOverride string, includeSub bool, overlayBase64 string) (string, error) {
	m.ctxMu.RLock()
	defer m.ctxMu.RUnlock()

	m.mu.Lock()
	api := m.api
	ctx := m.activeCtx
	surface := m.activeSurface
	native := m.activeNative
	active := m.playing && ((api != nil && ctx != 0) || native != nil)
	dir := strings.TrimSpace(screenshotDir)
	ext := normalizeScreenshotFormat(formatOverride)
	if formatOverride == "" {
		ext = m.screenshotFmt
	}
	m.mu.Unlock()

	if !active {
		return "", errors.New("当前未在播放")
	}
	if native != nil {
		if dir == "" {
			var err error
			dir, err = paths.DesktopDir()
			if err != nil {
				return "", fmt.Errorf("无法获取系统桌面，请在设置中选择截图目录：%w", err)
			}
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("创建截图目录失败：%w", err)
		}
		img, err := native.driver.captureFrame()
		if err != nil {
			return "", err
		}
		if includeSub {
			if overlayPNG := decodeOverlayPNG(overlayBase64); len(overlayPNG) > 0 {
				if compErr := compositePNGOverlay(img, overlayPNG); compErr != nil {
					log.Printf("[AniKino][Player] AVPlayer 合成弹幕图层失败（已回退为无弹幕截图）：%v", compErr)
				}
			}
		}
		fullPath := filepath.Join(dir, fmt.Sprintf("AniKino_%s.%s", time.Now().Format("20060102_150405"), ext))
		if err := saveRGBAImage(fullPath, img, ext); err != nil {
			return "", fmt.Errorf("写入截图文件失败：%w", err)
		}
		return fullPath, nil
	}
	// 视频尚未解码出有效帧时禁止截图，避免返回底层错误码
	vw := int(readFloatProp(api, ctx, "width"))
	vh := int(readFloatProp(api, ctx, "height"))
	if vw <= 0 || vh <= 0 {
		return "", errors.New("视频尚未加载完成，暂不可截图")
	}
	if dir == "" {
		// 每次截图都查询系统桌面，播放中清空自定义路径也会立即生效。
		var err error
		dir, err = paths.DesktopDir()
		if err != nil {
			return "", fmt.Errorf("无法获取系统桌面，请在设置中选择截图目录：%w", err)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建截图目录失败：%w", err)
	}

	var overlayPNG []byte
	if includeSub {
		overlayPNG = decodeOverlayPNG(overlayBase64)
	}
	fullPath := filepath.Join(dir, fmt.Sprintf("AniKino_%s.%s", time.Now().Format("20060102_150405"), ext))

	// 1. 优先从原生 OpenGL 渲染表面直接抓帧（包含 Anime4K 超分与 HDR 色调映射，且不依赖精简版 libmpv 编码器）
	if surface != nil {
		// 关闭「包含字幕与弹幕」时，临时隐藏 mpv 字幕层等待一帧重绘后再抓帧，抓完立即恢复
		if !includeSub {
			prevSubVis := readStringProp(api, ctx, "sub-visibility")
			if prevSubVis != "no" {
				_ = api.setPropertyString(ctx, "sub-visibility", "no")
				defer func() {
					restore := prevSubVis
					if restore == "" {
						restore = "yes"
					}
					_ = api.setPropertyString(ctx, "sub-visibility", restore)
				}()
				time.Sleep(50 * time.Millisecond)
			}
		}
		if img, err := surface.CaptureFrame(); err == nil && img != nil {
			if len(overlayPNG) > 0 {
				if compErr := compositePNGOverlay(img, overlayPNG); compErr != nil {
					log.Printf("[AniKino][Player] 合成弹幕图层失败（已回退为无弹幕截图）：%v", compErr)
				}
			}
			if err := saveRGBAImage(fullPath, img, ext); err != nil {
				return "", fmt.Errorf("写入截图文件失败：%w", err)
			}
			return fullPath, nil
		} else if err != nil && !errors.Is(err, errSurfaceCaptureUnsupported) {
			log.Printf("[AniKino][Player] OpenGL 表面截图失败，尝试回退 mpv screenshot-to-file：%v", err)
		}
	}

	// 2. Windows wid 模式等场景回退 mpv 原生 screenshot-to-file
	mode := "video"
	if includeSub {
		mode = "subtitles"
	}
	// 当需要叠加前端 Canvas 弹幕或输出 WebP 时，先由 mpv 输出临时 PNG，再由 Go 合成并按目标格式编码
	if len(overlayPNG) > 0 || ext == "webp" {
		tmpPNG := fullPath + ".tmp.png"
		defer os.Remove(tmpPNG)
		if code := api.commandString(ctx, fmt.Sprintf("screenshot-to-file %s %s", quoteMPV(tmpPNG), mode)); code < 0 {
			return "", fmt.Errorf("截图失败（错误码 %d）", code)
		}
		rgba, loadErr := loadImageAsRGBA(tmpPNG)
		if loadErr != nil {
			return "", fmt.Errorf("读取临时截图失败：%w", loadErr)
		}
		if len(overlayPNG) > 0 {
			if compErr := compositePNGOverlay(rgba, overlayPNG); compErr != nil {
				log.Printf("[AniKino][Player] 合成弹幕图层失败：%v", compErr)
			}
		}
		if err := saveRGBAImage(fullPath, rgba, ext); err != nil {
			return "", fmt.Errorf("写入截图文件失败：%w", err)
		}
		return fullPath, nil
	}
	if code := api.commandString(ctx, fmt.Sprintf("screenshot-to-file %s %s", quoteMPV(fullPath), mode)); code < 0 {
		return "", fmt.Errorf("截图失败（错误码 %d）", code)
	}
	return fullPath, nil
}

// ApplyVideoOptionsLive 播放中实时热切换独立画质、色彩、比例与解码开关。
func normalizeVideoRotate(deg int) int {
	d := ((deg % 360) + 360) % 360
	switch {
	case d >= 45 && d < 135:
		return 90
	case d >= 135 && d < 225:
		return 180
	case d >= 225 && d < 315:
		return 270
	default:
		return 0
	}
}

func (m *Manager) ApplyVideoOptionsLive(opts model.VideoQualityOptions) error {
	opts.HwdecMode = normalizeHwdecMode(opts.HwdecMode)
	opts.AspectMode = normalizeAspectMode(opts.AspectMode)
	opts.VideoRotate = normalizeVideoRotate(opts.VideoRotate)
	opts.HDRMode = model.NormalizeHDRMode(opts.HDRMode, opts.HDRToneMapping)
	opts.HDRToneMapping = opts.HDRMode == model.HDRModeToneMap
	opts.VideoBrightness = clampInt(opts.VideoBrightness, -50, 50)
	opts.VideoContrast = clampInt(opts.VideoContrast, -50, 50)
	opts.VideoSaturation = clampInt(opts.VideoSaturation, -50, 50)
	opts.VideoGamma = clampInt(opts.VideoGamma, -50, 50)

	m.mu.Lock()
	prevMirror := m.currentVideoOpts.VideoMirror
	m.cachedMediaInfoAt = time.Time{}
	surface := m.activeSurface
	native := m.activeNative
	m.mu.Unlock()

	if native != nil {
		if err := native.driver.setAspectMode(opts.AspectMode); err != nil {
			return err
		}
		if err := native.driver.setVideoTransform(opts.VideoRotate, opts.VideoMirror); err != nil {
			return err
		}
		m.mu.Lock()
		m.currentVideoOpts = opts
		m.mu.Unlock()
		return nil
	}

	m.selectAnime4KShaders(ResolveAnime4KShaders(m.shaderDir, opts.Anime4KMode))

	applyVideoProperties(opts, runtime.GOOS == "windows", hdrOutputConfigured(surface), func(name, value string) {
		_ = m.SetProperty(name, value)
	})
	if opts.VideoMirror != prevMirror {
		if opts.VideoMirror {
			_ = m.Command("vf add @anikino_mirror:hflip")
		} else {
			_ = m.Command("vf remove @anikino_mirror")
		}
	}
	_ = m.SetProperty("hwdec", resolveEffectiveHwdec(opts.HwdecMode))

	m.mu.Lock()
	m.currentVideoOpts = opts
	m.mu.Unlock()
	return nil
}

// applyVideoProperties 将画质选项转换为当前渲染器支持的 mpv 属性。
func applyVideoProperties(opts model.VideoQualityOptions, gpuNext, edr bool, set func(name, value string)) {
	hdrMode := model.NormalizeHDRMode(opts.HDRMode, opts.HDRToneMapping)
	// gpu-next 可自动协商显示器的 HDR 格式；另外两档统一向 SDR 目标输出。
	if gpuNext {
		if hdrMode == model.HDRModeAuto {
			set("target-colorspace-hint", "auto")
		} else {
			set("target-colorspace-hint", "no")
		}
	}
	switch {
	case hdrMode == model.HDRModeToneMap && gpuNext:
		set("hdr-compute-peak", "yes")
		set("tone-mapping", "spline")
		set("tone-mapping-mode", "hybrid")
	case hdrMode == model.HDRModeToneMap:
		set("hdr-compute-peak", "no")
		set("tone-mapping", "bt.2390")
	default:
		set("hdr-compute-peak", "no")
		set("tone-mapping", "auto")
	}
	if opts.Deband {
		set("deband", "yes")
	} else {
		set("deband", "no")
	}
	if opts.HighQualityScale {
		set("scale", "ewa_lanczossharp")
		set("cscale", "ewa_lanczos")
		set("dscale", "mitchell")
	} else {
		set("scale", "bilinear")
		set("cscale", "bilinear")
		set("dscale", "bilinear")
	}
	if opts.Interpolation {
		set("video-sync", "display-resample")
		set("interpolation", "yes")
		set("tscale", "oversample")
	} else {
		set("interpolation", "no")
	}
	if opts.ICCProfileAuto && !edr {
		set("icc-profile-auto", "yes")
	} else {
		set("icc-profile-auto", "no")
	}
	switch normalizeAspectMode(opts.AspectMode) {
	case "fill":
		set("keepaspect", "yes")
		set("panscan", "1.0")
	case "stretch":
		set("keepaspect", "no")
		set("panscan", "0.0")
	default:
		set("keepaspect", "yes")
		set("panscan", "0.0")
	}
	set("video-rotate", strconv.Itoa(normalizeVideoRotate(opts.VideoRotate)))
	set("brightness", strconv.Itoa(opts.VideoBrightness))
	set("contrast", strconv.Itoa(opts.VideoContrast))
	set("saturation", strconv.Itoa(opts.VideoSaturation))
	set("gamma", strconv.Itoa(opts.VideoGamma))
}

func normalizeHwdecMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "auto-safe", "auto-copy", "no":
		return strings.ToLower(strings.TrimSpace(mode))
	default:
		return "auto-safe"
	}
}

// resolveEffectiveHwdec 返回传递给 libmpv 的实际 hwdec 参数：
// Linux vo=libmpv（GtkGLArea OpenGL）模式下，NVIDIA 驱动使用 cuda 零拷贝互操作容易出现前后帧乱序跳动，
// 因此将默认的 auto-safe 自动映射为 auto-copy（依然走 GPU 硬解，规避 CUDA-GL 互操作抖动）。
func resolveEffectiveHwdec(mode string) string {
	norm := normalizeHwdecMode(mode)
	if runtime.GOOS == "linux" && norm == "auto-safe" {
		return "auto-copy"
	}
	return norm
}

func normalizeAspectMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "fill", "stretch":
		return strings.ToLower(strings.TrimSpace(mode))
	default:
		return "auto"
	}
}

func normalizeASSOverride(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "yes", "force":
		return strings.ToLower(strings.TrimSpace(mode))
	default:
		return "no"
	}
}

func normalizeScreenshotFormat(fmtName string) string {
	switch strings.ToLower(strings.TrimSpace(fmtName)) {
	case "webp", "jpg", "jpeg":
		if strings.ToLower(strings.TrimSpace(fmtName)) == "jpeg" {
			return "jpg"
		}
		return strings.ToLower(strings.TrimSpace(fmtName))
	default:
		return "png"
	}
}

func clampInt(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func clampFloat(v, minV, maxV, def float64) float64 {
	if v <= 0 {
		return def
	}
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func (m *Manager) ensureLoaded(customPath string) (*libmpvAPI, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	libPath := m.discoverLibmpv(customPath)
	if libPath == "" {
		return nil, errors.New("尚未下载 libmpv 内核：请前往「设置 → 内核与画质」点击「一键下载内核与资源」")
	}
	if m.api != nil && m.api.libPath == libPath {
		return m.api, nil
	}

	h, err := openSharedLib(libPath)
	if err != nil {
		return nil, fmt.Errorf("加载 libmpv 动态库失败（%s）：%w", libPath, err)
	}
	api := &libmpvAPI{handle: h, libPath: libPath}
	purego.RegisterLibFunc(&api.clientAPIVersion, h, "mpv_client_api_version")
	purego.RegisterLibFunc(&api.create, h, "mpv_create")
	purego.RegisterLibFunc(&api.initialize, h, "mpv_initialize")
	purego.RegisterLibFunc(&api.setOptionString, h, "mpv_set_option_string")
	purego.RegisterLibFunc(&api.setPropertyString, h, "mpv_set_property_string")
	purego.RegisterLibFunc(&api.commandString, h, "mpv_command_string")
	purego.RegisterLibFunc(&api.getPropertyString, h, "mpv_get_property_string")
	purego.RegisterLibFunc(&api.free, h, "mpv_free")
	purego.RegisterLibFunc(&api.waitEvent, h, "mpv_wait_event")
	purego.RegisterLibFunc(&api.requestLogMessages, h, "mpv_request_log_messages")
	purego.RegisterLibFunc(&api.terminateDestroy, h, "mpv_terminate_destroy")
	m.api = api
	return api, nil
}

func (m *Manager) discoverLibmpv(customPath string) string {
	candidates := make([]string, 0, 6)
	if strings.TrimSpace(customPath) != "" {
		candidates = append(candidates, strings.TrimSpace(customPath))
	}

	// 仅扫描应用自身 runtime/libmpv 目录中的同进程动态库
	libDir := filepath.Join(m.runtimeDir, "libmpv")
	switch runtime.GOOS {
	case "darwin":
		candidates = append(candidates,
			filepath.Join(libDir, "libmpv.dylib"),
			filepath.Join(libDir, "libmpv.2.dylib"),
			filepath.Join(m.runtimeDir, "libmpv.dylib"),
			filepath.Join(m.runtimeDir, "libmpv.2.dylib"),
		)
	case "windows":
		candidates = append(candidates,
			filepath.Join(libDir, "libmpv-2.dll"),
			filepath.Join(libDir, "mpv-2.dll"),
			filepath.Join(m.runtimeDir, "libmpv-2.dll"),
		)
	default:
		candidates = append(candidates,
			filepath.Join(libDir, "libmpv.so.2"),
			filepath.Join(libDir, "libmpv.so.1"),
			filepath.Join(libDir, "libmpv.so"),
			// Linux 各发行版 ABI 差异大，优先复用系统包管理器安装的 libmpv2 / libmpv1
			"/usr/lib/x86_64-linux-gnu/libmpv.so.2",
			"/usr/lib/aarch64-linux-gnu/libmpv.so.2",
			"/usr/lib64/libmpv.so.2",
			"/usr/lib/libmpv.so.2",
			"/usr/local/lib/libmpv.so.2",
			"/usr/lib/x86_64-linux-gnu/libmpv.so.1",
			"/usr/lib/aarch64-linux-gnu/libmpv.so.1",
			"/usr/lib64/libmpv.so.1",
			"/usr/lib/libmpv.so.1",
			"/usr/lib/x86_64-linux-gnu/libmpv.so",
			"/usr/lib/aarch64-linux-gnu/libmpv.so",
			"/usr/lib64/libmpv.so",
			"/usr/lib/libmpv.so",
		)
	}

	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	if runtime.GOOS == "linux" {
		if found := discoverLinuxLibmpvViaLdconfig(); found != "" {
			return found
		}
	}
	return ""
}

// discoverLinuxLibmpvViaLdconfig 通过 ldconfig -p 扫描系统动态库缓存，兼容非标准 multiarch 或自定义前缀路径。
func discoverLinuxLibmpvViaLdconfig() string {
	out, err := exec.Command("ldconfig", "-p").Output()
	if err != nil {
		return ""
	}
	var fallback string
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.Contains(line, "libmpv.so") {
			continue
		}
		idx := strings.Index(line, "=>")
		if idx < 0 {
			continue
		}
		p := strings.TrimSpace(line[idx+2:])
		if p == "" {
			continue
		}
		info, statErr := os.Stat(p)
		if statErr != nil || info.IsDir() {
			continue
		}
		if strings.Contains(filepath.Base(p), "libmpv.so.2") {
			return p
		}
		if fallback == "" {
			fallback = p
		}
	}
	return fallback
}

func detectChapterSkipKind(title string) string {
	low := strings.ToLower(strings.TrimSpace(title))
	if low == "" {
		return ""
	}
	for _, kw := range []string{"opening", "intro", "片头"} {
		if strings.Contains(low, kw) {
			return "op"
		}
	}
	if low == "op" || (strings.HasPrefix(low, "op") && len(low) <= 4) {
		return "op"
	}
	for _, kw := range []string{"ending", "outro", "片尾"} {
		if strings.Contains(low, kw) {
			return "ed"
		}
	}
	if low == "ed" || (strings.HasPrefix(low, "ed") && len(low) <= 4) {
		return "ed"
	}
	return ""
}

// decodedComponentDepth 只从已知像素格式读取分量位深。videotoolbox 等硬件表面名称本身不包含位深。
func decodedComponentDepth(format string) string {
	pf := strings.ToLower(strings.TrimSpace(format))
	pf = strings.TrimSuffix(strings.TrimSuffix(pf, "le"), "be")
	switch pf {
	case "p010", "p210", "p410":
		return "10-bit"
	case "p012", "p212", "p412":
		return "12-bit"
	case "p016", "p216", "p416":
		return "16-bit"
	case "nv12", "nv21", "nv16", "nv24", "nv42", "yuyv422", "uyvy422",
		"rgb24", "bgr24", "rgba", "bgra", "argb", "abgr", "rgb0", "bgr0", "0rgb", "0bgr", "gray", "gray8":
		return "8-bit"
	}

	switch {
	case strings.HasPrefix(pf, "yuv"), strings.HasPrefix(pf, "gbr"):
		if strings.HasSuffix(pf, "p") {
			return "8-bit"
		}
		for _, bits := range []string{"9", "10", "12", "14", "16"} {
			if strings.HasSuffix(pf, "p"+bits) {
				return bits + "-bit"
			}
		}
	}
	return ""
}

// formatColorInfo 显示解码帧参数。PQ 是传输曲线，不能据此判定 HDR10 或杜比视界。
func formatColorInfo(pixfmt, hwPixfmt, primaries, gamma string) string {
	var parts []string
	depth := decodedComponentDepth(hwPixfmt)
	if depth == "" {
		depth = decodedComponentDepth(pixfmt)
	}
	if depth != "" {
		parts = append(parts, depth)
	}

	pr := strings.ToLower(strings.TrimSpace(primaries))
	switch {
	case strings.Contains(pr, "2020"):
		parts = append(parts, "BT.2020")
	case pr == "display-p3" || pr == "p3-d65":
		parts = append(parts, "Display P3")
	case strings.Contains(pr, "p3") || strings.Contains(pr, "dci"):
		parts = append(parts, "DCI-P3")
	case strings.Contains(pr, "709"):
		parts = append(parts, "BT.709")
	case pr != "" && pr != "unknown" && pr != "auto" && pr != "unspecified" && pr != "(null)" && pr != "null":
		parts = append(parts, strings.ToUpper(pr))
	}

	gm := strings.ToLower(strings.TrimSpace(gamma))
	if hdr := hdrTransferLabel(gm); hdr != "" {
		parts = append(parts, hdr)
	} else if gm == "srgb" || gm == "bt.1886" || gm == "bt.709" || strings.HasPrefix(gm, "gamma") {
		parts = append(parts, "SDR")
	}
	return strings.Join(parts, " · ")
}

// hdrTransferLabel 仅识别需要 HDR 输出的传输曲线，BT.2020 SDR 不触发 EDR。
func hdrTransferLabel(gamma string) string {
	gm := strings.ToLower(strings.TrimSpace(gamma))
	switch {
	case gm == "pq" || strings.Contains(gm, "2084"):
		return "PQ (HDR)"
	case gm == "hlg" || gm == "arib-std-b67":
		return "HLG (HDR)"
	default:
		return ""
	}
}

// formatAudioInfo 将音频编码、声道数与采样率整理为紧凑标签（如 FLAC · 5.1 · 48 kHz）。
func formatAudioInfo(codec string, channels, sampleRate int) string {
	var parts []string
	if c := strings.ToUpper(strings.TrimSpace(codec)); c != "" {
		parts = append(parts, c)
	}
	switch channels {
	case 1:
		parts = append(parts, "1.0")
	case 2:
		parts = append(parts, "2.0")
	case 6:
		parts = append(parts, "5.1")
	case 8:
		parts = append(parts, "7.1")
	default:
		if channels > 0 {
			parts = append(parts, fmt.Sprintf("%dch", channels))
		}
	}
	if sampleRate > 0 {
		khz := float64(sampleRate) / 1000.0
		if sampleRate%1000 == 0 {
			parts = append(parts, fmt.Sprintf("%.0f kHz", khz))
		} else {
			parts = append(parts, fmt.Sprintf("%.1f kHz", khz))
		}
	}
	return strings.Join(parts, " · ")
}

func readStringProp(api *libmpvAPI, ctx uintptr, name string) string {
	ptr := api.getPropertyString(ctx, name)
	if ptr == nil {
		return ""
	}
	defer api.free(ptr)
	return goStringFromPtr(ptr)
}

func readFloatProp(api *libmpvAPI, ctx uintptr, name string) float64 {
	str := readStringProp(api, ctx, name)
	if str == "" {
		return 0
	}
	v, _ := strconv.ParseFloat(strings.TrimSpace(str), 64)
	return v
}

// goStringFromPtr 在原生字符串释放前复制内容，用指针偏移保留地址类型。
func goStringFromPtr(ptr *byte) string {
	if ptr == nil {
		return ""
	}
	var bytes []byte
	for i := uintptr(0); ; i++ {
		b := *(*byte)(unsafe.Add(unsafe.Pointer(ptr), i))
		if b == 0 {
			break
		}
		bytes = append(bytes, b)
	}
	return string(bytes)
}

func quoteMPV(s string) string {
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

// mpvTrackItem 对应播放器解封装后读取的轨道信息。
type mpvTrackItem struct {
	ID       int    `json:"id"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	Lang     string `json:"lang"`
	Selected bool   `json:"selected"`
	External bool   `json:"external"`
	Default  bool   `json:"default"`
	Index    *int   `json:"ff-index"`
	Codec    string `json:"codec"`
	Path     string `json:"external-filename"`
}

// applyInitialTrackSelection 映射详情页选择到本次解封装的实际轨道 ID。
func (m *Manager) applyInitialTrackSelection(api *libmpvAPI, ctx uintptr, req PlayRequest) {
	var audioSelected bool
	if choice := req.TrackSelection; choice != nil {
		tracks := readPlaybackTracks(api, ctx)
		if id := requestedTrackID(tracks, "audio", choice.Audio); id > 0 {
			audioSelected = api.setPropertyString(ctx, "aid", strconv.Itoa(id)) >= 0
		}
		if choice.Subtitle != nil && !choice.Subtitle.Track.External && !choice.SubtitlesOff {
			if id := requestedTrackID(tracks, "sub", choice.Subtitle); id > 0 && api.setPropertyString(ctx, "sid", strconv.Itoa(id)) >= 0 {
				m.userPickedSub.Store(true)
			}
		}
	}
	if !audioSelected {
		ensurePreferredAudioSelected(api, ctx, req.Settings.PreferAudioLang)
	}
}

// readPlaybackTracks 读取 mpv 识别到的实际轨道。
func readPlaybackTracks(api *libmpvAPI, ctx uintptr) []mpvTrackItem {
	raw := readStringProp(api, ctx, "track-list")
	var tracks []mpvTrackItem
	if raw == "" || json.Unmarshal([]byte(raw), &tracks) != nil {
		return nil
	}
	return tracks
}

// ensurePreferredAudioSelected 只在确实匹配首选语言时显式选轨，其余情况沿用 mpv 原生选择。
func ensurePreferredAudioSelected(api *libmpvAPI, ctx uintptr, preferLang string) {
	prefs := splitLangTokens(preferLang)
	if len(prefs) == 0 {
		return
	}
	var audio []mpvTrackItem
	for _, track := range readPlaybackTracks(api, ctx) {
		if track.Type == "audio" {
			audio = append(audio, track)
		}
	}
	rankAudioTracks(audio, preferLang)
	if len(audio) > 0 && !audio[0].Selected && audioLanguageScore(audio[0].Lang, prefs) > 0 {
		_ = api.setPropertyString(ctx, "aid", strconv.Itoa(audio[0].ID))
	}
}

// ensureSubtitleSelected 用播放时可读到的轨道更新主字幕，跳过弹幕轨。
func ensureSubtitleSelected(api *libmpvAPI, ctx uintptr, preferLang string) {
	tracks := readPlaybackTracks(api, ctx)
	chosenID, currentID := pickBestSubtitleID(tracks, preferLang)
	if chosenID > 0 && chosenID != currentID {
		log.Printf("[AniKino][Player] 自动切换主字幕：sid %d -> %d（prefer=%q）", currentID, chosenID, preferLang)
		_ = api.setPropertyString(ctx, "sid", strconv.Itoa(chosenID))
	}
}

// pickBestSubtitleID 在外挂字幕挂载完成后对全部非弹幕字幕轨打分，避免内封默认日语字幕压过外挂简体字幕。
func pickBestSubtitleID(tracks []mpvTrackItem, preferLang string) (chosenID int, currentSelectedID int) {
	var subs []mpvTrackItem
	for _, t := range tracks {
		if t.Type != "sub" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(t.Title), "Danmaku") {
			continue
		}
		if t.Selected && currentSelectedID == 0 {
			currentSelectedID = t.ID
		}
		subs = append(subs, t)
	}
	if len(subs) == 0 {
		return 0, currentSelectedID
	}

	bestID := 0
	bestScore := 0
	for _, t := range subs {
		sc := scoreSubtitleTrack(t, preferLang)
		if sc > bestScore {
			bestScore = sc
			bestID = t.ID
		}
	}
	if bestID > 0 {
		return bestID, currentSelectedID
	}
	// 所有字幕均未命中首选语言时：保留当前已选；若未选则优先外挂第一条，其次内封第一条
	if currentSelectedID > 0 {
		return currentSelectedID, currentSelectedID
	}
	for _, t := range subs {
		if t.External {
			return t.ID, currentSelectedID
		}
	}
	return subs[0].ID, currentSelectedID
}

func scoreSubtitleTrack(t mpvTrackItem, preferLang string) int {
	lang := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(t.Lang)), "_", "-")
	title := strings.ToLower(strings.TrimSpace(t.Title))
	prefs := splitLangTokens(preferLang)
	if len(prefs) == 0 {
		return 0
	}

	wantsSC := false
	wantsTC := false
	for _, p := range prefs {
		switch p {
		case "chs", "sc", "zh-hans", "zh-cn", "hans", "gb":
			wantsSC = true
		case "cht", "tc", "zh-hant", "zh-tw", "zh-hk", "hant", "big5":
			wantsTC = true
		}
	}

	score := 0
	// 1. 按用户首选语言代码顺序打分（越靠前分越高）
	for idx, p := range prefs {
		weight := 1000 - idx*20
		if weight < 200 {
			weight = 200
		}
		if lang != "" && (lang == p || strings.HasPrefix(lang, p+"-")) {
			if weight > score {
				score = weight
			}
			continue
		}
		if matchSubtitleToken(title, p) {
			if weight-10 > score {
				score = weight - 10
			}
		}
	}

	// 2. 中文/简繁/日/英语义别名兜底（兼容国内番剧常见的「简日/简体/繁日/中文/CHS/CHT/JPSC/SCJP/cmn」命名）
	prefAll := strings.ToLower(preferLang)
	wantsZH := wantsSC || wantsTC || strings.Contains(prefAll, "zho") || strings.Contains(prefAll, "chi") || strings.Contains(prefAll, "zh")
	if wantsZH {
		isSC := containsAny(title, "简", "chs", "hans", "gb", "jpsc", "scjp") ||
			matchSubtitleToken(title, "sc") ||
			lang == "chs" || lang == "zh-hans" || lang == "zh-cn" || lang == "cmn-hans"
		isTC := containsAny(title, "繁", "cht", "hant", "big5", "jptc", "tcjp") ||
			matchSubtitleToken(title, "tc") ||
			lang == "cht" || lang == "zh-hant" || lang == "zh-tw" || lang == "zh-hk" || lang == "cmn-hant"
		isZH := isSC || isTC ||
			containsAny(title, "中", "双语", "双字", "国语") ||
			lang == "zho" || lang == "chi" || lang == "zh" || lang == "cmn" ||
			strings.HasPrefix(lang, "zh-") || strings.HasPrefix(lang, "cmn-")

		if isZH && score == 0 {
			score = 600
		}
		if isZH {
			if wantsTC && !wantsSC {
				if isTC {
					score += 120
				} else if isSC {
					score += 40
				}
			} else {
				// 默认中文或简体偏好：简体明显优先于繁体与泛中文
				if isSC {
					score += 120
				} else if isTC {
					score += 40
				}
			}
		}
	} else if strings.Contains(prefAll, "jpn") || strings.Contains(prefAll, "ja") {
		if containsAny(title, "日", "jpn") || matchSubtitleToken(title, "ja") || matchSubtitleToken(title, "jp") || lang == "jpn" || lang == "ja" {
			if score == 0 {
				score = 600
			}
		}
	} else if strings.Contains(prefAll, "eng") || strings.Contains(prefAll, "en") {
		if containsAny(title, "英", "eng") || matchSubtitleToken(title, "en") || lang == "eng" || lang == "en" {
			if score == 0 {
				score = 600
			}
		}
	}

	// 3. 命中首选语言时，外挂字幕优先于同等级内封字幕
	if score > 0 && t.External {
		score += 35
	}
	return score
}

func splitLangTokens(raw string) []string {
	parts := strings.Split(strings.ToLower(raw), ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// matchSubtitleToken 对短英文语言代码（如 sc/tc/zh/ja/en）按非字母边界匹配，避免误伤普通英文单词。
func matchSubtitleToken(title, token string) bool {
	if title == "" || token == "" {
		return false
	}
	if len(token) >= 3 {
		return strings.Contains(title, token)
	}
	start := 0
	for {
		idx := strings.Index(title[start:], token)
		if idx < 0 {
			return false
		}
		abs := start + idx
		leftOK := abs == 0 || !isASCIILetter(title[abs-1])
		rightIdx := abs + len(token)
		rightOK := rightIdx == len(title) || !isASCIILetter(title[rightIdx])
		if leftOK && rightOK {
			return true
		}
		start = abs + len(token)
	}
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
