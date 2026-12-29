package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/danmaku"
	"github.com/wushuo894/ani-kino/internal/downloader"
	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/player"
	"github.com/wushuo894/ani-kino/internal/source/local"
	"github.com/wushuo894/ani-kino/internal/source/plex"
	"github.com/wushuo894/ani-kino/internal/sysinfo"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// GetSystemUsage 按需采样当前主机的实时 CPU 与 GPU 利用率（供播放器统计浮层按 2 秒周期轮询，关闭面板时零开销）。
func (a *App) GetSystemUsage() model.SystemUsage {
	snap := sysinfo.SampleUsage()
	return model.SystemUsage{
		CPUPercent: snap.CPUPercent,
		GPUPercent: snap.GPUPercent,
	}
}

// GetPlayerStatus 返回首选和实际播放内核、资源状态与主机硬件环境信息。
func (a *App) GetPlayerStatus() model.PlayerRuntimeStatus {
	cfg, _ := a.store.GetSettings()
	st := a.player.Status(cfg.LibmpvPath)
	st.PreferredEngine = player.PreferredEngine(cfg.PlaybackEngine)
	sys := sysinfo.Detect()
	st.Platform = sys.Platform
	st.CPU = sys.CPU
	st.GPU = sys.GPU
	st.Memory = sys.Memory
	return st
}

// DownloadPlayerAssets 一键下载内置 libmpv 内核、FFmpeg 媒体组件、Anime4K 超分着色器与兜底字体。
func (a *App) DownloadPlayerAssets() error {
	return a.runPlayerAssetDownload(true, true)
}

// DownloadPlayerAVAssets 专为 AVPlayer 一键下载 FFmpeg/ffprobe 媒体组件与思源黑体兜底字体。
func (a *App) DownloadPlayerAVAssets() error {
	return a.runPlayerAssetDownload(false, false)
}

// DownloadPlayerAVLibass 专为 AVPlayer 一键补全 libass（ASS 字幕引擎）、FFmpeg 与兜底字体，不下载 Anime4K 着色器。
func (a *App) DownloadPlayerAVLibass() error {
	return a.runPlayerAssetDownload(true, false)
}

func (a *App) runPlayerAssetDownload(includeMPV, includeShaders bool) error {
	cfg, _ := a.store.GetSettings()
	var err error
	switch {
	case includeMPV && includeShaders:
		err = a.player.DownloadAssets()
	case includeMPV:
		err = a.player.DownloadAVLibass()
	default:
		err = a.player.DownloadAVPlayerAssets()
	}
	if err != nil {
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
						a.sendSystemNotification("asset-download", "download", "播放组件下载完成", "", "播放内核与媒体组件已准备就绪")
					}
					return
				}
			}
		}
	}(cfg.LibmpvPath)
	return nil
}

// ImportPlayerFFmpeg 弹出文件选择器，将用户手动下载的 FFmpeg / ffprobe 压缩包或可执行文件导入至内置目录。
func (a *App) ImportPlayerFFmpeg() (string, error) {
	entries, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:     "选择 FFmpeg / ffprobe 压缩包或可执行文件（可多选）",
		Directory: false,
		Multiple:  true,
		Filters: []mygo.FileFilter{
			{Name: "FFmpeg 压缩包或可执行文件", Extensions: []string{"zip", "exe", "*"}},
		},
	})
	if err != nil || len(entries) == 0 {
		return "", nil
	}
	if err := player.ImportFFmpeg(entries, a.paths.RuntimeDir); err != nil {
		return "", err
	}
	return player.FindFFmpegBinary(), nil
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

// PlayEpisode 在主窗口内使用当前选定的内核播放指定剧集。
func (a *App) PlayEpisode(sourceID, itemID, episodeID, presetID string) error {
	go a.pauseDownloadsForPlayback()
	return a.playEpisode(a.player.BeginPlayback(), sourceID, itemID, episodeID, presetID, -1)
}

// PlayEpisodeWithTracks 从详情页起播指定分集，并应用用户为该版本选中的音频和字幕。
func (a *App) PlayEpisodeWithTracks(sourceID, itemID, episodeID, presetID string, startSec float64, selection model.PlaybackTrackSelection) error {
	go a.pauseDownloadsForPlayback()
	return a.playEpisodeWithRecovery(a.player.BeginPlayback(), sourceID, itemID, episodeID, presetID, startSec, true, false, &selection)
}

// PlayEpisodeAt 从指定起始秒数起播剧集（startSec < 0 表示按默认历史续播点起播；供时间点分享链接使用）。
func (a *App) PlayEpisodeAt(sourceID, itemID, episodeID, presetID string, startSec float64) error {
	go a.pauseDownloadsForPlayback()
	return a.playEpisode(a.player.BeginPlayback(), sourceID, itemID, episodeID, presetID, startSec)
}

const resolveStreamCacheTTL = 30 * time.Second

// streamKey 按源、作品和剧集隔离缓存，避免标识中含分隔符时发生冲突。
type streamKey struct {
	source, item, episode string
	line, endpoint        string
	skipTLS               bool
}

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
	resolved, _, err := a.resolveStreamWithCacheStatus(ctx, src, itemID, episodeID)
	return resolved, err
}

// episodeFormatHint 结合服务端扩展名、文件名与目标地址推断媒体容器提示。
func episodeFormatHint(target string, ep model.EpisodeItem) string {
	container := strings.ToLower(strings.Trim(strings.TrimSpace(ep.ExtName), "."))
	filename := ep.FileName
	switch container {
	case "matroska":
		filename = ".mkv"
	case "mkv", "mp4", "mov", "m4v", "m3u8", "mpd", "iso", "webm", "avi", "flv", "wmv", "rmvb", "ts", "m2ts":
		filename = "." + container
	}
	return player.TargetFormatHint(target, filename)
}

// resolvePlayTarget 让远端 HTTP 播放经 Go 回源，使每次请求和重定向都遵循全局代理策略，
// 并为 AVPlayer 远端 MKV 提供持久 Keep-Alive 连接池与首尾元数据块内存缓存加速起播和 Seek。
func (a *App) resolvePlayTarget(target, formatHint string, cfg model.AppSettings, src model.MediaSource, headers map[string]string) string {
	if a.stream == nil || (!strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://")) {
		return target
	}
	// 远程文件系统已有本地流入口，沿用各自的回源传输。
	if isRemoteFSSource(src.Type) {
		return target
	}
	if cfg.MultiThreadStream {
		return a.stream.RegisterRangeProxyWithHeaders(target, cfg.MultiThreadConns, src, headers)
	}
	skipTLS := src.SkipTLSVerifyForActiveLine()
	isAVPlayerMKV := player.PreferredEngine(cfg.PlaybackEngine) == model.PlaybackEngineAVPlayer &&
		strings.EqualFold(player.TargetFormatHint(target, formatHint), ".mkv")
	if cfg.ProxyEnabled || skipTLS || len(headers) != 0 || isAVPlayerMKV {
		return a.stream.RegisterRangeProxyWithHeaders(target, 1, src, headers)
	}
	return target
}

// proxyPlaybackSubtitles 让两个内核共享远程文件入口和应用代理。
func (a *App) proxyPlaybackSubtitles(subs []model.SubtitleTrack, cfg model.AppSettings, src model.MediaSource) []model.SubtitleTrack {
	subs = player.CoalesceVobSubTracks(subs)
	if a.stream == nil {
		return subs
	}
	skipTLS := src.SkipTLSVerifyForActiveLine()
	for i := range subs {
		// 远程文件系统路径优先转换成播放器可访问的本机 HTTP 地址。
		if mediafs.IsRemotePath(subs[i].FilePath) {
			if subs[i].Format == "" {
				subs[i].Format = strings.TrimPrefix(filepath.Ext(subs[i].FilePath), ".")
			}
			subs[i].URL = a.stream.ProxySubtitleURL(a.stream.FileURL(subs[i].FilePath), skipTLS)
			subs[i].FilePath = ""
		}
		if subs[i].FilePath == "" && (cfg.ProxyEnabled || skipTLS) {
			subs[i].URL = a.stream.ProxySubtitleURL(subs[i].URL, skipTLS)
		}
		if mediafs.IsRemotePath(subs[i].CompanionURL) {
			subs[i].CompanionURL = a.stream.ProxySubtitleURL(a.stream.FileURL(subs[i].CompanionURL), skipTLS)
		} else if cfg.ProxyEnabled || skipTLS {
			subs[i].CompanionURL = a.stream.ProxySubtitleURL(subs[i].CompanionURL, skipTLS)
		}
	}
	return subs
}

// resolveStreamWithCacheStatus 报告使用缓存、等待已有请求或发起新解析。
func (a *App) resolveStreamWithCacheStatus(ctx context.Context, src model.MediaSource, itemID, episodeID string) (*model.ResolvedStream, string, error) {
	mp, ok := a.registry.AsMediaResolve(src.Type)
	if !ok {
		return nil, "unsupported", nil
	}
	skipTLS := src.SkipTLSVerifyForActiveLine()
	key := streamKey{source: src.ID, item: itemID, episode: episodeID,
		line: src.ActiveLineID, endpoint: src.URL, skipTLS: skipTLS}
	a.resolveCacheMu.Lock()
	if entry, hit := a.resolveCache[key]; hit && time.Now().Before(entry.expiresAt) {
		a.resolveCacheMu.Unlock()
		return &entry.stream, "hit", nil
	}
	f := a.resolveFlights[key]
	cache := "shared"
	if f == nil {
		cache = "miss"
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
		return nil, cache, ctx.Err()
	case <-f.done:
		if f.stream == nil {
			return nil, cache, f.err
		}
		result := *f.stream
		return &result, cache, f.err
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

// PlayDownloadedEpisodeAt 在保留作品身份和进度的情况下直接播放本地副本。
func (a *App) PlayDownloadedEpisodeAt(sourceID, itemID, episodeID, presetID string, startSec float64) error {
	go a.pauseDownloadsForPlayback()
	seq := a.player.BeginPlayback()
	return a.playEpisodeWithRecovery(seq, sourceID, itemID, episodeID, presetID, startSec, true, true, nil)
}

// emitPlaybackFailure 将适合显示的中断原因发送给当前播放页。
func (a *App) emitPlaybackFailure(notice model.PlaybackFailureNotice) {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		_ = playbackFailureEvent.Emit(w, notice)
	}
}

// playEpisode 自动连播复用原会话，防止迟到的请求覆盖用户的新选择。
func (a *App) playEpisode(seq uint64, sourceID, itemID, episodeID, presetID string, overrideStartSec float64) error {
	return a.playEpisodeWithRecovery(seq, sourceID, itemID, episodeID, presetID, overrideStartSec, true, false, nil)
}

// playEpisodeWithRecovery 允许单次故障续播，避免多个入口反复中断时循环换线。
func (a *App) playEpisodeWithRecovery(seq uint64, sourceID, itemID, episodeID, presetID string, overrideStartSec float64, allowRecovery, downloadedOnly bool, selection *model.PlaybackTrackSelection) (playbackErr error) {
	if !a.player.IsCurrent(seq) {
		return context.Canceled
	}
	started := time.Now()
	stage := "detail"
	// 成功时由播放器注册实例并清除过渡态，避免误清下一次自动连播。
	defer func() {
		if playbackErr != nil {
			a.player.EndTransition(seq)
			if !errors.Is(playbackErr, context.Canceled) {
				log.Printf("[AniKino][Playback] startup_failed session=%d source=%q stage=%s elapsedMs=%d error=%s",
					seq, sourceID, stage, time.Since(started).Milliseconds(), netproxy.DiagnosticError(playbackErr))
			}
		}
	}()
	// 指定分集命中下载时直接从本地恢复进度，远端详情无须参与起播。
	var detail model.PlayDetail
	var offlineDetail bool
	if downloadedOnly || episodeID != "" && a.downloader != nil &&
		a.downloader.FindCompletedFile(sourceID, itemID, episodeID) != "" {
		detail, offlineDetail = a.downloadedPlayDetail(sourceID, itemID, episodeID)
	}
	if downloadedOnly && !offlineDetail {
		return errors.New("本地下载文件不存在或无法访问")
	}
	if offlineDetail && !downloadedOnly {
		// 片源已在本地，已有的完整详情可以提供分集顺序和标记。
		a.detailCacheMu.Lock()
		cached, ok := a.detailCache[playDetailCacheKey(sourceID, itemID)]
		a.detailCacheMu.Unlock()
		if ok && time.Now().Before(cached.expiresAt) && findEpisodeIndexInSlice(cached.detail.Episodes, episodeID) >= 0 {
			detail = clonePlayDetail(cached.detail)
		}
	}
	if !offlineDetail {
		var err error
		detail, err = a.getPlayDetailCached(sourceID, itemID, true)
		if err != nil {
			detail, offlineDetail = a.downloadedPlayDetail(sourceID, itemID, episodeID)
			if !offlineDetail {
				return err
			}
		}
	}
	// 若拉取详情期间用户又切到了更新的一集，直接放弃本次过时请求
	if !a.player.IsCurrent(seq) {
		return context.Canceled
	}
	stage = "episode"
	if episodeID == "" {
		episodeID = a.resumeDetail(clonePlayDetail(detail), sourceID, offlineDetail).LastEpisodeID
	}
	var ep *model.EpisodeItem
	for i := range detail.Episodes {
		if detail.Episodes[i].ID == episodeID {
			ep = &detail.Episodes[i]
			break
		}
	}
	if ep == nil && !offlineDetail && episodeID != "" && detail.EpisodeNextStart > 0 {
		src, err := a.store.GetSource(sourceID)
		if err != nil {
			return err
		}
		if src != nil {
			var title string
			if hist, _ := a.store.GetWatchHistoryEpisode(sourceID, itemID, episodeID); hist != nil {
				title = hist.EpisodeTitle
			}
			target, err := a.lookupPagedEpisode(*src, itemID, episodeID, title)
			if err != nil {
				return err
			}
			if target.ID != "" {
				ep = &target
			}
		}
	}
	if ep == nil && len(detail.Episodes) > 0 {
		ep = &detail.Episodes[0]
	}
	if ep == nil {
		return errors.New("未找到可播放的剧集")
	}
	// 版本缺失而回退到其他视频时，不套用原版本的轨道索引。
	if selection != nil && selection.EpisodeID != ep.ID {
		selection = nil
	}

	if !a.player.IsCurrent(seq) {
		return context.Canceled
	}
	item := detail.Item
	trackVersion := model.PlaybackTrackVersion{
		SourceID: item.SourceID, ItemID: item.ID, EpisodeID: ep.ID,
		FileSize: ep.FileSize, LastModify: ep.LastModify,
	}
	startTracks := selection
	if startTracks == nil {
		// 记忆失效或无法读取时，继续按全局语言偏好起播。
		startTracks, _ = a.store.GetPlaybackTrackSelection(trackVersion)
	}
	cfg, err := a.store.GetSettings()
	if err != nil {
		cfg = model.DefaultSettings()
	}
	if presetID == "" {
		presetID = "original"
	}

	var playSrc model.MediaSource
	if loadedSrc, srcErr := a.store.GetSource(item.SourceID); srcErr == nil && loadedSrc != nil {
		playSrc = *loadedSrc
	}
	reporter := a.playbackReporter(playSrc)
	var startSec float64
	switch {
	case overrideStartSec >= 0:
		startSec = overrideStartSec
	case reporter != nil:
		startSec = a.remotePlaybackStart(playSrc, *ep, offlineDetail)
	default:
		if hist, _ := a.store.GetWatchHistory(item.SourceID, item.ID); hist != nil && hist.EpisodeID == ep.ID {
			if !hist.Completed {
				startSec = hist.PositionSec
			}
		} else if !ep.Played && ep.PositionSec > 5 {
			startSec = ep.PositionSec
		}
	}
	subs := collectPlayableSubtitles(item.SourceType, detail.Episodes, *ep)

	stage = "resolve_target"
	target := ep.FilePath
	offlineFile := ""
	formatHint := ""
	if item.SourceType != model.SourceLocal && a.downloader != nil {
		offlineFile = a.downloader.FindCompletedFile(item.SourceID, item.ID, ep.ID)
	}
	if offlineDetail && offlineFile == "" {
		return errors.New("本地下载文件已移除")
	}
	if offlineFile != "" {
		// 命中本地已下载文件时离线优先播放（零缓冲秒开，仍保留弹幕匹配与观看进度同步）
		a.playingOffline.Store(true)
		target = offlineFile
		if localSubs := downloader.FindCompanionSubtitles(offlineFile); len(localSubs) > 0 {
			subs = append(localSubs, subs...)
		}
	} else {
		a.playingOffline.Store(false)
		if item.SourceType != model.SourceLocal || target == "" {
			target = ep.StreamURL
			// 若播放源支持按需动态解析播放直链（如插件源飞牛/极空间/夸克/IPTV），优先命中详情页预热缓存
			if _, ok := a.registry.AsMediaResolve(item.SourceType); ok && playSrc.ID != "" {
				rCtx, rCancel := context.WithTimeout(context.Background(), 15*time.Second)
				resolveStarted := time.Now()
				resolved, cache, rErr := a.resolveStreamWithCacheStatus(rCtx, playSrc, item.ID, ep.ID)
				rCancel()
				usable := rErr == nil && resolved != nil && strings.TrimSpace(resolved.URL) != ""
				log.Printf("[AniKino][Playback] resolve session=%d source=%q cache=%s usable=%t fallback=%t elapsedMs=%d error=%s",
					seq, sourceID, cache, usable, !usable && target != "", time.Since(resolveStarted).Milliseconds(), netproxy.DiagnosticError(rErr))
				if usable {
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
		// 带鉴权的文件接口常省略扩展名，优先保留服务端提供的媒体格式。
		formatHint = episodeFormatHint(target, *ep)
		target = a.resolvePlayTarget(target, formatHint, cfg, playSrc, ep.StreamHeaders)
		// 若走了本地 Range 预读代理，立刻后台并发拉取前 256 KiB 首块，与 libmpv 初始化及原生视图挂载并行
		if a.stream != nil && strings.Contains(target, "/stream/proxy-range?id=") {
			go a.stream.WarmupRangeProxy(target)
		}
	}
	if offlineFile != "" && strings.EqualFold(filepath.Ext(target), ".iso") && a.stream != nil {
		target = a.stream.BlurayISOURL(target)
	}

	subs = a.proxyPlaybackSubtitles(subs, cfg, playSrc)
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

	progress := a.newPlaybackProgress(playSrc, reporter, makeHistorySnapshot(startSec, ep.DurationSec, false))
	if offlineDetail {
		pending, _ := a.store.GetPlaybackCheckpoint(context.Background(), sourceID, progress.key)
		if pending != nil && pending.Account == playbackAccount(playSrc) {
			progress.base = pending.Base
		}
	} else if isRemoteHistorySource(playSrc.Type) {
		progress.base = &model.PlaybackBookmark{
			PositionSec: ep.PositionSec, Played: ep.Played, UpdatedAt: ep.PlaybackUpdatedAt,
		}
	}

	// 播放器保留最后位置，自动恢复用尽后让用户在原地选择重试方式。
	onStreamFailure := func(position float64) {
		defer a.player.EndTransition(seq)
		if !a.player.IsCurrent(seq) {
			return
		}
		if position <= 0 {
			position = startSec
		}
		message := "播放意外中断，请重试"
		if offlineFile != "" {
			message = "本地视频播放中断，请重试"
		}
		if allowRecovery && playSrc.AutoFailover && len(playSrc.Lines) > 1 && offlineFile == "" {
			checkCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			cause := a.verifyPlaybackLine(checkCtx, playSrc, itemID, ep.ID)
			cancel()
			if !a.player.IsCurrent(seq) {
				return
			}
			ok := a.recoverSourceLine(context.Background(), playSrc, cause, func(ctx context.Context, candidate model.MediaSource) error {
				if !a.player.IsCurrent(seq) {
					return context.Canceled
				}
				return a.verifyPlaybackLine(ctx, candidate, itemID, ep.ID)
			})
			log.Printf("[AniKino][Playback] recovery session=%d source=%q switched=%t error=%s",
				seq, sourceID, ok, netproxy.DiagnosticError(cause))
			if ok && a.player.IsCurrent(seq) {
				if err := a.playEpisodeWithRecovery(seq, sourceID, itemID, ep.ID, presetID, position, false, false, selection); err == nil {
					return
				} else {
					log.Printf("[AniKino][Playback] recovery_restart_failed session=%d source=%q error=%s",
						seq, sourceID, netproxy.DiagnosticError(err))
				}
			}
			if netproxy.IsConnectionFailure(cause) {
				message = "播放线路连接中断，暂未恢复"
			}
		}
		if a.player.IsCurrent(seq) && a.isSourceVisible(playSrc) {
			a.emitPlaybackFailure(model.PlaybackFailureNotice{
				SourceID: sourceID, ItemID: itemID, EpisodeID: ep.ID, PresetID: presetID, PositionSec: position,
				HasLocalCopy: offlineFile == "" && a.downloader != nil && a.downloader.FindCompletedFile(sourceID, itemID, ep.ID) != "",
				Message:      message,
			})
		}
	}
	var autoDM danmakuRequest
	var tailPrefetched atomic.Bool
	stage = "player"
	// 传给播放器的地址可能含签名，仅记录传输分类和准备耗时。
	log.Printf("[AniKino][Playback] target_ready session=%d source=%q type=%q offline=%t elapsedMs=%d",
		seq, sourceID, item.SourceType, offlineFile != "", time.Since(started).Milliseconds())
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
		SourceType:       item.SourceType,
		TargetURL:        target,
		FormatHint:       formatHint,
		Subtitles:        subs,
		TrackSelection:   startTracks,
		TrackVersion:     trackVersion,
		Markers:          ep.Markers,
		StartSec:         startSec,
		PresetID:         presetID,
		Settings:         cfg,
		WindowHandle:     a.mainWindowHandle(),
		WillAutoPlayNext: cfg.AutoPlayNext && nextAutoEp != nil,
		OnPlaybackSample: func(sample player.PlaybackSample) {
			a.syncNowPlayingState(false)
			progress.sample(sample)
			// 自动连播开启时，在本集进入最后 90 秒（片尾阶段）自动静默预热下一集直链、弹幕与 MKV 轨道头。
			if cfg.AutoPlayNext && !cfg.PrefetchNextEpisode && !downloadedOnly && nextAutoEp != nil &&
				sample.DurationSec > 120 && sample.PositionSec > 0 && sample.DurationSec-sample.PositionSec <= 90 {
				if tailPrefetched.CompareAndSwap(false, true) {
					nextCopy := *nextAutoEp
					itemCopy := item
					cfgCopy := cfg
					srcCopy := playSrc
					go a.prefetchNextEpisodeAsync(itemCopy, nextCopy, cfgCopy, srcCopy, 0)
				}
			}
		},
		OnStreamFailure: onStreamFailure,
		OnFinished: func(posSec, durSec float64, naturalEnd, streamFailed bool) {
			completed := progress.finish(posSec, durSec, naturalEnd, streamFailed)
			if completed {
				_, _ = a.store.IncrementCompletedEpisodes()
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
					if err := a.playEpisodeWithRecovery(seq, item.SourceID, item.ID, nextID, presetID, -1, true, downloadedOnly, nil); err != nil && !errors.Is(err, context.Canceled) {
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
		if cfg.PrefetchNextEpisode && !downloadedOnly {
			if nextEp := findNextEpisodeInSlice(allEpisodes, ep.ID); nextEp != nil {
				tailPrefetched.Store(true)
				nextCopy := *nextEp
				itemCopy := item
				cfgCopy := cfg
				srcCopy := playSrc
				go a.prefetchNextEpisodeAsync(itemCopy, nextCopy, cfgCopy, srcCopy, 8*time.Second)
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
						localMatch := model.DanmakuMatchInfo{
							SourceName:   "本地弹幕",
							EpisodeTitle: filepath.Base(epCopy.DanmakuPath),
							MatchMode:    "local",
						}
						_ = a.applyDM(autoDM, parsed, epCopy.DanmakuPath, "", "", 0, false, 0, localMatch)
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
					_ = a.applyDM(autoDM, cached.Comments, "", cached.SourceURL, cached.APIKey, cached.MatchedEpID, cached.Manual, 0, cached.Match)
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
						derivedMatch := model.DanmakuMatchInfo{
							SourceName:   anchor.SourceName,
							AnimeTitle:   anchor.AnimeTitle,
							EpisodeTitle: formatEpisodeLabel(epCopy),
							EpisodeID:    derivedID,
							MatchMode:    "derived",
						}
						if err := a.applyDM(autoDM, comments, "", anchor.SourceURL, anchor.APIKey, derivedID, anchor.Manual, 0, derivedMatch); err != nil {
							a.setDMStatus(autoDM, "empty")
						}
						return
					}
				}

				// 2b. 推导未命中或无锚点时，回退至所有已启用弹幕源自动匹配
				for _, src := range apiSources {
					ctx, cancel := context.WithTimeout(context.Background(), dmTimeout)
					cli := danmaku.NewClientWithTimeout(src.URL, src.APIKey, dmTimeout)
					comments, matched, err := cli.FetchCommentsWithMatch(ctx, query)
					cancel()
					if err == nil && len(comments) > 0 {
						matchInfo := model.DanmakuMatchInfo{
							SourceName:   strings.TrimSpace(src.Name),
							AnimeTitle:   matched.AnimeTitle,
							EpisodeTitle: matched.EpisodeTitle,
							EpisodeID:    matched.EpisodeID,
							MatchMode:    matched.MatchMode,
						}
						if err := a.applyDM(autoDM, comments, "", src.URL, src.APIKey, matched.EpisodeID, false, 0, matchInfo); err != nil {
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
	Match       model.DanmakuMatchInfo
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
	SourceName string
	SourceURL  string
	APIKey     string
	AnimeTitle string
	EpisodeID  int64
	Season     int
	Episode    float64
	EpIndex    int
	Manual     bool
}

func formatEpisodeLabel(ep model.EpisodeItem) string {
	if ep.Episode > 0 {
		num := fmt.Sprintf("%g", ep.Episode)
		if t := strings.TrimSpace(ep.EpisodeTitle); t != "" {
			return fmt.Sprintf("第%s集 %s", num, t)
		}
		return fmt.Sprintf("第%s集", num)
	}
	return strings.TrimSpace(ep.EpisodeTitle)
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
		Year:          item.Year,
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

// StopPlayback 停止播放并释放视频层。Windows 10 同步退出全屏后返回主窗口状态。
func (a *App) StopPlayback() *model.WindowFrameState {
	a.playingOffline.Store(false)
	a.clearNowPlaying()
	if err := a.player.Stop(); err != nil {
		log.Printf("[AniKino] 停止播放失败：%v", err)
	}
	a.waitForPlaybackProgress()
	if a.stream != nil {
		a.stream.ClearProxySessions()
	}
	a.resumeDownloadsAfterPlayback()
	// Windows 与 Linux 无边框全屏会移除窗口缩放边框（如 WS_THICKFRAME / GTK fullscreen），
	// 退出播放页时自动退出全屏，防止回到主界面后无法拖拽修改窗口大小。
	if runtime.GOOS != "darwin" {
		a.winMu.RLock()
		w := a.mainWin
		a.winMu.RUnlock()
		if w != nil && !w.IsDestroyed() {
			if usesWindowsWebViewCorners() {
				// 在返回浏览页前重新应用 HWND 裁剪，包括普通窗口进出播放器的情况。
				var frame model.WindowFrameState
				mygo.RunOnMain(func() {
					w.SetFullScreen(false)
					a.windowCornerClip.sync(w, true)
					frame = a.readWindowFrameState(w)
				})
				return &frame
			}
			if a.isFullscreen.Load() || w.IsFullScreen() {
				go w.SetFullScreen(false)
			}
		}
	}
	return nil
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
	err := a.player.TogglePause()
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
	err := a.player.SetPaused(paused)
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
	err := a.player.Seek(sec, false)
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
	err := a.player.Seek(delta, true)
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
		cfg.HDRMode = videoOpts.HDRMode
		cfg.HDRToneMapping = videoOpts.HDRToneMapping
		cfg.HDRTargetPeak = model.NormalizeHDRTargetPeak(videoOpts.HDRTargetPeak)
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
	v, err := a.player.SetVolume(vol)
	if err != nil {
		return err
	}
	a.queuePlayerSettingsPatch(func() {
		a.pendingVol = &v
	})
	return nil
}

// PlayerToggleMute 切换静音，若开启记忆音量则同步防抖记录静音状态。
func (a *App) PlayerToggleMute() error {
	muted, err := a.player.ToggleMute()
	if err != nil {
		return err
	}
	a.queuePlayerSettingsPatch(func() {
		a.pendingMuted = &muted
	})
	return nil
}

// PlayerSetSpeed 设置播放倍速（0.25x ~ 8.0x）。
func (a *App) PlayerSetSpeed(speed float64) error {
	if speed <= 0 {
		speed = 1.0
	} else if speed < 0.25 {
		speed = 0.25
	} else if speed > 8.0 {
		speed = 8.0
	}
	err := a.player.SetSpeed(speed)
	if err == nil {
		go func() {
			time.Sleep(80 * time.Millisecond)
			a.syncNowPlayingState(true)
		}()
	}
	return err
}

// GetPlaybackTrackPreview 按已保存的播放器设置计算详情页的轨道展示顺序。
func (a *App) GetPlaybackTrackPreview(tracks []model.MediaTrack) model.PlaybackTrackPreview {
	cfg, err := a.store.GetSettings()
	if err != nil {
		cfg = model.DefaultSettings()
	}
	return player.PreviewPlaybackTracks(tracks, cfg)
}

// GetPlaybackTrackSelection 读取当前视频版本的手动选轨记忆。
func (a *App) GetPlaybackTrackSelection(version model.PlaybackTrackVersion) (*model.PlaybackTrackSelection, error) {
	return a.store.GetPlaybackTrackSelection(version)
}

// SavePlaybackTrackChoice 保存详情页点选的轨道，nil 字幕表示关闭字幕。
func (a *App) SavePlaybackTrackChoice(version model.PlaybackTrackVersion, kind string, choice *model.PlaybackTrackChoice) error {
	return a.store.SavePlaybackTrackChoice(version, kind, choice)
}

// rememberPlayerTrack 仅在用户成功手动切轨后，保存当前有效视频的选择。
func (a *App) rememberPlayerTrack(kind string, trackID int) error {
	version, choice, err := a.player.SelectRememberedTrack(kind, trackID)
	if err != nil {
		return err
	}
	if version.SourceID == "" || version.ItemID == "" || version.EpisodeID == "" || (choice == nil && trackID > 0) {
		return nil
	}
	if err := a.store.SavePlaybackTrackChoice(version, kind, choice); err != nil {
		return fmt.Errorf("已切换轨道，但未能记住选择：%w", err)
	}
	return nil
}

// PlayerSetAudioTrack 切换并记住指定音轨。
func (a *App) PlayerSetAudioTrack(trackID int) error {
	return a.rememberPlayerTrack("audio", trackID)
}

// PlayerSetSubtitleTrack 切换并记住主字幕（<= 0 时关闭字幕）。
func (a *App) PlayerSetSubtitleTrack(trackID int) error {
	return a.rememberPlayerTrack("subtitle", trackID)
}

// GetPlayerSubtitleCues 读取 AVPlayer 当前所选外挂字幕的时间轴。
func (a *App) GetPlayerSubtitleCues(revision uint64) []model.PlayerSubtitleCue {
	return a.player.NativeSubtitleCues(revision)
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
	return a.player.AddSubDelay(delta)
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
	return a.player.ToggleABLoop()
}

// PlayerFrameStep 逐帧前进或逐帧后退一帧。
func (a *App) PlayerFrameStep(forward bool) error {
	return a.player.FrameStep(forward)
}

// PlayerTogglePiP 切换 macOS 原生 AVPlayer 画中画。
func (a *App) PlayerTogglePiP() (bool, error) {
	return a.player.TogglePiP()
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

// PlayerLoadLocalSubtitle 弹出文件选择器并临时挂载当前内核兼容的外挂字幕。
func (a *App) PlayerLoadLocalSubtitle() (string, error) {
	picked, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:     "选择本地字幕文件",
		Directory: false,
		Filters:   []mygo.FileFilter{{Name: "字幕文件", Extensions: model.SubtitleFileExtensions()}},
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
func (a *App) applyDM(req danmakuRequest, comments []danmaku.Comment, xml, src, key string, id int64, manual bool, offset float64, match model.DanmakuMatchInfo) error {
	a.dmMu.Lock()
	defer a.dmMu.Unlock()
	if req != a.dmRequest || req.token == nil {
		return context.Canceled
	}
	if match.EpisodeID <= 0 && id > 0 {
		match.EpisodeID = id
	}
	matchCopy := match
	nextVer := a.curDmVersion + 1
	if err := a.player.PublishDanmaku(req.token, len(comments), true, nextVer, &matchCopy); err != nil {
		return err
	}
	a.curDmVersion = nextVer
	a.curDmComments = comments
	a.curDmMatch = &matchCopy
	a.curDmXML, a.curDmAPIURL, a.curDmAPIKey, a.curDmAPIEp, a.curDmOffset = xml, src, key, id, offset
	if id > 0 {
		a.saveAnchorLocked(a.curDmSourceID, a.curDmItemID, danmakuAnchor{
			SourceName: matchCopy.SourceName,
			SourceURL:  src,
			APIKey:     key,
			AnimeTitle: matchCopy.AnimeTitle,
			EpisodeID:  id,
			Season:     a.curDmSeason,
			Episode:    a.curDmEpisode,
			EpIndex:    a.curDmEpIndex,
			Manual:     manual,
		})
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
	var matchCopy *model.DanmakuMatchInfo
	if a.curDmMatch != nil {
		cp := *a.curDmMatch
		matchCopy = &cp
	}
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
		Match:     matchCopy,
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
	localMatch := model.DanmakuMatchInfo{
		SourceName:   "本地弹幕",
		EpisodeTitle: filepath.Base(picked[0]),
		MatchMode:    "local",
	}
	if err := a.applyDM(req, comments, picked[0], "", "", 0, false, 0, localMatch); err != nil {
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
func (a *App) PlayerApplyRemoteDanmaku(sourceURL, apiKey string, episodeID int64, sourceName, animeTitle, episodeTitle string) (int, error) {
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
	manualMatch := model.DanmakuMatchInfo{
		SourceName:   strings.TrimSpace(sourceName),
		AnimeTitle:   strings.TrimSpace(animeTitle),
		EpisodeTitle: strings.TrimSpace(episodeTitle),
		EpisodeID:    episodeID,
		MatchMode:    "manual",
	}
	if err := a.applyDM(req, comments, "", sourceURL, apiKey, episodeID, true, 0, manualMatch); err != nil {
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

// SearchRemoteItemsWithStatus 并行搜索可见源，保留成功来源并报告失败数量。
func (a *App) SearchRemoteItemsWithStatus(sourceID, keyword string) (model.RemoteSearchResult, error) {
	out := model.RemoteSearchResult{Items: []model.MediaItem{}}
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return out, nil
	}
	var targets []model.MediaSource
	if sourceID != "" {
		if src, err := a.store.GetSource(sourceID); err == nil && src != nil {
			targets = append(targets, *src)
		}
	} else {
		var err error
		targets, err = a.store.ListSources()
		if err != nil {
			return out, err
		}
	}
	targets = a.filterVisibleSources(targets)
	type searchResult struct {
		items []model.MediaItem
		err   error
	}
	results := make([]searchResult, len(targets))
	var wg sync.WaitGroup
	for i, src := range targets {
		provider, ok := a.registry.AsSearch(src.Type)
		if !ok {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if a.isSourceVisible(src) {
				results[i].items, results[i].err = provider.SearchItems(ctx, src, keyword)
			}
		}()
	}
	wg.Wait()

	// 搜索期间可能锁定隐私或隐藏播放源，提交结果前重新检查当前可见性。
	current, err := a.store.ListSources()
	if err != nil {
		return out, err
	}
	visible := make(map[string]bool)
	for _, src := range a.filterVisibleSources(current) {
		visible[src.ID] = true
	}
	seen := make(map[[2]string]bool)
	for i, result := range results {
		if !visible[targets[i].ID] {
			continue
		}
		if result.err != nil {
			out.FailedSources++
			continue
		}
		for _, item := range result.items {
			item.SourceID = targets[i].ID
			key := [2]string{item.SourceID, item.ID}
			if !seen[key] {
				seen[key] = true
				out.Items = append(out.Items, item)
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

// PlexPollPIN 获取授权账号的服务器清单，空结果表示用户尚未确认网页授权。
func (a *App) PlexPollPIN(pinID int64, code string) (*model.PlexPINResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	token, err := plex.PollPIN(ctx, pinID, code)
	if err != nil || token == "" {
		return nil, err
	}
	// 头像是可选信息，与服务器发现并行读取。
	avatar := make(chan string, 1)
	go func() { avatar <- plex.FetchAccountAvatar(ctx, token) }()
	servers, err := plex.FetchServerResources(ctx, token)
	if err != nil {
		return nil, err
	}
	if len(servers) > 0 {
		avatarURL := <-avatar
		for i := range servers {
			servers[i].AvatarURL = avatarURL
		}
	}
	return &model.PlexPINResult{Servers: servers}, nil
}

// PlexConnectServer 验证所选服务器的地址、身份和媒体库权限，只返回预填用的配置。
func (a *App) PlexConnectServer(src model.MediaSource, server model.PlexServerResource) (model.MediaSource, error) {
	if a.plex == nil {
		return model.MediaSource{}, errors.New("Plex 播放源未初始化")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	return a.plex.ConnectServer(ctx, src, server)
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

// PlayerToggleFullscreen 暂停 OpenGL 重绘后切换主窗口全屏。
func (a *App) PlayerToggleFullscreen() error {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		if a.player != nil {
			a.player.BeginWindowTransition(700 * time.Millisecond)
		}
		if usesWindowsWebViewCorners() {
			// Win32 切换同步完成，避免延迟提交的全屏请求落到返回页面之后。
			w.ToggleFullScreen()
		} else {
			go w.ToggleFullScreen()
		}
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

// prefetchNextEpisodeAsync 在当前集稳定播放或进入尾声后后台静默预热下一集（解析插件直链/.strm、预热首块、MKV EBML 轨探与弹幕）。
func (a *App) prefetchNextEpisodeAsync(item model.MediaItem, nextEp model.EpisodeItem, cfg model.AppSettings, src model.MediaSource, delay time.Duration) {
	if delay > 0 {
		time.Sleep(delay)
	}
	st := a.player.GetPlaybackState()
	if !st.Active || st.ItemID != item.ID {
		return
	}

	nextTarget := nextEp.FilePath
	nextHeaders := nextEp.StreamHeaders
	if item.SourceType != model.SourceLocal || nextTarget == "" {
		nextTarget = nextEp.StreamURL
		if nextTarget == "" {
			resolveCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			resolved, err := a.resolveStreamCached(resolveCtx, src, item.ID, nextEp.ID)
			cancel()
			if err == nil && resolved != nil && strings.TrimSpace(resolved.URL) != "" {
				nextTarget = strings.TrimSpace(resolved.URL)
				if len(resolved.Headers) > 0 {
					nextHeaders = resolved.Headers
				}
			}
		}
	} else if strings.EqualFold(filepath.Ext(nextTarget), ".strm") {
		if resolved, err := local.ResolveSTRMTarget(nextTarget); err == nil {
			nextTarget = resolved
		}
	}
	// 远程文件系统（WebDAV / SMB / NFS）禁止后台预热下一集视频流，避免同时拉取两集触发网盘风控
	if !isRemoteFSSource(src.Type) && (strings.HasPrefix(nextTarget, "http://") || strings.HasPrefix(nextTarget, "https://")) {
		nextHint := episodeFormatHint(nextTarget, nextEp)
		playTarget := a.resolvePlayTarget(nextTarget, nextHint, cfg, src, nextHeaders)
		if a.stream != nil && strings.Contains(playTarget, "/stream/proxy-range?id=") {
			a.stream.WarmupRangeProxy(playTarget)
		}
		if player.PreferredEngine(cfg.PlaybackEngine) == model.PlaybackEngineAVPlayer && strings.EqualFold(nextHint, ".mkv") {
			probeCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			a.player.WarmupMediaProbe(probeCtx, playTarget, nextHint)
			cancel()
		}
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
						Match: model.DanmakuMatchInfo{
							SourceName:   anchor.SourceName,
							AnimeTitle:   anchor.AnimeTitle,
							EpisodeTitle: formatEpisodeLabel(nextEp),
							EpisodeID:    derivedID,
							MatchMode:    "derived",
						},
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
				comments, matched, err := cli.FetchCommentsWithMatch(ctx, query)
				cancel()
				if err == nil && len(comments) > 0 {
					a.storePrefetchedDanmaku(item.SourceID, item.ID, nextEp.ID, prefetchedDanmaku{
						Comments:    comments,
						SourceURL:   dmSrc.URL,
						APIKey:      dmSrc.APIKey,
						MatchedEpID: matched.EpisodeID,
						Manual:      false,
						Match: model.DanmakuMatchInfo{
							SourceName:   strings.TrimSpace(dmSrc.Name),
							AnimeTitle:   matched.AnimeTitle,
							EpisodeTitle: matched.EpisodeTitle,
							EpisodeID:    matched.EpisodeID,
							MatchMode:    matched.MatchMode,
						},
					})
					break
				}
			}
		}
	}
}
