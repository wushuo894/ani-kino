package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/danmaku"
	"github.com/wushuo894/ani-kino/internal/downloader"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/player"
	"github.com/wushuo894/ani-kino/internal/source/local"
	"github.com/wushuo894/ani-kino/internal/source/plex"
	"github.com/wushuo894/ani-kino/internal/subtitle"
	"github.com/wushuo894/ani-kino/internal/sysinfo"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// GetPlayerPresets 返回内置的 4 档画质/超分预设。
func (a *App) GetPlayerPresets() []model.PlayerPreset {
	return player.BuiltinPresets()
}

// GetSystemUsage 按需采样当前主机的实时 CPU 与 GPU 利用率（供播放器统计浮层按 2 秒周期轮询，关闭面板时零开销）。
func (a *App) GetSystemUsage() model.SystemUsage {
	snap := sysinfo.SampleUsage()
	return model.SystemUsage{
		CPUPercent: snap.CPUPercent,
		GPUPercent: snap.GPUPercent,
	}
}

// GetPlayerStatus 返回 libmpv 动态库、着色器、当前播放状态与主机硬件环境信息。
func (a *App) GetPlayerStatus() model.PlayerRuntimeStatus {
	cfg, _ := a.store.GetSettings()
	st := a.player.Status(cfg.LibmpvPath)
	sys := sysinfo.Detect()
	st.Platform = sys.Platform
	st.CPU = sys.CPU
	st.GPU = sys.GPU
	st.Memory = sys.Memory
	return st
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
	go a.pauseDownloadsForPlayback()
	return a.playEpisode(a.player.BeginPlayback(), sourceID, itemID, episodeID, presetID, -1)
}

// PlayEpisodeAt 从指定起始秒数起播剧集（startSec < 0 表示按默认历史续播点起播；供时间点分享链接使用）。
func (a *App) PlayEpisodeAt(sourceID, itemID, episodeID, presetID string, startSec float64) error {
	go a.pauseDownloadsForPlayback()
	return a.playEpisode(a.player.BeginPlayback(), sourceID, itemID, episodeID, presetID, startSec)
}

const resolveStreamCacheTTL = 30 * time.Second

// streamKey 按源、作品和剧集隔离缓存，避免标识中含分隔符时发生冲突。
type streamKey struct{ source, item, episode string }

type streamFlight struct {
	done   chan struct{}
	stream *model.ResolvedStream
	err    error
}

// invalidateStreams 在源更新或移除时隔离旧请求，防止迟到的结果写回。
func (a *App) invalidateStreams(sourceID string) {
	a.resolveCacheMu.Lock()
	defer a.resolveCacheMu.Unlock()
	for k := range a.resolveCache {
		if k.source == sourceID {
			delete(a.resolveCache, k)
		}
	}
	for k := range a.resolveFlights {
		if k.source == sourceID {
			delete(a.resolveFlights, k)
		}
	}
}

// cacheStreamLocked 写入时回收过期条目，满额时淘汰最早到期的直链。
func (a *App) cacheStreamLocked(key streamKey, stream model.ResolvedStream) {
	const capacity = 128
	now := time.Now()
	if a.resolveCache == nil {
		a.resolveCache = make(map[streamKey]resolvedStreamCacheEntry)
	}
	var oldest streamKey
	var expiry time.Time
	for k, entry := range a.resolveCache {
		if !now.Before(entry.expiresAt) {
			delete(a.resolveCache, k)
		} else if expiry.IsZero() || entry.expiresAt.Before(expiry) {
			oldest, expiry = k, entry.expiresAt
		}
	}
	if len(a.resolveCache) >= capacity {
		delete(a.resolveCache, oldest)
	}
	a.resolveCache[key] = resolvedStreamCacheEntry{stream: stream, expiresAt: now.Add(resolveStreamCacheTTL)}
}

// resolveStreamCached 合并预解析与播放请求，各调用方可独立停止等待。
func (a *App) resolveStreamCached(ctx context.Context, src model.MediaSource, itemID, episodeID string) (*model.ResolvedStream, error) {
	mp, ok := a.registry.AsMediaResolve(src.Type)
	if !ok {
		return nil, nil
	}
	key := streamKey{src.ID, itemID, episodeID}
	a.resolveCacheMu.Lock()
	if entry, hit := a.resolveCache[key]; hit && time.Now().Before(entry.expiresAt) {
		a.resolveCacheMu.Unlock()
		return &entry.stream, nil
	}
	f := a.resolveFlights[key]
	if f == nil {
		if a.resolveFlights == nil {
			a.resolveFlights = make(map[streamKey]*streamFlight)
		}
		f = &streamFlight{done: make(chan struct{})}
		a.resolveFlights[key] = f
		go func() {
			// 预热等待超时不应取消正在被播放流程复用的解析。
			shared, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			f.stream, f.err = mp.ResolveStream(shared, src, itemID, episodeID)
			a.resolveCacheMu.Lock()
			if a.resolveFlights[key] == f {
				delete(a.resolveFlights, key)
				if f.err == nil && f.stream != nil {
					a.cacheStreamLocked(key, *f.stream)
				}
			}
			close(f.done)
			a.resolveCacheMu.Unlock()
		}()
	}
	a.resolveCacheMu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-f.done:
		if f.stream == nil {
			return nil, f.err
		}
		result := *f.stream
		return &result, f.err
	}
}

// prefetchResolveStreamAsync 进入详情页后后台静默预解析即将播放分集的直链（不下载视频流，防网盘风控）。
func (a *App) prefetchResolveStreamAsync(sourceID, itemID, episodeID string) {
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil {
		return
	}
	if _, ok := a.registry.AsMediaResolve(src.Type); !ok {
		return
	}
	srcCopy := *src
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = a.resolveStreamCached(ctx, srcCopy, itemID, episodeID)
	}()
}

// playEpisode 自动连播复用原会话，防止迟到的请求覆盖用户的新选择。
func (a *App) playEpisode(seq uint64, sourceID, itemID, episodeID, presetID string, overrideStartSec float64) (playbackErr error) {
	if !a.player.IsCurrent(seq) {
		return context.Canceled
	}
	// 成功时由播放器注册实例并清除过渡态，避免误清下一次自动连播。
	defer func() {
		if playbackErr != nil {
			a.player.EndTransition(seq)
		}
	}()
	detail, err := a.getPlayDetailCached(sourceID, itemID, true)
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
		presetID = "original"
	}

	var startSec float64
	if overrideStartSec >= 0 {
		startSec = overrideStartSec
	} else if hist, _ := a.store.GetWatchHistory(item.SourceID, item.ID); hist != nil && hist.EpisodeID == ep.ID && !hist.Completed {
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
	var mpvHTTPProxy string
	offlineFile := ""
	if item.SourceType != model.SourceLocal && a.downloader != nil {
		offlineFile = a.downloader.FindCompletedFile(item.SourceID, item.ID, ep.ID)
	}
	if offlineFile != "" {
		// 命中本地已下载文件时离线优先播放（零缓冲秒开，仍保留弹幕匹配与观看进度同步）
		a.playingOffline.Store(true)
		target = offlineFile
		if localSubs := downloader.FindCompanionSubtitles(offlineFile); len(localSubs) > 0 {
			subs = append(localSubs, subs...)
		}
		log.Printf("[AniKino] 命中本地已下载文件，离线优先播放：%s", offlineFile)
	} else {
		a.playingOffline.Store(false)
		if item.SourceType != model.SourceLocal || target == "" {
			target = ep.StreamURL
			// 若播放源支持按需动态解析播放直链（如插件源飞牛/极空间/夸克/IPTV），优先命中详情页预热缓存
			if _, ok := a.registry.AsMediaResolve(item.SourceType); ok && playSrc.ID != "" {
				rCtx, rCancel := context.WithTimeout(context.Background(), 15*time.Second)
				resolved, rErr := a.resolveStreamCached(rCtx, playSrc, item.ID, ep.ID)
				rCancel()
				if rErr == nil && resolved != nil && strings.TrimSpace(resolved.URL) != "" {
					target = resolved.URL
					if len(resolved.Headers) > 0 {
						ep.StreamHeaders = resolved.Headers
					}
					if len(resolved.Subtitles) > 0 {
						ep.Subtitles = resolved.Subtitles
						subs = append([]model.SubtitleTrack(nil), ep.Subtitles...)
					}
				} else if rErr != nil && target == "" {
					return rErr
				}
			}
		} else if strings.EqualFold(filepath.Ext(target), ".strm") {
			resolved, resolveErr := local.ResolveSTRMTarget(target)
			if resolveErr != nil {
				return resolveErr
			}
			target = resolved
		} else if strings.EqualFold(filepath.Ext(target), ".iso") && a.stream != nil {
			// 本地蓝光 ISO 经由本机 UDF 2.50 / MPLS 拼接流提供给 libmpv
			target = a.stream.BlurayISOURL(target)
		}
		if len(ep.StreamHeaders) > 0 && a.stream != nil && (strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://")) {
			conns := cfg.MultiThreadConns
			if !cfg.MultiThreadStream || conns <= 0 {
				conns = 2
			}
			target = a.stream.RegisterRangeProxyWithHeaders(target, conns, playSrc, ep.StreamHeaders)
			mpvHTTPProxy = ""
		} else {
			target, mpvHTTPProxy = a.resolvePlayTargetAndProxy(target, cfg, playSrc)
		}
		// 若走了本地 Range 预读代理，立刻后台并发拉取前 256 KiB 首块，与 libmpv 初始化及原生视图挂载并行
		if a.stream != nil && strings.Contains(target, "/stream/proxy-range?id=") {
			go a.stream.WarmupRangeProxy(target)
		}
	}
	if offlineFile != "" && strings.EqualFold(filepath.Ext(target), ".iso") && a.stream != nil {
		target = a.stream.BlurayISOURL(target)
	}

	title := item.Title
	if ep.EpisodeTitle != "" && ep.EpisodeTitle != item.Title {
		title = fmt.Sprintf("%s · %s", item.Title, ep.EpisodeTitle)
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

		if a.hasRemoteHistory(item.SourceType) && playSrc.ID != "" {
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
				} else if rp, ok := a.registry.AsReporter(srcCopy.Type); ok {
					if err := rp.ReportProgress(ctx, srcCopy, epID, p, durSec, false); err != nil {
						log.Printf("[AniKino] %s 周期进度上报失败：%v", srcCopy.Type, err)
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
			a.curDmAPIURL = ""
			a.curDmAPIKey = ""
			a.curDmAPIEp = 0
			a.curDmOffset = 0
			a.dmMu.Unlock()
			// 本地/ANI-RSS 源异步记录本机观看记录，避免 SQLite 写盘阻塞起播主链路；远端源异步建立服务端播放会话
			if !a.hasRemoteHistory(item.SourceType) {
				snap := makeHistorySnapshot(startSec, ep.DurationSec, false)
				go func() {
					_ = a.store.UpsertWatchHistory(snap)
				}()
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
			go a.setNowPlayingMeta(npTitle, npArtist, npAlbum, artURL, item.SourceID, item.ID, prevID, nextID, presetID)
		},
		Title:            title,
		SourceID:         item.SourceID,
		ItemID:           item.ID,
		EpisodeID:        ep.ID,
		TargetURL:        target,
		HTTPProxy:        mpvHTTPProxy,
		Subtitles:        subs,
		Markers:          ep.Markers,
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
				if a.hasRemoteHistory(item.SourceType) && playSrc.ID != "" {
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
						} else if rp, ok := a.registry.AsReporter(srcCopy.Type); ok {
							if err := rp.ReportStopped(ctx, srcCopy, epID, posSec, durSec, completed); err != nil {
								log.Printf("[AniKino] %s 结束上报失败：%v", srcCopy.Type, err)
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
			// 播完（自然结束或进度 >= 85%）且开启 Bangumi 自动点格子时，异步同步进度（支持回退复用 Bangumi 刮削插件 Token）
			if completed && cfg.BangumiAutoSync {
				if bgmTok := a.effectiveBangumiToken(cfg); bgmTok != "" {
					go func(tok, t, ot string, epNum float64) {
						ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
						defer cancel()
						if msg, err := a.bangumi.SyncEpisodeWatched(ctx, tok, t, ot, epNum); err == nil {
							log.Printf("[AniKino] %s", msg)
						} else {
							log.Printf("[AniKino] Bangumi 自动点格子失败：%v", err)
						}
					}(bgmTok, item.Title, item.OriginalTitle, ep.Episode)
				}
			}
			// 单集正常播完且开启自动连播时，自动衔接下一集（含跨季衔接）
			if naturalEnd && cfg.AutoPlayNext && nextAutoEp != nil {
				go func(nextID string) {
					if err := a.playEpisode(seq, item.SourceID, item.ID, nextID, presetID, -1); err != nil && !errors.Is(err, context.Canceled) {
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

		// 弹幕库权限判定、本地 XML 解析与在线弹幕拉取全部移至后台异步执行，彻底不阻塞视频开播
		if !cfg.DanmakuEnabled {
			a.setDMStatus(autoDM, "disabled")
		} else {
			epCopy := *ep
			itemCopy := item
			cfgCopy := cfg
			srcCopy := playSrc
			go func() {
				if a.isDanmakuDisabledForItem(cfgCopy, srcCopy, itemCopy) {
					a.setDMStatus(autoDM, "disabled")
					return
				}

				// 1. 优先尝试解析本地同名 XML 弹幕
				if epCopy.DanmakuPath != "" {
					if parsed, dmErr := danmaku.ParseXMLFile(epCopy.DanmakuPath); dmErr == nil && len(parsed) > 0 {
						_ = a.applyDM(autoDM, parsed, epCopy.DanmakuPath, "", "", 0, false, 0)
						return
					}
				}

				if !cfgCopy.DanmakuAPIEnabled {
					return
				}

				// 2. 在线弹幕：先查最新同季锚点与预加载缓存，未命中再后台拉取
				anchor, hasAnchor := a.lookupDanmakuAnchor(itemCopy.SourceID, itemCopy.ID, epCopy.Season)
				derivedID, canDerive := int64(0), false
				if hasAnchor {
					derivedID, canDerive = deriveAnchorEpisodeID(anchor, epCopy.Season, epCopy.Episode, curEpIndex)
				}
				if cached, hit := a.takePrefetchedDanmaku(itemCopy.SourceID, itemCopy.ID, epCopy.ID, anchor, hasAnchor, derivedID, canDerive); hit {
					_ = a.applyDM(autoDM, cached.Comments, "", cached.SourceURL, cached.APIKey, cached.MatchedEpID, cached.Manual, 0)
					return
				}

				apiSources := collectEnabledDanmakuSources(cfgCopy)
				if len(apiSources) == 0 && !canDerive {
					return
				}
				query := buildDanmakuFetchQuery(itemCopy, epCopy)
				dmTimeout := danmakuAPITimeout(cfgCopy)
				a.setDMStatus(autoDM, "loading")

				// 2a. 若同季曾手动选中或成功匹配过弹幕，利用 epid 连续特性直接按偏移推导拉取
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

				// 2b. 推导未命中或无锚点时，回退至所有已启用弹幕源自动匹配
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

// StopPlayback 停止当前播放并卸载主窗口底层视频层，同时释放预读分片内存缓存。
func (a *App) StopPlayback() {
	a.playingOffline.Store(false)
	a.clearNowPlaying()
	if err := a.player.Stop(); err != nil {
		log.Printf("[AniKino] 停止播放失败：%v", err)
	}
	if a.stream != nil {
		a.stream.ClearProxySessions()
	}
	a.resumeDownloadsAfterPlayback()
}

// GetPlaybackState 返回当前实时播放状态（进度、缓冲、音轨、字幕、章节、跳过片头/片尾信息）。
func (a *App) GetPlaybackState() model.PlayerPlaybackState {
	st := a.player.GetPlaybackState()
	st.Fullscreen = a.isFullscreen.Load()
	st.MiniMode = a.miniMode.Load()
	st.OfflineLocal = a.playingOffline.Load()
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

// PlayerSetPaused 显式设置暂停（true）或恢复播放（false），供 anikino://control/play 与 pause 幂等控制。
func (a *App) PlayerSetPaused(paused bool) error {
	val := "no"
	if paused {
		val = "yes"
	}
	err := a.player.SetProperty("pause", val)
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

// queuePlayerSettingsPatch 将高频播放控制滑块（音量、静音、字幕样式、画质参数）合并防抖 400ms 后串行落库，
// 避免拖动滑块时高频读写 SQLite 与并发 goroutine 读-改-写竞态。
func (a *App) queuePlayerSettingsPatch(mutate func()) {
	a.settingsPatchMu.Lock()
	mutate()
	if a.settingsPatchTimer != nil {
		a.settingsPatchTimer.Stop()
	}
	a.settingsPatchTimer = time.AfterFunc(400*time.Millisecond, a.flushPlayerSettingsPatch)
	a.settingsPatchMu.Unlock()
}

func (a *App) flushPlayerSettingsPatch() {
	a.settingsPatchMu.Lock()
	if a.settingsPatchTimer != nil {
		a.settingsPatchTimer.Stop()
		a.settingsPatchTimer = nil
	}
	vol := a.pendingVol
	muted := a.pendingMuted
	subStyle := a.pendingSubStyle
	videoOpts := a.pendingVideoOpts
	a.pendingVol = nil
	a.pendingMuted = nil
	a.pendingSubStyle = nil
	a.pendingVideoOpts = nil
	a.settingsPatchMu.Unlock()

	if vol == nil && muted == nil && subStyle == nil && videoOpts == nil {
		return
	}
	if a.store == nil {
		return
	}
	cfg, err := a.store.GetSettings()
	if err != nil {
		return
	}
	changed := false
	if vol != nil && cfg.RememberVolume {
		cfg.LastVolume = *vol
		changed = true
	}
	if muted != nil && cfg.RememberVolume {
		cfg.LastMuted = *muted
		changed = true
	}
	if subStyle != nil {
		cfg.SubScale = subStyle.SubScale
		cfg.SubPos = subStyle.SubPos
		cfg.SubASSOverride = subStyle.SubASSOverride
		cfg.SubUseMargins = subStyle.SubUseMargins
		changed = true
	}
	if videoOpts != nil {
		cfg.Anime4KMode = videoOpts.Anime4KMode
		cfg.Deband = videoOpts.Deband
		cfg.HDRToneMapping = videoOpts.HDRToneMapping
		cfg.HighQualityScale = videoOpts.HighQualityScale
		cfg.HwdecMode = videoOpts.HwdecMode
		cfg.Interpolation = videoOpts.Interpolation
		cfg.ICCProfileAuto = videoOpts.ICCProfileAuto
		cfg.AspectMode = videoOpts.AspectMode
		cfg.VideoBrightness = videoOpts.VideoBrightness
		cfg.VideoContrast = videoOpts.VideoContrast
		cfg.VideoSaturation = videoOpts.VideoSaturation
		cfg.VideoGamma = videoOpts.VideoGamma
		changed = true
	}
	if changed {
		_ = a.store.SaveSettings(cfg)
	}
}

// PlayerSetVolume 设置音量（0 ~ 150），若开启记忆音量则自动防抖保存。
func (a *App) PlayerSetVolume(vol int) error {
	if vol < 0 {
		vol = 0
	}
	if err := a.player.SetProperty("volume", fmt.Sprintf("%d", vol)); err != nil {
		return err
	}
	v := vol
	a.queuePlayerSettingsPatch(func() {
		a.pendingVol = &v
	})
	return nil
}

// PlayerToggleMute 切换静音，若开启记忆音量则同步防抖记录静音状态。
func (a *App) PlayerToggleMute() error {
	if err := a.player.Command("cycle mute"); err != nil {
		return err
	}
	go func() {
		st := a.player.GetPlaybackState()
		m := st.Muted
		a.queuePlayerSettingsPatch(func() {
			a.pendingMuted = &m
		})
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

// PlayerSetSubtitleStyle 播放中实时热调整字幕缩放、垂直位置、ASS 覆盖与黑边显示，并防抖持久化。
func (a *App) PlayerSetSubtitleStyle(opts model.SubtitleStyleOptions) error {
	if err := a.player.ApplySubtitleStyleLive(opts); err != nil {
		return err
	}
	o := opts
	a.queuePlayerSettingsPatch(func() {
		a.pendingSubStyle = &o
	})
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

// CheckAISubtitleCapability 检测当前设备对 macOS 系统端侧模型（Apple FoundationModels）的可用状态。
func (a *App) CheckAISubtitleCapability() model.AISubtitleCapability {
	return subtitle.CheckAISubtitleCapability(a.paths.CacheDir)
}

// ListAISubtitleModels 从 OpenAI 官方或自定义中转站拉取可用模型列表，供设置页一键选择。
func (a *App) ListAISubtitleModels(baseURL, apiKey string) ([]string, error) {
	cfg, _ := a.store.GetSettings()
	proxyURL := ""
	if cfg.ProxyEnabled && strings.TrimSpace(cfg.ProxyURL) != "" {
		proxyURL = strings.TrimSpace(cfg.ProxyURL)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return subtitle.ListOpenAIModels(ctx, baseURL, apiKey, proxyURL)
}

// TestAISubtitleConfig 使用指定参数（支持测试尚未保存的表单值）试译一句日语台词，验证 AI 字幕配置是否可用。
func (a *App) TestAISubtitleConfig(provider, baseURL, apiKey, modelName, targetLang string) (string, error) {
	cfg, _ := a.store.GetSettings()
	proxyURL := ""
	if cfg.ProxyEnabled && strings.TrimSpace(cfg.ProxyURL) != "" {
		proxyURL = strings.TrimSpace(cfg.ProxyURL)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	return subtitle.TestTranslate(ctx, subtitle.TranslateConfig{
		Provider:      strings.TrimSpace(provider),
		BaseURL:       strings.TrimSpace(baseURL),
		APIKey:        strings.TrimSpace(apiKey),
		Model:         strings.TrimSpace(modelName),
		TargetLang:    strings.TrimSpace(targetLang),
		ProxyURL:      proxyURL,
		DownloadProxy: netproxy.EffectiveDownloadProxy(cfg),
		CacheDir:      a.paths.CacheDir,
	})
}

// PlayerGetAITranslateProgress 查询当前播放器 AI 字幕翻译的实时进度。
func (a *App) PlayerGetAITranslateProgress() model.AISubtitleTranslateProgress {
	a.aiSubMu.RLock()
	defer a.aiSubMu.RUnlock()
	return a.aiSubProg
}

// PlayerTranslateSubtitleAI 使用配置的 AI 翻译引擎（OpenAI 兼容 API 或 macOS 端侧模型）翻译当前外挂字幕并热挂载。
func (a *App) PlayerTranslateSubtitleAI() (string, error) {
	subPath := a.player.CurrentSubtitleFile()
	if subPath == "" {
		return "", errors.New("请先选中一条外挂字幕轨（内封字幕暂不支持直接 AI 翻译）")
	}

	a.aiSubMu.Lock()
	if a.aiSubProg.Running {
		a.aiSubMu.Unlock()
		return "", errors.New("已有字幕正在 AI 翻译中，请稍候")
	}
	a.aiSubProg = model.AISubtitleTranslateProgress{
		Running: true,
		Stage:   "正在准备 AI 翻译...",
	}
	a.aiSubMu.Unlock()

	defer func() {
		a.aiSubMu.Lock()
		a.aiSubProg.Running = false
		a.aiSubMu.Unlock()
	}()

	cfg, err := a.store.GetSettings()
	if err != nil {
		return "", err
	}
	proxyURL := ""
	if cfg.ProxyEnabled && strings.TrimSpace(cfg.ProxyURL) != "" {
		proxyURL = strings.TrimSpace(cfg.ProxyURL)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	outPath, err := subtitle.TranslateFile(ctx, subPath, subtitle.TranslateConfig{
		Provider:      cfg.AISubProvider,
		BaseURL:       cfg.AISubBaseURL,
		APIKey:        cfg.AISubAPIKey,
		Model:         cfg.AISubModel,
		TargetLang:    cfg.AISubTargetLang,
		Bilingual:     cfg.AISubBilingual,
		ProxyURL:      proxyURL,
		DownloadProxy: netproxy.EffectiveDownloadProxy(cfg),
		CacheDir:      a.paths.CacheDir,
	}, func(done, total int, stage string) {
		pct := 0
		if total > 0 {
			pct = done * 100 / total
			if pct > 100 {
				pct = 100
			}
		}
		a.aiSubMu.Lock()
		a.aiSubProg = model.AISubtitleTranslateProgress{
			Running: true,
			Done:    done,
			Total:   total,
			Percent: pct,
			Stage:   stage,
		}
		a.aiSubMu.Unlock()
	})
	if err != nil {
		a.aiSubMu.Lock()
		a.aiSubProg.Error = err.Error()
		a.aiSubMu.Unlock()
		return "", err
	}

	if err := a.player.LoadExternalSubtitle(outPath); err != nil {
		return "", err
	}
	a.aiSubMu.Lock()
	a.aiSubProg = model.AISubtitleTranslateProgress{
		Running: false,
		Done:    1,
		Total:   1,
		Percent: 100,
		Stage:   "翻译完成并已加载",
	}
	a.aiSubMu.Unlock()
	return filepath.Base(outPath), nil
}

func (a *App) allOnlineSubtitleProviders() []subtitle.OnlineProvider {
	list := []subtitle.OnlineProvider{subtitle.NewXunleiProvider()}
	if a.plugins != nil {
		for _, p := range a.plugins.ListEnabledSubtitleProviders() {
			list = append(list, p)
		}
	}
	return list
}

// ListOnlineSubtitleProviders 返回内置迅雷字幕与所有已启用的在线字幕插件列表。
func (a *App) ListOnlineSubtitleProviders() []model.PluginSubtitleMeta {
	out := []model.PluginSubtitleMeta{
		{
			ID:          "xunlei",
			Name:        "迅雷字幕（内置）",
			Description: "免 API Key、国内直连，覆盖热门电影、美剧与番剧中文字幕",
			Builtin:     true,
		},
	}
	if a.plugins != nil {
		out = append(out, a.plugins.ListEnabledSubtitleMetas()...)
	}
	return out
}

// subtitleSearch 统一控制一次搜索内两批关键词及所有字幕源的生命周期。
type subtitleSearch struct {
	once               sync.Once
	language, proxyURL string
	providers          []subtitle.OnlineProvider
	ctx                context.Context
	cancel             context.CancelFunc
}

// BeginSubtitleSearch 创建有时限的搜索会话，页面异常退出也能自动释放。
func (a *App) BeginSubtitleSearch() string {
	id := newID()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	a.subtitleSearches.Store(id, &subtitleSearch{ctx: ctx, cancel: cancel})
	context.AfterFunc(ctx, func() { a.subtitleSearches.Delete(id) })
	return id
}

// CancelSubtitleSearch 仅中止指定会话，旧弹窗的清理不会打断下一次搜索。
func (a *App) CancelSubtitleSearch(id string) {
	if value, ok := a.subtitleSearches.LoadAndDelete(id); ok {
		value.(*subtitleSearch).cancel()
	}
}

// SearchSubtitleTerm 查询单个关键词，已取消的会话不允许启动新请求。
func (a *App) SearchSubtitleTerm(id, providerID, query string, season int, episode float64, tmdbID int, mediaType string) ([]model.OnlineSubtitleItem, error) {
	value, ok := a.subtitleSearches.Load(id)
	if !ok {
		return nil, context.Canceled
	}
	session := value.(*subtitleSearch)
	parent := session.ctx
	if err := parent.Err(); err != nil {
		return nil, err
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return []model.OnlineSubtitleItem{}, nil
	}
	// 同一会话首个有效请求创建快照，并发关键词共享配置和来源列表。
	session.once.Do(func() {
		cfg, _ := a.store.GetSettings()
		session.language = cfg.TMDBLanguage
		if cfg.ProxyEnabled {
			session.proxyURL = strings.TrimSpace(cfg.ProxyURL)
		}
		session.providers = a.allOnlineSubtitleProviders()
	})
	req := subtitle.OnlineSearchRequest{
		Query:     q,
		Season:    season,
		Episode:   episode,
		TMDBID:    tmdbID,
		MediaType: mediaType,
		Language:  session.language,
		ProxyURL:  session.proxyURL,
	}

	providers := session.providers
	pid := strings.TrimSpace(providerID)
	if pid != "" {
		for _, p := range providers {
			if p.ID() == pid {
				ctx, cancel := context.WithTimeout(parent, 20*time.Second)
				defer cancel()
				return p.Search(ctx, req)
			}
		}
		return nil, errors.New("指定的在线字幕源不可用或未启用")
	}

	// 聚合搜索：并发查询所有已启用字幕源，单源失败不影响其他源返回
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()

	results := make([][]model.OnlineSubtitleItem, len(providers))
	errs := make([]error, len(providers))
	var wg sync.WaitGroup
	for i, p := range providers {
		wg.Add(1)
		go func(idx int, prov subtitle.OnlineProvider) {
			defer wg.Done()
			items, err := prov.Search(ctx, req)
			results[idx] = items
			errs[idx] = err
		}(i, p)
	}
	wg.Wait()

	merged := make([]model.OnlineSubtitleItem, 0, 32)
	var firstErr error
	for i := range results {
		if errs[i] != nil && firstErr == nil {
			firstErr = errs[i]
		}
		merged = append(merged, results[i]...)
	}
	if len(merged) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return merged, nil
}

// PlayerDownloadAndLoadSubtitle 下载（并自动解压 ZIP）选中的在线字幕文件，立即热挂载到当前播放器。
func (a *App) PlayerDownloadAndLoadSubtitle(item model.OnlineSubtitleItem) (string, error) {
	cfg, _ := a.store.GetSettings()
	proxyURL := ""
	if cfg.ProxyEnabled && strings.TrimSpace(cfg.ProxyURL) != "" {
		proxyURL = strings.TrimSpace(cfg.ProxyURL)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	dlURL := strings.TrimSpace(item.DownloadURL)
	headers := item.Headers
	if dlURL == "" {
		var prov subtitle.OnlineProvider
		for _, p := range a.allOnlineSubtitleProviders() {
			if p.ID() == item.ProviderID {
				prov = p
				break
			}
		}
		if prov == nil {
			return "", errors.New("未找到对应的在线字幕源")
		}
		var err error
		dlURL, headers, err = prov.ResolveDownload(ctx, item, proxyURL)
		if err != nil {
			return "", err
		}
	}

	outPath, err := subtitle.DownloadOnlineSubtitle(ctx, dlURL, headers, item.Format, a.paths.CacheDir, proxyURL)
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

// effectiveBangumiToken 返回生效的 Bangumi Token：优先使用全局设置，留空时自动回退复用 Bangumi 刮削插件配置。
func (a *App) effectiveBangumiToken(cfg model.AppSettings) string {
	if tok := strings.TrimSpace(cfg.BangumiToken); tok != "" {
		return tok
	}
	if a.plugins != nil {
		if pcfg, err := a.plugins.GetPluginConfig("ani-kino-plugin-bangumi"); err == nil {
			if tok := strings.TrimSpace(pcfg["accessToken"]); tok != "" {
				return tok
			}
		}
	}
	return ""
}

// SyncBangumiEpisode 手动将指定番剧的某一集同步到 Bangumi 标记为「看过」。
func (a *App) SyncBangumiEpisode(title, originalTitle string, episode float64) (string, error) {
	cfg, err := a.GetSettings()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return a.bangumi.SyncEpisodeWatched(ctx, a.effectiveBangumiToken(cfg), title, originalTitle, episode)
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
	results := make([][]model.DanmakuSearchEpisode, len(sources))
	var wg sync.WaitGroup
	for idx, src := range sources {
		i, s := idx, src
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), dmTimeout)
			defer cancel()
			cli := danmaku.NewClientWithTimeout(s.URL, s.APIKey, dmTimeout)
			if list, err := cli.SearchEpisodes(ctx, s.Name, keyword); err == nil {
				results[i] = list
			}
		}()
	}
	wg.Wait()
	out := make([]model.DanmakuSearchEpisode, 0, 32)
	for _, batch := range results {
		if len(batch) > 0 {
			out = append(out, batch...)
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

	results := make([][]model.MediaItem, len(targets))
	var wg sync.WaitGroup
	for idx, src := range targets {
		sp, ok := a.registry.AsSearch(src.Type)
		if !ok {
			continue
		}
		i, s, provider := idx, src, sp
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if found, err := provider.SearchItems(ctx, s, keyword); err == nil {
				results[i] = found
			}
		}()
	}
	wg.Wait()

	out := make([]model.MediaItem, 0)
	seen := map[string]bool{}
	for _, found := range results {
		for _, it := range found {
			k := it.SourceID + ":" + it.ID
			if !seen[k] {
				seen[k] = true
				out = append(out, it)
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

// PlayerSetVideoOptions 播放中实时热切换独立画质、色彩、比例与解码开关，并防抖保存为全局默认设置。
func (a *App) PlayerSetVideoOptions(opts model.VideoQualityOptions) error {
	if err := a.player.ApplyVideoOptionsLive(opts); err != nil {
		return err
	}
	o := opts
	a.queuePlayerSettingsPatch(func() {
		a.pendingVideoOpts = &o
	})
	return nil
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

// isDanmakuDisabledForItem 判断指定作品所属媒体库是否被用户加入了「禁用自动弹幕」列表。
// 当用户未禁用当前播放源的任何媒体库时直接 O(1) 返回 false，不产生任何网络请求。
func (a *App) isDanmakuDisabledForItem(cfg model.AppSettings, src model.MediaSource, item model.MediaItem) bool {
	if len(cfg.DanmakuDisabledShelves) == 0 || item.SourceID == "" {
		return false
	}
	prefix := item.SourceID + ":"
	disabledSet := make(map[string]bool)
	hasForSource := false
	for _, k := range cfg.DanmakuDisabledShelves {
		if strings.HasPrefix(k, prefix) {
			hasForSource = true
			disabledSet[k] = true
		}
	}
	if !hasForSource {
		return false
	}

	// 1. 本地 / 远程文件系统源：直接根据 DirPath 与 LocalPaths 离线算出 shelfID
	if isLocalIndexedSource(src.Type) {
		shelfID := resolveLocalShelfID(src, item.DirPath)
		return disabledSet[prefix+shelfID]
	}

	// 2. ANI-RSS 源：虚拟视图统一按 sourceId:all 开关
	if src.Type == model.SourceAniRSS {
		return disabledSet[prefix+"all"]
	}

	// 3. Plex 源：详情已自带 LibraryID（librarySectionID）
	if src.Type == model.SourcePlex {
		if item.LibraryID != "" {
			return disabledSet[prefix+item.LibraryID]
		}
		return false
	}

	// 4. Emby / Jellyfin 源：先查内存缓存，未命中再查一次 /Items/{id}/Ancestors 并缓存
	if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
		if item.LibraryID != "" {
			return disabledSet[prefix+item.LibraryID]
		}
		cacheKey := prefix + item.ID
		a.itemLibMu.RLock()
		libID, cached := a.itemLibCache[cacheKey]
		a.itemLibMu.RUnlock()
		if !cached && a.emby != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			fetched, err := a.emby.GetItemLibraryID(ctx, src, item.ID)
			cancel()
			if err == nil && fetched != "" {
				libID = fetched
				a.itemLibMu.Lock()
				if a.itemLibCache == nil {
					a.itemLibCache = make(map[string]string)
				}
				a.itemLibCache[cacheKey] = libID
				a.itemLibMu.Unlock()
			}
		}
		if libID != "" {
			return disabledSet[prefix+libID]
		}
	}
	return false
}

// resolveLocalShelfID 根据本地或远程文件系统源的根目录列表计算作品归属的媒体库货架 ID。
func resolveLocalShelfID(src model.MediaSource, dirPath string) string {
	if len(src.LocalPaths) == 0 {
		return fmt.Sprintf("local-dir:%s:all", src.ID)
	}
	idx := matchLocalRootIndex(dirPath, src.LocalPaths)
	if idx >= 0 {
		return fmt.Sprintf("local-dir:%s:%d", src.ID, idx)
	}
	return fmt.Sprintf("local-dir:%s:other", src.ID)
}

// OpenExternalURL 使用系统协议唤起外部播放器或打开链接。
func (a *App) OpenExternalURL(targetURL string) error {
	return mygo.Shell.OpenExternal(targetURL)
}

// ---- 全局设置与工具 ----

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

	// 若开启了在线弹幕且当前库未禁用弹幕、下一集无本地 XML，提前拉取结构化弹幕到内存缓存供 Canvas 引擎切集秒开复用
	if cfg.DanmakuEnabled && cfg.DanmakuAPIEnabled && nextEp.DanmakuPath == "" && !a.isDanmakuDisabledForItem(cfg, src, item) {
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
