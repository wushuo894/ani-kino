package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	secret "github.com/wushuo894/ani-kino/internal/crypto"
	"github.com/wushuo894/ani-kino/internal/danmaku"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/paths"
	"github.com/wushuo894/ani-kino/internal/player"
	"github.com/wushuo894/ani-kino/internal/source/emby"
	"github.com/wushuo894/ani-kino/internal/source/local"
	"github.com/wushuo894/ani-kino/internal/store"
	"github.com/wushuo894/ani-kino/internal/stream"
)

// App 是通过 MyGo 绑定暴露给 Vue 前端的本机服务。
type App struct {
	paths  *paths.AppPaths
	store  *store.Store
	stream *stream.Server
	player *player.Manager
	emby   *emby.Client

	winMu        sync.RWMutex
	mainWin      *mygo.Window
	isFullscreen atomic.Bool

	scanMu       sync.Mutex
	scanProgress map[string]model.ScanProgress
	countMu      sync.RWMutex
	remoteCounts map[string]int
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
	box, err := secret.Open(p.ConfigDir)
	if err != nil {
		return nil, fmt.Errorf("初始化加密密钥失败：%w", err)
	}
	st, err := store.Open(p.DBFile, box)
	if err != nil {
		return nil, fmt.Errorf("打开 SQLite 数据库失败：%w", err)
	}
	srv, err := stream.Start(st, p.CacheDir)
	if err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("启动本地流服务失败：%w", err)
	}

	return &App{
		paths:        p,
		store:        st,
		stream:       srv,
		player:       player.NewManager(p.RuntimeDir, p.ShaderDir, p.FontDir),
		emby:         emby.NewClient(srv.RemoteImageURL),
		scanProgress: make(map[string]model.ScanProgress),
		remoteCounts: make(map[string]int),
	}, nil
}

// Shutdown 释放流服务、播放器与数据库连接。
func (a *App) Shutdown() {
	if a.player != nil {
		a.player.Stop()
	}
	if a.stream != nil {
		_ = a.stream.Close()
	}
	if a.store != nil {
		_ = a.store.Close()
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
		if list[i].Type == model.SourceEmby || list[i].Type == model.SourceJellyfin {
			list[i].Online = list[i].Token != "" || list[i].APIKey != ""
			list[i].AvatarURL = a.emby.BuildAvatarURL(list[i])
			a.countMu.RLock()
			cnt, ok := a.remoteCounts[list[i].ID]
			a.countMu.RUnlock()
			if !ok && list[i].Online {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				if fetched, err := a.emby.CountItems(ctx, list[i]); err == nil {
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

// SaveSource 新增或更新播放源，返回保存后的实体。
func (a *App) SaveSource(src model.MediaSource) (model.MediaSource, error) {
	src.Name = strings.TrimSpace(src.Name)
	if src.Name == "" {
		return src, errors.New("请填写播放源名称")
	}
	if src.Type == "" {
		src.Type = model.SourceLocal
	}
	if src.Type == model.SourceLocal && len(src.LocalPaths) == 0 {
		return src, errors.New("请至少选择一个本地刮削目录")
	}
	if src.Type != model.SourceLocal && strings.TrimSpace(src.URL) == "" {
		return src, errors.New("请填写播放源服务器地址")
	}
	// Emby / Jellyfin 保存前自动完成一次认证以持久化 Token 与 UserID
	if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.emby.Authenticate(ctx, &src); err != nil {
			return src, err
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
	if saved.Type == model.SourceEmby || saved.Type == model.SourceJellyfin {
		saved.Online = saved.Token != "" || saved.APIKey != ""
	}
	return *saved, nil
}

// TestSourceConnection 测试播放源连通性与认证凭据。
func (a *App) TestSourceConnection(src model.MediaSource) (model.MediaSource, error) {
	if src.Type == model.SourceLocal {
		if len(src.LocalPaths) == 0 {
			return src, errors.New("请至少选择一个本地目录")
		}
		for _, dir := range src.LocalPaths {
			info, err := os.Stat(dir)
			if err != nil || !info.IsDir() {
				return src, fmt.Errorf("目录不存在或不可访问：%s", dir)
			}
		}
		src.Online = true
		return src, nil
	}
	if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.emby.Authenticate(ctx, &src); err != nil {
			return src, err
		}
		src.Online = true
		return src, nil
	}
	return src, errors.New("Plex 适配器将在下一阶段接入")
}

// DeleteSource 删除播放源。
func (a *App) DeleteSource(sourceID string) error {
	return a.store.DeleteSource(sourceID)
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

// ScanLocalSource 异步扫描指定本地播放源目录并写入 SQLite。
func (a *App) ScanLocalSource(sourceID string) error {
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return fmt.Errorf("未找到播放源：%w", err)
	}
	if src.Type != model.SourceLocal {
		return errors.New("仅本地播放源支持目录扫描")
	}

	a.scanMu.Lock()
	if cur, ok := a.scanProgress[sourceID]; ok && cur.Running {
		a.scanMu.Unlock()
		return errors.New("该播放源正在扫描中")
	}
	a.scanProgress[sourceID] = model.ScanProgress{
		SourceID: sourceID,
		Running:  true,
		Message:  "正在准备扫描本地目录...",
	}
	a.scanMu.Unlock()

	go func() {
		res, scanErr := local.ScanDirs(sourceID, src.LocalPaths, func(scanned, items, episodes int, msg string) {
			a.scanMu.Lock()
			a.scanProgress[sourceID] = model.ScanProgress{
				SourceID: sourceID,
				Running:  true,
				Scanned:  scanned,
				Items:    items,
				Episodes: episodes,
				Message:  msg,
			}
			a.scanMu.Unlock()
		})

		a.scanMu.Lock()
		defer a.scanMu.Unlock()
		if scanErr != nil {
			a.scanProgress[sourceID] = model.ScanProgress{
				SourceID:  sourceID,
				Running:   false,
				LastError: scanErr.Error(),
				Message:   "扫描失败",
			}
			return
		}
		if saveErr := a.store.ReplaceLocalLibrary(sourceID, res.Items, res.Episodes); saveErr != nil {
			a.scanProgress[sourceID] = model.ScanProgress{
				SourceID:  sourceID,
				Running:   false,
				LastError: saveErr.Error(),
				Message:   "写入 SQLite 失败",
			}
			return
		}
		epCount := 0
		for _, eps := range res.Episodes {
			epCount += len(eps)
		}
		a.scanProgress[sourceID] = model.ScanProgress{
			SourceID: sourceID,
			Running:  false,
			Scanned:  res.Scanned,
			Items:    len(res.Items),
			Episodes: epCount,
			Message:  fmt.Sprintf("扫描完成，共入库 %d 部作品 / %d 集", len(res.Items), epCount),
		}
	}()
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
		items, err := a.store.ListLocalItems(sourceID)
		if err != nil {
			return nil, err
		}
		for i := range items {
			a.hydrateItemURLs(&items[i])
		}
		return items, nil
	}

	// 全部视图：合并本地播放源与所有已配置的 Emby / Jellyfin 源
	items, err := a.store.ListLocalItems("")
	if err != nil {
		return nil, err
	}
	for i := range items {
		a.hydrateItemURLs(&items[i])
	}
	sources, _ := a.store.ListSources()
	for _, src := range sources {
		if src.Type != model.SourceEmby && src.Type != model.SourceJellyfin {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		remoteItems, err := a.emby.ListItems(ctx, src)
		cancel()
		if err == nil {
			items = append(items, remoteItems...)
		}
	}
	return items, nil
}

// ListHomeShelves 返回首页按媒体库分排展示的横向海报货架（Emby/Jellyfin 真实媒体库 + 本地源按剧集/电影分组）。
func (a *App) ListHomeShelves(sourceID string) ([]model.MediaShelf, error) {
	shelves := make([]model.MediaShelf, 0)

	appendLocalShelves := func(sid string) {
		items, err := a.store.ListLocalItems(sid)
		if err != nil || len(items) == 0 {
			return
		}
		series := make([]model.MediaItem, 0)
		movies := make([]model.MediaItem, 0)
		for i := range items {
			a.hydrateItemURLs(&items[i])
			if items[i].MediaType == model.MediaMovie {
				movies = append(movies, items[i])
			} else {
				series = append(series, items[i])
			}
		}
		if len(movies) > 0 {
			shelves = append(shelves, model.MediaShelf{
				ID:         "local-movies-" + sid,
				SourceID:   sid,
				Title:      "电影",
				CoverURL:   movies[0].BackdropURL,
				Collection: "movies",
				Items:      movies,
			})
		}
		if len(series) > 0 {
			shelves = append(shelves, model.MediaShelf{
				ID:         "local-series-" + sid,
				SourceID:   sid,
				Title:      "番剧",
				CoverURL:   series[0].BackdropURL,
				Collection: "tvshows",
				Items:      series,
			})
		}
	}

	if sourceID != "" {
		src, err := a.store.GetSource(sourceID)
		if err != nil {
			return shelves, nil
		}
		if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			return a.emby.ListShelves(ctx, *src, 24)
		}
		appendLocalShelves(sourceID)
		return shelves, nil
	}

	sources, _ := a.store.ListSources()
	for _, src := range sources {
		if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			remoteShelves, err := a.emby.ListShelves(ctx, src, 24)
			cancel()
			if err == nil {
				shelves = append(shelves, remoteShelves...)
			}
		}
	}
	appendLocalShelves("")
	return shelves, nil
}

// ListShelfItems 按具体媒体库（shelfID）拉取该库全部作品。
func (a *App) ListShelfItems(sourceID, shelfID string) ([]model.MediaItem, error) {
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
		if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			return a.emby.ListShelfItems(ctx, *src, shelfID)
		}
	}
	return a.ListItems(sourceID)
}

// GetPlayDetail 聚合指定作品的剧场详情页数据与单集列表（兼容本地与 Emby/Jellyfin）。
func (a *App) GetPlayDetail(sourceID, itemID string) (model.PlayDetail, error) {
	var detail model.PlayDetail
	if sourceID != "" {
		if src, err := a.store.GetSource(sourceID); err == nil && src != nil {
			if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				res, err := a.emby.GetPlayDetail(ctx, *src, itemID)
				if err != nil {
					return detail, err
				}
				if hist, err := a.store.GetWatchHistory(src.ID, itemID); err == nil && hist != nil && hist.EpisodeID != "" {
					// 将本机最近播放进度合入对应单集，确保播放结束后立即可见进度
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
					// 若本地记录有明确未看完进度，优先续播本地记录；否则保留 Emby 服务端推导出的进度集
					if !hist.Completed && hist.PositionSec > 5 {
						res.LastEpisodeID = hist.EpisodeID
						res.LastPosition = hist.PositionSec
					} else if res.LastEpisodeID == "" {
						res.LastEpisodeID = hist.EpisodeID
						res.LastPosition = hist.PositionSec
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
	a.hydrateItemURLs(item)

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

// ToggleFavorite 切换作品收藏状态（Emby / Jellyfin 同步调用服务端收藏接口）。
func (a *App) ToggleFavorite(sourceID, itemID string) (bool, error) {
	fav, err := a.store.ToggleFavorite(sourceID, itemID)
	if err != nil {
		return false, err
	}
	if sourceID != "" {
		if src, sErr := a.store.GetSource(sourceID); sErr == nil && src != nil {
			if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				if rErr := a.emby.SetFavorite(ctx, *src, itemID, fav); rErr != nil {
					return fav, rErr
				}
			}
		}
	}
	return fav, nil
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
		}
	}
	return a.store.SetPlayed(sourceID, itemID, episodeID, played)
}

// SaveWatchProgress 保存观看进度。
func (a *App) SaveWatchProgress(item model.WatchHistoryItem) error {
	return a.store.UpsertWatchHistory(item)
}

// ListContinueWatching 返回首页继续观看与观看历史列表（聚合本地 SQLite 与 Emby/Jellyfin）。
func (a *App) ListContinueWatching(sourceID string, limit int) ([]model.ContinueWatchingItem, error) {
	if limit <= 0 {
		limit = 24
	}
	list := make([]model.ContinueWatchingItem, 0)
	seen := map[string]bool{}

	if sourceID == "" {
		if localList, err := a.store.ListContinueWatching(limit); err == nil {
			for i := range localList {
				a.hydrateItemURLs(&localList[i].Item)
				seen[localList[i].Item.SourceID+":"+localList[i].Item.ID] = true
				list = append(list, localList[i])
			}
		}
		sources, _ := a.store.ListSources()
		for _, src := range sources {
			if src.Type != model.SourceEmby && src.Type != model.SourceJellyfin {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			remote, err := a.emby.ListResume(ctx, src, limit)
			cancel()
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
	localList, err := a.store.ListContinueWatching(limit)
	if err != nil {
		return nil, err
	}
	for i := range localList {
		if localList[i].Item.SourceID == sourceID {
			a.hydrateItemURLs(&localList[i].Item)
			list = append(list, localList[i])
		}
	}
	return list, nil
}

// ListWatchHistory 仅返回本机记录的观看历史（不包含远程服务端续播列表，确保清理操作立即可见且不影响服务端）。
func (a *App) ListWatchHistory(sourceID string, limit int) ([]model.ContinueWatchingItem, error) {
	list, err := a.store.ListWatchHistory(sourceID, limit)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Item.SourceType == model.SourceLocal {
			a.hydrateItemURLs(&list[i].Item)
		} else {
			list[i].Item.PosterURL = a.remapStreamURL(list[i].Item.PosterURL)
			list[i].Item.BackdropURL = a.remapStreamURL(list[i].Item.BackdropURL)
			list[i].Item.LogoURL = a.remapStreamURL(list[i].Item.LogoURL)
		}
	}
	return list, nil
}

// DeleteWatchHistory 删除单条本机观看记录。
func (a *App) DeleteWatchHistory(historyID string) error {
	return a.store.DeleteWatchHistory(historyID)
}

// ClearWatchHistory 清空全部本机观看记录。
func (a *App) ClearWatchHistory() error {
	return a.store.ClearWatchHistory()
}

func (a *App) hydrateItemURLs(item *model.MediaItem) {
	item.PosterURL = a.stream.FileURL(item.PosterPath)
	item.BackdropURL = a.stream.FileURL(item.BackdropPath)
	item.LogoURL = a.stream.FileURL(item.LogoPath)
}

// remapStreamURL 将历史快照中可能残留的旧随机端口（http://127.0.0.1:<oldPort>）重映射为当前流服务地址。
func (a *App) remapStreamURL(raw string) string {
	if raw == "" || !strings.HasPrefix(raw, "http://127.0.0.1:") {
		return raw
	}
	rest := strings.TrimPrefix(raw, "http://127.0.0.1:")
	slashIdx := strings.IndexByte(rest, '/')
	if slashIdx <= 0 {
		return raw
	}
	return a.stream.BaseURL() + rest[slashIdx:]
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

// DownloadPlayerAssets 一键下载 Anime4K 超分着色器包。
func (a *App) DownloadPlayerAssets() error {
	cfg, _ := a.store.GetSettings()
	return a.player.DownloadAssets(cfg.DownloadProxy)
}

// CancelPlayerDownload 取消下载任务。
func (a *App) CancelPlayerDownload() {
	a.player.CancelDownload()
}

// ClearPlayerAssets 删除已下载的内置播放内核、超分着色器与兜底字体。
func (a *App) ClearPlayerAssets() error {
	return a.player.ClearDownloadedAssets()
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
	detail, err := a.GetPlayDetail(sourceID, itemID)
	if err != nil {
		return err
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

	subs := make([]string, 0, len(ep.Subtitles))
	for _, s := range ep.Subtitles {
		if s.FilePath != "" {
			subs = append(subs, s.FilePath)
		} else if s.URL != "" {
			subs = append(subs, s.URL)
		}
	}

	target := ep.FilePath
	if item.SourceType != model.SourceLocal || target == "" {
		target = ep.StreamURL
	}

	title := item.Title
	if ep.EpisodeTitle != "" && ep.EpisodeTitle != item.Title {
		title = fmt.Sprintf("%s · %s", item.Title, ep.EpisodeTitle)
	}

	// 若存在本地 XML 弹幕且已开启弹幕功能，转换为 ASS 交给 libass 副字幕轨渲染
	danmakuASS := ""
	danmakuCount := 0
	dmDir := filepath.Join(a.paths.CacheDir, "danmaku")
	if cfg.DanmakuEnabled && ep.DanmakuPath != "" {
		if assPath, cnt, dmErr := danmaku.ConvertXMLToASSFile(ep.DanmakuPath, dmDir, danmaku.Options{
			FontSize: cfg.DanmakuFontSize,
			Opacity:  cfg.DanmakuOpacity,
		}); dmErr == nil {
			danmakuASS = assPath
			danmakuCount = cnt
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
	playErr := a.player.Play(player.PlayRequest{
		Title:          title,
		SourceID:       item.SourceID,
		ItemID:         item.ID,
		EpisodeID:      ep.ID,
		TargetURL:      target,
		Subtitles:      subs,
		DanmakuASSPath: danmakuASS,
		DanmakuCount:   danmakuCount,
		StartSec:       startSec,
		PresetID:       presetID,
		Settings:       cfg,
		WindowHandle:   a.mainWindowHandle(),
		OnFinished: func(posSec, durSec float64, naturalEnd bool) {
			if posSec > 0 {
				completed := naturalEnd || (durSec > 0 && posSec/durSec >= 0.9)
				_ = a.store.UpsertWatchHistory(makeHistorySnapshot(posSec, durSec, completed))
			}
			// 单集正常播完且开启自动连播时，自动衔接下一集（含跨季衔接）
			if naturalEnd && cfg.AutoPlayNext {
				if nextEp := findNextEpisodeInSlice(allEpisodes, ep.ID); nextEp != nil {
					go func(nextID string) {
						_ = a.PlayEpisode(item.SourceID, item.ID, nextID, presetID)
					}(nextEp.ID)
				}
			}
		},
	})
	if playErr == nil {
		// 开播成功即记录一条本机观看记录，避免用户中途直接关闭程序时遗漏记录
		_ = a.store.UpsertWatchHistory(makeHistorySnapshot(startSec, ep.DurationSec, false))

		// 若无本地弹幕且已开启在线弹幕 API，在后台按顺序尝试所有已启用弹幕源并动态挂载到副字幕轨，绝不阻塞首帧出画
		if cfg.DanmakuEnabled && danmakuASS == "" && cfg.DanmakuAPIEnabled {
			apiSources := collectEnabledDanmakuSources(cfg)
			if len(apiSources) > 0 {
				query := danmaku.FetchQuery{
					Title:        item.Title,
					Season:       ep.Season,
					Episode:      ep.Episode,
					EpisodeTitle: ep.EpisodeTitle,
					FileName:     filepath.Base(ep.FilePath),
					MediaType:    item.MediaType,
				}
				epIDCopy := ep.ID
				dmOpts := danmaku.Options{
					FontSize: cfg.DanmakuFontSize,
					Opacity:  cfg.DanmakuOpacity,
				}
				go func() {
					for _, src := range apiSources {
						ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
						cli := danmaku.NewClient(src.URL, src.APIKey)
						assPath, cnt, err := cli.FetchToASSFile(ctx, query, dmDir, dmOpts)
						cancel()
						if err == nil && assPath != "" && cnt > 0 {
							_ = a.player.AttachDanmakuASSForEpisode(epIDCopy, assPath, cnt, true)
							return
						}
					}
				}()
			}
		}
	}
	return playErr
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
	a.player.Stop()
}

// GetPlaybackState 返回当前实时播放状态（进度、缓冲、音轨、字幕、章节、跳过片头/片尾信息）。
func (a *App) GetPlaybackState() model.PlayerPlaybackState {
	st := a.player.GetPlaybackState()
	st.Fullscreen = a.isFullscreen.Load()
	return st
}

// PlayerTogglePause 切换播放 / 暂停。
func (a *App) PlayerTogglePause() error {
	return a.player.Command("cycle pause")
}

// PlayerSeek 跳转到指定绝对秒数。
func (a *App) PlayerSeek(sec float64) error {
	if sec < 0 {
		sec = 0
	}
	return a.player.SetProperty("time-pos", fmt.Sprintf("%.2f", sec))
}

// PlayerSeekRelative 相对当前进度快进或快退指定秒数。
func (a *App) PlayerSeekRelative(delta float64) error {
	return a.player.Command(fmt.Sprintf("seek %.2f relative", delta))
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
	return a.player.SetProperty("speed", fmt.Sprintf("%.2f", speed))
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
	cfg, err := a.store.GetSettings()
	if err != nil {
		cfg = model.DefaultSettings()
	}
	return a.player.TakeScreenshot(cfg.ScreenshotDir, cfg.ScreenshotFormat, cfg.ScreenshotIncludeSub)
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

// PlayerToggleDanmaku 实时开关当前播放的弹幕显示。
func (a *App) PlayerToggleDanmaku() (bool, error) {
	return a.player.ToggleDanmaku()
}

// TestDanmakuAPI 检测在线弹幕 API 地址与密钥的连通性。
func (a *App) TestDanmakuAPI(apiURL, apiKey string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return danmaku.NewClient(apiURL, apiKey).TestConnection(ctx)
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
	return a.store.SaveSettings(cfg)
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

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
