package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/bangumi"
	secret "github.com/wushuo894/ani-kino/internal/crypto"
	"github.com/wushuo894/ani-kino/internal/danmaku"
	"github.com/wushuo894/ani-kino/internal/logger"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/paths"
	"github.com/wushuo894/ani-kino/internal/player"
	"github.com/wushuo894/ani-kino/internal/source"
	"github.com/wushuo894/ani-kino/internal/source/anirss"
	"github.com/wushuo894/ani-kino/internal/source/emby"
	"github.com/wushuo894/ani-kino/internal/source/plex"
	"github.com/wushuo894/ani-kino/internal/store"
	"github.com/wushuo894/ani-kino/internal/stream"
	"log"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type remoteCountEntry struct {
	count     int
	expiresAt time.Time
	fetching  bool
}

// App 是通过 MyGo 绑定暴露给 Vue 前端的本机服务。
type App struct {
	paths    *paths.AppPaths
	logger   *logger.FileLogger
	store    *store.Store
	stream   *stream.Server
	player   *player.Manager
	registry *source.Registry
	emby     *emby.Client
	plex     *plex.Client
	anirss   *anirss.Client
	bangumi  *bangumi.Client

	winMu         sync.RWMutex
	mainWin       *mygo.Window
	trayMu        sync.Mutex
	tray          *mygo.Tray
	forceQuitting atomic.Bool
	quitPrompting atomic.Bool
	isFullscreen  atomic.Bool
	alwaysOnTop   atomic.Bool
	miniMode      atomic.Bool
	miniPrevW     int
	miniPrevH     int
	miniPrevX     int
	miniPrevY     int
	miniPrevTop   bool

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
	dmAnchors     map[string]danmakuAnchor
	dmPrefetch    map[string]prefetchedDanmaku

	updMu       sync.Mutex
	updStatus   model.AppUpdateStatus
	pendingUpd  *mygo.Update
	cancelUpdDL context.CancelFunc

	dlMu            sync.Mutex
	pendingDeepLink *model.DeepLinkAction

	scanMu       sync.Mutex
	scanProgress map[string]model.ScanProgress
	scanCancels  map[string]context.CancelFunc
	scanEmitAt   map[string]time.Time
	countMu      sync.RWMutex
	remoteCounts map[string]remoteCountEntry

	npMu              sync.Mutex
	npMeta            nowPlayingMeta
	npLastSyncAt      time.Time
	dbCleanupRunning  atomic.Bool
	webdavSyncRunning atomic.Bool
	webdavAutoMu      sync.Mutex
	webdavAutoTimer   *time.Timer
	webdavAutoClosing bool
	powerMu           sync.Mutex
	releasePlayAwake  func()
	releaseScanAwake  func()
	powerOffs         []func()

	settingsPatchMu    sync.Mutex
	settingsPatchTimer *time.Timer
	pendingVol         *int
	pendingMuted       *bool
	pendingSubStyle    *model.SubtitleStyleOptions
	pendingVideoOpts   *model.VideoQualityOptions
}

// SetMainWindow 注入主窗口实例，供单窗口同进程 libmpv 视频层嵌入，并监听全屏状态避免轮询抢占主线程。
func (a *App) SetMainWindow(w *mygo.Window) {
	a.winMu.Lock()
	a.mainWin = w
	a.winMu.Unlock()
	if w != nil {
		w.OnEnterFullScreen(func() {
			a.isFullscreen.Store(true)
			if a.player != nil {
				a.player.EndWindowTransition()
			}
		})
		w.OnLeaveFullScreen(func() {
			a.isFullscreen.Store(false)
			if a.player != nil {
				a.player.EndWindowTransition()
			}
		})
	}
}

// SaveWindowBounds 在用户开启「记住窗口大小与位置」且非全屏时持久化主窗口几何信息。
func (a *App) SaveWindowBounds(w, h, x, y int) {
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

func newApp() (*App, error) {
	p, err := paths.Resolve()
	if err != nil {
		return nil, fmt.Errorf("解析应用目录失败：%w", err)
	}
	fl, _ := logger.Init(p.LogDir)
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
		netproxy.Configure(cfg)
		srv.SetMaxCacheMB(cfg.ImageCacheMaxMB)
		srv.EnforceCacheLimitAsync()
	}

	embyCli := emby.NewClient(srv.RemoteImageURL)
	plexCli := plex.NewClient(srv.RemoteImageURL)
	aniCli := anirss.NewClient(srv.RemoteImageURL)

	return &App{
		paths:        p,
		logger:       fl,
		store:        st,
		stream:       srv,
		player:       player.NewManager(p.RuntimeDir, p.ShaderDir, p.FontDir, p.CacheDir, p.LogDir),
		registry:     source.NewDefaultRegistry(st, embyCli, plexCli, aniCli),
		emby:         embyCli,
		plex:         plexCli,
		anirss:       aniCli,
		bangumi:      bangumi.NewClient(),
		scanProgress: make(map[string]model.ScanProgress),
		scanCancels:  make(map[string]context.CancelFunc),
		scanEmitAt:   make(map[string]time.Time),
		remoteCounts: make(map[string]remoteCountEntry),
	}, nil
}

// Shutdown 释放流服务、播放器与数据库连接。
func (a *App) Shutdown() {
	a.syncTray(false)
	a.clearNowPlaying()
	a.shutdownPowerManagement()
	if a.player != nil {
		if err := a.player.Stop(); err != nil {
			log.Printf("[AniKino] 停止播放失败：%v", err)
		}
	}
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
