package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/bangumi"
	secret "github.com/wushuo894/ani-kino/internal/crypto"
	"github.com/wushuo894/ani-kino/internal/danmaku"
	"github.com/wushuo894/ani-kino/internal/downloader"
	"github.com/wushuo894/ani-kino/internal/logger"
	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/paths"
	"github.com/wushuo894/ani-kino/internal/player"
	"github.com/wushuo894/ani-kino/internal/plugin"
	"github.com/wushuo894/ani-kino/internal/source"
	"github.com/wushuo894/ani-kino/internal/source/anirss"
	"github.com/wushuo894/ani-kino/internal/source/emby"
	"github.com/wushuo894/ani-kino/internal/source/plex"
	"github.com/wushuo894/ani-kino/internal/store"
	"github.com/wushuo894/ani-kino/internal/stream"
	"golang.org/x/sync/singleflight"
	"log"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// appIconPNG 由 main 包通过 go:embed 注入，供系统托盘与窗口图标复用。
var appIconPNG []byte

// deepLinkEvent 向前端广播 anikino:// 自定义协议唤起事件。
var deepLinkEvent = mygo.NewEvent[model.DeepLinkAction]("deeplink")

// scanProgressEvent 向前端实时推送全页面可见的扫描与刮削进度。
var scanProgressEvent = mygo.NewEvent[model.ScanProgress]("scanProgress")

// webdavSyncEvent 在后台 WebDAV 自动拉取合并完成后通知前端静默刷新数据。
var webdavSyncEvent = mygo.NewEvent[model.WebDAVSyncResult]("webdavSync")

// playbackFailureEvent 在正常播放意外中断时通知前端保留播放器。
var playbackFailureEvent = mygo.NewEvent[model.PlaybackFailureNotice]("playbackFailure")

// playbackFirstFrameEvent 提示播放页读取就绪状态，实际遮罩仍按当前播放快照控制。
var playbackFirstFrameEvent = mygo.NewEvent[uint64]("playbackFirstFrame")

// playbackEndedEvent 在单集或直链自然播完且不自动连播时通知前端立即遮盖背景并退出播放页。
var playbackEndedEvent = mygo.NewEvent[uint64]("playbackEnded")

// playbackProgressSavedEvent 通知前端补传或远端停止上报已完成。
var playbackProgressSavedEvent = mygo.NewEvent[string]("playbackProgressSaved")

// windowFrameChangedEvent 同步同一次读取的原生窗口全屏和最大化状态。
var windowFrameChangedEvent = mygo.NewEvent[model.WindowFrameState]("windowFrameChanged")

// downloadProgressEvent 向前端实时推送媒体下载任务队列的进度、速率与状态变更。
var downloadProgressEvent = mygo.NewEvent[model.DownloadSummaryEvent]("downloadProgress")

type remoteCountEntry struct {
	count       int
	countKnown  bool
	online      bool
	onlineKnown bool
	expiresAt   time.Time
	fetching    bool
}

type playDetailCacheEntry struct {
	episodesUntil time.Time // 仅稳定媒体源的选集可比用户状态保留更久。
	detail        model.PlayDetail
	expiresAt     time.Time
}

type playDetailFlight struct {
	done   chan struct{}
	detail model.PlayDetail
	err    error
}

type adminCacheEntry struct {
	isAdmin     bool
	canDownload bool
	expiresAt   time.Time
}

type resolvedStreamCacheEntry struct {
	stream    model.ResolvedStream
	expiresAt time.Time
}

// App 是通过 MyGo 绑定暴露给 Vue 前端的本机服务。
type App struct {
	paths      *paths.AppPaths
	logger     *logger.FileLogger
	store      *store.Store
	stream     *stream.Server
	player     *player.Manager
	registry   *source.Registry
	plugins    *plugin.Manager
	emby       *emby.Client
	plex       *plex.Client
	anirss     *anirss.Client
	bangumi    *bangumi.Client
	downloader *downloader.Manager

	playbackProgressMu sync.Mutex
	playbackProgress   *playbackProgress
	playbackSendMu     sync.Mutex
	playbackReportCtx  context.Context
	playbackReportStop context.CancelFunc
	playbackWorkers    sync.WaitGroup
	playbackClosing    bool
	playbackRetryStop  context.CancelFunc
	playbackRetryDone  chan struct{}

	aiSubMu   sync.RWMutex
	aiSubProg model.AISubtitleTranslateProgress

	winMu           sync.RWMutex
	mainWin         *mygo.Window
	trayMu          sync.Mutex
	tray            *mygo.Tray
	forceQuitting   atomic.Bool
	quitPrompting   atomic.Bool
	isFullscreen    atomic.Bool
	alwaysOnTop     atomic.Bool
	miniMode        atomic.Bool
	privacyUnlocked atomic.Bool // 当前会话是否已解锁隐私锁（显示隐藏播放源，重启默认锁定）
	miniPrevW       int
	miniPrevH       int
	miniPrevX       int
	miniPrevY       int
	miniPrevTop     bool

	windowFrameRevision  uint64 // 只在 UI 线程读写。
	linuxWindowMaximized bool   // GTK 事件先于 GtkWindow 属性更新，以事件值为准。
	windowCornerClip     windowCornerClip

	// 退出与关闭状态只在主线程的窗口和应用回调中读写。
	windowClosePending bool
	quitRequested      bool
	sessionEnding      bool

	dmMu          sync.Mutex
	dmRequest     danmakuRequest
	curDmSourceID string
	curDmItemID   string
	curDmEpID     string
	curDmSeason   int
	curDmEpisode  float64
	curDmEpIndex  int
	curDmXML      string
	curDmAPIURL   string
	curDmAPIKey   string
	curDmAPIEp    int64
	curDmOffset   float64
	curDmComments []danmaku.Comment
	curDmVersion  int64
	curDmMatch    *model.DanmakuMatchInfo
	dmAnchors     map[string]danmakuAnchor
	dmPrefetch    map[string]prefetchedDanmaku
	itemLibMu     sync.RWMutex
	itemLibCache  map[string]string

	updMu       sync.Mutex
	updStatus   model.AppUpdateStatus
	pendingUpd  *mygo.Update
	cancelUpdDL context.CancelFunc

	dlMu            sync.Mutex
	pendingDeepLink *model.DeepLinkAction

	subtitleSearches sync.Map // 搜索会话 ID → *subtitleSearch，同批关键词共享取消信号

	scanMu       sync.Mutex
	scanProgress map[string]model.ScanProgress
	scanCancels  map[string]context.CancelFunc
	scanEmitAt   map[string]time.Time
	countMu      sync.RWMutex
	remoteCounts map[string]*remoteCountEntry

	recommendations recommendationCache

	warmingEpisode      atomic.Bool        // 预热只允许一个首块请求，避免连续选集挤占播放带宽。
	nativeEpisodeProbes singleflight.Group // 选集预览与起播共用同一集的轨道请求
	detailCacheMu       sync.Mutex
	detailCache         map[string]playDetailCacheEntry
	detailFlights       map[string]*playDetailFlight
	adminCacheMu        sync.RWMutex
	adminCache          map[string]adminCacheEntry
	lineFailoverMu      sync.Mutex
	lineFailovers       map[string]*lineFailoverAttempt
	resolveCacheMu      sync.Mutex
	resolveCache        map[streamKey]resolvedStreamCacheEntry
	resolveFlights      map[streamKey]*streamFlight

	npMu                 sync.Mutex
	npMeta               nowPlayingMeta
	npLastSyncAt         time.Time
	dbCleanupRunning     atomic.Bool
	webdavSyncRunning    atomic.Bool
	webdavAutoMu         sync.Mutex
	cloudSettingsMu      sync.Mutex
	webdavLastPullAt     time.Time
	webdavLastPullTarget string
	webdavPullRevision   string
	webdavPullTimer      *time.Timer
	webdavPullRetry      bool
	webdavPushDue        time.Time
	webdavAutoTimer      *time.Timer
	webdavAutoClosing    bool
	powerMu              sync.Mutex
	releasePlayAwake     func()
	releaseScanAwake     func()
	releaseDownloadAwake func()
	powerOffs            []func()
	dlPauseMu            sync.Mutex
	dlPausedByPlay       []string
	playingOffline       atomic.Bool

	settingsPatchMu    sync.Mutex
	settingsPatchTimer *time.Timer
	pendingVol         *int
	pendingMuted       *bool
	pendingSubStyle    *model.SubtitleStyleOptions
	pendingVideoOpts   playerVideoSettingsPatch
}

// setMainWindow 注入主窗口实例，供单窗口同进程 libmpv 视频层嵌入，并监听原生窗口状态避免轮询抢占主线程。
func (a *App) setMainWindow(w *mygo.Window) {
	a.winMu.Lock()
	a.mainWin = w
	a.winMu.Unlock()
	if w == nil {
		return
	}
	if runtime.GOOS == "linux" {
		mygo.RunOnMain(func() { a.linuxWindowMaximized = w.IsMaximized() })
	}
	if usesWindowsWebViewCorners() {
		syncCorners := func() { a.windowCornerClip.sync(w, false) }
		w.OnShow(syncCorners)
		w.OnResize(syncCorners)
		w.OnMove(syncCorners)
		w.OnEnterFullScreen(syncCorners)
		w.OnLeaveFullScreen(syncCorners)
		// 主窗口创建时可能已显示，先应用一次初始裁剪。
		mygo.RunOnMain(syncCorners)
	} else if runtime.GOOS == "windows" {
		// Win11 上 MyGo 为原生阴影向客户区顶部延伸 1 个物理像素。
		// 最大化时透明主窗口会把这条边叠在视频上，回到普通窗口后再恢复阴影。
		syncShadow := func() {
			if w.IsDestroyed() || w.IsMinimized() {
				return
			}
			shadow := !w.IsMaximized() && !w.IsFullScreen()
			if w.HasShadow() != shadow {
				w.SetHasShadow(shadow)
			}
		}
		// 从最小化或全屏恢复时可能直接回到最大化，按实际窗口状态同步。
		w.OnMaximize(syncShadow)
		w.OnUnmaximize(syncShadow)
		w.OnRestore(syncShadow)
		w.OnEnterFullScreen(syncShadow)
		w.OnLeaveFullScreen(syncShadow)
		mygo.RunOnMain(syncShadow)
	}
	emitFrame := func() { _ = windowFrameChangedEvent.Emit(w, a.readWindowFrameState(w)) }
	syncMaximizedFrame := func(maximized bool) {
		if runtime.GOOS == "linux" {
			a.linuxWindowMaximized = maximized
		}
		emitFrame()
		// GTK 视频层在暂停时也需要按新的最大化状态重新裁切。
		if runtime.GOOS == "linux" && a.player != nil {
			a.player.EndWindowTransition()
		}
	}
	w.OnMaximize(func() { syncMaximizedFrame(true) })
	w.OnUnmaximize(func() { syncMaximizedFrame(false) })
	// 从最小化恢复时，系统可能回到普通窗口，也可能回到最大化窗口。
	w.OnRestore(emitFrame)
	w.OnEnterFullScreen(func() {
		a.isFullscreen.Store(true)
		emitFrame()
		if a.player != nil {
			a.player.EndWindowTransition()
		}
	})
	w.OnLeaveFullScreen(func() {
		a.isFullscreen.Store(false)
		emitFrame()
		if a.player != nil {
			a.player.EndWindowTransition()
		}
	})
}

// GetWindowFrameState 返回当前主窗口状态，供前端初始化窗口控制与圆角。
func (a *App) GetWindowFrameState() model.WindowFrameState {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	return a.readWindowFrameState(w)
}

// readWindowFrameState 在同一次 UI 线程调用中读取窗口标志并编号。
func (a *App) readWindowFrameState(w *mygo.Window) (state model.WindowFrameState) {
	mygo.RunOnMain(func() {
		if w == nil || w.IsDestroyed() {
			return
		}
		// GTK 信号回调里查询 IsMaximized 会得到变更前的值。
		maximized := a.linuxWindowMaximized
		if runtime.GOOS != "linux" {
			maximized = w.IsMaximized()
		}
		a.windowFrameRevision++
		state = model.WindowFrameState{
			Revision:       a.windowFrameRevision,
			Maximized:      maximized,
			Fullscreen:     w.IsFullScreen(),
			WebViewCorners: runtime.GOOS == "linux" || usesWindowsWebViewCorners(),
		}
	})
	return state
}

// saveWindowBounds 在用户开启「记住窗口大小与位置」且非全屏时持久化主窗口几何信息。
func (a *App) saveWindowBounds(w, h, x, y int) {
	if a.isFullscreen.Load() || w < 920 || h < 620 {
		return
	}
	cfg, err := a.store.GetSettings()
	if err != nil || !cfg.RememberWindowBounds {
		return
	}
	if cfg.WindowWidth == w && cfg.WindowHeight == h && cfg.WindowX == x && cfg.WindowY == y {
		return
	}
	cfg.WindowWidth = w
	cfg.WindowHeight = h
	cfg.WindowX = x
	cfg.WindowY = y
	_ = a.store.SaveSettings(cfg)
}

func (a *App) mainWindowHandle() uintptr {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w == nil || w.IsDestroyed() {
		return 0
	}
	return w.NativeHandle()
}

// New 初始化应用核心服务实例并注入嵌入图标字节。
func New(iconPNG []byte) (*App, error) {
	if len(iconPNG) > 0 {
		appIconPNG = iconPNG
	}
	model.SetAppVersion(mygo.App.Version())
	p, err := paths.Resolve()
	if err != nil {
		return nil, fmt.Errorf("解析应用目录失败：%w", err)
	}
	fl, logErr := logger.Init(p.LogDir)
	if logErr != nil {
		// 文件日志不可用时，标准库日志仍会写入 stderr。
		log.Printf("[AniKino][Logger] 日志初始化失败：%v", logErr)
	}
	box, err := secret.Open(p.ConfigDir)
	if err != nil {
		_ = fl.Close()
		return nil, fmt.Errorf("初始化加密密钥失败：%w", err)
	}
	st, err := store.Open(p.DBFile, box)
	if err != nil {
		_ = fl.Close()
		return nil, fmt.Errorf("打开 SQLite 数据库失败：%w", err)
	}
	srv, err := stream.Start(st, p.CacheDir)
	if err != nil {
		_ = st.Close()
		_ = fl.Close()
		return nil, fmt.Errorf("启动本地流服务失败：%w", err)
	}

	if cfg, err := st.GetSettings(); err == nil {
		logDiagnosticSettings("startup", cfg)
		netproxy.Configure(cfg)
		srv.SetMaxCacheMB(cfg.ImageCacheMaxMB)
		srv.EnforceCacheLimitAsync()
	}

	// 内置更新器和应用 API 共用代理及直连名单。
	mygo.Updater.SetHTTPClient(netproxy.SharedHTTPClient(false, 0))

	embyCli := emby.NewClient(srv.RemoteImageURL)
	plexCli := plex.NewClient(srv.RemoteImageURL)
	aniCli := anirss.NewClient(srv.RemoteImageURL)

	app := &App{
		paths:         p,
		logger:        fl,
		store:         st,
		stream:        srv,
		player:        player.NewManager(p.RuntimeDir, p.ShaderDir, p.FontDir, p.CacheDir, p.LogDir),
		registry:      source.NewDefaultRegistry(st, embyCli, plexCli, aniCli),
		emby:          embyCli,
		plex:          plexCli,
		anirss:        aniCli,
		bangumi:       bangumi.NewClient(),
		scanProgress:  make(map[string]model.ScanProgress),
		scanCancels:   make(map[string]context.CancelFunc),
		scanEmitAt:    make(map[string]time.Time),
		remoteCounts:  make(map[string]*remoteCountEntry),
		detailCache:   make(map[string]playDetailCacheEntry),
		detailFlights: make(map[string]*playDetailFlight),
		adminCache:    make(map[string]adminCacheEntry),
		itemLibCache:  make(map[string]string),
	}
	app.player.SetPlaybackHLSHost(srv.MountPlaybackHLS, srv.BlurayPlaylist)
	app.player.SetPlaybackSpeedProvider(srv.PlaybackSpeedBytes)
	srv.SetFFmpegResolver(player.FindFFmpegBinary)
	app.plugins = plugin.NewManager(p.PluginsDir, model.CurrentAppVersion(), app.registry, srv.RemoteImageURL)
	// 刮削插件留空 accessToken 时，自动复用「设置 → Bangumi 追番同步」已填写的 Token，避免重复配置
	app.plugins.SetConfigFallback(func(pluginID string, cfg map[string]string) {
		if pluginID != "ani-kino-plugin-bangumi" || strings.TrimSpace(cfg["accessToken"]) != "" {
			return
		}
		if s, err := app.store.GetSettings(); err == nil {
			if tok := strings.TrimSpace(s.BangumiToken); tok != "" {
				cfg["accessToken"] = tok
			}
		}
	})
	app.plugins.LoadAll()
	srv.SetImageHeaderProvider(func(src model.MediaSource, targetURL string) map[string]string {
		if ihp, ok := app.registry.AsImageHeader(src.Type); ok {
			return ihp.ImageHeaders(src, targetURL)
		}
		return nil
	})
	srv.SetRemoteFailover(func(ctx context.Context, src model.MediaSource, path string, cause error) bool {
		return app.recoverSourceLine(ctx, src, cause, func(ctx context.Context, candidate model.MediaSource) error {
			return mediafs.VerifyHTTPFile(ctx, candidate, path)
		})
	})
	app.initDownloader()
	go logDiagnosticHardware()
	return app, nil
}

// InitWindowLifecycle 在主窗口创建完成后初始化平台桌面集成（灵动岛、防休眠、托盘与 WebDAV 自动同步）。
func InitWindowLifecycle(a *App, w *mygo.Window) {
	a.setMainWindow(w)
	a.initMacIsland()
	a.initPowerManagement()
	a.startAutoWebDAVSync()
	a.startPlaybackRetries()
	if cfg, err := a.GetSettings(); err == nil && cfg.EnableTray {
		a.syncTray(true)
	}
	// 首页首屏渲染后预热首选播放内核，把框架和动态库加载移出首次起播路径。
	go func() {
		time.Sleep(1500 * time.Millisecond)
		if a.forceQuitting.Load() || a.player == nil || a.store == nil {
			return
		}
		customPath := ""
		if cfg, err := a.store.GetSettings(); err == nil {
			if player.PreferredEngine(cfg.PlaybackEngine) == model.PlaybackEngineAVPlayer {
				if err := player.PrewarmAVPlayer(cfg.AVMetalFXUpscale); err != nil {
					log.Printf("[AniKino][Player] AVPlayer 框架预热失败：%v", err)
				}
				return
			}
			customPath = cfg.LibmpvPath
		}
		a.player.Preload(customPath)
	}()
}

// HandleBeforeQuit 处理应用退出前确认逻辑（系统关机强制放行，后台刮削中弹出确认）。
func HandleBeforeQuit(a *App, e *mygo.QuitEvent) {
	if e != nil && e.SessionEnding {
		a.sessionEnding = true
		a.forceQuitting.Store(true)
		return
	}
	if !a.confirmQuitIfScraping() {
		if e != nil {
			e.PreventDefault()
		}
		return
	}
	// 应用退出（如 ⌘Q）应关闭窗口，只有单独关闭窗口才适用最小化到托盘。
	a.quitRequested = stopsPlaybackBeforeWindowClose()
}

// stopsPlaybackBeforeWindowClose 判断视频层是否依赖窗口和原生主线程来释放。
func stopsPlaybackBeforeWindowClose() bool {
	return runtime.GOOS == "linux" || runtime.GOOS == "darwin"
}

// HandleWindowClose 处理主窗口关闭事件（保存窗口几何尺寸、最小化到托盘或刮削退出确认）。
func HandleWindowClose(a *App, w *mygo.Window, e *mygo.CloseEvent) {
	width, height := w.Size()
	x, y := w.Position()
	a.saveWindowBounds(width, height, x, y)
	if !a.forceQuitting.Load() && !a.quitRequested {
		if cfg, err := a.GetSettings(); err == nil && cfg.EnableTray && cfg.CloseToTray {
			if e != nil {
				e.PreventDefault()
			}
			w.Hide()
			return
		}
		if !a.confirmQuitIfScraping() && e != nil {
			e.PreventDefault()
			return
		}
	}
	if stopsPlaybackBeforeWindowClose() && !a.sessionEnding && a.player != nil && e != nil {
		e.PreventDefault()
		a.closeWindowAfterPlayback(w)
	}
}

// closeWindowAfterPlayback 保持 GTK 或 AppKit 事件循环活跃，直到播放器卸载视频层。
func (a *App) closeWindowAfterPlayback(w *mygo.Window) {
	if a.windowClosePending {
		return
	}
	a.windowClosePending = true
	go func() {
		err := a.player.StopForWindowClose()
		mygo.RunOnMain(func() {
			a.windowClosePending = false
			if err != nil {
				log.Printf("[AniKino] 关闭窗口前停止播放失败：%v", err)
				return
			}
			a.forceQuitting.Store(true)
			// 本次关闭已经通过确认。销毁最后一个窗口后由 MyGo 发起退出。
			w.Destroy()
		})
	}()
}

// shutdown 释放流服务、播放器与数据库连接。
func (a *App) shutdown() {
	// 先停止在途字幕请求，再关闭插件及数据库。
	a.subtitleSearches.Range(func(key, _ any) bool {
		a.CancelSubtitleSearch(key.(string))
		return true
	})
	if a.downloader != nil {
		a.downloader.Shutdown()
	}
	a.syncTray(false)
	a.clearNowPlaying()
	a.shutdownPowerManagement()
	if a.player != nil {
		if err := a.player.Stop(); err != nil {
			log.Printf("[AniKino] 停止播放失败：%v", err)
		}
	}
	a.waitForPlaybackProgress()
	a.stopPlaybackRetries()
	a.stopPlaybackReports()
	a.flushPlayerSettingsPatch()
	a.flushAutoWebDAVSyncOnShutdown()
	if a.stream != nil {
		_ = a.stream.Close()
	}
	if a.store != nil {
		_ = a.store.Close()
	}
	if a.logger != nil {
		log.Println("[AniKino] 应用正常退出")
		_ = a.logger.Close()
	}
}

// ---- 播放源管理 ----

func deriveDefaultSourceName(src model.MediaSource) string {
	if src.Type == model.SourceLocal {
		if len(src.LocalPaths) > 0 {
			base := filepath.Base(filepath.Clean(src.LocalPaths[0]))
			if base != "" && base != "." && base != string(filepath.Separator) {
				return base
			}
		}
		return "本地媒体库"
	}
	typeLabel := map[string]string{
		model.SourceEmby:     "Emby",
		model.SourceJellyfin: "Jellyfin",
		model.SourcePlex:     "Plex",
		model.SourceAniRSS:   "ANI-RSS",
	}[src.Type]
	if typeLabel == "" {
		typeLabel = "媒体源"
	}
	raw := strings.TrimSpace(src.URL)
	if raw != "" {
		if !strings.Contains(raw, "://") {
			raw = "http://" + raw
		}
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			return fmt.Sprintf("%s (%s)", typeLabel, u.Hostname())
		}
	}
	return typeLabel
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
