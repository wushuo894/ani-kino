package main

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"github.com/wushuo894/ani-kino/internal/bangumi"
	secret "github.com/wushuo894/ani-kino/internal/crypto"
	"github.com/wushuo894/ani-kino/internal/danmaku"
	"github.com/wushuo894/ani-kino/internal/logger"
	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/paths"
	"github.com/wushuo894/ani-kino/internal/player"
	"github.com/wushuo894/ani-kino/internal/scraper"
	"github.com/wushuo894/ani-kino/internal/source"
	"github.com/wushuo894/ani-kino/internal/source/anirss"
	"github.com/wushuo894/ani-kino/internal/source/emby"
	"github.com/wushuo894/ani-kino/internal/source/local"
	"github.com/wushuo894/ani-kino/internal/source/plex"
	"github.com/wushuo894/ani-kino/internal/store"
	"github.com/wushuo894/ani-kino/internal/stream"
	"github.com/wushuo894/ani-kino/internal/subtitle"
)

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
	alwaysOnTop  atomic.Bool
	miniMode     atomic.Bool
	miniPrevW    int
	miniPrevH    int
	miniPrevX    int
	miniPrevY    int
	miniPrevTop  bool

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
	remoteCounts map[string]int

	npMu             sync.Mutex
	npMeta           nowPlayingMeta
	npLastSyncAt     time.Time
	dbCleanupRunning  atomic.Bool
	webdavSyncRunning atomic.Bool
	webdavAutoMu      sync.Mutex
	webdavAutoTimer   *time.Timer
	webdavAutoClosing bool
	powerMu           sync.Mutex
	releasePlayAwake  func()
	releaseScanAwake  func()
	powerOffs         []func()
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
		remoteCounts: make(map[string]int),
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

// ListSources 返回全部播放源并附加当前扫描状态。
func (a *App) ListSources() ([]model.MediaSource, error) {
	list, err := a.store.ListSources()
	if err != nil {
		return nil, err
	}
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	for i := range list {
		if prog, ok := a.scanProgress[list[i].ID]; ok && prog.Running {
			list[i].Scanning = true
		}
		if list[i].Type == model.SourceEmby || list[i].Type == model.SourceJellyfin || list[i].Type == model.SourcePlex || list[i].Type == model.SourceAniRSS {
			if list[i].Type == model.SourceAniRSS {
				list[i].Online = strings.TrimSpace(list[i].APIKey) != ""
			} else {
				list[i].Online = list[i].Token != "" || list[i].APIKey != ""
			}
			if list[i].Type == model.SourceEmby || list[i].Type == model.SourceJellyfin {
				list[i].AvatarURL = a.emby.BuildAvatarURL(list[i])
			}
			a.countMu.RLock()
			cnt, ok := a.remoteCounts[list[i].ID]
			a.countMu.RUnlock()
			if !ok && list[i].Online {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				var fetched int
				var fetchErr error
				switch list[i].Type {
				case model.SourcePlex:
					fetched, fetchErr = a.plex.CountItems(ctx, list[i])
				case model.SourceAniRSS:
					fetched, fetchErr = a.anirss.CountItems(ctx, list[i])
				default:
					fetched, fetchErr = a.emby.CountItems(ctx, list[i])
				}
				if fetchErr == nil {
					cnt = fetched
					a.countMu.Lock()
					a.remoteCounts[list[i].ID] = fetched
					a.countMu.Unlock()
				}
				cancel()
			}
			list[i].ItemCount = cnt
		}
	}
	return list, nil
}

// SaveSource 新增或更新播放源，返回保存后的实体；未填写名称时自动按地址或目录推导默认名称。
func (a *App) SaveSource(src model.MediaSource) (model.MediaSource, error) {
	if src.Type == "" {
		src.Type = model.SourceLocal
	}
	if src.Type == model.SourceLocal && len(src.LocalPaths) == 0 {
		return src, errors.New("请至少选择一个本地刮削目录")
	}
	if src.Type != model.SourceLocal && strings.TrimSpace(src.URL) == "" {
		return src, errors.New("请填写播放源服务器地址")
	}
	src.Name = strings.TrimSpace(src.Name)
	if src.Name == "" {
		src.Name = deriveDefaultSourceName(src)
	}
	// Emby / Jellyfin / Plex 保存前自动完成一次认证以持久化 Token 与标识
	if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.emby.Authenticate(ctx, &src); err != nil {
			return src, err
		}
	} else if src.Type == model.SourcePlex {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.plex.Authenticate(ctx, &src); err != nil {
			return src, err
		}
	} else if src.Type == model.SourceAniRSS {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.anirss.Authenticate(ctx, &src); err != nil {
			return src, err
		}
	}
	if isLocalIndexedSource(src.Type) {
		if src.Type == model.SourceOpenList {
			src.Username = ""
			if strings.TrimSpace(src.APIKey) == "" {
				return src, errors.New("请填写 OpenList Token")
			}
		} else if src.Type != model.SourceLocal && len(src.LocalPaths) == 0 {
			src.LocalPaths = []string{"/"}
		}
		src.ScrapeLanguage = strings.TrimSpace(src.ScrapeLanguage)
		if src.ScrapeThreads < 0 {
			src.ScrapeThreads = 0
		} else if src.ScrapeThreads > 16 {
			src.ScrapeThreads = 16
		}
		if src.ScrapeDelayMs < 0 {
			src.ScrapeDelayMs = 0
		} else if src.ScrapeDelayMs > 30000 {
			src.ScrapeDelayMs = 30000
		}
		if src.ScrapeMaxBackdrops < 0 {
			src.ScrapeMaxBackdrops = 0
		} else if src.ScrapeMaxBackdrops > 10 {
			src.ScrapeMaxBackdrops = 10
		}
		if src.Type != model.SourceLocal {
			src.ScrapeWriteNFO = false
			src.ScrapeDownloadImages = false
		}
	}
	if src.ID == "" {
		src.ID = newID()
	}
	if err := a.store.SaveSource(src); err != nil {
		return src, err
	}
	saved, err := a.store.GetSource(src.ID)
	if err != nil {
		return src, err
	}
	if saved.Type == model.SourceEmby || saved.Type == model.SourceJellyfin || saved.Type == model.SourcePlex {
		saved.Online = saved.Token != "" || saved.APIKey != ""
	} else if saved.Type == model.SourceAniRSS {
		saved.Online = strings.TrimSpace(saved.APIKey) != ""
	} else if saved.Type == model.SourceOpenList {
		saved.Online = strings.TrimSpace(saved.URL) != "" && strings.TrimSpace(saved.APIKey) != ""
	} else if isRemoteFSSource(saved.Type) {
		saved.Online = strings.TrimSpace(saved.URL) != ""
	}
	if saved.Type != model.SourceLocal {
		a.scheduleAutoWebDAVPush("save-source")
	}
	return *saved, nil
}

// isLocalIndexedSource 判断播放源是否采用本地 SQLite 索引与刮削流水线（本地目录 / WebDAV / SMB / NFS）。
func isLocalIndexedSource(srcType string) bool {
	return srcType == model.SourceLocal || isRemoteFSSource(srcType)
}

// isRemoteFSSource 判断播放源是否为远程文件系统（WebDAV / OpenList / SMB / NFS），用于启用防网盘风控策略。
func isRemoteFSSource(srcType string) bool {
	return srcType == model.SourceWebDAV || srcType == model.SourceOpenList || srcType == model.SourceSMB || srcType == model.SourceNFS
}

// BrowseRemoteDirs 统一浏览 WebDAV / OpenList / SMB / NFS 在指定远程路径下的子目录列表（供前端远程目录浏览器使用）。
func (a *App) BrowseRemoteDirs(src model.MediaSource, dirPath string) ([]model.RemoteDirEntry, error) {
	if strings.TrimSpace(src.URL) == "" {
		return nil, errors.New("请先填写服务器地址")
	}
	// 新建尚未保存的播放源 ID 为空，补临时占位 ID 以便 FormatRemotePath / ParseRemotePath 正确剥离协议前缀
	if strings.TrimSpace(src.ID) == "" {
		src.ID = "preview"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	target := mediafs.CleanRemoteRelPath(dirPath)

	var (
		entries []mediafs.Entry
		err     error
	)
	switch src.Type {
	case model.SourceWebDAV:
		dav, cErr := mediafs.NewWebDAV(src)
		if cErr != nil {
			return nil, cErr
		}
		entries, err = dav.ListSubDirs(ctx, target)
	case model.SourceOpenList:
		ol, cErr := mediafs.NewOpenListFS(src)
		if cErr != nil {
			return nil, cErr
		}
		entries, err = ol.ListSubDirs(ctx, target)
	case model.SourceSMB:
		smbFS, cErr := mediafs.NewSMB(src)
		if cErr != nil {
			return nil, cErr
		}
		defer smbFS.Close()
		entries, err = smbFS.ListSubDirs(ctx, target)
	case model.SourceNFS:
		nfsFS, cErr := mediafs.NewNFS(src)
		if cErr != nil {
			return nil, cErr
		}
		defer nfsFS.Close()
		entries, err = nfsFS.ListSubDirs(ctx, target)
	default:
		return nil, errors.New("当前播放源类型不支持远程目录浏览")
	}
	if err != nil {
		return nil, err
	}
	out := make([]model.RemoteDirEntry, 0, len(entries))
	for _, e := range entries {
		rel := e.Path
		if _, _, parsedRel, ok := mediafs.ParseRemotePath(e.Path); ok {
			rel = parsedRel
		}
		out = append(out, model.RemoteDirEntry{
			Name: e.Name,
			Path: mediafs.CleanRemoteRelPath(rel),
		})
	}
	return out, nil
}

// BrowseWebDAVDirs 兼容旧调用，委托给 BrowseRemoteDirs。
func (a *App) BrowseWebDAVDirs(src model.MediaSource, dirPath string) ([]model.RemoteDirEntry, error) {
	src.Type = model.SourceWebDAV
	return a.BrowseRemoteDirs(src, dirPath)
}

// TestSourceConnection 通过统一媒体源注册表测试播放源连通性与认证凭据。
func (a *App) TestSourceConnection(src model.MediaSource) (model.MediaSource, error) {
	provider, err := a.registry.Get(src.Type)
	if err != nil {
		return src, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return provider.TestConnection(ctx, src)
}

// DeleteSource 删除播放源；若该源被设为默认首页则自动回退到全部播放源。
func (a *App) DeleteSource(sourceID string) error {
	var deletedType string
	if src, err := a.store.GetSource(sourceID); err == nil && src != nil {
		deletedType = src.Type
	}
	if err := a.store.DeleteSource(sourceID); err != nil {
		return err
	}
	if cfg, err := a.store.GetSettings(); err == nil && cfg.DefaultHomeSourceID == sourceID {
		cfg.DefaultHomeSourceID = ""
		_ = a.store.SaveSettings(cfg)
	}
	if deletedType != model.SourceLocal {
		a.scheduleAutoWebDAVPush("delete-source")
	}
	return nil
}

// PickLocalDirectory 打开系统目录选择器。
func (a *App) PickLocalDirectory() (string, error) {
	entries, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:                      "选择本地刮削媒体目录",
		Directory:                  true,
		TreatPackagesAsDirectories: true,
	})
	if err != nil || len(entries) == 0 {
		return "", err
	}
	return entries[0], nil
}

// ScanMediaItem 触发单个作品（剧集/电影）的扫描与元数据刷新（兼容 Emby / Jellyfin / Plex / 本地源 / ANI-RSS）。
func (a *App) ScanMediaItem(sourceID, itemID string) (string, error) {
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil {
		return "", fmt.Errorf("未找到播放源：%w", err)
	}
	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.emby.RefreshLibrary(ctx, *src, itemID); err != nil {
			return "", fmt.Errorf("触发服务端扫描失败：%w", err)
		}
		return "已通知服务端开始扫描该作品", nil
	case model.SourcePlex:
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.plex.RefreshItem(ctx, *src, itemID); err != nil {
			return "", fmt.Errorf("触发 Plex 扫描失败：%w", err)
		}
		return "已通知 Plex 服务端开始扫描该作品", nil
	case model.SourceAniRSS:
		if err := a.RefreshAniRSSItem(sourceID, itemID); err != nil {
			return "", err
		}
		return "已触发 ANI-RSS 刷新该订阅", nil
	case model.SourceLocal, model.SourceWebDAV, model.SourceOpenList, model.SourceSMB, model.SourceNFS:
		cfg, err := a.store.GetSettings()
		if err != nil {
			return "", err
		}
		if !src.ScrapeEnabled || strings.TrimSpace(cfg.TMDBAPIKey) == "" {
			if err := a.ScanLocalSource(sourceID); err != nil {
				return "", err
			}
			return "已开始重新扫描媒体库", nil
		}
		item, err := a.store.GetLocalItem(itemID)
		if err != nil || item == nil {
			return "", fmt.Errorf("未找到本地作品：%w", err)
		}
		eps, err := a.store.ListLocalEpisodes(itemID)
		if err != nil {
			return "", err
		}
		sharedDir := false
		if all, listErr := a.store.ListLocalItems(item.SourceID); listErr == nil {
			for _, other := range all {
				if other.ID != item.ID && other.DirPath == item.DirPath {
					sharedDir = true
					break
				}
			}
		}
		fileStem, skipLocalWrite := resolveLocalWritePrefix(sharedDir, *item, eps)
		ctx, cancel := context.WithTimeout(context.Background(), singleScrapeTimeout(src.ScrapeDelayMs, len(eps)))
		defer cancel()
		out := a.newScraperEngineForSource(cfg, src).ScrapeOne(ctx, scraper.ScrapeTask{
			Item:           *item,
			Episodes:       eps,
			CleanTitle:     item.Title,
			HintYear:       item.Year,
			HintTMDBID:     item.TMDBID,
			EpisodeGroupID: item.EpisodeGroupID,
			SkipNFO:        skipLocalWrite,
			SkipArtwork:    skipLocalWrite,
			FileStemPrefix: fileStem,
			LockResult:     item.MetadataLocked,
		})
		if out.Err != nil {
			return "", fmt.Errorf("扫描刮削失败：%w", out.Err)
		}
		if !out.Matched {
			return "", errors.New("未在 TMDB 匹配到该作品，请在详情页手动识别")
		}
		if err := a.store.UpsertLocalItemWithEpisodes(item.SourceID, out.Item, out.Episodes); err != nil {
			return "", err
		}
		return fmt.Sprintf("已完成「%s」的扫描与刮削", out.Item.Title), nil
	default:
		return "", errors.New("当前播放源不支持作品扫描")
	}
}

// ScanMediaLibrary 触发指定媒体库扫描：本地源执行本地目录扫描与刮削，Emby / Jellyfin / Plex 通知服务端刷新对应媒体库。
func (a *App) ScanMediaLibrary(sourceID, libraryID string) (string, error) {
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return "", fmt.Errorf("未找到播放源：%w", err)
	}
	switch src.Type {
	case model.SourceLocal, model.SourceWebDAV, model.SourceOpenList, model.SourceSMB, model.SourceNFS:
		if err := a.ScanLocalSource(sourceID); err != nil {
			return "", err
		}
		return "已开始扫描媒体库", nil
	case model.SourceEmby, model.SourceJellyfin:
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.emby.RefreshLibrary(ctx, *src, libraryID); err != nil {
			return "", fmt.Errorf("触发服务端扫描失败：%w", err)
		}
		return "已通知服务端开始扫描该媒体库", nil
	case model.SourcePlex:
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.plex.RefreshLibrary(ctx, *src, libraryID); err != nil {
			return "", fmt.Errorf("触发 Plex 扫描失败：%w", err)
		}
		return "已通知 Plex 服务端开始扫描该媒体库", nil
	default:
		return "", errors.New("当前播放源不支持媒体库扫描")
	}
}

// UpdateLibraryCoverImage 更换 Emby / Jellyfin 指定媒体库的封面图片（需服务端管理员权限）。
// dataURL 支持标准 data:image/(png|jpeg|webp);base64,... 字符串。
func (a *App) UpdateLibraryCoverImage(sourceID, libraryID, dataURL string) error {
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil {
		return fmt.Errorf("未找到播放源：%w", err)
	}
	if src.Type != model.SourceEmby && src.Type != model.SourceJellyfin {
		return errors.New("当前仅支持为 Emby / Jellyfin 媒体库更换服务端封面图片")
	}

	raw := strings.TrimSpace(dataURL)
	if raw == "" {
		return errors.New("请先选择或生成封面图片")
	}
	contentType := "image/jpeg"
	b64Part := raw
	if strings.HasPrefix(raw, "data:") {
		commaIdx := strings.IndexByte(raw, ',')
		if commaIdx < 0 {
			return errors.New("图片数据格式无效")
		}
		header := raw[5:commaIdx]
		b64Part = raw[commaIdx+1:]
		if semiIdx := strings.IndexByte(header, ';'); semiIdx > 0 {
			contentType = strings.TrimSpace(header[:semiIdx])
		} else if header != "" {
			contentType = strings.TrimSpace(header)
		}
	}
	imgBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64Part))
	if err != nil || len(imgBytes) == 0 {
		return errors.New("图片 Base64 解码失败")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return a.emby.UploadLibraryPrimaryImage(ctx, *src, libraryID, imgBytes, contentType)
}

// CountShelfItems 极速查询指定媒体库的真实作品总数（用于 Emby / Jellyfin 封面生成等场景，避免仅统计首页货架前 24 条）。
func (a *App) CountShelfItems(sourceID, libraryID string) (int, error) {
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil {
		return 0, fmt.Errorf("未找到播放源：%w", err)
	}
	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return a.emby.CountLibraryItems(ctx, *src, libraryID)
	default:
		return 0, nil
	}
}

// GetLibraryScanProgress 查询指定媒体库的实时扫描进度（支持本地媒体库、Emby、Jellyfin 与 Plex）。
func (a *App) GetLibraryScanProgress(sourceID, libraryID string) model.LibraryScanProgress {
	out := model.LibraryScanProgress{
		SourceID:  sourceID,
		LibraryID: libraryID,
		Progress:  -1,
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil {
		return out
	}
	switch src.Type {
	case model.SourceLocal, model.SourceWebDAV, model.SourceOpenList, model.SourceSMB, model.SourceNFS:
		p := a.GetScanProgress(sourceID)
		out.Running = p.Running
		out.Message = p.Message
		out.LastError = p.LastError
		if p.Running {
			// 解析「正在刮削 (3/10)：...」中的精确进度
			if lIdx := strings.Index(p.Message, "("); lIdx >= 0 {
				if rIdx := strings.Index(p.Message[lIdx+1:], ")"); rIdx > 0 {
					parts := strings.SplitN(p.Message[lIdx+1:lIdx+1+rIdx], "/", 2)
					if len(parts) == 2 {
						if done, err1 := strconv.Atoi(strings.TrimSpace(parts[0])); err1 == nil {
							if total, err2 := strconv.Atoi(strings.TrimSpace(parts[1])); err2 == nil && total > 0 {
								out.Progress = math.Min(100, math.Max(0, float64(done)*100.0/float64(total)))
							}
						}
					}
				}
			}
		}
		return out
	case model.SourceEmby, model.SourceJellyfin:
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if p, err := a.emby.GetLibraryScanProgress(ctx, *src, libraryID); err == nil {
			return p
		}
	case model.SourcePlex:
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if p, err := a.plex.GetLibraryScanProgress(ctx, *src, libraryID); err == nil {
			return p
		}
	}
	return out
}

// SetLocalMetadataLocked 切换单个本地作品的元数据锁定状态（锁定后自动扫描与默认批量强制刮削均跳过该条目）。
func (a *App) SetLocalMetadataLocked(sourceID, itemID string, locked bool) error {
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !isLocalIndexedSource(src.Type) {
		return errors.New("仅本地目录或 WebDAV 播放源支持锁定元数据")
	}
	return a.store.SetLocalItemMetadataLocked(itemID, locked)
}

// ForceRescrapeLocalSource 按细粒度选项强制重新刮削指定本地媒体库（支持单独勾选元数据、本地 NFO、本地图片）。
func (a *App) ForceRescrapeLocalSource(sourceID string, opts model.ForceScrapeOptions) error {
	if !opts.OverwriteMetadata && !opts.OverwriteNFO && !opts.OverwriteImages {
		return errors.New("请至少勾选一项要强制刮削的内容")
	}
	if opts.OverwriteMetadata || opts.OverwriteImages {
		cfg, _ := a.store.GetSettings()
		if strings.TrimSpace(cfg.TMDBAPIKey) == "" {
			return errors.New("请先在「设置 → 刮削与媒体」中配置 TMDB API Key")
		}
	}
	return a.scanLocalSource(sourceID, &opts)
}

// ForceRescrapeLocalItem 按细粒度选项强制重新刮削单个本地作品（支持单独勾选元数据、本地 NFO、本地图片）。
func (a *App) ForceRescrapeLocalItem(sourceID, itemID string, opts model.ForceScrapeOptions) (string, error) {
	if !opts.OverwriteMetadata && !opts.OverwriteNFO && !opts.OverwriteImages {
		return "", errors.New("请至少勾选一项要强制刮削的内容")
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !isLocalIndexedSource(src.Type) {
		return "", errors.New("仅本地目录或 WebDAV 播放源支持强制重新刮削")
	}
	item, err := a.store.GetLocalItem(itemID)
	if err != nil || item == nil {
		return "", fmt.Errorf("未找到本地作品：%w", err)
	}
	eps, err := a.store.ListLocalEpisodes(itemID)
	if err != nil {
		return "", err
	}
	sharedDir := false
	if all, listErr := a.store.ListLocalItems(item.SourceID); listErr == nil {
		for _, other := range all {
			if other.ID != item.ID && other.DirPath == item.DirPath {
				sharedDir = true
				break
			}
		}
	}

	fileStem, skipLocalWrite := resolveLocalWritePrefix(sharedDir, *item, eps)

	// 仅勾选「覆盖本地 .nfo」：直接使用库内已有元数据重写 NFO，无需请求 TMDB
	if opts.OverwriteNFO && !opts.OverwriteMetadata && !opts.OverwriteImages {
		if skipLocalWrite || item.DirPath == "" {
			return "", errors.New("多部作品共用同一目录且无法区分文件名前缀，已跳过写入 NFO")
		}
		if err := scraper.WriteLocalNFOWithStem(*item, fileStem); err != nil {
			return "", fmt.Errorf("写入本地 NFO 失败：%w", err)
		}
		if item.MediaType == "series" {
			if err := scraper.WriteSeasonNFOs(*item, eps, nil); err != nil {
				return "", fmt.Errorf("写入本地季 NFO 失败：%w", err)
			}
			if err := scraper.WriteEpisodeNFOs(*item, eps); err != nil {
				return "", fmt.Errorf("写入本地单集 NFO 失败：%w", err)
			}
		}
		return fmt.Sprintf("已覆盖写入「%s」的本地 NFO 文件", item.Title), nil
	}

	cfg, err := a.store.GetSettings()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(cfg.TMDBAPIKey) == "" {
		return "", errors.New("请先在「设置 → 刮削与媒体」中配置 TMDB API Key")
	}
	srcScrape := resolveSourceScrapeOptions(cfg, src)
	ctx, cancel := context.WithTimeout(context.Background(), singleScrapeTimeout(src.ScrapeDelayMs, len(eps)))
	defer cancel()
	out := a.newScraperEngineForSource(cfg, src).ScrapeOne(ctx, scraper.ScrapeTask{
		Item:                 *item,
		Episodes:             eps,
		CleanTitle:           item.Title,
		HintYear:             item.Year,
		HintTMDBID:           item.TMDBID,
		EpisodeGroupID:       item.EpisodeGroupID,
		SkipNFO:              skipLocalWrite || (!opts.OverwriteNFO && !srcScrape.writeNFO),
		SkipArtwork:          skipLocalWrite,
		FileStemPrefix:       fileStem,
		ForceOverwriteNFO:    opts.OverwriteNFO,
		ForceOverwriteImages: opts.OverwriteImages,
		ImagesOnly:           !opts.OverwriteMetadata && opts.OverwriteImages,
		LockResult:           item.MetadataLocked,
	})
	if out.Err != nil {
		return "", fmt.Errorf("强制刮削失败：%w", out.Err)
	}
	if !out.Matched {
		return "", errors.New("未在 TMDB 匹配到该作品，请在详情页手动识别")
	}
	if err := a.store.UpsertLocalItemWithEpisodes(item.SourceID, out.Item, out.Episodes); err != nil {
		return "", err
	}
	return fmt.Sprintf("已完成「%s」的强制刮削", out.Item.Title), nil
}

// DeleteLocalItemMetadata 快速删除单个本地作品磁盘上的刮削元数据（.nfo 与/或本地刮削图片），绝不删除视频或字幕文件。
func (a *App) DeleteLocalItemMetadata(sourceID, itemID string, deleteNFO, deleteImages bool) (string, error) {
	if !deleteNFO && !deleteImages {
		return "", errors.New("请至少勾选一项要删除的元数据")
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || src.Type != model.SourceLocal {
		return "", errors.New("仅本地播放源支持删除本地元数据")
	}
	item, err := a.store.GetLocalItem(itemID)
	if err != nil || item == nil {
		return "", fmt.Errorf("未找到本地作品：%w", err)
	}
	if item.SourceID != sourceID {
		return "", errors.New("作品不属于当前播放源")
	}
	eps, err := a.store.ListLocalEpisodes(itemID)
	if err != nil {
		return "", err
	}
	sharedDir := false
	all, listErr := a.store.ListLocalItems(item.SourceID)
	if listErr != nil {
		return "", listErr
	}
	for _, other := range all {
		if other.ID != item.ID && other.DirPath == item.DirPath {
			sharedDir = true
			break
		}
	}
	fileStem, skipLocal := resolveLocalWritePrefix(sharedDir, *item, eps)
	if skipLocal {
		return "", errors.New("多部作品共用同一目录且无法区分文件名前缀，已中止删除以防误删")
	}

	res, err := scraper.DeleteLocalItemMetadata(*item, eps, fileStem, deleteNFO, deleteImages)
	if err != nil {
		return "", fmt.Errorf("删除本地元数据失败：%w", err)
	}

	// 同步清理库内已失效的本地图片路径、NFO 状态与增量指纹，避免 404 死链及下次扫描被跳过
	if reconcileDeletedItemMetadata(item, eps, deleteNFO, deleteImages) {
		if err := a.store.UpdateCleanedMetadata(*item, eps, deleteImages); err != nil {
			return "", fmt.Errorf("清理后同步作品索引失败：%w", err)
		}
	}
	return formatDeleteMetadataSummary(res), nil
}

// DeleteLocalSourceMetadata 快速删除整个本地播放源所有根目录下的刮削元数据（.nfo 与/或本地刮削图片），绝不删除视频或字幕文件。
func (a *App) DeleteLocalSourceMetadata(sourceID string, deleteNFO, deleteImages bool) (string, error) {
	if !deleteNFO && !deleteImages {
		return "", errors.New("请至少勾选一项要删除的元数据")
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || src.Type != model.SourceLocal {
		return "", errors.New("仅本地播放源支持删除本地元数据")
	}
	if len(src.LocalPaths) == 0 {
		return "", errors.New("该本地播放源未配置目录")
	}
	res, err := scraper.DeleteLocalDirMetadata(src.LocalPaths, deleteNFO, deleteImages)
	if err != nil {
		return "", fmt.Errorf("删除本地元数据失败：%w", err)
	}

	// 同步清理该本地源在 SQLite 中所有已失效的本地图片路径、NFO 状态与增量指纹
	items, err := a.store.ListLocalItems(sourceID)
	if err != nil {
		return "", fmt.Errorf("清理后读取作品列表失败：%w", err)
	}
	for _, it := range items {
		var eps []model.EpisodeItem
		// 仅清理 NFO 时无需加载或替换分集，清理图片才需要完整背景图和缩略图路径。
		if deleteImages {
			full, err := a.store.GetLocalItem(it.ID)
			if err != nil {
				return "", fmt.Errorf("读取作品 %s 失败：%w", it.Title, err)
			}
			it = *full
			eps, err = a.store.ListLocalEpisodes(it.ID)
			if err != nil {
				return "", fmt.Errorf("读取 %s 分集失败：%w", it.Title, err)
			}
		}
		if reconcileDeletedItemMetadata(&it, eps, deleteNFO, deleteImages) {
			if err := a.store.UpdateCleanedMetadata(it, eps, deleteImages); err != nil {
				return "", fmt.Errorf("清理后同步 %s 索引失败：%w", it.Title, err)
			}
		}
	}
	return formatDeleteMetadataSummary(res), nil
}

// reconcileDeletedItemMetadata 清理单个条目在磁盘删除元数据后失效的图片路径、NFO 状态与增量指纹。
func reconcileDeletedItemMetadata(item *model.MediaItem, eps []model.EpisodeItem, deleteNFO, deleteImages bool) bool {
	if item == nil {
		return false
	}
	changed := false
	if (deleteNFO || deleteImages) && item.Fingerprint != "" {
		item.Fingerprint = ""
		changed = true
	}
	if deleteNFO && item.ScrapeStatus == "nfo" {
		item.ScrapeStatus = ""
		changed = true
	}
	if deleteImages {
		if item.PosterPath != "" && !localFileExists(item.PosterPath) {
			item.PosterPath = ""
			changed = true
		}
		if item.BackdropPath != "" && !localFileExists(item.BackdropPath) {
			item.BackdropPath = ""
			changed = true
		}
		if item.LogoPath != "" && !localFileExists(item.LogoPath) {
			item.LogoPath = ""
			changed = true
		}
		if len(item.BackdropPaths) > 0 {
			kept := make([]string, 0, len(item.BackdropPaths))
			for _, p := range item.BackdropPaths {
				if localFileExists(p) {
					kept = append(kept, p)
				}
			}
			if len(kept) != len(item.BackdropPaths) {
				item.BackdropPaths = kept
				changed = true
			}
		}
		for i := range eps {
			if eps[i].ThumbPath != "" && !localFileExists(eps[i].ThumbPath) {
				eps[i].ThumbPath = ""
				changed = true
			}
		}
	}
	return changed
}

func formatDeleteMetadataSummary(res scraper.DeleteLocalMetadataResult) string {
	if res.DeletedNFO == 0 && res.DeletedImages == 0 {
		return "未找到可删除的本地元数据文件"
	}
	parts := make([]string, 0, 2)
	if res.DeletedNFO > 0 {
		parts = append(parts, fmt.Sprintf("%d 个 .nfo", res.DeletedNFO))
	}
	if res.DeletedImages > 0 {
		parts = append(parts, fmt.Sprintf("%d 张本地图片", res.DeletedImages))
	}
	return "已删除 " + strings.Join(parts, "、")
}

func localFileExists(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// resolveLocalWritePrefix 为平铺在同一目录下的多部电影生成独立视频文件名前缀（<视频名>.nfo / <视频名>-poster / <视频名>-fanart），
// 避免互相覆盖；若无法提取唯一前缀则跳过写入目录级文件。
func resolveLocalWritePrefix(sharedDir bool, item model.MediaItem, eps []model.EpisodeItem) (fileStem string, skip bool) {
	if mediafs.IsRemotePath(item.DirPath) {
		return "", true
	}
	if !sharedDir {
		return "", false
	}
	if item.MediaType == "series" || len(eps) == 0 {
		return "", true
	}
	fp := strings.TrimSpace(eps[0].FilePath)
	if fp == "" {
		return "", true
	}
	stem := strings.TrimSuffix(filepath.Base(fp), filepath.Ext(fp))
	if stem == "" {
		return "", true
	}
	return stem, false
}

// ScanLocalSource 异步扫描指定本地播放源目录并写入 SQLite。
func (a *App) ScanLocalSource(sourceID string) error {
	return a.scanLocalSource(sourceID, nil)
}

func (a *App) scanLocalSource(sourceID string, forceOpts *model.ForceScrapeOptions) error {
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return fmt.Errorf("未找到播放源：%w", err)
	}
	if !isLocalIndexedSource(src.Type) {
		return errors.New("仅本地目录或 WebDAV 播放源支持目录扫描")
	}

	a.scanMu.Lock()
	if cur, ok := a.scanProgress[sourceID]; ok && cur.Running {
		a.scanMu.Unlock()
		return errors.New("该播放源正在扫描中")
	}
	initMsg := "正在准备扫描目录..."
	if forceOpts != nil {
		initMsg = "正在准备强制重新刮削..."
	}
	scanCtx, scanCancel := context.WithCancel(context.Background())
	if a.scanCancels == nil {
		a.scanCancels = make(map[string]context.CancelFunc)
	}
	a.scanCancels[sourceID] = scanCancel
	a.scanMu.Unlock()

	makeProg := func(stage string, running bool, scanned, items, episodes, done, total int, curTitle, msg, lastErr string) model.ScanProgress {
		pct := -1.0
		if total > 0 {
			pct = math.Min(100, math.Max(0, float64(done)*100.0/float64(total)))
		} else if stage == "done" {
			pct = 100
		}
		return model.ScanProgress{
			SourceID:     sourceID,
			SourceName:   src.Name,
			SourceType:   src.Type,
			Running:      running,
			Stage:        stage,
			Scanned:      scanned,
			Items:        items,
			Episodes:     episodes,
			Done:         done,
			Total:        total,
			Percent:      pct,
			CurrentTitle: curTitle,
			Message:      msg,
			LastError:    lastErr,
			UpdatedAt:    time.Now().UnixMilli(),
		}
	}
	a.publishScanProgress(makeProg("scanning", true, 0, 0, 0, 0, 0, "", initMsg, ""), true)

	go func() {
		defer func() {
			scanCancel()
			a.scanMu.Lock()
			delete(a.scanCancels, sourceID)
			a.scanMu.Unlock()
		}()

		cfg, _ := a.store.GetSettings()
		tmdbKey := strings.TrimSpace(cfg.TMDBAPIKey)
		enableScrape := (src.ScrapeEnabled || forceOpts != nil) && tmdbKey != ""
		onlyRewriteNFO := forceOpts != nil && forceOpts.OverwriteNFO && !forceOpts.OverwriteMetadata && !forceOpts.OverwriteImages

		// 先读取已有索引，用于增量跳过、保留手动锁定元数据与冷却期过滤
		existingByID := map[string]model.MediaItem{}
		existingEpsByID := map[string][]model.EpisodeItem{}
		// 旧索引读取失败时终止扫描，避免误覆盖手动识别结果。
		prevItems, readErr := a.store.ListLocalItems(sourceID)
		for _, it := range prevItems {
			if readErr != nil {
				break
			}
			existingByID[it.ID] = it
			existingEpsByID[it.ID], readErr = a.store.ListLocalEpisodes(it.ID)
		}
		if readErr != nil {
			a.publishScanProgress(makeProg("error", false, 0, 0, 0, 0, 0, "", "无法读取旧索引", readErr.Error()), true)
			return
		}

		var (
			res     *local.ScanResult
			scanErr error
		)
		progressCb := func(scanned, items, episodes int, msg string) {
			a.publishScanProgress(makeProg("scanning", true, scanned, items, episodes, 0, 0, "", msg, ""), false)
		}
		// 扫描目录途中每发现一部作品即实时增量落库（已有刮削或锁定数据时保留原封面/元数据，不回退为空白），
		// 确保扫描大目录或 OpenList / WebDAV 远程目录时，无需等整个目录树扫完就能提前浏览和播放。
		onDiscovered := func(it model.MediaItem, eps []model.EpisodeItem) {
			if len(eps) == 0 {
				return
			}
			if prev, ok := existingByID[it.ID]; ok && (prev.MetadataLocked || prev.ScrapeStatus == "scraped") {
				it = mergePreservedMetadata(prev, it)
				eps = mergePreservedEpisodes(existingEpsByID[it.ID], eps)
			}
			_ = a.store.UpsertLocalItemWithEpisodes(sourceID, it, eps)
		}
		scanOpts := local.ScanOptions{
			IncludeUnscraped: enableScrape,
			OnItemDiscovered: onDiscovered,
		}
		switch src.Type {
		case model.SourceWebDAV:
			dav, davErr := mediafs.NewWebDAV(*src)
			if davErr != nil {
				scanErr = davErr
			} else {
				roots := src.LocalPaths
				if len(roots) == 0 {
					roots = []string{"/"}
				}
				res, scanErr = local.ScanFSWithOptions(scanCtx, dav, sourceID, model.SourceWebDAV, roots, scanOpts, progressCb)
			}
		case model.SourceOpenList:
			ol, olErr := mediafs.NewOpenListFS(*src)
			if olErr != nil {
				scanErr = olErr
			} else if len(src.LocalPaths) == 0 {
				scanErr = errors.New("请先在播放源配置中添加至少一个 OpenList 媒体目录")
			} else {
				res, scanErr = local.ScanFSWithOptions(scanCtx, ol, sourceID, model.SourceOpenList, src.LocalPaths, scanOpts, progressCb)
			}
		case model.SourceSMB:
			smbFS, smbErr := mediafs.NewSMB(*src)
			if smbErr != nil {
				scanErr = smbErr
			} else {
				roots := src.LocalPaths
				if len(roots) == 0 {
					roots = []string{"/"}
				}
				res, scanErr = local.ScanFSWithOptions(scanCtx, smbFS, sourceID, model.SourceSMB, roots, scanOpts, progressCb)
				_ = smbFS.Close()
			}
		case model.SourceNFS:
			nfsFS, nfsErr := mediafs.NewNFS(*src)
			if nfsErr != nil {
				scanErr = nfsErr
			} else {
				roots := src.LocalPaths
				if len(roots) == 0 {
					roots = []string{"/"}
				}
				res, scanErr = local.ScanFSWithOptions(scanCtx, nfsFS, sourceID, model.SourceNFS, roots, scanOpts, progressCb)
				_ = nfsFS.Close()
			}
		default:
			res, scanErr = local.ScanDirsWithOptions(sourceID, src.LocalPaths, scanOpts, progressCb)
		}

		if scanCtx.Err() != nil {
			a.publishScanProgress(makeProg("canceled", false, 0, 0, 0, 0, 0, "", "已手动停止扫描", ""), true)
			return
		}

		// 部分挂载点掉线时，其他根目录仍可能扫描到有效作品。
		if scanErr == nil && len(src.LocalPaths) > 1 {
			scanErr = a.checkScannedRoots(sourceID, src.LocalPaths, res.Items)
		}
		if scanErr != nil {
			a.publishScanProgress(makeProg("error", false, 0, 0, 0, 0, 0, "", "扫描失败", scanErr.Error()), true)
			return
		}

		// 统一新旧 ID 后优先保留手动锁定数据，NFO 回写不能清除已下载的图片。
		preserveLocalIDs(res, existingEpsByID)
		dirCounts := map[string]int{}
		for i, it := range res.Items {
			dirCounts[it.DirPath]++
			prev, ok := existingByID[it.ID]
			if !ok {
				continue
			}
			if prev.MetadataLocked {
				res.Items[i] = mergePreservedMetadata(prev, it)
				res.Episodes[it.ID] = mergePreservedEpisodes(existingEpsByID[it.ID], res.Episodes[it.ID])
			} else if it.ScrapeStatus == "nfo" && it.TMDBID > 0 && it.TMDBID == prev.TMDBID {
				if it.PosterPath == "" {
					res.Items[i].PosterPath = prev.PosterPath
				}
				if it.BackdropPath == "" {
					res.Items[i].BackdropPath = prev.BackdropPath
				}
				res.Episodes[it.ID] = mergePreservedEpisodes(existingEpsByID[it.ID], res.Episodes[it.ID])
			}
		}
		scrapeFailures := 0
		scrapeAuthFailed := false
		// 若开启在线刮削，对无 NFO 且未命中增量跳过的条目启动多线程 TMDB 刮削
		scrapedMatched := 0
		if onlyRewriteNFO && len(res.Items) > 0 {
			for i := range res.Items {
				it := res.Items[i]
				if prev, ok := existingByID[it.ID]; ok {
					res.Items[i] = mergePreservedMetadata(prev, it)
					res.Episodes[it.ID] = mergePreservedEpisodes(existingEpsByID[it.ID], res.Episodes[it.ID])
					it = res.Items[i]
				}
				if it.MetadataLocked && !forceOpts.IncludeLocked {
					continue
				}
				fileStem, skipLocalWrite := resolveLocalWritePrefix(dirCounts[it.DirPath] > 1, it, res.Episodes[it.ID])
				if skipLocalWrite || it.DirPath == "" {
					continue
				}
				if err := scraper.WriteLocalNFOWithStem(it, fileStem); err != nil {
					scrapeFailures++
				} else {
					if it.MediaType == "series" {
						_ = scraper.WriteSeasonNFOs(it, res.Episodes[it.ID], nil)
						_ = scraper.WriteEpisodeNFOs(it, res.Episodes[it.ID])
					}
					scrapedMatched++
				}
			}
		} else if enableScrape && len(res.Items) > 0 {
			const notFoundCooldownSec = 7 * 24 * 3600
			nowSec := time.Now().Unix()

			var tasks []scraper.ScrapeTask
			var taskItemIdx []int
			for i := range res.Items {
				it := res.Items[i]
				fileStem, skipNFO := resolveLocalWritePrefix(dirCounts[it.DirPath] > 1, it, res.Episodes[it.ID])

				if forceOpts != nil {
					// 强制刮削模式：仅受 IncludeLocked 保护，忽略增量跳过与冷却期
					if it.MetadataLocked && !forceOpts.IncludeLocked {
						continue
					}
					if prev, ok := existingByID[it.ID]; ok {
						// 仅刷新图片时保留已有文字元数据与 TMDBID，便于直接按 TMDBID 重下图片
						if !forceOpts.OverwriteMetadata && forceOpts.OverwriteImages {
							it = mergePreservedMetadata(prev, it)
							res.Items[i] = it
							res.Episodes[it.ID] = mergePreservedEpisodes(existingEpsByID[it.ID], res.Episodes[it.ID])
						} else if it.TMDBID <= 0 && prev.TMDBID > 0 {
							it.TMDBID = prev.TMDBID
						}
						// 强制重新刮削绝不刷掉已绑定的剧集组 ID（优先保留 NFO 中显式写入的 <tmdbegid>，否则沿用库内记录）
						if it.EpisodeGroupID == "" && prev.EpisodeGroupID != "" {
							it.EpisodeGroupID = prev.EpisodeGroupID
						}
					}
					hint := res.ScrapeHints[it.ID]
					srcScrape := resolveSourceScrapeOptions(cfg, src)
					tasks = append(tasks, scraper.ScrapeTask{
						Item:                 it,
						SkipNFO:              skipNFO || (!forceOpts.OverwriteNFO && !srcScrape.writeNFO),
						SkipArtwork:          skipNFO,
						FileStemPrefix:       fileStem,
						ForceOverwriteNFO:    forceOpts.OverwriteNFO,
						ForceOverwriteImages: forceOpts.OverwriteImages,
						ImagesOnly:           !forceOpts.OverwriteMetadata && forceOpts.OverwriteImages,
						LockResult:           it.MetadataLocked,
						Episodes:             res.Episodes[it.ID],
						CleanTitle:           hint.CleanTitle,
						HintYear:             hint.HintYear,
						HintTMDBID:           hint.HintTMDBID,
						HintIMDbID:           hint.HintIMDbID,
						EpisodeGroupID:       it.EpisodeGroupID,
					})
					taskItemIdx = append(taskItemIdx, i)
					continue
				}

				// 常规扫描模式：
				// 1. 手动锁定条目无条件跳过
				if it.MetadataLocked {
					continue
				}
				// 若用户开启了写入本地 NFO 或预先下载图像，但作品目录内尚缺对应本地文件，则不可被增量跳过
				srcScrape := resolveSourceScrapeOptions(cfg, src)
				needLocalNFO := srcScrape.writeNFO && !skipNFO && it.DirPath != "" && it.ScrapeStatus != "nfo"
				posterInMediaDir := it.PosterPath != "" && it.DirPath != "" && filepath.Dir(filepath.Clean(it.PosterPath)) == filepath.Clean(it.DirPath)
				needLocalImages := srcScrape.writeNFO && srcScrape.downloadImages && !skipNFO && it.DirPath != "" && !posterInMediaDir

				// 2. 已有本地 NFO 且已具备海报图（且不缺本地目录海报）时直接跳过在线刮削
				if it.ScrapeStatus == "nfo" && it.PosterPath != "" && !needLocalImages {
					continue
				}
				// 3. 开启跳过已有元数据且指纹未变且不缺本地落盘文件时，直接复用旧元数据
				if !needLocalNFO && !needLocalImages {
					if prev, ok := existingByID[it.ID]; ok {
						if srcScrape.skipExisting && prev.Fingerprint != "" && prev.Fingerprint == it.Fingerprint {
							if (prev.ScrapeStatus == "scraped" && prev.PosterPath != "") ||
								(prev.ScrapeStatus == "not_found" && nowSec-prev.LastScrapedAt < notFoundCooldownSec) {
								res.Items[i] = mergePreservedMetadata(prev, it)
								res.Episodes[it.ID] = mergePreservedEpisodes(existingEpsByID[it.ID], res.Episodes[it.ID])
								continue
							}
						}
					}
				}

				if prev, ok := existingByID[it.ID]; ok && it.EpisodeGroupID == "" && prev.EpisodeGroupID != "" {
					it.EpisodeGroupID = prev.EpisodeGroupID
				}
				hint := res.ScrapeHints[it.ID]
				tasks = append(tasks, scraper.ScrapeTask{
					Item:           it,
					SkipNFO:        skipNFO || (it.ScrapeStatus == "nfo" && !needLocalNFO),
					SkipArtwork:    skipNFO,
					FileStemPrefix: fileStem,
					EpisodeGroupID: it.EpisodeGroupID,
					Episodes:       res.Episodes[it.ID],
					CleanTitle:     hint.CleanTitle,
					HintYear:       hint.HintYear,
					HintTMDBID:     hint.HintTMDBID,
					HintIMDbID:     hint.HintIMDbID,
				})
				taskItemIdx = append(taskItemIdx, i)
			}

			if len(tasks) > 0 {
				// 先将已扫描出的基础作品/分集骨架与复用条目立即落库，确保刮削中途即可浏览与播放
				if initErr := a.store.ReplaceLocalLibrary(sourceID, res.Items, res.Episodes); initErr != nil {
					log.Printf("[AniKino][Scraper] 预写入媒体库骨架失败：%v", initErr)
				}

				srcScrape := resolveSourceScrapeOptions(cfg, src)
				threads := srcScrape.threads
				eng := a.newScraperEngineForSource(cfg, src)
				rateDesc := ""
				if src.ScrapeDelayMs > 0 {
					if src.ScrapeDelayMs >= 1000 && src.ScrapeDelayMs%1000 == 0 {
						rateDesc = fmt.Sprintf(" · 流控 %ds", src.ScrapeDelayMs/1000)
					} else {
						rateDesc = fmt.Sprintf(" · 流控 %dms", src.ScrapeDelayMs)
					}
				}
				a.publishScanProgress(
					makeProg(
						"scraping",
						true,
						res.Scanned,
						len(res.Items),
						0,
						0,
						len(tasks),
						"",
						fmt.Sprintf("正在并行刮削 %d 部作品（%d 线程%s）...", len(tasks), threads, rateDesc),
						"",
					),
					true,
				)

				outcomes := eng.ScrapeBatchWithCallback(scanCtx, tasks, threads, func(k int, out scraper.ScrapeOutcome) {
					// 每刮削完一部作品立刻增量落盘，前端刷新即可立即看到封面并点开播放
					if out.Err != nil {
						return
					}
					idx := taskItemIdx[k]
					it := res.Items[idx]
					if prev, ok := existingByID[it.ID]; ok && !out.Matched && prev.ScrapeStatus == "scraped" {
						preserved := mergePreservedMetadata(prev, it)
						preserved.Fingerprint = ""
						preservedEps := mergePreservedEpisodes(existingEpsByID[it.ID], res.Episodes[it.ID])
						_ = a.store.UpsertLocalItemWithEpisodes(sourceID, preserved, preservedEps)
						return
					}
					_ = a.store.UpsertLocalItemWithEpisodes(sourceID, out.Item, out.Episodes)
				}, func(done, total int, title string) {
					a.publishScanProgress(
						makeProg(
							"scraping",
							true,
							res.Scanned,
							len(res.Items),
							0,
							done,
							total,
							title,
							fmt.Sprintf("正在刮削 (%d/%d)：%s", done, total, title),
							"",
						),
						done == total,
					)
				})
				for k, out := range outcomes {
					idx := taskItemIdx[k]
					if out.Err != nil {
						scrapeFailures++
						if errors.Is(out.Err, scraper.ErrInvalidAPIKey) {
							scrapeAuthFailed = true
						}
					}
					// 查询失败或暂时未命中时复用旧元数据，清空指纹供下次重试。
					it := res.Items[idx]
					if prev, ok := existingByID[it.ID]; ok && !out.Matched && prev.ScrapeStatus == "scraped" {
						res.Items[idx] = mergePreservedMetadata(prev, it)
						res.Items[idx].Fingerprint = ""
						res.Episodes[it.ID] = mergePreservedEpisodes(existingEpsByID[it.ID], res.Episodes[it.ID])
						if out.Err != nil {
							log.Printf("[AniKino] 刮削失败，保留旧元数据：%v", out.Err)
						}
						continue
					}
					if out.Err != nil {
						log.Printf("[AniKino][Scraper] 刮削 %q 失败：%v", out.Item.Title, out.Err)
						continue
					}
					res.Items[idx] = out.Item
					res.Episodes[out.Item.ID] = out.Episodes
					if out.Matched {
						scrapedMatched++
					}
				}
			}
		}

		epCount := 0
		for _, eps := range res.Episodes {
			epCount += len(eps)
		}
		a.publishScanProgress(makeProg("saving", true, res.Scanned, len(res.Items), epCount, len(res.Items), len(res.Items), "", "正在保存媒体库索引...", ""), true)

		if saveErr := a.store.ReplaceLocalLibrary(sourceID, res.Items, res.Episodes); saveErr != nil {
			a.publishScanProgress(makeProg("error", false, res.Scanned, len(res.Items), epCount, 0, 0, "", "保存媒体索引失败", saveErr.Error()), true)
			return
		}
		if scrapeAuthFailed {
			msg := "TMDB API Key 无效或已过期，请前往「设置 → 刮削与媒体」检查"
			a.publishScanProgress(makeProg("error", false, res.Scanned, len(res.Items), epCount, scrapedMatched, len(res.Items), "", msg, scraper.ErrInvalidAPIKey.Error()), true)
			return
		}
		if scanCtx.Err() != nil {
			msg := fmt.Sprintf("已停止刮削，已保存 %d 部作品（本次新刮削 %d 部）", len(res.Items), scrapedMatched)
			a.publishScanProgress(makeProg("canceled", false, res.Scanned, len(res.Items), epCount, scrapedMatched, len(res.Items), "", msg, ""), true)
			return
		}
		msg := fmt.Sprintf("扫描完成，共入库 %d 部作品 / %d 集", len(res.Items), epCount)
		if scrapedMatched > 0 {
			msg = fmt.Sprintf("扫描完成，共入库 %d 部作品 / %d 集（新刮削 %d 部）", len(res.Items), epCount, scrapedMatched)
		}
		if scrapeFailures > 0 {
			msg += fmt.Sprintf("，%d 部刮削或写入失败", scrapeFailures)
		}
		a.publishScanProgress(makeProg("done", false, res.Scanned, len(res.Items), epCount, len(res.Items), len(res.Items), "", msg, ""), true)
	}()
	return nil
}

// publishScanProgress 更新内存中的扫描进度并向前端实时广播（运行中做 100ms 节流，阶段切换或终态立即推送）。
func (a *App) publishScanProgress(prog model.ScanProgress, forceEmit bool) {
	a.scanMu.Lock()
	if a.scanProgress == nil {
		a.scanProgress = make(map[string]model.ScanProgress)
	}
	if a.scanEmitAt == nil {
		a.scanEmitAt = make(map[string]time.Time)
	}
	prev := a.scanProgress[prog.SourceID]
	a.scanProgress[prog.SourceID] = prog
	now := time.Now()
	shouldEmit := forceEmit || !prog.Running || prev.Stage != prog.Stage || now.Sub(a.scanEmitAt[prog.SourceID]) >= 100*time.Millisecond
	if shouldEmit {
		a.scanEmitAt[prog.SourceID] = now
	}
	a.scanMu.Unlock()

	if !shouldEmit {
		return
	}
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		_ = scanProgressEvent.Emit(w, prog)
	}
	// 仅在任务从运行态切换到终态（done / error）时触发后台系统通知
	if prev.Running && !prog.Running {
		a.notifyScanCompleted(prog)
	}
	a.syncScanKeepRunning()
}

// ListScanProgresses 返回所有正在进行或最近结束的扫描/刮削进度快照（按更新时间倒序）。
func (a *App) ListScanProgresses() []model.ScanProgress {
	a.scanMu.Lock()
	out := make([]model.ScanProgress, 0, len(a.scanProgress))
	for _, p := range a.scanProgress {
		out = append(out, p)
	}
	a.scanMu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Running != out[j].Running {
			return out[i].Running
		}
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	return out
}

// CancelLocalScan 手动中止指定播放源正在执行的扫描或刮削任务（已刮削结果仍会安全保存）。
func (a *App) CancelLocalScan(sourceID string) error {
	a.scanMu.Lock()
	cancel, ok := a.scanCancels[sourceID]
	a.scanMu.Unlock()
	if !ok || cancel == nil {
		return errors.New("当前没有可停止的扫描任务")
	}
	cancel()
	return nil
}

func singleScrapeTimeout(delayMs, epCount int) time.Duration {
	timeout := 40 * time.Second
	if delayMs > 0 {
		// 估算搜索 + 详情 + 分季 + 海报/背景/单集封面请求次数，避免长流控间隔下提前超时
		estReqs := 8 + epCount
		if estReqs > 60 {
			estReqs = 60
		}
		need := time.Duration(estReqs*delayMs)*time.Millisecond + 30*time.Second
		if need > timeout {
			timeout = need
		}
		if timeout > 5*time.Minute {
			timeout = 5 * time.Minute
		}
	}
	return timeout
}

type resolvedScrapeOptions struct {
	language       string
	threads        int
	delayMs        int
	skipExisting   bool
	writeNFO       bool
	downloadImages bool
	maxBackdrops   int
}

// resolveSourceScrapeOptions 合并全局默认语言与单播放源独立刮削配置。
func resolveSourceScrapeOptions(cfg model.AppSettings, src *model.MediaSource) resolvedScrapeOptions {
	lang := strings.TrimSpace(cfg.TMDBLanguage)
	if lang == "" {
		lang = "zh-CN"
	}
	threads := scraper.ClampThreads(cfg.ScrapeThreads)
	maxBackdrops := cfg.ScrapeMaxBackdrops
	if maxBackdrops <= 0 {
		maxBackdrops = 3
	}
	out := resolvedScrapeOptions{
		language:       lang,
		threads:        threads,
		skipExisting:   cfg.ScrapeSkipExisting,
		writeNFO:       cfg.ScrapeWriteNFO,
		downloadImages: cfg.ScrapeWriteNFO && cfg.ScrapeDownloadImages,
		maxBackdrops:   maxBackdrops,
	}
	if src == nil {
		return out
	}
	if l := strings.TrimSpace(src.ScrapeLanguage); l != "" {
		out.language = l
	}
	if src.ScrapeThreads > 0 {
		out.threads = scraper.ClampThreads(src.ScrapeThreads)
	}
	out.delayMs = src.ScrapeDelayMs
	out.skipExisting = src.ScrapeSkipExisting
	if src.ScrapeMaxBackdrops > 0 {
		out.maxBackdrops = src.ScrapeMaxBackdrops
	}
	if src.Type == model.SourceLocal {
		out.writeNFO = src.ScrapeWriteNFO
		out.downloadImages = src.ScrapeWriteNFO && src.ScrapeDownloadImages
	} else {
		out.writeNFO = false
		out.downloadImages = false
	}
	return out
}

func (a *App) newScraperEngine(cfg model.AppSettings) *scraper.Engine {
	return a.newScraperEngineForSource(cfg, nil)
}

func (a *App) newScraperEngineForSource(cfg model.AppSettings, src *model.MediaSource) *scraper.Engine {
	opts := resolveSourceScrapeOptions(cfg, src)
	proxyURL := ""
	if cfg.ProxyEnabled && strings.TrimSpace(cfg.ProxyURL) != "" {
		proxyURL = strings.TrimSpace(cfg.ProxyURL)
	}
	tmdbCli := scraper.NewClient(scraper.Config{
		APIKey:         cfg.TMDBAPIKey,
		Language:       opts.language,
		ProxyURL:       proxyURL,
		CacheDir:       a.paths.CacheDir,
		WriteNFO:       opts.writeNFO,
		DownloadImages: opts.downloadImages,
		MaxBackdrops:   opts.maxBackdrops,
		Threads:        opts.threads,
		RequestDelayMs: opts.delayMs,
	})
	return scraper.NewEngine(tmdbCli)
}

// preserveLocalIDs 路径唯一匹配时沿用历史作品和单集 ID，兼容旧版无 NFO 索引。
func preserveLocalIDs(res *local.ScanResult, old map[string][]model.EpisodeItem) {
	owners := map[string]string{}
	used := map[string]bool{}
	for id, eps := range old {
		for _, ep := range eps {
			owners[ep.FilePath] = id
		}
	}
	for _, it := range res.Items {
		used[it.ID] = true
	}
	for i, it := range res.Items {
		eps := res.Episodes[it.ID]
		var id string
		for _, ep := range eps {
			prev := owners[ep.FilePath]
			if prev == "" {
				continue
			}
			if id != "" && id != prev {
				id = ""
				break
			}
			id = prev
		}
		if id == "" || used[id] {
			continue
		}
		used[id] = true
		res.Items[i].ID = id
		res.ScrapeHints[id] = res.ScrapeHints[it.ID]
		delete(res.ScrapeHints, it.ID)
		for j := range eps {
			eps[j].ItemID = id
			eps[j].ID = local.EpisodeID(id, eps[j].FilePath)
		}
		res.Episodes[id] = eps
		delete(res.Episodes, it.ID)
	}
}

// mergePreservedMetadata 保留已识别资料，同时更新文件统计。
func mergePreservedMetadata(prev, scanned model.MediaItem) model.MediaItem {
	merged := prev
	merged.DirPath = scanned.DirPath
	merged.EpisodeCount = scanned.EpisodeCount
	if scanned.TotalEpisodes > merged.TotalEpisodes {
		merged.TotalEpisodes = scanned.TotalEpisodes
	}
	merged.Fingerprint = scanned.Fingerprint
	if merged.PosterPath == "" {
		merged.PosterPath = scanned.PosterPath
	}
	if merged.BackdropPath == "" {
		merged.BackdropPath = scanned.BackdropPath
	}
	if merged.LogoPath == "" {
		merged.LogoPath = scanned.LogoPath
	}
	if merged.EpisodeGroupID == "" && scanned.EpisodeGroupID != "" {
		merged.EpisodeGroupID = scanned.EpisodeGroupID
	}
	return merged
}

func mergePreservedEpisodes(prevEps, scannedEps []model.EpisodeItem) []model.EpisodeItem {
	if len(prevEps) == 0 {
		return scannedEps
	}
	byPath := make(map[string]model.EpisodeItem, len(prevEps))
	for _, ep := range prevEps {
		byPath[ep.FilePath] = ep
	}
	out := make([]model.EpisodeItem, len(scannedEps))
	for i, ep := range scannedEps {
		if old, ok := byPath[ep.FilePath]; ok {
			if old.EpisodeTitle != "" {
				ep.EpisodeTitle = old.EpisodeTitle
			}
			if old.Overview != "" {
				ep.Overview = old.Overview
			}
			if old.Aired != "" {
				ep.Aired = old.Aired
			}
			if old.Runtime != "" {
				ep.Runtime = old.Runtime
			}
			if old.SeasonTitle != "" {
				ep.SeasonTitle = old.SeasonTitle
			}
			if ep.ThumbPath == "" && old.ThumbPath != "" {
				ep.ThumbPath = old.ThumbPath
			}
		}
		out[i] = ep
	}
	return out
}

// SearchTMDB 在 TMDB 中搜索电影或剧集候选，供详情页手动重新识别使用。
func (a *App) SearchTMDB(query, mediaType string, year int) ([]model.TMDBSearchResult, error) {
	cfg, err := a.store.GetSettings()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.TMDBAPIKey) == "" {
		return nil, errors.New("请先在「设置 → 刮削与媒体」中配置 TMDB API Key")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return a.newScraperEngine(cfg).SearchMedia(ctx, query, mediaType, year)
}

// ListTMDBEpisodeGroups 查询指定 TMDB 剧集的可用剧集组列表（如 TV 顺序 / DVD 顺序 / 绝对集数 / 篇章分季）。
func (a *App) ListTMDBEpisodeGroups(tmdbID int) ([]model.TMDBEpisodeGroup, error) {
	if tmdbID <= 0 {
		return []model.TMDBEpisodeGroup{}, nil
	}
	cfg, err := a.store.GetSettings()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.TMDBAPIKey) == "" {
		return []model.TMDBEpisodeGroup{}, nil
	}
	proxyURL := ""
	if cfg.ProxyEnabled && strings.TrimSpace(cfg.ProxyURL) != "" {
		proxyURL = strings.TrimSpace(cfg.ProxyURL)
	}
	cli := scraper.NewClient(scraper.Config{
		APIKey:   cfg.TMDBAPIKey,
		Language: cfg.TMDBLanguage,
		ProxyURL: proxyURL,
		CacheDir: a.paths.CacheDir,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return cli.ListTVEpisodeGroups(ctx, tmdbID)
}

// ManualScrapeLocalItem 按用户指定的 TMDB ID（及可选剧集组 ID）重新刮削单个本地条目并自动锁定元数据。
func (a *App) ManualScrapeLocalItem(sourceID, itemID string, tmdbID int, mediaType, episodeGroupID string, writeNFO bool) (model.PlayDetail, error) {
	if tmdbID <= 0 {
		return model.PlayDetail{}, errors.New("无效的 TMDB ID")
	}
	cfg, err := a.store.GetSettings()
	if err != nil {
		return model.PlayDetail{}, err
	}
	if strings.TrimSpace(cfg.TMDBAPIKey) == "" {
		return model.PlayDetail{}, errors.New("请先在「设置 → 刮削与媒体」中配置 TMDB API Key")
	}
	item, err := a.store.GetLocalItem(itemID)
	if err != nil || item == nil {
		return model.PlayDetail{}, fmt.Errorf("未找到本地媒体条目：%w", err)
	}
	eps, err := a.store.ListLocalEpisodes(itemID)
	if err != nil {
		return model.PlayDetail{}, err
	}
	// 手动识别严格遵循本次勾选，同时支持平铺多电影共享目录按 <视频名> 前缀写入 NFO 与图像。
	cfg.ScrapeWriteNFO = writeNFO
	sharedDir := false
	if all, listErr := a.store.ListLocalItems(item.SourceID); listErr == nil {
		for _, other := range all {
			if other.ID != item.ID && other.DirPath == item.DirPath {
				sharedDir = true
				break
			}
		}
	}
	fileStem, skipLocalWrite := resolveLocalWritePrefix(sharedDir, *item, eps)
	if writeNFO && skipLocalWrite {
		return model.PlayDetail{}, errors.New("多部作品共用目录且无法区分文件名前缀，请取消写入 NFO 后重试")
	}
	egID := strings.TrimSpace(episodeGroupID)
	src, _ := a.store.GetSource(item.SourceID)
	var srcForScrape *model.MediaSource
	delayMs := 0
	if src != nil {
		cp := *src
		cp.ScrapeWriteNFO = writeNFO
		srcForScrape = &cp
		delayMs = src.ScrapeDelayMs
	}
	ctx, cancel := context.WithTimeout(context.Background(), singleScrapeTimeout(delayMs, len(eps)))
	defer cancel()
	out := a.newScraperEngineForSource(cfg, srcForScrape).ScrapeOne(ctx, scraper.ScrapeTask{
		Item:              *item,
		Episodes:          eps,
		HintTMDBID:        tmdbID,
		EpisodeGroupID:    egID,
		ClearEpisodeGroup: egID == "",
		ForceType:         mediaType,
		SkipNFO:           !writeNFO || skipLocalWrite,
		SkipArtwork:       skipLocalWrite,
		FileStemPrefix:    fileStem,
		LockResult:        true,
	})
	if out.Err != nil {
		return model.PlayDetail{}, out.Err
	}
	if err := a.store.UpsertLocalItemWithEpisodes(item.SourceID, out.Item, out.Episodes); err != nil {
		return model.PlayDetail{}, err
	}
	return a.GetPlayDetail(sourceID, itemID)
}

// GetRelatedItems 获取指定作品所属的系列/合集（Collection）以及相似/相关推荐列表（兼容所有播放源）。
func (a *App) GetRelatedItems(sourceID, itemID string) (model.RelatedMedia, error) {
	out := model.RelatedMedia{
		CollectionItems: []model.MediaItem{},
		SimilarItems:    []model.MediaItem{},
	}
	detail, err := a.GetPlayDetail(sourceID, itemID)
	if err != nil {
		return out, nil
	}
	cur := detail.Item
	out.CollectionName = strings.TrimSpace(cur.Collection)

	// 1. 拉取同源条目列表，用于组装同系列作品及通用相关推荐兜底
	allItems, _ := a.ListItems(sourceID)
	seenInCollection := map[string]bool{cur.ID: true}
	if out.CollectionName != "" {
		for _, it := range allItems {
			if it.ID == cur.ID {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(it.Collection), out.CollectionName) {
				out.CollectionItems = append(out.CollectionItems, it)
				seenInCollection[it.ID] = true
			}
		}
		sort.SliceStable(out.CollectionItems, func(i, j int) bool {
			if out.CollectionItems[i].Year != out.CollectionItems[j].Year {
				return out.CollectionItems[i].Year < out.CollectionItems[j].Year
			}
			return out.CollectionItems[i].Title < out.CollectionItems[j].Title
		})
	}

	// 2. Emby / Jellyfin 优先调用服务端原生相似推荐接口
	if src, sErr := a.store.GetSource(sourceID); sErr == nil && src != nil {
		if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			sim, simErr := a.emby.ListSimilar(ctx, *src, itemID, 14)
			cancel()
			if simErr == nil && len(sim) > 0 {
				for _, it := range sim {
					if seenInCollection[it.ID] {
						continue
					}
					out.SimilarItems = append(out.SimilarItems, it)
					if len(out.SimilarItems) >= 12 {
						break
					}
				}
			}
		}
	}

	// 3. 若服务端未返回或非 Emby/Jellyfin 源，基于类型重合度 + 同导演/演职员 + 评分计算库内相关推荐
	if len(out.SimilarItems) == 0 && len(allItems) > 1 {
		curGenres := map[string]bool{}
		for _, g := range cur.Genres {
			if g != "" {
				curGenres[strings.ToLower(g)] = true
			}
		}
		curActors := map[string]bool{}
		for _, act := range cur.Actors {
			if act.Name != "" {
				curActors[strings.ToLower(act.Name)] = true
			}
		}
		type scoredItem struct {
			item  model.MediaItem
			score float64
		}
		var cands []scoredItem
		for _, it := range allItems {
			if seenInCollection[it.ID] {
				continue
			}
			sc := 0.0
			if it.MediaType == cur.MediaType {
				sc += 2.0
			}
			if cur.Director != "" && strings.EqualFold(cur.Director, it.Director) {
				sc += 8.0
			}
			for _, g := range it.Genres {
				if curGenres[strings.ToLower(g)] {
					sc += 3.0
				}
			}
			for _, act := range it.Actors {
				if curActors[strings.ToLower(act.Name)] {
					sc += 2.5
				}
			}
			if sc <= 2.0 {
				continue
			}
			sc += it.Rating * 0.2
			cands = append(cands, scoredItem{item: it, score: sc})
		}
		sort.SliceStable(cands, func(i, j int) bool {
			return cands[i].score > cands[j].score
		})
		for _, c := range cands {
			out.SimilarItems = append(out.SimilarItems, c.item)
			if len(out.SimilarItems) >= 12 {
				break
			}
		}
	}

	return out, nil
}

// checkScannedRoots 拒绝用空结果覆盖曾经有作品的根目录。
func (a *App) checkScannedRoots(sourceID string, roots []string, items []model.MediaItem) error {
	found := make(map[int]bool)
	for _, it := range items {
		found[matchLocalRootIndex(it.DirPath, roots)] = true
	}
	if len(found) == len(roots) {
		return nil
	}
	old, err := a.store.ListLocalItems(sourceID)
	if err != nil {
		return err
	}
	for _, it := range old {
		if i := matchLocalRootIndex(it.DirPath, roots); i >= 0 && !found[i] {
			return fmt.Errorf("目录 %s 未扫描到原有作品，已保留索引，请检查挂载状态", roots[i])
		}
	}
	return nil
}

// GetScanProgress 获取指定播放源的扫描进度。
func (a *App) GetScanProgress(sourceID string) model.ScanProgress {
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	if p, ok := a.scanProgress[sourceID]; ok {
		return p
	}
	return model.ScanProgress{SourceID: sourceID}
}

// ---- 媒体库与详情 ----

func isRemoteHistorySource(t string) bool {
	return t == model.SourceEmby || t == model.SourceJellyfin || t == model.SourcePlex
}

func isRemoteFavoriteSource(t string) bool {
	return t == model.SourceEmby || t == model.SourceJellyfin
}

// applyLocalFavorites 为使用本地收藏存储的播放源（Plex / ANI-RSS 等）回填收藏标记。
func (a *App) applyLocalFavorites(items []model.MediaItem) {
	if len(items) == 0 {
		return
	}
	favs, err := a.store.ListFavorites()
	if err != nil || len(favs) == 0 {
		return
	}
	favSet := make(map[string]bool, len(favs))
	for _, f := range favs {
		favSet[f.SourceID+":"+f.ItemID] = true
	}
	for i := range items {
		if !isRemoteFavoriteSource(items[i].SourceType) && favSet[items[i].SourceID+":"+items[i].ID] {
			items[i].Favorite = true
		}
	}
}

// ListItems 返回指定播放源（为空时聚合全部播放源）的媒体列表。
func (a *App) ListItems(sourceID string) ([]model.MediaItem, error) {
	if sourceID != "" {
		src, err := a.store.GetSource(sourceID)
		if err != nil {
			return nil, err
		}
		if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			return a.emby.ListItems(ctx, *src)
		}
		if src.Type == model.SourcePlex {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			list, err := a.plex.ListItems(ctx, *src)
			if err == nil {
				a.applyLocalFavorites(list)
			}
			return list, err
		}
		if src.Type == model.SourceAniRSS {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			list, err := a.anirss.ListItems(ctx, *src)
			if err == nil {
				a.applyLocalFavorites(list)
			}
			return list, err
		}
		items, err := a.store.ListLocalItems(sourceID)
		if err != nil {
			return nil, err
		}
		for i := range items {
			items[i].SourceType = src.Type
			a.hydrateItemURLs(&items[i])
		}
		return items, nil
	}

	// 全部视图：合并本地播放源与所有已配置的 Emby / Jellyfin / Plex / ANI-RSS 源
	items, err := a.store.ListLocalItems("")
	if err != nil {
		return nil, err
	}
	for i := range items {
		a.hydrateItemURLs(&items[i])
	}
	sources, _ := a.store.ListSources()
	for _, src := range sources {
		if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			remoteItems, err := a.emby.ListItems(ctx, src)
			cancel()
			if err == nil {
				items = append(items, remoteItems...)
			}
		} else if src.Type == model.SourcePlex {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			remoteItems, err := a.plex.ListItems(ctx, src)
			cancel()
			if err == nil {
				a.applyLocalFavorites(remoteItems)
				items = append(items, remoteItems...)
			}
		} else if src.Type == model.SourceAniRSS {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			remoteItems, err := a.anirss.ListItems(ctx, src)
			cancel()
			if err == nil {
				a.applyLocalFavorites(remoteItems)
				items = append(items, remoteItems...)
			}
		}
	}
	return items, nil
}

// ListAnimeSchedule 返回首页「今日更新 / 追番时间表」（聚合 ANI-RSS 在追番剧按周一至周日分组）。
func (a *App) ListAnimeSchedule(sourceID string) ([]model.ScheduleDay, error) {
	var targets []model.MediaSource
	if sourceID != "" {
		src, err := a.store.GetSource(sourceID)
		if err != nil || src == nil || src.Type != model.SourceAniRSS {
			return []model.ScheduleDay{}, nil
		}
		targets = append(targets, *src)
	} else {
		sources, err := a.store.ListSources()
		if err != nil {
			return []model.ScheduleDay{}, nil
		}
		for _, s := range sources {
			if s.Type == model.SourceAniRSS {
				targets = append(targets, s)
			}
		}
	}
	if len(targets) == 0 {
		return []model.ScheduleDay{}, nil
	}

	now := time.Now()
	if len(targets) == 1 {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		days, err := a.anirss.ListSchedule(ctx, targets[0], now)
		if err != nil || len(days) == 0 {
			return []model.ScheduleDay{}, nil
		}
		return days, nil
	}

	// 多个 ANI-RSS 实例时按星期合并
	var merged []model.ScheduleDay
	for _, src := range targets {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		days, err := a.anirss.ListSchedule(ctx, src, now)
		cancel()
		if err != nil || len(days) == 0 {
			continue
		}
		if len(merged) == 0 {
			merged = days
			continue
		}
		for i := range merged {
			if i < len(days) {
				merged[i].Items = append(merged[i].Items, days[i].Items...)
			}
		}
	}
	if merged == nil {
		return []model.ScheduleDay{}, nil
	}
	return merged, nil
}

// ListHomeShelves 返回首页按媒体库分排展示的横向海报货架（Emby/Jellyfin/Plex 真实媒体库 + 本地源按添加的目录拆分媒体库）。
func (a *App) ListHomeShelves(sourceID string) ([]model.MediaShelf, error) {
	shelves := make([]model.MediaShelf, 0)

	appendLocalSourceShelves := func(src model.MediaSource) {
		items, err := a.store.ListLocalItems(src.ID)
		if err != nil || len(items) == 0 {
			return
		}
		for i := range items {
			items[i].SourceType = src.Type
			a.hydrateItemURLs(&items[i])
		}

		// 若未配置多目录，直接以播放源名称作为单个媒体库
		if len(src.LocalPaths) == 0 {
			shelves = append(shelves, buildLocalDirShelf(
				fmt.Sprintf("local-dir:%s:all", src.ID),
				src.ID,
				src.Name,
				items,
			))
			return
		}

		buckets := make([][]model.MediaItem, len(src.LocalPaths))
		orphans := make([]model.MediaItem, 0)
		for _, it := range items {
			idx := matchLocalRootIndex(it.DirPath, src.LocalPaths)
			if idx >= 0 {
				buckets[idx] = append(buckets[idx], it)
			} else {
				orphans = append(orphans, it)
			}
		}

		for idx, rootDir := range src.LocalPaths {
			if len(buckets[idx]) == 0 {
				continue
			}
			title := filepath.Base(filepath.Clean(rootDir))
			if title == "" || title == "." || title == string(filepath.Separator) {
				title = src.Name
			}
			shelves = append(shelves, buildLocalDirShelf(
				fmt.Sprintf("local-dir:%s:%d", src.ID, idx),
				src.ID,
				title,
				buckets[idx],
			))
		}
		if len(orphans) > 0 {
			shelves = append(shelves, buildLocalDirShelf(
				fmt.Sprintf("local-dir:%s:other", src.ID),
				src.ID,
				src.Name,
				orphans,
			))
		}
	}

	if sourceID != "" {
		src, err := a.store.GetSource(sourceID)
		if err != nil {
			return shelves, nil
		}
		if sp, ok := a.registry.AsShelf(src.Type); ok {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			return sp.ListHomeShelves(ctx, *src)
		}
		appendLocalSourceShelves(*src)
		return shelves, nil
	}

	sources, _ := a.store.ListSources()
	for _, src := range sources {
		if sp, ok := a.registry.AsShelf(src.Type); ok {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			remoteShelves, err := sp.ListHomeShelves(ctx, src)
			cancel()
			if err == nil {
				shelves = append(shelves, remoteShelves...)
			}
		} else if isLocalIndexedSource(src.Type) {
			appendLocalSourceShelves(src)
		}
	}
	return shelves, nil
}

func buildLocalDirShelf(id, sourceID, title string, items []model.MediaItem) model.MediaShelf {
	allMovies := true
	cover := ""
	for _, it := range items {
		if it.MediaType != model.MediaMovie {
			allMovies = false
		}
		if cover == "" {
			if it.BackdropURL != "" {
				cover = it.BackdropURL
			} else if it.PosterURL != "" {
				cover = it.PosterURL
			}
		}
	}
	collection := "tvshows"
	if allMovies {
		collection = "movies"
	}
	preview := items
	if len(preview) > 24 {
		preview = preview[:24]
	}
	return model.MediaShelf{
		ID:         id,
		SourceID:   sourceID,
		Title:      title,
		CoverURL:   cover,
		Collection: collection,
		CanScan:    true,
		TotalCount: len(items),
		Items:      preview,
	}
}

// matchLocalRootIndex 返回 itemDir 归属的最佳（最长前缀）根目录索引，未命中返回 -1。
func matchLocalRootIndex(itemDir string, roots []string) int {
	if _, _, relItem, ok := mediafs.ParseRemotePath(itemDir); ok {
		bestIdx := -1
		bestLen := -1
		for i, r := range roots {
			cleanRoot := mediafs.CleanRemoteRelPath(r)
			matched := cleanRoot == "/" || relItem == cleanRoot || strings.HasPrefix(relItem, cleanRoot+"/")
			if matched && len(cleanRoot) > bestLen {
				bestLen = len(cleanRoot)
				bestIdx = i
			}
		}
		return bestIdx
	}
	cleanItem := filepath.Clean(strings.TrimSpace(itemDir))
	if cleanItem == "" || cleanItem == "." {
		return -1
	}
	sep := string(filepath.Separator)
	bestIdx := -1
	bestLen := -1
	for i, r := range roots {
		cleanRoot := filepath.Clean(strings.TrimSpace(r))
		if cleanRoot == "" || cleanRoot == "." {
			continue
		}
		if cleanItem == cleanRoot || strings.HasPrefix(cleanItem, cleanRoot+sep) {
			if len(cleanRoot) > bestLen {
				bestLen = len(cleanRoot)
				bestIdx = i
			}
		}
	}
	return bestIdx
}

// ListShelfItems 按具体媒体库（shelfID）拉取该库全部作品。
func (a *App) ListShelfItems(sourceID, shelfID string) ([]model.MediaItem, error) {
	if strings.HasPrefix(shelfID, "local-dir:") {
		parts := strings.SplitN(shelfID, ":", 3)
		if len(parts) == 3 {
			sid := parts[1]
			key := parts[2]
			src, err := a.store.GetSource(sid)
			if err != nil {
				return nil, err
			}
			all, err := a.store.ListLocalItems(sid)
			if err != nil {
				return nil, err
			}
			out := make([]model.MediaItem, 0, len(all))
			for i := range all {
				a.hydrateItemURLs(&all[i])
				if key == "all" {
					out = append(out, all[i])
					continue
				}
				idx := matchLocalRootIndex(all[i].DirPath, src.LocalPaths)
				if key == "other" {
					if idx < 0 {
						out = append(out, all[i])
					}
					continue
				}
				if fmt.Sprintf("%d", idx) == key {
					out = append(out, all[i])
				}
			}
			return out, nil
		}
	}
	if strings.HasPrefix(shelfID, "local-movies-") || strings.HasPrefix(shelfID, "local-series-") {
		wantType := model.MediaSeries
		if strings.HasPrefix(shelfID, "local-movies-") {
			wantType = model.MediaMovie
		}
		all, err := a.store.ListLocalItems(sourceID)
		if err != nil {
			return nil, err
		}
		out := make([]model.MediaItem, 0)
		for i := range all {
			if all[i].MediaType == wantType {
				a.hydrateItemURLs(&all[i])
				out = append(out, all[i])
			}
		}
		return out, nil
	}

	if sourceID != "" {
		src, err := a.store.GetSource(sourceID)
		if err != nil {
			return nil, err
		}
		if sp, ok := a.registry.AsShelf(src.Type); ok {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			return sp.ListShelfItems(ctx, *src, shelfID)
		}
	}
	return a.ListItems(sourceID)
}

// GetPlayDetail 聚合指定作品的剧场详情页数据与单集列表（兼容本地与 Emby/Jellyfin/Plex/ANI-RSS）。
func (a *App) GetPlayDetail(sourceID, itemID string) (model.PlayDetail, error) {
	var detail model.PlayDetail
	var localSrcType string
	if sourceID != "" {
		if src, err := a.store.GetSource(sourceID); err == nil && src != nil {
			localSrcType = src.Type
			if !isLocalIndexedSource(src.Type) {
				provider, pErr := a.registry.Get(src.Type)
				if pErr != nil {
					return detail, pErr
				}
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				res, err := provider.GetPlayDetail(ctx, *src, itemID)
				if err != nil {
					return detail, err
				}
				// 非 Emby/Jellyfin 源回填本地收藏状态
				if !isRemoteFavoriteSource(src.Type) {
					tmp := []model.MediaItem{res.Item}
					a.applyLocalFavorites(tmp)
					res.Item.Favorite = tmp[0].Favorite
				}
				// 仅 ANI-RSS 等无服务端观看记录的源合并本地进度；Emby/Jellyfin/Plex 直接以服务端为准
				if !isRemoteHistorySource(src.Type) {
					if hist, err := a.store.GetWatchHistory(src.ID, itemID); err == nil && hist != nil && hist.EpisodeID != "" {
						for i := range res.Episodes {
							if res.Episodes[i].ID == hist.EpisodeID {
								if hist.Completed {
									res.Episodes[i].Played = true
								} else if hist.PositionSec > res.Episodes[i].PositionSec {
									res.Episodes[i].PositionSec = hist.PositionSec
									if hist.DurationSec > 0 {
										res.Episodes[i].DurationSec = hist.DurationSec
									}
								}
							}
						}
						if !hist.Completed && hist.PositionSec > 5 {
							res.LastEpisodeID = hist.EpisodeID
							res.LastPosition = hist.PositionSec
						} else if res.LastEpisodeID == "" {
							res.LastEpisodeID = hist.EpisodeID
							res.LastPosition = hist.PositionSec
						}
					}
				}
				return *res, nil
			}
		}
	}

	item, err := a.store.GetLocalItem(itemID)
	if err != nil {
		return detail, err
	}
	if localSrcType != "" {
		item.SourceType = localSrcType
	} else if src, sErr := a.store.GetSource(item.SourceID); sErr == nil && src != nil {
		item.SourceType = src.Type
	}
	a.hydrateItemURLs(item)
	item.BackdropURLs = a.collectLocalBackdropURLs(item)

	eps, err := a.store.ListLocalEpisodes(itemID)
	if err != nil {
		return detail, err
	}
	for i := range eps {
		eps[i].ThumbURL = a.stream.FileURL(eps[i].ThumbPath)
		eps[i].StreamURL = a.stream.VideoURL(eps[i].ID)
		for j := range eps[i].Subtitles {
			eps[i].Subtitles[j].URL = a.stream.FileURL(eps[i].Subtitles[j].FilePath)
		}
	}

	detail.Item = *item
	detail.Episodes = eps

	if hist, err := a.store.GetWatchHistory(item.SourceID, item.ID); err == nil && hist != nil {
		if hist.Completed {
			// 本地记录上一集已看完时，自动定位到下一集
			if nextEp := findNextEpisodeInSlice(eps, hist.EpisodeID); nextEp != nil {
				detail.LastEpisodeID = nextEp.ID
				detail.LastPosition = 0
			} else {
				detail.LastEpisodeID = hist.EpisodeID
				detail.LastPosition = 0
			}
		} else {
			detail.LastEpisodeID = hist.EpisodeID
			detail.LastPosition = hist.PositionSec
		}
	} else {
		// 若无 watch_history，根据单集已看标记推导下一集
		lastPlayedIdx := -1
		for i, ep := range eps {
			if ep.Season > 0 && ep.Played {
				lastPlayedIdx = i
			}
		}
		if lastPlayedIdx >= 0 {
			if nextEp := findNextEpisodeInSlice(eps, eps[lastPlayedIdx].ID); nextEp != nil {
				detail.LastEpisodeID = nextEp.ID
			} else {
				detail.LastEpisodeID = eps[lastPlayedIdx].ID
			}
		}
	}
	return detail, nil
}

// ToggleFavorite 切换作品收藏状态：Emby / Jellyfin 纯走服务端接口，其余源走本地存储。
func (a *App) ToggleFavorite(sourceID, itemID string) (bool, error) {
	if sourceID != "" {
		if src, sErr := a.store.GetSource(sourceID); sErr == nil && src != nil && isRemoteFavoriteSource(src.Type) {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			curFav, err := a.emby.GetItemFavorite(ctx, *src, itemID)
			if err != nil {
				return false, err
			}
			nextFav := !curFav
			if err := a.emby.SetFavorite(ctx, *src, itemID, nextFav); err != nil {
				return curFav, err
			}
			return nextFav, nil
		}
	}
	fav, err := a.store.ToggleFavorite(sourceID, itemID)
	if err == nil {
		a.scheduleAutoWebDAVPushForSource(sourceID, "toggle-favorite")
	}
	return fav, err
}

// SetPlayed 设置剧集/电影或单集为已看 / 未看（episodeID 为空表示操作整部作品，非空表示操作单集）。
func (a *App) SetPlayed(sourceID, itemID, episodeID string, played bool) error {
	if sourceID != "" {
		if src, err := a.store.GetSource(sourceID); err == nil && src != nil {
			if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
				targetID := itemID
				if episodeID != "" {
					targetID = episodeID
				}
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				if err := a.emby.SetPlayed(ctx, *src, targetID, played); err != nil {
					return err
				}
				// 同步更新本地状态缓存
				_ = a.store.SetPlayed(sourceID, itemID, episodeID, played)
				return nil
			}
			if src.Type == model.SourcePlex {
				targetID := itemID
				if episodeID != "" {
					// 剥离多版本后缀 ::mediaID 还原 ratingKey
					targetID = strings.Split(episodeID, "::")[0]
				}
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				if err := a.plex.SetPlayed(ctx, *src, targetID, played); err != nil {
					return err
				}
				_ = a.store.SetPlayed(sourceID, itemID, episodeID, played)
				return nil
			}
		}
	}
	if err := a.store.SetPlayed(sourceID, itemID, episodeID, played); err != nil {
		return err
	}
	a.scheduleAutoWebDAVPushForSource(sourceID, "set-played")
	return nil
}

// SaveWatchProgress 保存观看进度。
func (a *App) SaveWatchProgress(item model.WatchHistoryItem) error {
	return a.store.UpsertWatchHistory(item)
}

// ListContinueWatching 返回首页继续观看列表（Emby/Jellyfin/Plex 纯走服务端，本地/ANI-RSS 走本地存储）。
func (a *App) ListContinueWatching(sourceID string, limit int) ([]model.ContinueWatchingItem, error) {
	if limit <= 0 {
		limit = 24
	}
	list := make([]model.ContinueWatchingItem, 0)
	seen := map[string]bool{}

	if sourceID == "" {
		// 本机记录已在 SQL 限量前排除服务端快照，随后与各服务端的续播结果合并。
		if localList, err := a.store.ListContinueWatchingForSource("", limit); err == nil {
			for i := range localList {
				if isRemoteHistorySource(localList[i].Item.SourceType) {
					continue
				}
				a.hydrateHistoryItemMedia(&localList[i].Item)
				seen[localList[i].Item.SourceID+":"+localList[i].Item.ID] = true
				list = append(list, localList[i])
			}
		}
		sources, _ := a.store.ListSources()
		for _, src := range sources {
			var (
				remote []model.ContinueWatchingItem
				err    error
			)
			if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				remote, err = a.emby.ListResume(ctx, src, limit)
				cancel()
			} else if src.Type == model.SourcePlex {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				remote, err = a.plex.ListResume(ctx, src, limit)
				cancel()
			} else {
				continue
			}
			if err == nil {
				for _, r := range remote {
					k := r.Item.SourceID + ":" + r.Item.ID
					if !seen[k] {
						seen[k] = true
						list = append(list, r)
					}
				}
			}
		}
		sort.SliceStable(list, func(i, j int) bool {
			return list[i].UpdatedAt > list[j].UpdatedAt
		})
		if len(list) > limit {
			list = list[:limit]
		}
		return list, nil
	}

	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return list, nil
	}
	if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		return a.emby.ListResume(ctx, *src, limit)
	}
	if src.Type == model.SourcePlex {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		return a.plex.ListResume(ctx, *src, limit)
	}
	localList, err := a.store.ListContinueWatchingForSource(sourceID, limit)
	if err != nil {
		return nil, err
	}
	for i := range localList {
		a.hydrateHistoryItemMedia(&localList[i].Item)
		list = append(list, localList[i])
	}
	return list, nil
}

// ListWatchHistory 返回统一观看记录（Emby/Jellyfin/Plex 纯走服务端历史，本地/ANI-RSS 走本地存储，全部视角按时间聚合）。
func (a *App) ListWatchHistory(sourceID string, limit int) ([]model.ContinueWatchingItem, error) {
	if limit <= 0 {
		limit = 60
	}
	if sourceID != "" {
		src, err := a.store.GetSource(sourceID)
		if err == nil && src != nil {
			if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				return a.emby.ListHistory(ctx, *src, limit)
			}
			if src.Type == model.SourcePlex {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				return a.plex.ListHistory(ctx, *src, limit)
			}
		}
		list, err := a.store.ListWatchHistory(sourceID, limit)
		if err != nil {
			return nil, err
		}
		for i := range list {
			a.hydrateHistoryItemMedia(&list[i].Item)
		}
		return list, nil
	}

	// 全部播放源视角：聚合本地源 + 各 Emby / Jellyfin / Plex 服务端观看记录
	out := make([]model.ContinueWatchingItem, 0)
	seen := map[string]bool{}
	if localList, err := a.store.ListContinueWatchingForSource("", limit); err == nil {
		for i := range localList {
			if isRemoteHistorySource(localList[i].Item.SourceType) {
				continue
			}
			a.hydrateHistoryItemMedia(&localList[i].Item)
			k := localList[i].Item.SourceID + ":" + localList[i].Item.ID
			seen[k] = true
			out = append(out, localList[i])
		}
	}
	sources, _ := a.store.ListSources()
	for _, src := range sources {
		var (
			remote []model.ContinueWatchingItem
			err    error
		)
		if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			remote, err = a.emby.ListHistory(ctx, src, limit)
			cancel()
		} else if src.Type == model.SourcePlex {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			remote, err = a.plex.ListHistory(ctx, src, limit)
			cancel()
		} else {
			continue
		}
		if err == nil {
			for _, r := range remote {
				k := r.Item.SourceID + ":" + r.Item.ID
				if !seen[k] {
					seen[k] = true
					out = append(out, r)
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// DeleteWatchHistory 删除单条观看记录（远端源同步清除服务端记录与续播进度，本地源删除本地记录）。
func (a *App) DeleteWatchHistory(historyID string) error {
	if strings.HasPrefix(historyID, "remote:") {
		parts := strings.SplitN(historyID, ":", 3)
		if len(parts) == 3 {
			src, err := a.store.GetSource(parts[1])
			if err != nil || src == nil {
				return errors.New("未找到对应的播放源")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
				return a.emby.ClearWatchRecord(ctx, *src, parts[2])
			}
			if src.Type == model.SourcePlex {
				return a.plex.ClearWatchRecord(ctx, *src, parts[2])
			}
		}
	}
	if err := a.store.DeleteWatchHistory(historyID); err != nil {
		return err
	}
	srcID := ""
	if idx := strings.IndexByte(historyID, ':'); idx > 0 {
		srcID = historyID[:idx]
	}
	a.scheduleAutoWebDAVPushForSource(srcID, "delete-history")
	return nil
}

// ClearWatchHistory 只操作确认框列出的远端源；空列表明确表示仅清理本机。
func (a *App) ClearWatchHistory(sourceID string, remoteIDs []string) error {
	// 先取得全部目标，远端不可用时不先删除本机数据。
	type plan struct {
		src model.MediaSource
		ids []string
	}
	var plans []plan
	seen := map[string]bool{}
	for _, id := range remoteIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		src, err := a.store.GetSource(id)
		if err != nil {
			return err
		}
		if src == nil || !isRemoteHistorySource(src.Type) || (sourceID != "" && sourceID != id) {
			return errors.New("播放源已变化，请重新确认")
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		var ids []string
		if src.Type == model.SourcePlex {
			ids, err = a.plex.HistoryTargets(ctx, *src)
		} else {
			ids, err = a.emby.HistoryTargets(ctx, *src)
		}
		cancel()
		if err != nil {
			return fmt.Errorf("读取 %s 的观看记录失败：%w", src.Name, err)
		}
		plans = append(plans, plan{*src, ids})
	}
	if sourceID != "" && len(plans) == 0 {
		src, err := a.store.GetSource(sourceID)
		if err != nil {
			return err
		}
		if src == nil || isRemoteHistorySource(src.Type) {
			return errors.New("请重新确认要清理的远端播放源")
		}
	}
	cleared := 0
	for _, p := range plans {
		for _, id := range p.ids {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			var err error
			if p.src.Type == model.SourcePlex {
				err = a.plex.ClearWatchRecord(ctx, p.src, id)
			} else {
				err = a.emby.ClearWatchRecord(ctx, p.src, id)
			}
			cancel()
			if err != nil {
				return fmt.Errorf("已处理 %d 条，清理 %s 失败：%w", cleared, p.src.Name, err)
			}
			cleared++
		}
	}
	if sourceID != "" && len(plans) > 0 {
		return nil
	}
	if err := a.store.ClearWatchHistoryBySource(sourceID); err != nil {
		return err
	}
	a.scheduleAutoWebDAVPushForSource(sourceID, "clear-history")
	return nil
}

func (a *App) hydrateItemURLs(item *model.MediaItem) {
	item.PosterURL = a.stream.FileURL(item.PosterPath)
	item.BackdropURL = a.stream.FileURL(item.BackdropPath)
	item.LogoURL = a.stream.FileURL(item.LogoPath)
}

// collectLocalBackdropURLs 扫描本地作品目录及 extrafanart 子目录中的多张背景图，供详情页定时淡入淡出轮播。
func (a *App) collectLocalBackdropURLs(item *model.MediaItem) []string {
	if item == nil {
		return nil
	}
	seen := make(map[string]struct{}, 8)
	out := make([]string, 0, 8)
	addPath := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		key := filepath.Clean(p)
		if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if _, ok := seen[key]; ok {
			return
		}
		u := a.stream.FileURL(p)
		if u == "" {
			return
		}
		seen[key] = struct{}{}
		out = append(out, u)
	}

	if item.BackdropPath != "" {
		addPath(item.BackdropPath)
	}
	for _, bp := range item.BackdropPaths {
		addPath(bp)
	}
	dir := strings.TrimSpace(item.DirPath)
	if dir == "" {
		return out
	}
	isImgExt := func(name string) bool {
		switch strings.ToLower(filepath.Ext(name)) {
		case ".jpg", ".jpeg", ".png", ".webp":
			return true
		default:
			return false
		}
	}
	isBackdropName := func(name string) bool {
		stem := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
		return strings.HasPrefix(stem, "fanart") ||
			strings.HasPrefix(stem, "backdrop") ||
			strings.HasPrefix(stem, "background")
	}

	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				if strings.EqualFold(e.Name(), "extrafanart") {
					subDir := filepath.Join(dir, e.Name())
					if subEntries, sErr := os.ReadDir(subDir); sErr == nil {
						for _, se := range subEntries {
							if !se.IsDir() && isImgExt(se.Name()) {
								addPath(filepath.Join(subDir, se.Name()))
								if len(out) >= 12 {
									return out
								}
							}
						}
					}
				}
				continue
			}
			if isImgExt(e.Name()) && isBackdropName(e.Name()) {
				addPath(filepath.Join(dir, e.Name()))
				if len(out) >= 12 {
					return out
				}
			}
		}
	}
	return out
}

// hydrateHistoryItemMedia 统一修复观看历史与继续观看条目的封面/剧照 URL：
// 1) 本地或已在本机扫描的远程文件系统源优先用本机 PosterPath/BackdropPath；
// 2) 若本机尚未扫描（例如跨设备云同步刚拉取完），保留快照 URL 并自动重映射旧端口与跨设备 TMDB 缓存路径。
func (a *App) hydrateHistoryItemMedia(item *model.MediaItem) {
	if item == nil {
		return
	}
	if isLocalIndexedSource(item.SourceType) {
		if item.PosterPath != "" {
			item.PosterURL = a.stream.FileURL(item.PosterPath)
		} else {
			item.PosterURL = a.remapStreamURL(item.PosterURL)
		}
		if item.BackdropPath != "" {
			item.BackdropURL = a.stream.FileURL(item.BackdropPath)
		} else {
			item.BackdropURL = a.remapStreamURL(item.BackdropURL)
		}
		if item.LogoPath != "" {
			item.LogoURL = a.stream.FileURL(item.LogoPath)
		} else {
			item.LogoURL = a.remapStreamURL(item.LogoURL)
		}
		return
	}
	item.PosterURL = a.remapStreamURL(item.PosterURL)
	item.BackdropURL = a.remapStreamURL(item.BackdropURL)
	item.LogoURL = a.remapStreamURL(item.LogoURL)
}

// remapStreamURL 将历史快照中可能残留的旧随机端口（http://127.0.0.1:<oldPort>）重映射为当前流服务地址，
// 并将跨设备同步过来的 TMDB 缓存图片路径重定位到本机缓存目录（支持缺失时自动回源下载）。
func (a *App) remapStreamURL(raw string) string {
	if raw == "" || !strings.HasPrefix(raw, "http://127.0.0.1:") {
		return raw
	}
	rest := strings.TrimPrefix(raw, "http://127.0.0.1:")
	slashIdx := strings.IndexByte(rest, '/')
	if slashIdx <= 0 {
		return raw
	}
	remapped := a.stream.BaseURL() + rest[slashIdx:]
	if a.paths == nil || a.paths.CacheDir == "" || !strings.HasPrefix(rest[slashIdx:], "/stream/file?") {
		return remapped
	}
	u, err := url.Parse(remapped)
	if err != nil {
		return remapped
	}
	encoded := u.Query().Get("p")
	if encoded == "" {
		return remapped
	}
	decodedBytes, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return remapped
	}
	normalized := strings.ReplaceAll(string(decodedBytes), "\\", "/")
	const tmdbMarker = "/tmdb/"
	idx := strings.LastIndex(normalized, tmdbMarker)
	if idx < 0 {
		return remapped
	}
	fileName := normalized[idx+len(tmdbMarker):]
	if fileName == "" || strings.Contains(fileName, "/") || strings.Contains(fileName, "..") {
		return remapped
	}
	localTMDBPath := filepath.Join(a.paths.CacheDir, "tmdb", fileName)
	return a.stream.FileURL(localTMDBPath)
}

// ---- 播放内核与画质控制 ----

// GetPlayerPresets 返回内置的 4 档画质/超分预设。
func (a *App) GetPlayerPresets() []model.PlayerPreset {
	return player.BuiltinPresets()
}

// GetPlayerStatus 返回 libmpv 动态库、着色器与当前播放状态。
func (a *App) GetPlayerStatus() model.PlayerRuntimeStatus {
	cfg, _ := a.store.GetSettings()
	return a.player.Status(cfg.LibmpvPath)
}

// DownloadPlayerAssets 一键下载 Anime4K 超分着色器包、内置 libmpv 内核与兜底字体。
func (a *App) DownloadPlayerAssets() error {
	cfg, _ := a.store.GetSettings()
	if err := a.player.DownloadAssets(netproxy.EffectiveDownloadProxy(cfg)); err != nil {
		return err
	}
	go func(libPath string) {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		timeout := time.NewTimer(30 * time.Minute)
		defer timeout.Stop()
		for {
			select {
			case <-timeout.C:
				return
			case <-ticker.C:
				st := a.player.Status(libPath)
				if !st.Downloading {
					if strings.TrimSpace(st.DownloadError) != "" {
						a.sendSystemNotification("asset-download", "download", "播放组件下载失败", "", st.DownloadError)
					} else {
						a.sendSystemNotification("asset-download", "download", "播放组件下载完成", "", "内置播放内核、超分着色器与字幕字体已准备就绪")
					}
					return
				}
			}
		}
	}(cfg.LibmpvPath)
	return nil
}

// CancelPlayerDownload 取消下载任务。
func (a *App) CancelPlayerDownload() {
	a.player.CancelDownload()
}

// ClearPlayerAssets 删除已下载的内置播放内核、超分着色器与兜底字体。
func (a *App) ClearPlayerAssets() error {
	return a.player.ClearDownloadedAssets()
}

// GetPlayerAssetGuide 返回当前平台手动下载与导入播放内核、着色器与兜底字体的指引信息。
func (a *App) GetPlayerAssetGuide() model.PlayerAssetGuide {
	return a.player.GetAssetGuide()
}

// ImportPlayerLibmpv 弹出文件选择器，将用户手动下载的 libmpv 安装包或动态库导入到内置目录。
func (a *App) ImportPlayerLibmpv() (string, error) {
	entries, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:     "选择 libmpv 安装包或动态库文件",
		Directory: false,
		Filters: []mygo.FileFilter{
			{Name: "内核安装包或动态库", Extensions: []string{"gz", "tgz", "zip", "dylib", "dll", "so"}},
		},
	})
	if err != nil || len(entries) == 0 {
		return "", err
	}
	return a.player.ImportLibmpv(entries[0])
}

// ImportPlayerShaders 弹出文件选择器，将用户手动下载的 Anime4K 压缩包或 GLSL 着色器导入到内置目录。
func (a *App) ImportPlayerShaders() (int, error) {
	entries, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:     "选择 Anime4K 压缩包（.zip）或 GLSL 着色器文件",
		Directory: false,
		Multiple:  true,
		Filters: []mygo.FileFilter{
			{Name: "Anime4K 压缩包或 GLSL", Extensions: []string{"zip", "glsl"}},
		},
	})
	if err != nil || len(entries) == 0 {
		return 0, err
	}
	return a.player.ImportShaders(entries)
}

// ImportPlayerFont 弹出文件选择器，将用户手动下载的兜底字幕字体导入到内置目录。
func (a *App) ImportPlayerFont() (string, error) {
	entries, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:     "选择字幕兜底字体文件（.otf / .ttf / .ttc / .zip）",
		Directory: false,
		Filters: []mygo.FileFilter{
			{Name: "字体文件或压缩包", Extensions: []string{"otf", "ttf", "ttc", "zip"}},
		},
	})
	if err != nil || len(entries) == 0 {
		return "", err
	}
	return a.player.ImportFallbackFont(entries[0])
}

// OpenRuntimeDirectory 打开内置播放引擎、着色器与字体资源所在目录。
func (a *App) OpenRuntimeDirectory() error {
	if err := os.MkdirAll(a.paths.RuntimeDir, 0o700); err != nil {
		return err
	}
	return mygo.Shell.OpenPath(a.paths.RuntimeDir)
}

// PickLibmpvFile 手动选择本地 libmpv 动态库文件。
func (a *App) PickLibmpvFile() (string, error) {
	entries, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:     "选择 libmpv 动态库文件",
		Directory: false,
	})
	if err != nil || len(entries) == 0 {
		return "", err
	}
	return entries[0], nil
}

// PlayEpisode 调起独立原生 libmpv 窗口播放指定剧集（兼容本地与 Emby/Jellyfin）。
func (a *App) PlayEpisode(sourceID, itemID, episodeID, presetID string) error {
	return a.playEpisode(a.player.BeginPlayback(), sourceID, itemID, episodeID, presetID)
}

// playEpisode 自动连播复用原会话，防止迟到的请求覆盖用户的新选择。
func (a *App) playEpisode(seq uint64, sourceID, itemID, episodeID, presetID string) (playbackErr error) {
	if !a.player.IsCurrent(seq) {
		return context.Canceled
	}
	// 成功时由播放器注册实例并清除过渡态，避免误清下一次自动连播。
	defer func() {
		if playbackErr != nil {
			a.player.EndTransition(seq)
		}
	}()
	detail, err := a.GetPlayDetail(sourceID, itemID)
	if err != nil {
		return err
	}
	// 若拉取详情期间用户又切到了更新的一集，直接放弃本次过时请求
	if !a.player.IsCurrent(seq) {
		return context.Canceled
	}
	if episodeID == "" && detail.LastEpisodeID != "" {
		episodeID = detail.LastEpisodeID
	}
	var ep *model.EpisodeItem
	for i := range detail.Episodes {
		if detail.Episodes[i].ID == episodeID {
			ep = &detail.Episodes[i]
			break
		}
	}
	if ep == nil && len(detail.Episodes) > 0 {
		ep = &detail.Episodes[0]
	}
	if ep == nil {
		return errors.New("未找到可播放的剧集")
	}

	item := detail.Item
	cfg, err := a.store.GetSettings()
	if err != nil {
		cfg = model.DefaultSettings()
	}
	if presetID == "" {
		presetID = cfg.QualityPreset
	}

	var startSec float64
	if hist, _ := a.store.GetWatchHistory(item.SourceID, item.ID); hist != nil && hist.EpisodeID == ep.ID && !hist.Completed {
		startSec = hist.PositionSec
	} else if !ep.Played && ep.PositionSec > 5 {
		startSec = ep.PositionSec
	}

	subs := collectPlayableSubtitles(item.SourceType, detail.Episodes, *ep)

	var playSrc model.MediaSource
	if loadedSrc, srcErr := a.store.GetSource(item.SourceID); srcErr == nil && loadedSrc != nil {
		playSrc = *loadedSrc
	}
	target := ep.FilePath
	if item.SourceType != model.SourceLocal || target == "" {
		target = ep.StreamURL
	} else if strings.EqualFold(filepath.Ext(target), ".strm") {
		resolved, resolveErr := local.ResolveSTRMTarget(target)
		if resolveErr != nil {
			return resolveErr
		}
		target = resolved
	}
	target, mpvHTTPProxy := a.resolvePlayTargetAndProxy(target, cfg, playSrc)

	title := item.Title
	if ep.EpisodeTitle != "" && ep.EpisodeTitle != item.Title {
		title = fmt.Sprintf("%s · %s", item.Title, ep.EpisodeTitle)
	}

	// 若存在本地 XML 弹幕且已开启弹幕功能，解析为内存弹幕列表供前端 Canvas 弹幕层渲染
	var localDanmaku []danmaku.Comment
	var localDanmakuVer int64
	if cfg.DanmakuEnabled && ep.DanmakuPath != "" {
		if parsed, dmErr := danmaku.ParseXMLFile(ep.DanmakuPath); dmErr == nil && len(parsed) > 0 {
			localDanmaku = parsed
			a.dmMu.Lock()
			a.curDmVersion++
			localDanmakuVer = a.curDmVersion
			a.dmMu.Unlock()
		}
	}

	// 构造本机观看记录快照，确保 Emby/Jellyfin 等远端源在本机播放后也能在观看记录页完整展示
	backdropSnap := item.BackdropURL
	if backdropSnap == "" {
		backdropSnap = ep.ThumbURL
	}
	makeHistorySnapshot := func(posSec, durSec float64, completed bool) model.WatchHistoryItem {
		return model.WatchHistoryItem{
			SourceID:     item.SourceID,
			SourceType:   item.SourceType,
			ItemID:       item.ID,
			EpisodeID:    ep.ID,
			MediaType:    item.MediaType,
			Title:        item.Title,
			PosterURL:    item.PosterURL,
			BackdropURL:  backdropSnap,
			Season:       ep.Season,
			Episode:      ep.Episode,
			EpisodeTitle: ep.EpisodeTitle,
			PositionSec:  posSec,
			DurationSec:  durSec,
			Completed:    completed,
		}
	}

	allEpisodes := detail.Episodes
	curEpIndex := findEpisodeIndexInSlice(allEpisodes, ep.ID)
	prevAutoEp := findPrevEpisodeInSlice(allEpisodes, ep.ID)
	nextAutoEp := findNextEpisodeInSlice(allEpisodes, ep.ID)

	// 再次确认未被更新的切集请求抢占，避免过时请求覆盖当前播放
	if !a.player.IsCurrent(seq) {
		return context.Canceled
	}

	// 定期节流保存观看进度（本地源每 10 秒落盘，远端源每 15 秒异步上报），防止闪退或强退丢失进度
	// 结束上报排在开播与最后一次周期上报之后，避免远端进度倒退或会话未建立导致服务端忽略。
	playSessionID := fmt.Sprintf("anikino-%d-%d", seq, time.Now().UnixNano())
	var reports sync.WaitGroup
	var progressMu sync.Mutex
	var lastSavedAt time.Time
	var lastSavedPos float64
	onProgress := func(posSec, durSec float64) {
		a.syncNowPlayingState(false)
		if posSec < 5 {
			return
		}
		interval := 10 * time.Second
		if isRemoteHistorySource(item.SourceType) {
			interval = 15 * time.Second
		}
		progressMu.Lock()
		if !lastSavedAt.IsZero() && (time.Since(lastSavedAt) < interval || math.Abs(posSec-lastSavedPos) < 5) {
			progressMu.Unlock()
			return
		}
		lastSavedAt = time.Now()
		lastSavedPos = posSec
		progressMu.Unlock()

		if isRemoteHistorySource(item.SourceType) && playSrc.ID != "" {
			srcCopy := playSrc
			epID := ep.ID
			reports.Add(1)
			go func(p float64) {
				defer reports.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()
				if srcCopy.Type == model.SourceEmby || srcCopy.Type == model.SourceJellyfin {
					if err := a.emby.ReportPlaybackProgress(ctx, srcCopy, epID, playSessionID, p, false); err != nil {
						log.Printf("[AniKino] Emby/Jellyfin 周期进度上报失败：%v", err)
					}
				} else if srcCopy.Type == model.SourcePlex {
					if err := a.plex.ReportTimeline(ctx, srcCopy, epID, playSessionID, p, durSec, "playing"); err != nil {
						log.Printf("[AniKino] Plex 周期时间线上报失败：%v", err)
						if fbErr := a.plex.ReportPlaying(ctx, srcCopy, epID, p); fbErr != nil {
							log.Printf("[AniKino] Plex 周期进度兜底上报失败：%v", fbErr)
						}
					}
				}
			}(posSec)
		} else {
			_ = a.store.UpsertWatchHistory(makeHistorySnapshot(posSec, durSec, false))
		}
	}

	var autoDM danmakuRequest
	playErr := a.player.Play(player.PlayRequest{
		Session: seq,
		OnStarted: func() {
			// 只有正式起播的请求才能修改当前弹幕与观看记录。
			a.dmMu.Lock()
			a.dmRequest = danmakuRequest{token: a.player.PlaybackToken()}
			autoDM = a.dmRequest
			a.curDmSourceID = item.SourceID
			a.curDmItemID = item.ID
			a.curDmEpID = ep.ID
			a.curDmSeason = ep.Season
			a.curDmEpisode = ep.Episode
			a.curDmEpIndex = curEpIndex
			a.curDmXML = ""
			a.curDmComments = nil
			if len(localDanmaku) > 0 {
				a.curDmXML = ep.DanmakuPath
				a.curDmComments = localDanmaku
			}
			a.curDmAPIURL = ""
			a.curDmAPIKey = ""
			a.curDmAPIEp = 0
			a.curDmOffset = 0
			a.dmMu.Unlock()
			// 本地/ANI-RSS 源开播即记录一条本机观看记录；Emby/Jellyfin/Plex 立即上报建立服务端实时播放会话
			if !isRemoteHistorySource(item.SourceType) {
				_ = a.store.UpsertWatchHistory(makeHistorySnapshot(startSec, ep.DurationSec, false))
			} else if playSrc.ID != "" {
				srcCopy := playSrc
				epID := ep.ID
				epDur := ep.DurationSec
				reports.Add(1)
				go func() {
					defer reports.Done()
					ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
					defer cancel()
					if srcCopy.Type == model.SourceEmby || srcCopy.Type == model.SourceJellyfin {
						if err := a.emby.ReportPlaybackStart(ctx, srcCopy, epID, playSessionID, startSec); err != nil {
							log.Printf("[AniKino] Emby/Jellyfin 开播会话上报失败：%v", err)
						}
					} else if srcCopy.Type == model.SourcePlex {
						if err := a.plex.ReportTimeline(ctx, srcCopy, epID, playSessionID, startSec, epDur, "playing"); err != nil {
							log.Printf("[AniKino] Plex 开播时间线上报失败：%v", err)
						}
					}
				}()
			}

			// 同步 macOS 系统媒体中心（灵动岛 / 控制中心 / 媒体键）
			npTitle, npArtist, npAlbum := formatNowPlayingEpisode(item, *ep)
			artURL := item.PosterURL
			if artURL == "" {
				artURL = ep.ThumbURL
			}
			if artURL == "" {
				artURL = item.BackdropURL
			}
			prevID, nextID := "", ""
			if prevAutoEp != nil {
				prevID = prevAutoEp.ID
			}
			if nextAutoEp != nil {
				nextID = nextAutoEp.ID
			}
			a.setNowPlayingMeta(npTitle, npArtist, npAlbum, artURL, item.SourceID, item.ID, prevID, nextID, presetID)
		},
		Title:            title,
		SourceID:         item.SourceID,
		ItemID:           item.ID,
		EpisodeID:        ep.ID,
		TargetURL:        target,
		HTTPProxy:        mpvHTTPProxy,
		Subtitles:        subs,
		Markers:          ep.Markers,
		DanmakuCount:     len(localDanmaku),
		DanmakuVersion:   localDanmakuVer,
		StartSec:         startSec,
		PresetID:         presetID,
		Settings:         cfg,
		WindowHandle:     a.mainWindowHandle(),
		WillAutoPlayNext: cfg.AutoPlayNext && nextAutoEp != nil,
		OnProgress:       onProgress,
		OnFinished: func(posSec, durSec float64, naturalEnd bool) {
			completed := false
			if posSec > 0 {
				completed = naturalEnd || (durSec > 0 && posSec/durSec >= 0.85)
				if isRemoteHistorySource(item.SourceType) && playSrc.ID != "" {
					srcCopy := playSrc
					epID := ep.ID
					go func() {
						reports.Wait()
						ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
						defer cancel()
						if srcCopy.Type == model.SourceEmby || srcCopy.Type == model.SourceJellyfin {
							if err := a.emby.ReportPlaybackStopped(ctx, srcCopy, epID, playSessionID, posSec, durSec, completed); err != nil {
								log.Printf("[AniKino] Emby/Jellyfin 结束上报失败：%v", err)
							}
						} else if srcCopy.Type == model.SourcePlex {
							if err := a.plex.ReportTimeline(ctx, srcCopy, epID, playSessionID, posSec, durSec, "stopped"); err != nil {
								log.Printf("[AniKino] Plex 结束时间线上报失败：%v", err)
							}
							if err := a.plex.ReportProgress(ctx, srcCopy, epID, posSec, durSec, completed); err != nil {
								log.Printf("[AniKino] Plex 结束上报失败：%v", err)
							}
						}
					}()
				} else {
					_ = a.store.UpsertWatchHistory(makeHistorySnapshot(posSec, durSec, completed))
					if item.SourceType != model.SourceLocal {
						a.scheduleAutoWebDAVPush("playback-ended")
					}
				}
				if completed {
					_, _ = a.store.IncrementCompletedEpisodes()
				}
			}
			// 播完（自然结束或进度 >= 85%）且开启 Bangumi 自动点格子时，异步同步进度
			if completed && cfg.BangumiAutoSync && strings.TrimSpace(cfg.BangumiToken) != "" {
				go func(tok, t, ot string, epNum float64) {
					ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
					defer cancel()
					if msg, err := a.bangumi.SyncEpisodeWatched(ctx, tok, t, ot, epNum); err == nil {
						log.Printf("[AniKino] %s", msg)
					} else {
						log.Printf("[AniKino] Bangumi 自动点格子失败：%v", err)
					}
				}(cfg.BangumiToken, item.Title, item.OriginalTitle, ep.Episode)
			}
			// 单集正常播完且开启自动连播时，自动衔接下一集（含跨季衔接）
			if naturalEnd && cfg.AutoPlayNext && nextAutoEp != nil {
				go func(nextID string) {
					if err := a.playEpisode(seq, item.SourceID, item.ID, nextID, presetID); err != nil && !errors.Is(err, context.Canceled) {
						log.Printf("[AniKino][Player] 自动连播下一集失败：%v", err)
					}
				}(nextAutoEp.ID)
			} else if a.player.IsCurrent(seq) {
				a.clearNowPlaying()
			}
		},
	})
	if playErr == nil {
		// 若开启下一集静默预热，延迟 8 秒待当前集首帧稳态播放后后台预热下一集首分片与在线弹幕
		if cfg.PrefetchNextEpisode {
			if nextEp := findNextEpisodeInSlice(allEpisodes, ep.ID); nextEp != nil {
				nextCopy := *nextEp
				itemCopy := item
				cfgCopy := cfg
				srcCopy := playSrc
				go a.prefetchNextEpisodeAsync(itemCopy, nextCopy, cfgCopy, srcCopy)
			}
		}

		// 若为 Emby/Jellyfin 源且未携带服务端 Marker，异步尝试拉取 Intro Skipper / MediaSegments
		if len(ep.Markers) == 0 && (item.SourceType == model.SourceEmby || item.SourceType == model.SourceJellyfin) {
			if src, err := a.store.GetSource(item.SourceID); err == nil && src != nil {
				epIDCopy := ep.ID
				srcCopy := *src
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
					defer cancel()
					if mks := a.emby.FetchEpisodeMarkers(ctx, srcCopy, epIDCopy); len(mks) > 0 {
						a.player.SetMarkers(epIDCopy, mks)
					}
				}()
			}
		}

		// 若无本地弹幕且已开启在线弹幕 API，先查最新同季锚点，再校验预加载缓存是否与手动锚点一致，未命中再后台拉取
		if cfg.DanmakuEnabled && len(localDanmaku) == 0 && cfg.DanmakuAPIEnabled {
			anchor, hasAnchor := a.lookupDanmakuAnchor(item.SourceID, item.ID, ep.Season)
			derivedID, canDerive := int64(0), false
			if hasAnchor {
				derivedID, canDerive = deriveAnchorEpisodeID(anchor, ep.Season, ep.Episode, curEpIndex)
			}
			if cached, hit := a.takePrefetchedDanmaku(item.SourceID, item.ID, ep.ID, anchor, hasAnchor, derivedID, canDerive); hit {
				_ = a.applyDM(autoDM, cached.Comments, "", cached.SourceURL, cached.APIKey, cached.MatchedEpID, cached.Manual, 0)
			} else {
				apiSources := collectEnabledDanmakuSources(cfg)
				if len(apiSources) > 0 || canDerive {
					query := buildDanmakuFetchQuery(item, *ep)
					dmTimeout := danmakuAPITimeout(cfg)
					a.setDMStatus(autoDM, "loading")
					go func() {
						// 1. 若同季曾手动选中或成功匹配过弹幕，利用 epid 连续特性直接按偏移推导拉取
						if canDerive {
							ctx, cancel := context.WithTimeout(context.Background(), dmTimeout)
							cli := danmaku.NewClientWithTimeout(anchor.SourceURL, anchor.APIKey, dmTimeout)
							comments, err := cli.FetchCommentsByID(ctx, derivedID)
							cancel()
							if err == nil && len(comments) > 0 {
								if err := a.applyDM(autoDM, comments, "", anchor.SourceURL, anchor.APIKey, derivedID, anchor.Manual, 0); err != nil {
									a.setDMStatus(autoDM, "empty")
								}
								return
							}
						}

						// 2. 推导未命中或无锚点时，回退至所有已启用弹幕源自动匹配
						for _, src := range apiSources {
							ctx, cancel := context.WithTimeout(context.Background(), dmTimeout)
							cli := danmaku.NewClientWithTimeout(src.URL, src.APIKey, dmTimeout)
							comments, matchedEpID, err := cli.FetchCommentsWithID(ctx, query)
							cancel()
							if err == nil && len(comments) > 0 {
								if err := a.applyDM(autoDM, comments, "", src.URL, src.APIKey, matchedEpID, false, 0); err != nil {
									a.setDMStatus(autoDM, "empty")
								}
								return
							}
						}
						a.setDMStatus(autoDM, "empty")
					}()
				}
			}
		}
	}
	return playErr
}

// prefetchedDanmaku 保存下一集预加载的结构化弹幕，切集时直接复用免去重复拉网与无效 ASS 生成。
type prefetchedDanmaku struct {
	Comments    []danmaku.Comment
	SourceURL   string
	APIKey      string
	MatchedEpID int64
	Manual      bool
	FetchedAt   time.Time
}

func danmakuPrefetchKey(sourceID, itemID, episodeID string) string {
	return fmt.Sprintf("%s|%s|%s", strings.TrimSpace(sourceID), strings.TrimSpace(itemID), strings.TrimSpace(episodeID))
}

func (a *App) storePrefetchedDanmaku(sourceID, itemID, episodeID string, item prefetchedDanmaku) {
	if len(item.Comments) == 0 || strings.TrimSpace(episodeID) == "" {
		return
	}
	key := danmakuPrefetchKey(sourceID, itemID, episodeID)
	a.dmMu.Lock()
	defer a.dmMu.Unlock()
	if a.dmPrefetch == nil {
		a.dmPrefetch = make(map[string]prefetchedDanmaku)
	}
	// 限制最多保留 4 集预加载缓存，避免长时间连播占用过多内存
	if len(a.dmPrefetch) >= 4 {
		var oldestKey string
		var oldestAt time.Time
		for k, v := range a.dmPrefetch {
			if oldestKey == "" || v.FetchedAt.Before(oldestAt) {
				oldestKey = k
				oldestAt = v.FetchedAt
			}
		}
		if oldestKey != "" {
			delete(a.dmPrefetch, oldestKey)
		}
	}
	item.FetchedAt = time.Now()
	a.dmPrefetch[key] = item
}

func (a *App) takePrefetchedDanmaku(
	sourceID, itemID, episodeID string,
	anchor danmakuAnchor, hasAnchor bool,
	derivedID int64, canDerive bool,
) (prefetchedDanmaku, bool) {
	key := danmakuPrefetchKey(sourceID, itemID, episodeID)
	a.dmMu.Lock()
	defer a.dmMu.Unlock()
	if len(a.dmPrefetch) == 0 {
		return prefetchedDanmaku{}, false
	}
	entry, ok := a.dmPrefetch[key]
	if !ok {
		return prefetchedDanmaku{}, false
	}
	delete(a.dmPrefetch, key)
	if time.Since(entry.FetchedAt) > 30*time.Minute || len(entry.Comments) == 0 {
		return prefetchedDanmaku{}, false
	}
	// 若同季存在最新手动锚点，必须校验预加载来源与推导分集 ID 一致，防止旧自动预加载覆盖手动修正结果
	if hasAnchor && anchor.Manual {
		if !canDerive || entry.SourceURL != anchor.SourceURL || entry.MatchedEpID != derivedID {
			return prefetchedDanmaku{}, false
		}
	}
	return entry, true
}

// danmakuAnchor 记录同一作品同季上次手动选中或自动命中的在线弹幕分集锚点，
// 以便切集时基于弹弹Play/danmaku-api 连续 episodeId 特性直接通过 epid+delta 推导目标集。
type danmakuAnchor struct {
	SourceURL string
	APIKey    string
	EpisodeID int64
	Season    int
	Episode   float64
	EpIndex   int
	Manual    bool
}

func danmakuAnchorKey(sourceID, itemID string, season int) string {
	return fmt.Sprintf("%s|%s|%d", strings.TrimSpace(sourceID), strings.TrimSpace(itemID), season)
}

func (a *App) saveDanmakuAnchor(sourceID, itemID string, anchor danmakuAnchor) {
	a.dmMu.Lock()
	defer a.dmMu.Unlock()
	a.saveAnchorLocked(sourceID, itemID, anchor)
}

// saveAnchorLocked 和挂载状态一起更新锚点，防止迟到的自动匹配覆盖手动结果。
func (a *App) saveAnchorLocked(sourceID, itemID string, anchor danmakuAnchor) {
	if strings.TrimSpace(sourceID) == "" || strings.TrimSpace(itemID) == "" ||
		strings.TrimSpace(anchor.SourceURL) == "" || anchor.EpisodeID <= 0 {
		return
	}
	key := danmakuAnchorKey(sourceID, itemID, anchor.Season)
	if a.dmAnchors == nil {
		a.dmAnchors = make(map[string]danmakuAnchor)
	}
	// 已有手动锚点时，不被非手动自动匹配覆盖
	if prev, ok := a.dmAnchors[key]; ok && prev.Manual && !anchor.Manual {
		return
	}
	a.dmAnchors[key] = anchor
	// 用户手动修正弹幕后，立即失效该作品此前按旧匹配预加载的下一集缓存
	if anchor.Manual && len(a.dmPrefetch) > 0 {
		prefix := fmt.Sprintf("%s|%s|", strings.TrimSpace(sourceID), strings.TrimSpace(itemID))
		for k := range a.dmPrefetch {
			if strings.HasPrefix(k, prefix) {
				delete(a.dmPrefetch, k)
			}
		}
	}
}

func (a *App) lookupDanmakuAnchor(sourceID, itemID string, season int) (danmakuAnchor, bool) {
	if strings.TrimSpace(sourceID) == "" || strings.TrimSpace(itemID) == "" {
		return danmakuAnchor{}, false
	}
	key := danmakuAnchorKey(sourceID, itemID, season)
	a.dmMu.Lock()
	defer a.dmMu.Unlock()
	anchor, ok := a.dmAnchors[key]
	return anchor, ok
}

// deriveAnchorEpisodeID 根据已有弹幕锚点与目标集的集号（或列表下标）偏移量推导目标弹幕 episodeId。
func deriveAnchorEpisodeID(anchor danmakuAnchor, targetSeason int, targetEp float64, targetIdx int) (int64, bool) {
	if anchor.EpisodeID <= 0 || strings.TrimSpace(anchor.SourceURL) == "" || anchor.Season != targetSeason {
		return 0, false
	}
	var (
		delta int64
		ok    bool
	)
	if anchor.Episode > 0 && targetEp > 0 {
		// 小数集（如 12.5 总集篇/SP）编号通常不连续，放弃偏移推导交由正常匹配处理
		if math.Trunc(anchor.Episode) != anchor.Episode || math.Trunc(targetEp) != targetEp {
			return 0, false
		}
		delta = int64(targetEp - anchor.Episode)
		ok = true
	} else if anchor.EpIndex >= 0 && targetIdx >= 0 {
		delta = int64(targetIdx - anchor.EpIndex)
		ok = true
	}
	if !ok {
		return 0, false
	}
	// 防止异常超大跨度误命中无关剧集
	if delta > 200 || delta < -200 {
		return 0, false
	}
	derived := anchor.EpisodeID + delta
	if derived <= 0 {
		return 0, false
	}
	return derived, true
}

func buildDanmakuFetchQuery(item model.MediaItem, ep model.EpisodeItem) danmaku.FetchQuery {
	fileName := strings.TrimSpace(ep.FileName)
	if fileName == "" && strings.TrimSpace(ep.FilePath) != "" {
		fileName = filepath.Base(strings.TrimSpace(ep.FilePath))
	}
	filePath := ""
	if p := strings.TrimSpace(ep.FilePath); p != "" &&
		!strings.HasPrefix(p, "http://") && !strings.HasPrefix(p, "https://") {
		filePath = p
	}
	durationSec := 0
	if ep.DurationSec > 0 {
		durationSec = int(math.Round(ep.DurationSec))
	}
	return danmaku.FetchQuery{
		Title:         item.Title,
		Season:        ep.Season,
		Episode:       ep.Episode,
		EpisodeTitle:  ep.EpisodeTitle,
		FileName:      fileName,
		FilePath:      filePath,
		FileSize:      ep.FileSize,
		VideoDuration: durationSec,
		MediaType:     item.MediaType,
	}
}

func findEpisodeIndexInSlice(eps []model.EpisodeItem, currentEpID string) int {
	for i, ep := range eps {
		if ep.ID == currentEpID {
			return i
		}
	}
	return -1
}

// collectPlayableSubtitles 汇总本次起播要挂载的外挂字幕。
// 对于本地媒体源，会在起播前实时重扫所在目录的三级外挂字幕并与已存记录去重合并，
// 既保留 sub-auto=no 的零重复保障，又不会遗漏扫描入库后新增的本地字幕文件。
func collectPlayableSubtitles(sourceType string, allEpisodes []model.EpisodeItem, ep model.EpisodeItem) []model.SubtitleTrack {
	seen := make(map[string]struct{}, len(ep.Subtitles)+4)
	out := make([]model.SubtitleTrack, 0, len(ep.Subtitles)+4)
	addTrack := func(s model.SubtitleTrack, verifyLocalExists bool) {
		p := strings.TrimSpace(s.FilePath)
		u := strings.TrimSpace(s.URL)
		if p == "" && u == "" {
			return
		}
		key := u
		if p != "" {
			if verifyLocalExists {
				if st, err := os.Stat(p); err != nil || st.IsDir() {
					return
				}
			}
			cleaned := filepath.Clean(p)
			if abs, err := filepath.Abs(cleaned); err == nil {
				cleaned = abs
			}
			if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
				key = "file:" + strings.ToLower(cleaned)
			} else {
				key = "file:" + cleaned
			}
		}
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out = append(out, s)
	}

	// 1. 本地源优先实时发现磁盘上的最新外挂字幕（含扫描后新增字幕）
	if sourceType == model.SourceLocal {
		fp := strings.TrimSpace(ep.FilePath)
		if fp != "" && !strings.HasPrefix(strings.ToLower(fp), "http://") && !strings.HasPrefix(strings.ToLower(fp), "https://") {
			dir := filepath.Dir(fp)
			base := strings.TrimSuffix(filepath.Base(fp), filepath.Ext(fp))
			sameSlotCount := 0
			for _, other := range allEpisodes {
				if filepath.Dir(strings.TrimSpace(other.FilePath)) == dir && other.Season == ep.Season && other.Episode == ep.Episode {
					sameSlotCount++
				}
			}
			fresh := local.FindSidecarSubtitlesEnhanced(dir, base, ep.Season, ep.Episode, sameSlotCount <= 1)
			for _, s := range fresh {
				addTrack(s, false)
			}
		}
	}

	// 2. 合并数据库中记录的外挂字幕（本地路径顺带过滤已删除文件，远端 URL 直接保留）
	for _, s := range ep.Subtitles {
		addTrack(s, sourceType == model.SourceLocal)
	}
	return out
}

func findPrevEpisodeInSlice(eps []model.EpisodeItem, currentEpID string) *model.EpisodeItem {
	for i, ep := range eps {
		if ep.ID == currentEpID {
			for j := i - 1; j >= 0; j-- {
				if eps[j].Season != ep.Season || eps[j].Episode != ep.Episode {
					return &eps[j]
				}
			}
			break
		}
	}
	return nil
}

func findNextEpisodeInSlice(eps []model.EpisodeItem, currentEpID string) *model.EpisodeItem {
	for i, ep := range eps {
		if ep.ID == currentEpID {
			for j := i + 1; j < len(eps); j++ {
				if eps[j].Season != ep.Season || eps[j].Episode != ep.Episode {
					return &eps[j]
				}
			}
			break
		}
	}
	return nil
}

// StopPlayback 停止当前播放并卸载主窗口底层视频层。
func (a *App) StopPlayback() {
	a.clearNowPlaying()
	if err := a.player.Stop(); err != nil {
		log.Printf("[AniKino] 停止播放失败：%v", err)
	}
}

// GetPlaybackState 返回当前实时播放状态（进度、缓冲、音轨、字幕、章节、跳过片头/片尾信息）。
func (a *App) GetPlaybackState() model.PlayerPlaybackState {
	st := a.player.GetPlaybackState()
	st.Fullscreen = a.isFullscreen.Load()
	st.MiniMode = a.miniMode.Load()
	return st
}

// PlayerTogglePause 切换播放 / 暂停。
func (a *App) PlayerTogglePause() error {
	err := a.player.Command("cycle pause")
	if err == nil {
		go func() {
			time.Sleep(80 * time.Millisecond)
			a.syncNowPlayingState(true)
		}()
	}
	return err
}

// PlayerSeek 跳转到指定绝对秒数。
func (a *App) PlayerSeek(sec float64) error {
	if sec < 0 {
		sec = 0
	}
	err := a.player.SetProperty("time-pos", fmt.Sprintf("%.2f", sec))
	if err == nil {
		go func() {
			time.Sleep(120 * time.Millisecond)
			a.syncNowPlayingState(true)
		}()
	}
	return err
}

// PlayerSeekRelative 相对当前进度快进或快退指定秒数。
func (a *App) PlayerSeekRelative(delta float64) error {
	err := a.player.Command(fmt.Sprintf("seek %.2f relative", delta))
	if err == nil {
		go func() {
			time.Sleep(120 * time.Millisecond)
			a.syncNowPlayingState(true)
		}()
	}
	return err
}

// PlayerSetVolume 设置音量（0 ~ 150），若开启记忆音量则自动保存。
func (a *App) PlayerSetVolume(vol int) error {
	if vol < 0 {
		vol = 0
	}
	if err := a.player.SetProperty("volume", fmt.Sprintf("%d", vol)); err != nil {
		return err
	}
	go func(v int) {
		if cfg, err := a.store.GetSettings(); err == nil && cfg.RememberVolume {
			cfg.LastVolume = v
			_ = a.store.SaveSettings(cfg)
		}
	}(vol)
	return nil
}

// PlayerToggleMute 切换静音，若开启记忆音量则同步记录静音状态。
func (a *App) PlayerToggleMute() error {
	if err := a.player.Command("cycle mute"); err != nil {
		return err
	}
	go func() {
		st := a.player.GetPlaybackState()
		if cfg, err := a.store.GetSettings(); err == nil && cfg.RememberVolume {
			cfg.LastMuted = st.Muted
			_ = a.store.SaveSettings(cfg)
		}
	}()
	return nil
}

// PlayerSetSpeed 设置播放倍速。
func (a *App) PlayerSetSpeed(speed float64) error {
	if speed <= 0 {
		speed = 1.0
	}
	err := a.player.SetProperty("speed", fmt.Sprintf("%.2f", speed))
	if err == nil {
		go func() {
			time.Sleep(80 * time.Millisecond)
			a.syncNowPlayingState(true)
		}()
	}
	return err
}

// PlayerSetAudioTrack 切换指定音轨 ID。
func (a *App) PlayerSetAudioTrack(trackID int) error {
	return a.player.SetProperty("aid", fmt.Sprintf("%d", trackID))
}

// PlayerSetSubtitleTrack 切换指定字幕轨 ID（<= 0 时关闭字幕）。
func (a *App) PlayerSetSubtitleTrack(trackID int) error {
	if trackID <= 0 {
		return a.player.SetProperty("sid", "no")
	}
	return a.player.SetProperty("sid", fmt.Sprintf("%d", trackID))
}

// PlayerSetSecondarySubtitleTrack 切换双语副字幕轨 ID（<= 0 时关闭副字幕）。
func (a *App) PlayerSetSecondarySubtitleTrack(trackID int) error {
	return a.player.SetSecondarySubtitleTrack(trackID)
}

// PlayerSetSubtitleStyle 播放中实时热调整字幕缩放、垂直位置、ASS 覆盖与黑边显示，并同步持久化。
func (a *App) PlayerSetSubtitleStyle(opts model.SubtitleStyleOptions) error {
	if err := a.player.ApplySubtitleStyleLive(opts); err != nil {
		return err
	}
	if cfg, err := a.store.GetSettings(); err == nil {
		cfg.SubScale = opts.SubScale
		cfg.SubPos = opts.SubPos
		cfg.SubASSOverride = opts.SubASSOverride
		cfg.SubUseMargins = opts.SubUseMargins
		_ = a.store.SaveSettings(cfg)
	}
	return nil
}

// PlayerScreenshot 对当前播放画面一键截图并按设置目录与格式保存，返回保存路径。
func (a *App) PlayerScreenshot() (string, error) {
	return a.PlayerScreenshotWithOverlay("")
}

// PlayerScreenshotWithOverlay 对当前播放画面一键截图；开启包含字幕与弹幕时会叠加前端弹幕透明图层。
func (a *App) PlayerScreenshotWithOverlay(overlayBase64 string) (string, error) {
	cfg, err := a.store.GetSettings()
	if err != nil {
		cfg = model.DefaultSettings()
	}
	return a.player.TakeScreenshot(cfg.ScreenshotDir, cfg.ScreenshotFormat, cfg.ScreenshotIncludeSub, overlayBase64)
}

// PickScreenshotDirectory 打开系统目录选择器设置截图保存位置。
func (a *App) PickScreenshotDirectory() (string, error) {
	entries, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:                      "选择截图保存目录",
		Directory:                  true,
		TreatPackagesAsDirectories: true,
	})
	if err != nil || len(entries) == 0 {
		return "", err
	}
	return entries[0], nil
}

// PlayerAddSubDelay 微调字幕时间轴延迟（秒）。
func (a *App) PlayerAddSubDelay(delta float64) error {
	return a.player.Command(fmt.Sprintf("add sub-delay %.2f", delta))
}

// PlayerAddAudioDelay 微调音频时间轴延迟（秒，解决蓝牙耳机音画不同步）。
func (a *App) PlayerAddAudioDelay(delta float64) error {
	return a.player.Command(fmt.Sprintf("add audio-delay %.3f", delta))
}

// PlayerResetAudioDelay 重置音频延迟为 0。
func (a *App) PlayerResetAudioDelay() error {
	return a.player.SetProperty("audio-delay", "0")
}

// PlayerToggleABLoop 依次循环切换 A 点 -> B 点 -> 清除 A-B 循环。
func (a *App) PlayerToggleABLoop() error {
	return a.player.Command("ab-loop")
}

// PlayerFrameStep 逐帧前进或逐帧后退一帧。
func (a *App) PlayerFrameStep(forward bool) error {
	if forward {
		return a.player.Command("frame-step")
	}
	return a.player.Command("frame-back-step")
}

// PlayerToggleMiniMode 切换极简迷你置顶浮窗模式（缩小并置顶；再次调用恢复原窗口尺寸与置顶态）。
func (a *App) PlayerToggleMiniMode() bool {
	a.winMu.Lock()
	w := a.mainWin
	if w == nil || w.IsDestroyed() || a.isFullscreen.Load() {
		a.winMu.Unlock()
		return false
	}
	entering := !a.miniMode.Load()
	if entering {
		a.miniPrevW, a.miniPrevH = w.Size()
		a.miniPrevX, a.miniPrevY = w.Position()
		a.miniPrevTop = a.alwaysOnTop.Load()
		a.miniMode.Store(true)
		a.alwaysOnTop.Store(true)
		a.winMu.Unlock()
		w.SetAlwaysOnTop(true)
		w.SetSize(520, 294)
		return true
	}
	prevW, prevH := a.miniPrevW, a.miniPrevH
	prevX, prevY := a.miniPrevX, a.miniPrevY
	prevTop := a.miniPrevTop
	a.miniMode.Store(false)
	a.alwaysOnTop.Store(prevTop)
	a.winMu.Unlock()
	w.SetAlwaysOnTop(prevTop)
	if prevW >= 920 && prevH >= 620 {
		w.SetSize(prevW, prevH)
		if prevX >= 0 && prevY >= 0 {
			w.SetPosition(prevX, prevY)
		}
	}
	return false
}

// PlayerConvertSubtitleToSC 将当前激活的外挂繁体字幕实时转换为简体字幕并热挂载。
func (a *App) PlayerConvertSubtitleToSC() (string, error) {
	subPath := a.player.CurrentSubtitleFile()
	if subPath == "" {
		return "", errors.New("请先选中一条外挂字幕轨（内封字幕不支持直接转换）")
	}
	outPath, err := subtitle.ConvertFileToSimplified(subPath, filepath.Join(a.paths.CacheDir, "subtitles"))
	if err != nil {
		return "", err
	}
	if err := a.player.LoadExternalSubtitle(outPath); err != nil {
		return "", err
	}
	return filepath.Base(outPath), nil
}

// PlayerGetSeekThumbURL 返回当前播放视频在指定秒数处的进度条预览缩略图 URL。
// 对 WebDAV / SMB / NFS 远程文件系统禁用 ffmpeg 远程抽帧，防止滑动进度条产生高频并发 Range 请求触发网盘风控。
func (a *App) PlayerGetSeekThumbURL(sec int) string {
	if a.stream == nil || sec < 0 {
		return ""
	}
	st := a.player.GetPlaybackState()
	if st.SourceID != "" {
		if src, err := a.store.GetSource(st.SourceID); err == nil && src != nil && isRemoteFSSource(src.Type) {
			return ""
		}
	}
	target := a.player.CurrentTargetURL()
	if target == "" {
		return ""
	}
	return a.stream.SeekThumbURL(target, sec)
}

// TestBangumiToken 验证 Bangumi Personal Access Token 并返回用户信息。
func (a *App) TestBangumiToken(token string) (*model.BangumiUser, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	return a.bangumi.GetMe(ctx, token)
}

// SyncBangumiEpisode 手动将指定番剧的某一集同步到 Bangumi 标记为「看过」。
func (a *App) SyncBangumiEpisode(title, originalTitle string, episode float64) (string, error) {
	cfg, err := a.GetSettings()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return a.bangumi.SyncEpisodeWatched(ctx, cfg.BangumiToken, title, originalTitle, episode)
}

// RefreshAniRSSItem 在详情页一键触发 ANI-RSS 刷新指定订阅。
func (a *App) RefreshAniRSSItem(sourceID, itemID string) error {
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || src.Type != model.SourceAniRSS {
		return errors.New("当前作品不属于 ANI-RSS 播放源")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	return a.anirss.RefreshAni(ctx, *src, itemID)
}

func buildDanmakuOptions(cfg model.AppSettings, offsetSec float64) danmaku.Options {
	return danmaku.Options{
		FontSize:      cfg.DanmakuFontSize,
		Opacity:       cfg.DanmakuOpacity,
		OffsetSec:     offsetSec,
		AreaPct:       cfg.DanmakuAreaPct,
		Speed:         cfg.DanmakuSpeed,
		BlockTop:      cfg.DanmakuBlockTop,
		BlockBottom:   cfg.DanmakuBlockBottom,
		BlockScroll:   cfg.DanmakuBlockScroll,
		BlockKeywords: cfg.DanmakuBlockKeywords,
	}
}

// PlayerToggleDanmaku 实时开关当前播放的弹幕显示。
func (a *App) PlayerToggleDanmaku() (bool, error) {
	return a.player.ToggleDanmaku()
}

// PlayerLoadLocalSubtitle 弹出文件选择器临时挂载本地外挂字幕文件（.ass/.srt/.vtt/.sup）。
func (a *App) PlayerLoadLocalSubtitle() (string, error) {
	picked, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:     "选择本地字幕文件",
		Directory: false,
		Filters:   []mygo.FileFilter{{Name: "字幕文件", Extensions: []string{"ass", "ssa", "srt", "vtt", "sup"}}},
	})
	if err != nil || len(picked) == 0 {
		return "", err
	}
	if err := a.player.LoadExternalSubtitle(picked[0]); err != nil {
		return "", err
	}
	return filepath.Base(picked[0]), nil
}

// danmakuRequest 同时区分播放实例和同一集内的多次手动操作。
type danmakuRequest struct {
	token <-chan struct{}
	seq   uint64
}

// beginDM 手动请求优先，先使旧请求失效再执行网络或文件操作。
func (a *App) beginDM() danmakuRequest {
	a.dmMu.Lock()
	defer a.dmMu.Unlock()
	a.dmRequest.seq++
	return a.dmRequest
}

// setDMStatus 过期任务不能更新加载提示。
func (a *App) setDMStatus(req danmakuRequest, status string) {
	a.dmMu.Lock()
	defer a.dmMu.Unlock()
	if req == a.dmRequest {
		a.player.SetDanmakuStatus(req.token, status)
	}
}

// applyDM 在同一个临界区校验请求、发布弹幕数据至 Canvas 渲染层并记录来源；网络请求在锁外完成。
func (a *App) applyDM(req danmakuRequest, comments []danmaku.Comment, xml, src, key string, id int64, manual bool, offset float64) error {
	a.dmMu.Lock()
	defer a.dmMu.Unlock()
	if req != a.dmRequest || req.token == nil {
		return context.Canceled
	}
	nextVer := a.curDmVersion + 1
	if err := a.player.PublishDanmaku(req.token, len(comments), true, nextVer); err != nil {
		return err
	}
	a.curDmVersion = nextVer
	a.curDmComments = comments
	a.curDmXML, a.curDmAPIURL, a.curDmAPIKey, a.curDmAPIEp, a.curDmOffset = xml, src, key, id, offset
	if id > 0 {
		a.saveAnchorLocked(a.curDmSourceID, a.curDmItemID, danmakuAnchor{SourceURL: src, APIKey: key, EpisodeID: id, Season: a.curDmSeason, Episode: a.curDmEpisode, EpIndex: a.curDmEpIndex, Manual: manual})
	}
	return nil
}

// PlayerGetDanmakuPayload 返回当前播放分集经屏蔽规则过滤后的弹幕数据与渲染样式，供前端 Canvas 弹幕层渲染。
func (a *App) PlayerGetDanmakuPayload() model.PlayerDanmakuPayload {
	cfg, _ := a.GetSettings()
	opts := buildDanmakuOptions(cfg, 0)
	st := a.player.GetPlaybackState()

	a.dmMu.Lock()
	ver := a.curDmVersion
	offset := a.curDmOffset
	raw := a.curDmComments
	a.dmMu.Unlock()

	filtered := danmaku.FilterComments(raw, opts)
	items := make([]model.DanmakuComment, len(filtered))
	for i, c := range filtered {
		items[i] = model.DanmakuComment{
			TimeSec: c.TimeSec,
			Mode:    c.Mode,
			Color:   c.Color,
			Text:    c.Text,
		}
	}
	fontSize := opts.FontSize
	if fontSize < 24 || fontSize > 64 {
		fontSize = 38
	}
	opacity := opts.Opacity
	if opacity < 20 || opacity > 100 {
		opacity = 80
	}
	areaPct := opts.AreaPct
	if areaPct < 25 || areaPct > 100 {
		areaPct = 50
	}
	speed := opts.Speed
	if speed < 0.5 || speed > 2.0 {
		speed = 1.0
	}
	return model.PlayerDanmakuPayload{
		Version:   ver,
		Visible:   st.DanmakuVisible,
		OffsetSec: offset,
		FontSize:  fontSize,
		Opacity:   opacity,
		AreaPct:   areaPct,
		Speed:     speed,
		Comments:  items,
	}
}

// PlayerLoadLocalDanmaku 弹出文件选择器临时挂载本地 XML 弹幕文件并立即叠加显示。
func (a *App) PlayerLoadLocalDanmaku() (int, error) {
	req := a.beginDM()
	defer a.setDMStatus(req, "empty")
	picked, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:     "选择本地 XML 弹幕文件",
		Directory: false,
		Filters:   []mygo.FileFilter{{Name: "XML 弹幕", Extensions: []string{"xml"}}},
	})
	if err != nil || len(picked) == 0 {
		return 0, err
	}
	comments, err := danmaku.ParseXMLFile(picked[0])
	if err != nil {
		return 0, err
	}
	if len(comments) == 0 {
		return 0, errors.New("所选 XML 文件中未解析到有效弹幕")
	}
	if err := a.applyDM(req, comments, picked[0], "", "", 0, false, 0); err != nil {
		return 0, err
	}
	return len(comments), nil
}

// PlayerSearchDanmaku 聚合所有已启用的在线弹幕源按关键词搜索番剧与分集列表。
func (a *App) PlayerSearchDanmaku(keyword string) ([]model.DanmakuSearchEpisode, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, nil
	}
	cfg, _ := a.GetSettings()
	sources := collectEnabledDanmakuSources(cfg)
	if len(sources) == 0 {
		return nil, errors.New("尚未启用任何在线弹幕 API 源，请先在「设置 → 播放与弹幕」中添加")
	}
	dmTimeout := danmakuAPITimeout(cfg)
	out := make([]model.DanmakuSearchEpisode, 0, 32)
	for _, src := range sources {
		ctx, cancel := context.WithTimeout(context.Background(), dmTimeout)
		cli := danmaku.NewClientWithTimeout(src.URL, src.APIKey, dmTimeout)
		list, err := cli.SearchEpisodes(ctx, src.Name, keyword)
		cancel()
		if err == nil {
			out = append(out, list...)
		}
	}
	return out, nil
}

// PlayerApplyRemoteDanmaku 手动选中指定在线弹幕分集并立即加载叠加。
func (a *App) PlayerApplyRemoteDanmaku(sourceURL, apiKey string, episodeID int64) (int, error) {
	req := a.beginDM()
	defer a.setDMStatus(req, "empty")
	cfg, _ := a.GetSettings()
	dmTimeout := danmakuAPITimeout(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), dmTimeout)
	defer cancel()
	cli := danmaku.NewClientWithTimeout(sourceURL, apiKey, dmTimeout)
	comments, err := cli.FetchCommentsByID(ctx, episodeID)
	if err != nil {
		return 0, err
	}
	if len(comments) == 0 {
		return 0, errors.New("该分集暂无可用弹幕")
	}
	if err := a.applyDM(req, comments, "", sourceURL, apiKey, episodeID, true, 0); err != nil {
		return 0, err
	}
	return len(comments), nil
}

// PlayerSetDanmakuOffset 实时调整当前弹幕的时间轴偏移（秒），前端 Canvas 层即时生效。
func (a *App) PlayerSetDanmakuOffset(offsetSec float64) error {
	a.dmMu.Lock()
	if len(a.curDmComments) == 0 || a.dmRequest.token == nil {
		a.dmMu.Unlock()
		return errors.New("请先通过「搜索弹幕」或「加载本地弹幕」挂载弹幕后再调整偏移")
	}
	a.curDmOffset = offsetSec
	a.curDmVersion++
	ver := a.curDmVersion
	tok := a.dmRequest.token
	a.dmMu.Unlock()
	return a.player.BumpDanmakuVersion(tok, ver)
}

// PlayerToggleAlwaysOnTop 切换主窗口置顶状态并返回切换后的布尔值。
func (a *App) PlayerToggleAlwaysOnTop() bool {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w == nil || w.IsDestroyed() {
		return false
	}
	next := !a.alwaysOnTop.Load()
	w.SetAlwaysOnTop(next)
	a.alwaysOnTop.Store(next)
	return next
}

// SearchRemoteItems 调用 Emby / Jellyfin / Plex 远端服务端全库搜索接口。
func (a *App) SearchRemoteItems(sourceID, keyword string) ([]model.MediaItem, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return []model.MediaItem{}, nil
	}
	var targets []model.MediaSource
	if sourceID != "" {
		if src, err := a.store.GetSource(sourceID); err == nil && src != nil {
			targets = append(targets, *src)
		}
	} else {
		targets, _ = a.store.ListSources()
	}

	out := make([]model.MediaItem, 0)
	seen := map[string]bool{}
	for _, src := range targets {
		sp, ok := a.registry.AsSearch(src.Type)
		if !ok {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		found, err := sp.SearchItems(ctx, src, keyword)
		cancel()
		if err == nil {
			for _, it := range found {
				k := it.SourceID + ":" + it.ID
				if !seen[k] {
					seen[k] = true
					out = append(out, it)
				}
			}
		}
	}
	return out, nil
}

// PlexRequestPIN 申请 Plex 官方网页 PIN 授权码并自动打开浏览器登录页。
func (a *App) PlexRequestPIN() (model.PlexPINInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	info, err := plex.RequestPIN(ctx)
	if err != nil {
		return info, err
	}
	if info.AuthURL != "" {
		_ = mygo.Shell.OpenExternal(info.AuthURL)
	}
	return info, nil
}

// PlexPollPIN 轮询检查 Plex PIN 授权是否完成，完成时返回 authToken。
func (a *App) PlexPollPIN(pinID int64, code string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return plex.PollPIN(ctx, pinID, code)
}

// TestDanmakuAPI 检测在线弹幕 API 地址与密钥的连通性。
func (a *App) TestDanmakuAPI(apiURL, apiKey string) error {
	cfg, _ := a.GetSettings()
	dmTimeout := danmakuAPITimeout(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), dmTimeout)
	defer cancel()
	return danmaku.NewClientWithTimeout(apiURL, apiKey, dmTimeout).TestConnection(ctx)
}

func danmakuAPITimeout(cfg model.AppSettings) time.Duration {
	sec := cfg.DanmakuAPITimeoutSec
	if sec <= 0 {
		sec = 15
	}
	if sec < 3 {
		sec = 3
	}
	if sec > 60 {
		sec = 60
	}
	return time.Duration(sec) * time.Second
}

// PlayerSetVideoOptions 播放中实时热切换独立画质、色彩、比例与解码开关，并同步保存为全局默认设置。
func (a *App) PlayerSetVideoOptions(opts model.VideoQualityOptions) error {
	if err := a.player.ApplyVideoOptionsLive(opts); err != nil {
		return err
	}
	if cfg, err := a.store.GetSettings(); err == nil {
		cfg.Anime4KMode = opts.Anime4KMode
		cfg.Deband = opts.Deband
		cfg.HDRToneMapping = opts.HDRToneMapping
		cfg.HighQualityScale = opts.HighQualityScale
		cfg.HwdecMode = opts.HwdecMode
		cfg.HardwareDecode = opts.HwdecMode != "no"
		cfg.Interpolation = opts.Interpolation
		cfg.ICCProfileAuto = opts.ICCProfileAuto
		cfg.AspectMode = opts.AspectMode
		cfg.VideoBrightness = opts.VideoBrightness
		cfg.VideoContrast = opts.VideoContrast
		cfg.VideoSaturation = opts.VideoSaturation
		cfg.VideoGamma = opts.VideoGamma
		_ = a.store.SaveSettings(cfg)
	}
	return nil
}

// PlayerSetPreset 播放中实时热切换 4 档画质/超分预设（保留兼容）。
func (a *App) PlayerSetPreset(presetID string) error {
	return a.player.ApplyPresetLive(presetID)
}

// PlayerToggleFullscreen 切换主窗口全屏（先暂停 OpenGL 重绘避免争锁，再异步触发系统全屏动画）。
func (a *App) PlayerToggleFullscreen() error {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		if a.player != nil {
			a.player.BeginWindowTransition(700 * time.Millisecond)
		}
		go w.ToggleFullScreen()
	}
	return nil
}

// OpenExternalURL 使用系统协议唤起外部播放器或打开链接。
func (a *App) OpenExternalURL(targetURL string) error {
	return mygo.Shell.OpenExternal(targetURL)
}

// ---- 全局设置与工具 ----

// GetSettings 获取全局应用与播放器设置（自动将旧版单条弹幕 API 迁移至多源列表）。
func (a *App) GetSettings() (model.AppSettings, error) {
	cfg, err := a.store.GetSettings()
	if err != nil {
		return cfg, err
	}
	if len(cfg.DanmakuAPISources) == 0 && strings.TrimSpace(cfg.DanmakuAPIURL) != "" {
		cfg.DanmakuAPISources = []model.DanmakuAPISource{
			{
				ID:      "legacy-default",
				Name:    "默认弹幕源",
				URL:     strings.TrimSpace(cfg.DanmakuAPIURL),
				APIKey:  cfg.DanmakuAPIKey,
				Enabled: true,
			},
		}
	}
	return cfg, nil
}

func collectEnabledDanmakuSources(cfg model.AppSettings) []model.DanmakuAPISource {
	out := make([]model.DanmakuAPISource, 0, len(cfg.DanmakuAPISources)+1)
	for _, s := range cfg.DanmakuAPISources {
		if s.Enabled && strings.TrimSpace(s.URL) != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 && strings.TrimSpace(cfg.DanmakuAPIURL) != "" {
		out = append(out, model.DanmakuAPISource{
			ID:      "legacy-default",
			Name:    "默认弹幕源",
			URL:     strings.TrimSpace(cfg.DanmakuAPIURL),
			APIKey:  cfg.DanmakuAPIKey,
			Enabled: true,
		})
	}
	return out
}

// SaveSettings 保存全局应用与播放器设置。
func (a *App) SaveSettings(cfg model.AppSettings) error {
	if err := a.store.SaveSettings(cfg); err != nil {
		return err
	}
	netproxy.Configure(cfg)
	if a.stream != nil {
		a.stream.SetMaxCacheMB(cfg.ImageCacheMaxMB)
		a.stream.EnforceCacheLimitAsync()
	}
	a.syncTray(cfg.EnableTray)
	a.scheduleAutoWebDAVPush("save-settings")
	return nil
}

// TestProxy 测试指定代理地址连通性并返回响应延迟（毫秒）。
func (a *App) TestProxy(proxyURL string) (int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	return netproxy.TestConnectivity(ctx, proxyURL)
}

// resolvePlayTargetAndProxy 根据多线程预读与代理配置，决定直连透传 http-proxy 给 libmpv 还是经本地代理转发（支持 SOCKS5）。
func (a *App) resolvePlayTargetAndProxy(target string, cfg model.AppSettings, src model.MediaSource) (string, string) {
	isHTTP := strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://")
	if !isHTTP {
		return target, ""
	}
	// WebDAV / SMB / NFS 经由本机回环 /stream/video 单路透传，禁止再套多线程分片并发连接，避免触发网盘风控
	if isRemoteFSSource(src.Type) {
		return target, ""
	}
	if cfg.MultiThreadStream {
		return a.stream.RegisterRangeProxy(target, cfg.MultiThreadConns, src), ""
	}
	proxyURL, isSocks := netproxy.ResolveForStream(target, src.ProxyURL)
	if proxyURL == "" {
		return target, ""
	}
	if isSocks {
		// libmpv 原生 http-proxy 不支持 SOCKS5，经由内置 Go 本地代理单路透传
		return a.stream.RegisterRangeProxy(target, 1, src), ""
	}
	return target, proxyURL
}

// OpenLogDirectory 打开日志目录。
func (a *App) OpenLogDirectory() error {
	if err := os.MkdirAll(a.paths.LogDir, 0o700); err != nil {
		return err
	}
	return mygo.Shell.OpenPath(a.paths.LogDir)
}

// OpenDataDirectory 打开配置与数据库所在目录。
func (a *App) OpenDataDirectory() error {
	return mygo.Shell.OpenPath(a.paths.ConfigDir)
}

// GetImageCacheStats 返回远端图片本地磁盘缓存占用统计。
func (a *App) GetImageCacheStats() model.ImageCacheStats {
	count, total := a.stream.CacheStats()
	return model.ImageCacheStats{FileCount: count, TotalSize: total}
}

// ClearImageCache 清空本地图片缓存。
func (a *App) ClearImageCache() error {
	return a.stream.ClearCache()
}

// CopyText 写入系统剪贴板。
func (a *App) CopyText(text string) {
	mygo.Clipboard.WriteText(text)
}

// GetUpdateStatus 返回当前应用更新状态快照（供自定义 Vue 更新弹窗实时轮询）。
func (a *App) GetUpdateStatus() model.AppUpdateStatus {
	a.updMu.Lock()
	st := a.updStatus
	a.updMu.Unlock()
	if st.State == "" {
		st.State = "idle"
	}
	st.CurrentVersion = a.GetAppVersion()
	st.BuiltinEnabled = mygo.Updater.Enabled()
	return st
}

// CheckForUpdates 使用 mygo.Updater 检查新版本；若当前为未签名开发构建，自动回退查询 GitHub Releases。
func (a *App) CheckForUpdates() model.AppUpdateStatus {
	curVer := a.GetAppVersion()
	builtin := mygo.Updater.Enabled()

	a.updMu.Lock()
	a.updStatus = model.AppUpdateStatus{
		State:          "checking",
		BuiltinEnabled: builtin,
		CurrentVersion: curVer,
		ReleaseURL:     "https://github.com/wushuo894/ani-kino/releases/latest",
	}
	a.pendingUpd = nil
	a.updMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if builtin {
		up, err := mygo.Updater.Check(ctx)
		a.updMu.Lock()
		defer a.updMu.Unlock()
		if err != nil {
			a.updStatus.State = "error"
			a.updStatus.Error = fmt.Sprintf("检查更新失败：%v", err)
			return a.updStatus
		}
		if up == nil {
			a.updStatus.State = "uptodate"
			a.updStatus.LatestVersion = curVer
			return a.updStatus
		}
		a.pendingUpd = up
		a.updStatus.State = "available"
		a.updStatus.LatestVersion = strings.TrimPrefix(up.Version, "v")
		a.updStatus.ReleaseNotes = strings.TrimSpace(up.Notes)
		if !up.Date.IsZero() {
			a.updStatus.PublishedAt = up.Date.Format("2006-01-02")
		}
		return a.updStatus
	}

	// 开发版 / 未启用签名更新的构建：回退探测 GitHub Releases API，仍可在自定义弹窗中查看版本动态
	latest, notes, pubDate, htmlURL, err := fetchLatestGitHubRelease(ctx)
	a.updMu.Lock()
	defer a.updMu.Unlock()
	if err != nil {
		a.updStatus.State = "error"
		a.updStatus.Error = err.Error()
		return a.updStatus
	}
	if htmlURL != "" {
		a.updStatus.ReleaseURL = htmlURL
	}
	a.updStatus.LatestVersion = latest
	a.updStatus.ReleaseNotes = notes
	a.updStatus.PublishedAt = pubDate
	if latest != "" && compareSemver(latest, curVer) > 0 {
		a.updStatus.State = "available"
	} else {
		a.updStatus.State = "uptodate"
	}
	return a.updStatus
}

// InstallAppUpdate 异步下载并安装 mygo.Updater 发现的新版本，实时更新下载进度。
func (a *App) InstallAppUpdate() error {
	a.updMu.Lock()
	up := a.pendingUpd
	if up == nil {
		a.updMu.Unlock()
		return errors.New("当前构建不支持应用内一键安装，请点击前往 GitHub 下载安装包")
	}
	if a.updStatus.State == "downloading" {
		a.updMu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancelUpdDL = cancel
	a.updStatus.State = "downloading"
	a.updStatus.Downloaded = 0
	a.updStatus.Total = 0
	a.updStatus.ProgressPct = 0
	a.updStatus.Error = ""
	a.updMu.Unlock()

	go func() {
		defer cancel()
		err := up.Install(ctx, func(downloaded, total int64) {
			pct := 0
			if total > 0 {
				pct = int(downloaded * 100 / total)
				if pct > 100 {
					pct = 100
				}
			}
			a.updMu.Lock()
			a.updStatus.Downloaded = downloaded
			a.updStatus.Total = total
			a.updStatus.ProgressPct = pct
			a.updMu.Unlock()
		})
		a.updMu.Lock()
		a.cancelUpdDL = nil
		if err != nil {
			if errors.Is(err, context.Canceled) {
				a.updStatus.State = "available"
				a.updStatus.Error = ""
			} else {
				a.updStatus.State = "error"
				a.updStatus.Error = fmt.Sprintf("下载或安装更新失败：%v", err)
			}
		} else {
			a.updStatus.State = "ready"
			a.updStatus.ProgressPct = 100
		}
		a.updMu.Unlock()
	}()
	return nil
}

// CancelAppUpdate 取消正在进行的应用更新下载。
func (a *App) CancelAppUpdate() {
	a.updMu.Lock()
	cancel := a.cancelUpdDL
	a.updMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// RelaunchApp 安装更新完成后立即重启应用。
func (a *App) RelaunchApp() {
	a.Shutdown()
	mygo.App.Relaunch()
}

func fetchLatestGitHubRelease(ctx context.Context) (version, notes, pubDate, htmlURL string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/wushuo894/ani-kino/releases/latest", nil)
	if err != nil {
		return "", "", "", "", err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("Accept", "application/vnd.github+json")
	cli := &http.Client{Timeout: 10 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		return "", "", "", "", fmt.Errorf("无法连接 GitHub Releases：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", "", "", "https://github.com/wushuo894/ani-kino/releases", nil
	}
	if resp.StatusCode >= 400 {
		return "", "", "", "", fmt.Errorf("查询发行版本失败（HTTP %d）", resp.StatusCode)
	}
	var rel struct {
		TagName     string `json:"tag_name"`
		Body        string `json:"body"`
		PublishedAt string `json:"published_at"`
		HTMLURL     string `json:"html_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return "", "", "", "", err
	}
	ver := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	dateStr := ""
	if len(rel.PublishedAt) >= 10 {
		dateStr = rel.PublishedAt[:10]
	}
	return ver, strings.TrimSpace(rel.Body), dateStr, rel.HTMLURL, nil
}

func compareSemver(a, b string) int {
	clean := func(s string) [3]int {
		s = strings.TrimPrefix(strings.TrimSpace(s), "v")
		if idx := strings.IndexByte(s, '-'); idx >= 0 {
			s = s[:idx]
		}
		parts := strings.Split(s, ".")
		var out [3]int
		for i := 0; i < 3 && i < len(parts); i++ {
			var n int
			_, _ = fmt.Sscanf(parts[i], "%d", &n)
			out[i] = n
		}
		return out
	}
	va, vb := clean(a), clean(b)
	for i := 0; i < 3; i++ {
		if va[i] > vb[i] {
			return 1
		}
		if va[i] < vb[i] {
			return -1
		}
	}
	return 0
}

// ExportConfigBackup 将播放源配置、全局设置与本地收藏一键导出为 JSON 备份文件。
func (a *App) ExportConfigBackup() (string, error) {
	defaultName := fmt.Sprintf("anikino-backup-%s.json", time.Now().Format("20060102"))
	savePath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出 AniKino 配置备份",
		DefaultPath: defaultName,
		Filters:     []mygo.FileFilter{{Name: "JSON 备份文件", Extensions: []string{"json"}}},
	})
	if err != nil || strings.TrimSpace(savePath) == "" {
		return "", err
	}
	sources, err := a.store.ListSources()
	if err != nil {
		return "", err
	}
	cfg, err := a.GetSettings()
	if err != nil {
		return "", err
	}
	favs, err := a.store.ListFavorites()
	if err != nil {
		return "", err
	}
	backup := model.ConfigBackup{
		SchemaVersion: 1,
		AppVersion:    a.GetAppVersion(),
		ExportedAt:    time.Now().UnixMilli(),
		Sources:       sources,
		Settings:      cfg,
		Favorites:     favs,
	}
	raw, err := json.MarshalIndent(backup, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(savePath, raw, 0o600); err != nil {
		return "", err
	}
	log.Printf("[AniKino] 已导出配置备份至 %s（%d 个播放源，%d 条收藏）", savePath, len(sources), len(favs))
	return savePath, nil
}

// ImportConfigBackup 从 JSON 备份文件恢复播放源、全局设置与本地收藏。
func (a *App) ImportConfigBackup() (model.ImportResult, error) {
	picked, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:     "选择 AniKino 配置备份文件（.json）",
		Directory: false,
	})
	if err != nil || len(picked) == 0 {
		return model.ImportResult{}, err
	}
	raw, err := os.ReadFile(picked[0])
	if err != nil {
		return model.ImportResult{}, fmt.Errorf("读取备份文件失败：%w", err)
	}
	var backup model.ConfigBackup
	if err := json.Unmarshal(raw, &backup); err != nil {
		return model.ImportResult{}, fmt.Errorf("备份文件格式无效：%w", err)
	}
	if backup.SchemaVersion <= 0 {
		return model.ImportResult{}, errors.New("不是有效的 AniKino 配置备份文件")
	}
	return a.restoreBackup(backup)
}

// restoreBackup 统计实际写入结果，空白或损坏的记录不计为成功。
func (a *App) restoreBackup(backup model.ConfigBackup) (model.ImportResult, error) {
	importedSources := 0
	failedSources := 0
	var firstErr error
	for _, src := range backup.Sources {
		if strings.TrimSpace(src.Name) == "" {
			failedSources++
			continue
		}
		if src.ID == "" {
			src.ID = newID()
		}
		if err := a.store.SaveSource(src); err != nil {
			failedSources++
			if firstErr == nil {
				firstErr = fmt.Errorf("恢复播放源 %q 失败：%w", src.Name, err)
			}
			log.Printf("[AniKino] 导入播放源 %q 失败：%v", src.Name, err)
			continue
		}
		importedSources++
	}
	settingsFailed := false
	if backup.Settings.Theme != "" {
		if err := a.store.SaveSettings(backup.Settings); err != nil {
			settingsFailed = true
			if firstErr == nil {
				firstErr = fmt.Errorf("恢复全局设置失败：%w", err)
			}
			log.Printf("[AniKino] 导入全局设置失败：%v", err)
		}
	}
	importedFavs := 0
	failedFavs := 0
	for _, fav := range backup.Favorites {
		if strings.TrimSpace(fav.SourceID) == "" || strings.TrimSpace(fav.ItemID) == "" {
			failedFavs++
			continue
		}
		if err := a.store.UpsertFavorite(fav.SourceID, fav.ItemID, fav.CreatedAt); err != nil {
			failedFavs++
			if firstErr == nil {
				firstErr = fmt.Errorf("恢复收藏失败：%w", err)
			}
			log.Printf("[AniKino] 导入收藏 %s/%s 失败：%v", fav.SourceID, fav.ItemID, err)
			continue
		}
		importedFavs++
	}
	settingsSaved := backup.Settings.Theme != "" && !settingsFailed
	if importedSources == 0 && importedFavs == 0 && !settingsSaved {
		if firstErr == nil {
			firstErr = errors.New("备份中没有可恢复的有效记录或全局设置")
		}
		return model.ImportResult{}, firstErr
	}
	// 只有真正写入的设置才能显示为已恢复。
	summary := fmt.Sprintf("已恢复 %d 个播放源、%d 条收藏", importedSources, importedFavs)
	if settingsSaved {
		summary += "与全局设置"
	}
	var warnings []string
	if failedSources > 0 {
		warnings = append(warnings, fmt.Sprintf("%d 个播放源无效或写入失败", failedSources))
	}
	if failedFavs > 0 {
		warnings = append(warnings, fmt.Sprintf("%d 条收藏无效或写入失败", failedFavs))
	}
	if settingsFailed {
		warnings = append(warnings, "全局设置写入失败")
	} else if !settingsSaved {
		warnings = append(warnings, "缺少有效的全局设置，保留原设置")
	}
	if len(warnings) > 0 {
		summary += "；" + strings.Join(warnings, "、")
	}
	log.Printf("[AniKino] 配置导入完成：%s", summary)
	return model.ImportResult{Summary: summary, Partial: len(warnings) > 0}, nil
}

// ExportDiagnosticsZip 打包运行环境信息、脱敏设置摘要与应用日志为诊断 zip 包。
func (a *App) ExportDiagnosticsZip() (string, error) {
	defaultName := fmt.Sprintf("anikino-diagnostics-%s.zip", time.Now().Format("20060102-150405"))
	savePath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出 AniKino 诊断包",
		DefaultPath: defaultName,
		Filters:     []mygo.FileFilter{{Name: "ZIP 诊断包", Extensions: []string{"zip"}}},
	})
	if err != nil || strings.TrimSpace(savePath) == "" {
		return "", err
	}
	f, err := os.Create(savePath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	defer zw.Close()

	writeJSONEntry := func(name string, payload any) {
		raw, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return
		}
		if w, err := zw.Create(name); err == nil {
			_, _ = w.Write(raw)
		}
	}

	cfg, _ := a.GetSettings()
	st := a.GetPlayerStatus()
	sources, _ := a.store.ListSources()
	// 脱敏处理：移除密码、Token、API Key 与弹幕密钥
	redactedSources := make([]map[string]any, 0, len(sources))
	for _, s := range sources {
		redactedSources = append(redactedSources, map[string]any{
			"id":            s.ID,
			"name":          s.Name,
			"type":          s.Type,
			"url":           s.URL,
			"skipTlsVerify": s.SkipTLSVerify,
			"hasProxy":      s.ProxyURL != "",
			"hasAuth":       s.Token != "" || s.APIKey != "" || s.Password != "",
			"localPathCnt":  len(s.LocalPaths),
		})
	}
	redactedCfg := cfg
	redactedCfg.DanmakuAPIKey = ""
	for i := range redactedCfg.DanmakuAPISources {
		redactedCfg.DanmakuAPISources[i].APIKey = ""
	}

	writeJSONEntry("system-info.json", map[string]any{
		"appVersion":    a.GetAppVersion(),
		"goVersion":     runtime.Version(),
		"os":            runtime.GOOS,
		"arch":          runtime.GOARCH,
		"exportedAt":    time.Now().Format(time.RFC3339),
		"playerStatus":  st,
		"sourceSummary": redactedSources,
	})
	writeJSONEntry("settings-redacted.json", redactedCfg)

	if entries, err := os.ReadDir(a.paths.LogDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			full := filepath.Join(a.paths.LogDir, e.Name())
			srcFile, err := os.Open(full)
			if err != nil {
				continue
			}
			if w, err := zw.Create("logs/" + e.Name()); err == nil {
				_, _ = io.Copy(w, srcFile)
			}
			_ = srcFile.Close()
		}
	}
	log.Printf("[AniKino] 已导出诊断包：%s", savePath)
	return savePath, nil
}

// WindowMinimize 最小化主窗口（供 Windows 沉浸式胶囊控制按钮调用）。
func (a *App) WindowMinimize() {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		w.Minimize()
	}
}

// WindowToggleMaximize 切换主窗口最大化/还原状态，返回切换后是否处于最大化。
func (a *App) WindowToggleMaximize() bool {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w == nil || w.IsDestroyed() {
		return false
	}
	if w.IsMaximized() {
		w.Unmaximize()
		return false
	}
	w.Maximize()
	return true
}

// WindowClose 关闭主窗口。
func (a *App) WindowClose() {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		w.Close()
	}
}

// GetAppVersion 返回当前应用版本号。
func (a *App) GetAppVersion() string {
	v := strings.TrimPrefix(mygo.App.Version(), "v")
	if v == "" {
		return "0.1.0-dev"
	}
	return v
}

// GetStreamBaseURL 返回当前本地回环流媒体与图片缓存服务根地址，供前端持久化缓存重映射图片端口。
func (a *App) GetStreamBaseURL() string {
	if a.stream == nil {
		return ""
	}
	return a.stream.BaseURL()
}

// ---- anikino:// 自定义 URL Scheme 唤起与直链播放 ----

// ParseDeepLink 解析 anikino:// 协议链接：
//   - anikino://play?url=<视频直链或本地路径>&title=<标题>&sub=<外挂字幕>&pos=<起始秒数>
//   - anikino://open?source=<sourceId或anirss>&item=<itemId>&episode=<集数>&autoplay=1
func ParseDeepLink(rawURL string) (*model.DeepLinkAction, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("无效的协议链接：%w", err)
	}
	if !strings.EqualFold(u.Scheme, "anikino") {
		return nil, fmt.Errorf("不支持的协议：%s", u.Scheme)
	}
	host := strings.ToLower(strings.TrimSpace(u.Host))
	if host == "" {
		host = strings.ToLower(strings.Trim(u.Path, "/"))
	}
	q := u.Query()
	act := &model.DeepLinkAction{
		RawURL: rawURL,
		Action: host,
		URL:    strings.TrimSpace(q.Get("url")),
		Title:  strings.TrimSpace(q.Get("title")),
		SubURL: strings.TrimSpace(q.Get("sub")),
		Source: strings.TrimSpace(q.Get("source")),
		ItemID: strings.TrimSpace(q.Get("item")),
	}
	if posStr := strings.TrimSpace(q.Get("pos")); posStr != "" {
		if v, err := strconv.ParseFloat(posStr, 64); err == nil && v > 0 {
			act.StartSec = v
		}
	}
	if epStr := strings.TrimSpace(q.Get("episode")); epStr != "" {
		if v, err := strconv.ParseFloat(epStr, 64); err == nil && v > 0 {
			act.Episode = v
		}
	}
	auto := strings.ToLower(strings.TrimSpace(q.Get("autoplay")))
	act.Autoplay = auto == "1" || auto == "true" || auto == "yes"

	switch act.Action {
	case "play":
		if act.URL == "" {
			return nil, errors.New("anikino://play 缺少 url 参数")
		}
	case "open":
		if act.ItemID == "" && act.Source == "" {
			return nil, errors.New("anikino://open 缺少 source 或 item 参数")
		}
	default:
		// 若省略 host 但携带了 url 参数，按 play 处理
		if act.URL != "" {
			act.Action = "play"
		} else {
			return nil, fmt.Errorf("未知的协议动作：%s", act.Action)
		}
	}
	return act, nil
}

// HandleOpenFiles 处理系统右键「打开方式」或直接拖入窗口的视频、.strm、外挂字幕或 XML 弹幕文件。
func (a *App) HandleOpenFiles(paths []string) {
	if len(paths) == 0 {
		return
	}
	videoExts := map[string]bool{
		".mkv": true, ".mp4": true, ".webm": true, ".mov": true,
		".avi": true, ".ts": true, ".m2ts": true, ".flv": true, ".m4v": true, ".strm": true,
	}
	subExts := map[string]bool{
		".ass": true, ".ssa": true, ".srt": true, ".sup": true, ".vtt": true,
	}
	var videoPath, subPath, xmlPath string
	for _, p := range paths {
		clean := strings.TrimSpace(p)
		if clean == "" {
			continue
		}
		ext := strings.ToLower(filepath.Ext(clean))
		switch {
		case videoExts[ext] && videoPath == "":
			videoPath = clean
		case subExts[ext] && subPath == "":
			subPath = clean
		case ext == ".xml" && xmlPath == "":
			xmlPath = clean
		}
	}

	if videoPath != "" {
		target := videoPath
		if strings.EqualFold(filepath.Ext(target), ".strm") {
			if resolved, err := local.ResolveSTRMTarget(target); err == nil {
				target = resolved
			}
		}
		title := strings.TrimSuffix(filepath.Base(videoPath), filepath.Ext(videoPath))
		q := url.Values{}
		q.Set("url", target)
		q.Set("title", title)
		if subPath != "" {
			q.Set("sub", subPath)
		}
		a.HandleDeepLink("anikino://play?" + q.Encode())
		return
	}

	if subPath != "" && a.player.GetPlaybackState().Active {
		_ = a.player.LoadExternalSubtitle(subPath)
		return
	}

	if xmlPath != "" && a.player.GetPlaybackState().Active {
		req := a.beginDM()
		defer a.setDMStatus(req, "empty")
		if comments, err := danmaku.ParseXMLFile(xmlPath); err == nil && len(comments) > 0 {
			_ = a.applyDM(req, comments, xmlPath, "", "", 0, false, 0)
		}
	}
}

// HandleDeepLink 处理来自系统的 anikino:// 唤起请求，将主窗口前置并通知前端执行。
func (a *App) HandleDeepLink(rawURL string) {
	act, err := ParseDeepLink(rawURL)
	if err != nil {
		log.Printf("[AniKino] 忽略无效的协议唤起 %q：%v", rawURL, err)
		return
	}
	log.Printf("[AniKino] 收到协议唤起：action=%s source=%s item=%s", act.Action, act.Source, act.ItemID)

	a.dlMu.Lock()
	a.pendingDeepLink = act
	a.dlMu.Unlock()

	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		w.Show()
		w.Focus()
		_ = deepLinkEvent.Emit(w, *act)
	}
}

// ConsumePendingDeepLink 消费并清空待处理的协议唤起请求（用于冷启动时前端挂载后主动拉取）。
func (a *App) ConsumePendingDeepLink() *model.DeepLinkAction {
	a.dlMu.Lock()
	defer a.dlMu.Unlock()
	act := a.pendingDeepLink
	a.pendingDeepLink = nil
	return act
}

// PlayDirectURL 直接通过内置 libmpv 播放任意视频流 URL 或本地文件路径（供 anikino://play 协议使用）。
func (a *App) PlayDirectURL(rawURL, title, subURL string, startSec float64, presetID string) error {
	// 直链、文件打开和普通切集共用同一个取消序号。
	seq := a.player.BeginPlayback()
	defer a.player.EndTransition(seq)
	target := strings.TrimSpace(rawURL)
	if target == "" {
		return errors.New("播放地址不能为空")
	}
	cfg, err := a.store.GetSettings()
	if err != nil {
		cfg = model.DefaultSettings()
	}
	if presetID == "" {
		presetID = cfg.QualityPreset
	}
	if strings.TrimSpace(title) == "" {
		if u, err := url.Parse(target); err == nil && u.Path != "" {
			title = filepath.Base(u.Path)
		} else {
			title = filepath.Base(target)
		}
		if title == "" || title == "." || title == "/" {
			title = "外部直链播放"
		}
	}
	var subs []model.SubtitleTrack
	if s := strings.TrimSpace(subURL); s != "" {
		subs = append(subs, model.SubtitleTrack{URL: s, Title: filepath.Base(s)})
	}

	target, mpvHTTPProxy := a.resolvePlayTargetAndProxy(target, cfg, model.MediaSource{})

	return a.player.Play(player.PlayRequest{
		Session: seq,
		OnStarted: func() {
			a.dmMu.Lock()
			a.dmRequest = danmakuRequest{token: a.player.PlaybackToken()}
			a.curDmSourceID, a.curDmItemID = "", ""
			a.curDmSeason, a.curDmEpisode, a.curDmEpIndex = 0, 0, -1
			a.curDmEpID = "direct"
			a.curDmXML = ""
			a.curDmComments = nil
			a.curDmAPIURL = ""
			a.curDmAPIKey = ""
			a.curDmAPIEp = 0
			a.curDmOffset = 0
			a.dmMu.Unlock()
			a.setNowPlayingMeta(title, "AniKino", "本地 / 直链播放", "", "", "", "", "", presetID)
		},
		Title:        title,
		SourceID:     "direct",
		ItemID:       "direct",
		EpisodeID:    "direct",
		TargetURL:    target,
		HTTPProxy:    mpvHTTPProxy,
		Subtitles:    subs,
		StartSec:     startSec,
		PresetID:     presetID,
		Settings:     cfg,
		WindowHandle: a.mainWindowHandle(),
		OnProgress: func(_, _ float64) {
			a.syncNowPlayingState(false)
		},
		OnFinished: func(_, _ float64, _ bool) {
			if a.player.IsCurrent(seq) {
				a.clearNowPlaying()
			}
		},
	})
}

// GetURLSchemeStatus 查询 anikino:// 自定义协议在当前系统的注册状态。
func (a *App) GetURLSchemeStatus() model.URLSchemeStatus {
	return model.URLSchemeStatus{
		Scheme:     "anikino",
		Registered: mygo.App.IsURLSchemeRegistered("anikino"),
	}
}

// RegisterURLScheme 手动重新将当前应用注册为 anikino:// 协议默认处理程序。
func (a *App) RegisterURLScheme() error {
	return mygo.App.RegisterURLScheme("anikino")
}

// shouldShowDonatePrompt 根据累计完整看完集数、终身最多 3 次上限与动态冷却期判断是否弹出感谢提示。
func shouldShowDonatePrompt(st model.DonatePromptState, now time.Time) bool {
	// 终身最多提醒 3 次，分别对应累计看完 10 / 30 / 60 集里程碑
	milestones := []int{10, 30, 60}
	if st.PromptCount < 0 || st.PromptCount >= len(milestones) {
		return false
	}
	if st.CompletedEpisodes < milestones[st.PromptCount] {
		return false
	}
	if st.NextAllowedAt > 0 && now.UnixMilli() < st.NextAllowedAt {
		return false
	}
	return true
}

// CheckDonatePrompt 在用户退出播放器回到主界面时调用，满足观影里程碑与防打扰频控时返回展示状态。
func (a *App) CheckDonatePrompt() model.DonatePromptStatus {
	st, err := a.store.GetDonatePromptState()
	if err != nil {
		return model.DonatePromptStatus{}
	}
	now := time.Now()
	if !shouldShowDonatePrompt(st, now) {
		return model.DonatePromptStatus{
			ShouldShow:      false,
			WatchedEpisodes: st.CompletedEpisodes,
		}
	}
	st.PromptCount++
	st.LastPromptAt = now.UnixMilli()
	// 弹出即默认写入 7 天冷却，防止异常关闭未回调导致短时间重复弹出
	st.NextAllowedAt = now.Add(7 * 24 * time.Hour).UnixMilli()
	_ = a.store.SaveDonatePromptState(st)
	return model.DonatePromptStatus{
		ShouldShow:      true,
		WatchedEpisodes: st.CompletedEpisodes,
	}
}

// RecordDonatePromptAction 记录用户在感谢/捐赠弹窗中的选择（support 冷却 14 天，later 冷却 7 天）。
func (a *App) RecordDonatePromptAction(action string) error {
	st, err := a.store.GetDonatePromptState()
	if err != nil {
		return err
	}
	now := time.Now()
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "support":
		st.NextAllowedAt = now.Add(14 * 24 * time.Hour).UnixMilli()
	default:
		st.NextAllowedAt = now.Add(7 * 24 * time.Hour).UnixMilli()
	}
	return a.store.SaveDonatePromptState(st)
}

// CleanupOrphanDatabase 手动触发清理已删除播放源残留的无关联数据库记录；
// 若当前正在扫描/刮削或播放视频，则主动拒绝以防止中途清理干扰写入。
func (a *App) CleanupOrphanDatabase() (model.DBCleanupReport, error) {
	if active, _ := a.hasActiveScans(); active {
		return model.DBCleanupReport{}, errors.New("当前有媒体库正在扫描或刮削，请等待完成后再清理数据库")
	}
	if a.player != nil && a.player.GetPlaybackState().Active {
		return model.DBCleanupReport{}, errors.New("当前正在播放视频，请停止播放后再清理数据库")
	}
	if !a.dbCleanupRunning.CompareAndSwap(false, true) {
		return model.DBCleanupReport{}, errors.New("数据库清理正在进行中，请稍候")
	}
	defer a.dbCleanupRunning.Store(false)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return a.store.CleanupOrphanRecords(ctx)
}

// prefetchNextEpisodeAsync 在当前集稳定播放后后台静默预热下一集（解析 .strm、预热多线程首分片与弹幕）。
func (a *App) prefetchNextEpisodeAsync(item model.MediaItem, nextEp model.EpisodeItem, cfg model.AppSettings, src model.MediaSource) {
	time.Sleep(8 * time.Second)
	st := a.player.GetPlaybackState()
	if !st.Active || st.ItemID != item.ID {
		return
	}

	nextTarget := nextEp.FilePath
	if item.SourceType != model.SourceLocal || nextTarget == "" {
		nextTarget = nextEp.StreamURL
	} else if strings.EqualFold(filepath.Ext(nextTarget), ".strm") {
		if resolved, err := local.ResolveSTRMTarget(nextTarget); err == nil {
			nextTarget = resolved
		}
	}
	// 远程文件系统（WebDAV / SMB / NFS）禁止后台预热下一集视频流，避免同时拉取两集触发网盘风控
	if !isRemoteFSSource(src.Type) && cfg.MultiThreadStream && (strings.HasPrefix(nextTarget, "http://") || strings.HasPrefix(nextTarget, "https://")) {
		proxyURL := a.stream.RegisterRangeProxy(nextTarget, cfg.MultiThreadConns, src)
		a.stream.WarmupRangeProxy(proxyURL)
	}

	// 若开启了在线弹幕且下一集无本地 XML，提前拉取结构化弹幕到内存缓存供 Canvas 引擎切集秒开复用
	if cfg.DanmakuEnabled && cfg.DanmakuAPIEnabled && nextEp.DanmakuPath == "" {
		dmTimeout := danmakuAPITimeout(cfg)
		// 优先使用同季弹幕锚点推导下一集 epid 预热缓存
		if anchor, ok := a.lookupDanmakuAnchor(item.SourceID, item.ID, nextEp.Season); ok {
			if derivedID, canDerive := deriveAnchorEpisodeID(anchor, nextEp.Season, nextEp.Episode, -1); canDerive {
				ctx, cancel := context.WithTimeout(context.Background(), dmTimeout)
				comments, err := danmaku.NewClientWithTimeout(anchor.SourceURL, anchor.APIKey, dmTimeout).FetchCommentsByID(ctx, derivedID)
				cancel()
				if err == nil && len(comments) > 0 {
					a.storePrefetchedDanmaku(item.SourceID, item.ID, nextEp.ID, prefetchedDanmaku{
						Comments:    comments,
						SourceURL:   anchor.SourceURL,
						APIKey:      anchor.APIKey,
						MatchedEpID: derivedID,
						Manual:      anchor.Manual,
					})
					return
				}
			}
		}
		enabledSources := collectEnabledDanmakuSources(cfg)
		if len(enabledSources) > 0 {
			query := buildDanmakuFetchQuery(item, nextEp)
			for _, dmSrc := range enabledSources {
				ctx, cancel := context.WithTimeout(context.Background(), dmTimeout)
				cli := danmaku.NewClientWithTimeout(dmSrc.URL, dmSrc.APIKey, dmTimeout)
				comments, matchedEpID, err := cli.FetchCommentsWithID(ctx, query)
				cancel()
				if err == nil && len(comments) > 0 {
					a.storePrefetchedDanmaku(item.SourceID, item.ID, nextEp.ID, prefetchedDanmaku{
						Comments:    comments,
						SourceURL:   dmSrc.URL,
						APIKey:      dmSrc.APIKey,
						MatchedEpID: matchedEpID,
						Manual:      false,
					})
					break
				}
			}
		}
	}
}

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
