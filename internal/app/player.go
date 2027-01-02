package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/danmaku"
	"github.com/wushuo894/ani-kino/internal/downloader"
	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/player"
	"github.com/wushuo894/ani-kino/internal/source/emby"
	"github.com/wushuo894/ani-kino/internal/source/local"
	"github.com/wushuo894/ani-kino/internal/source/plex"
	"github.com/wushuo894/ani-kino/internal/stream"
	"github.com/wushuo894/ani-kino/internal/sysinfo"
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
	case "iso":
		return ".iso"
	case "matroska":
		filename = ".mkv"
	case "mkv", "mp4", "mov", "m4v", "m3u8", "mpd", "webm", "avi", "flv", "wmv", "rmvb", "ts", "m2ts":
		filename = "." + container
	}
	return player.TargetFormatHint(target, filename)
}

// resolvePlayTarget 让远端 HTTP 播放经 Go 回源，使每次请求和重定向都遵循全局代理策略，
// 需要探测或转封装的 AVPlayer 片源复用 Range 代理的连接池及首尾缓存。
func (a *App) resolvePlayTarget(target, formatHint string, cfg model.AppSettings, src model.MediaSource, headers map[string]string) string {
	if a.stream == nil {
		return target
	}
	// 蓝光读取服务已提供 Range，避免再套上远程预读代理导致播放器失去 ISO 时间信息。
	if filepath.IsAbs(target) && strings.EqualFold(filepath.Ext(target), ".iso") {
		return a.stream.BlurayISOURL(target)
	}
	if strings.HasPrefix(target, a.stream.BaseURL()+"/stream/bluray-iso?") ||
		(!strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://")) {
		return target
	}
	// 远程文件系统已有本地流入口，沿用各自的回源传输。
	if isRemoteFSSource(src.Type) {
		return target
	}
	avPlayer := player.PreferredEngine(cfg.PlaybackEngine) == model.PlaybackEngineAVPlayer
	format := player.ClassifyAVPlayerFormat(player.TargetFormatHint(target, formatHint))
	// 远程 HTTP ISO 借用现有回源会话，传给 AVPlayer 的仍是可定位的蓝光正片。
	if avPlayer && (format == player.AVPlayerISO || player.ClassifyAVPlayerFormat(formatHint) == player.AVPlayerISO) {
		proxy := a.stream.RegisterRangeProxyWithHeaders(target, 1, src, headers)
		return a.stream.BlurayISOURL(proxy)
	}
	if cfg.MultiThreadStream {
		return a.stream.RegisterRangeProxyWithHeaders(target, cfg.MultiThreadConns, src, headers)
	}
	skipTLS := src.SkipTLSVerifyForActiveLine()
	if cfg.ProxyEnabled || skipTLS || len(headers) != 0 || (avPlayer && format.UsesRangeProxy()) {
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
	return a.playEpisodeWithRecovery(seq, sourceID, itemID, episodeID, presetID, startSec, true, true)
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

// emitPlaybackFirstFrame 仅通知当前会话，防止切集后旧文件触发无效刷新。
func (a *App) emitPlaybackFirstFrame(seq uint64) {
	if !a.player.IsCurrent(seq) {
		return
	}
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		_ = playbackFirstFrameEvent.Emit(w, seq)
	}
}

// emitPlaybackEnded 在单集或直链自然播完且无后续连播时立即通知前端执行不透明退出。
func (a *App) emitPlaybackEnded(seq uint64) {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil && !w.IsDestroyed() {
		_ = playbackEndedEvent.Emit(w, seq)
	}
}

// playEpisode 自动连播复用原会话，防止迟到的请求覆盖用户的新选择。
func (a *App) playEpisode(seq uint64, sourceID, itemID, episodeID, presetID string, overrideStartSec float64) error {
	return a.playEpisodeWithRecovery(seq, sourceID, itemID, episodeID, presetID, overrideStartSec, true, false)
}

// playEpisodeWithRecovery 允许单次故障续播，避免多个入口反复中断时循环换线。
func (a *App) playEpisodeWithRecovery(seq uint64, sourceID, itemID, episodeID, presetID string, overrideStartSec float64, allowRecovery, downloadedOnly bool) error {
	return a.playEpisodeAttempt(seq, sourceID, itemID, episodeID, presetID, overrideStartSec, playbackAttemptOptions{
		allowRecovery: allowRecovery, downloadedOnly: downloadedOnly,
	})
}

// playbackAttemptOptions 只在同一版本内传递分卷队列，换集或换线时重新加载详情。
type playbackAttemptOptions struct {
	allowRecovery  bool
	downloadedOnly bool
	lowerBitrate   bool
	partQueue      *model.PlayDetail
}

// playEpisodeAttempt 在原画、已设上限的转码和单次降码率恢复之间保留同一个作品和进度。
func (a *App) playEpisodeAttempt(seq uint64, sourceID, itemID, episodeID, presetID string, overrideStartSec float64, opts playbackAttemptOptions) (playbackErr error) {
	allowRecovery, downloadedOnly, lowerBitrate := opts.allowRecovery, opts.downloadedOnly, opts.lowerBitrate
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
	// 同版本连续播放复用当前会话的分卷列表，缓存到期也无需重新拉取整季。
	// 本地下载仍通过下方的文件查找优先播放，纯离线模式只使用已下载的条目。
	if opts.partQueue != nil && !downloadedOnly {
		detail = clonePlayDetail(*opts.partQueue)
	} else if !offlineDetail {
		var err error
		detail, err = a.playbackDetail(sourceID, itemID, episodeID)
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
	// 首次点击、跨集连播和从历史直接打开子卷，都只解析当前选集。
	if episodeID == "" && len(detail.Episodes) > 0 {
		episodeID = detail.Episodes[0].ID
	}
	if !offlineDetail {
		expandSelectedParts(&detail, episodeID)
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
		// 详情缓存过期后，补充分卷接口可能暂时失败。禁止把指定分卷误播为第一集。
		if episodeID != "" && (detail.Item.SourceType == model.SourceEmby || detail.Item.SourceType == model.SourceJellyfin) {
			return errors.New("所选分集或分卷已不可用，请刷新详情后重试")
		}
		ep = &detail.Episodes[0]
	}
	if ep == nil {
		return errors.New("未找到可播放的剧集")
	}
	// 直接从历史或跨季播放时也获取所选集的字幕和轨道，探测失败仍可用原始直链。
	if !offlineDetail && ep.MediaPending {
		if full, err := a.LoadNativeEpisode(sourceID, itemID, ep.ID); err == nil {
			full.Played, full.PositionSec, full.PlaybackUpdatedAt = ep.Played, ep.PositionSec, ep.PlaybackUpdatedAt
			*ep = full
		}
	}
	if !a.player.IsCurrent(seq) {
		return context.Canceled
	}
	item := detail.Item
	trackVersion := model.PlaybackTrackVersion{
		SourceID: item.SourceID, ItemID: item.ID, EpisodeID: ep.ID,
		FileSize: ep.FileSize, LastModify: ep.LastModify,
	}
	// 按实际起播的视频版本读取选轨记忆，未命中时使用全局语言偏好。
	startTracks, _ := a.store.GetPlaybackTrackSelection(trackVersion)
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
	transcodeSession := ""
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
		}
		// 带鉴权的文件接口常省略扩展名，优先保留服务端提供的媒体格式。
		formatHint = episodeFormatHint(target, *ep)
		bitrate := embyPlaybackBitrate(cfg, *ep, lowerBitrate)
		if emby.DynamicEndpointEnabled(playSrc) {
			stage = "dynamic_endpoint"
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			resolved, err := emby.ResolveDynamicPlaybackURL(netproxy.PlaybackContext(ctx), playSrc, target, subs)
			cancel()
			if err != nil {
				return fmt.Errorf("无法取得 Emby 动态播放地址：%w", err)
			}
			target = resolved
		}
		if playSrc.Type == model.SourceEmby && bitrate > 0 {
			stage = "transcode"
			playback, err := a.openEmbyPlaybackStream(playSrc, *ep, startTracks, bitrate)
			if err != nil {
				log.Printf("[AniKino][Playback] Emby 转码协商失败：session=%d error=%s", seq, netproxy.DiagnosticError(err))
				return errors.New("Emby 未能提供降码率播放流")
			}
			target, formatHint, transcodeSession = playback.URL, ".m3u8", playback.SessionID
			defer func() {
				if playbackErr != nil {
					// 首帧前失败或请求被替换时，结束已创建但尚未交给进度任务的会话。
					ctx, cancel := context.WithTimeout(context.Background(), playbackReportTimeout)
					defer cancel()
					_ = a.emby.ReportPlaybackEnd(emby.WithTranscodedPlaybackReport(ctx), playSrc, emby.PlaybackTarget(ep.ID, ep.EmbyMediaSourceID), transcodeSession, startSec, false, true)
				}
			}()
			log.Printf("[AniKino][Playback] Emby 服务端转码：session=%d maxBitrate=%d", seq, bitrate)
		} else {
			target = a.resolvePlayTarget(target, formatHint, cfg, playSrc, ep.StreamHeaders)
		}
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
	continuesPart, autoAdvance := autoPlayDecision(ep, nextAutoEp, cfg.AutoPlayNext)

	// 再次确认未被更新的切集请求抢占，避免过时请求覆盖当前播放
	if !a.player.IsCurrent(seq) {
		return context.Canceled
	}

	progress := a.newPlaybackProgress(playSrc, reporter, makeHistorySnapshot(startSec, ep.DurationSec, false))
	progress.mediaSourceID = ep.EmbyMediaSourceID
	if transcodeSession != "" {
		progress.id, progress.transcoded = transcodeSession, true
	}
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

	// 保留原画优先及一次转码恢复；已转码的会话不会重复降码率。
	canLowerBitrate := allowRecovery && playSrc.Type == model.SourceEmby && offlineFile == "" && transcodeSession == "" &&
		embyPlaybackBitrate(cfg, *ep, true) > 0
	lowerBitrateRetry := func(position float64) error {
		return a.playEpisodeAttempt(seq, sourceID, itemID, ep.ID, presetID, position, playbackAttemptOptions{
			lowerBitrate: true, partQueue: opts.partQueue,
		})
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
				if err := a.playEpisodeWithRecovery(seq, sourceID, itemID, ep.ID, presetID, position, false, false); err == nil {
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
		if canLowerBitrate && a.player.IsCurrent(seq) {
			if err := lowerBitrateRetry(position); err == nil {
				return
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
	// 捕获本次实际播放的条目与版本，后台加载由播放器按每次加载的代次隔离。
	var fetchMarkers func(context.Context) []model.EpisodeMarker
	if len(ep.Markers) == 0 && (playSrc.Type == model.SourceEmby || playSrc.Type == model.SourceJellyfin) {
		targetID := ep.ID
		if ep.EmbyMediaSourceID != "" && !strings.Contains(targetID, "::") {
			targetID = emby.PlaybackTarget(targetID, ep.EmbyMediaSourceID)
		}
		fetchMarkers = func(ctx context.Context) []model.EpisodeMarker {
			return a.emby.FetchEpisodeMarkers(ctx, playSrc, targetID)
		}
	}
	playErr := a.player.Play(player.PlayRequest{
		Session:          seq,
		StartupStartedAt: started,
		OnFirstFrame:     a.emitPlaybackFirstFrame,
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
		SourceVideoRange: ep.VideoRange,
		Subtitles:        subs,
		TrackSelection:   startTracks,
		TrackVersion:     trackVersion,
		Markers:          ep.Markers,
		FetchMarkers:     fetchMarkers,
		StartSec:         startSec,
		PresetID:         presetID,
		Settings:         cfg,
		WindowHandle:     a.mainWindowHandle(),
		WillAutoPlayNext: autoAdvance,
		OnPlaybackSample: func(sample player.PlaybackSample) {
			a.syncNowPlayingState(false)
			progress.sample(sample)
			// 自动连播开启时，在本集进入最后 90 秒（片尾阶段）自动静默预热下一集直链、弹幕与 MKV 轨道头。
			if autoAdvance && !cfg.PrefetchNextEpisode && !downloadedOnly &&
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
			// 服务器逐卷记录进度，观影里程碑和 Bangumi 只在最后一卷结算。
			completed := progress.finish(posSec, durSec, naturalEnd, streamFailed) && !continuesPart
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
			// 分卷优先，最后一卷后再按用户的跨集设置处理。
			if naturalEnd && !streamFailed && autoAdvance {
				go func(nextID string) {
					nextOpts := playbackAttemptOptions{allowRecovery: true, downloadedOnly: downloadedOnly}
					if continuesPart && !downloadedOnly {
						nextOpts.partQueue = &detail
					}
					if err := a.playEpisodeAttempt(seq, item.SourceID, item.ID, nextID, presetID, -1, nextOpts); err != nil && !errors.Is(err, context.Canceled) {
						log.Printf("[AniKino][Player] 自动连播失败：%v", err)
						if a.player.IsCurrent(seq) {
							a.emitPlaybackFailure(model.PlaybackFailureNotice{
								SourceID: item.SourceID, ItemID: item.ID, EpisodeID: nextID, PresetID: presetID,
								PositionSec: -1, Message: "自动连播失败，请重试或重新选择分集",
							})
						}
					}
				}(nextAutoEp.ID)
			} else if a.player.IsCurrent(seq) {
				a.clearNowPlaying()
				if naturalEnd {
					a.emitPlaybackEnded(seq)
				}
			}
		},
	})
	if playErr != nil && !errors.Is(playErr, context.Canceled) && canLowerBitrate && a.player.IsCurrent(seq) {
		retryErr := lowerBitrateRetry(startSec)
		if retryErr == nil || errors.Is(retryErr, context.Canceled) {
			return retryErr
		}
	}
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

// autoPlayDecision 同版本的分卷属于同一集，只有跨集时才应用自动播放设置。
func autoPlayDecision(current, next *model.EpisodeItem, autoPlayNext bool) (continuesPart, advance bool) {
	if next == nil {
		return false, false
	}
	continuesPart = current.PartGroupID != "" && current.PartGroupID == next.PartGroupID
	return continuesPart, continuesPart || autoPlayNext
}

// sameEpisode 与前端的分集键一致，避免合并跨集文件和同号单集。
func sameEpisode(a, b *model.EpisodeItem) bool {
	return a.Season == b.Season && a.Episode == b.Episode && max(a.Episode, a.EpisodeEnd) == max(b.Episode, b.EpisodeEnd)
}

// findPrevEpisodeInSlice 先回到本版本的上一卷；跨集时定位上一集默认版本的末卷。
func findPrevEpisodeInSlice(eps []model.EpisodeItem, currentEpID string) *model.EpisodeItem {
	i := findEpisodeIndexInSlice(eps, currentEpID)
	if i <= 0 {
		return nil
	}
	cur := &eps[i]
	for j := i - 1; j >= 0; j-- {
		prev := &eps[j]
		if cur.PartGroupID != "" && prev.PartGroupID == cur.PartGroupID {
			return prev
		}
		if !sameEpisode(cur, prev) {
			for j > 0 && sameEpisode(&eps[j-1], prev) {
				j--
			}
			for j+1 < i && eps[j].PartGroupID != "" && eps[j+1].PartGroupID == eps[j].PartGroupID {
				j++
			}
			return &eps[j]
		}
	}
	return nil
}

// findNextEpisodeInSlice 只沿当前版本的分卷前进，跳过同集的其他版本。
func findNextEpisodeInSlice(eps []model.EpisodeItem, currentEpID string) *model.EpisodeItem {
	i := findEpisodeIndexInSlice(eps, currentEpID)
	if i < 0 {
		return nil
	}
	cur := &eps[i]
	for j := i + 1; j < len(eps); j++ {
		next := &eps[j]
		if cur.PartGroupID != "" && cur.PartGroupID == next.PartGroupID || !sameEpisode(cur, next) {
			return next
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

// PlayerSkipSegment 执行前复核当前文件和标记，避免切集或进度变化后执行过期跳转。
func (a *App) PlayerSkipSegment(loadGen uint64, kind string, targetSec float64, automatic bool) error {
	st := a.player.GetPlaybackState()
	if !st.PlaybackReady || st.SkipLoadGen == 0 || st.SkipLoadGen != loadGen ||
		st.SkipKind != kind || st.SkipTargetSec != targetSec {
		return errors.New("片头片尾标记已失效")
	}
	err := a.PlayerSeek(st.SkipTargetSec)
	// 只记录来源类型和秒数，不写入片名、地址或用户信息。
	log.Printf("[AniKino][Playback] skip_segment load=%d origin=%s kind=%s automatic=%t start=%.3f position=%.3f target=%.3f duration=%.3f accepted=%t",
		loadGen, st.SkipOrigin, st.SkipKind, automatic, st.SkipStartSec, st.PositionSec, st.SkipTargetSec, st.DurationSec, err == nil)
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

// playerVideoSettingsPatch 保留同一批次内各内核最后一次调整和最新的共用选项。
type playerVideoSettingsPatch struct {
	common *model.VideoQualityOptions
	av     *model.VideoQualityOptions
	mpv    *model.VideoQualityOptions
}

func (p *playerVideoSettingsPatch) set(engine string, opts model.VideoQualityOptions) {
	p.common = &opts
	if engine == model.PlaybackEngineAVPlayer {
		p.av = &opts
	} else {
		p.mpv = &opts
	}
}

// apply 只覆盖本批次有修改的内核设置，另一内核的设置沿用数据库中的值。
func (p playerVideoSettingsPatch) apply(cfg *model.AppSettings) {
	if p.av != nil {
		cfg.AVMetalFXUpscale = p.av.AVMetalFXUpscale
	}
	if opts := p.mpv; opts != nil {
		cfg.Anime4KMode = opts.Anime4KMode
		cfg.Deband = opts.Deband
		cfg.HDRMode = opts.HDRMode
		cfg.HDRTargetPeak = model.NormalizeHDRTargetPeak(opts.HDRTargetPeak)
		cfg.HighQualityScale = opts.HighQualityScale
		cfg.HwdecMode = opts.HwdecMode
		cfg.Interpolation = opts.Interpolation
		cfg.ICCProfileAuto = opts.ICCProfileAuto
	}
	if opts := p.common; opts != nil {
		cfg.AspectMode = opts.AspectMode
		cfg.VideoBrightness = opts.VideoBrightness
		cfg.VideoContrast = opts.VideoContrast
		cfg.VideoSaturation = opts.VideoSaturation
		cfg.VideoGamma = opts.VideoGamma
	}
}

func (a *App) flushPlayerSettingsPatch() {
	a.settingsPatchMu.Lock()
	defer a.settingsPatchMu.Unlock()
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
	a.pendingVideoOpts = playerVideoSettingsPatch{}
	if vol == nil && muted == nil && subStyle == nil && videoOpts.common == nil {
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
	if videoOpts.common != nil {
		videoOpts.apply(&cfg)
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

// PlayerSetSubtitleAvoidance 更新播放页为底部控制栏预留的临时空间。
func (a *App) PlayerSetSubtitleAvoidance(inset, height int) {
	a.player.SetSubtitleAvoidance(inset, height)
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
	return a.stream.SeekThumbURL(target, sec, seekThumbHDRMode(st))
}

// seekThumbHDRMode 根据当前播放器的色彩信息判断进度条预览图是否需要 HDR -> SDR 色调映射。
func seekThumbHDRMode(st model.PlayerPlaybackState) string {
	info := strings.ToLower(strings.TrimSpace(st.ColorInfo))
	switch {
	case strings.Contains(info, "hlg"), strings.Contains(info, "arib-std-b67"), strings.Contains(info, "profile 8.4"):
		return stream.SeekThumbHDRHLG
	case strings.Contains(info, "hdr10"), strings.Contains(info, "pq"), strings.Contains(info, "2084"):
		return stream.SeekThumbHDRPQ
	case strings.Contains(info, "dolby vision"):
		// 只有标准 HDR 基础层才能走普通 PQ/HLG 映射，P5 必须应用 RPU。
		return stream.SeekThumbDolbyVision
	case st.HDREDR:
		return stream.SeekThumbHDRPQ
	default:
		return ""
	}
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

// RefreshRemoteSearch 按完成顺序发布远端搜索快照，最终结果保留来源顺序和失败统计。
func (a *App) RefreshRemoteSearch(ctx context.Context, sourceID, keyword string, includeHiddenShelves bool, revision int) (model.RemoteSearchResult, error) {
	return a.searchRemoteItemsWithStatus(ctx, sourceID, keyword, includeHiddenShelves, func(result model.RemoteSearchResult) {
		a.publishBrowseUpdate(model.BrowseUpdate{Revision: revision, Search: &result})
	})
}

// searchRemoteItemsWithStatus 在单源请求内完成隐藏媒体库过滤，避免慢源及归属补查挡住其他源。
func (a *App) searchRemoteItemsWithStatus(ctx context.Context, sourceID, keyword string, includeHiddenShelves bool, publish func(model.RemoteSearchResult)) (model.RemoteSearchResult, error) {
	empty := model.RemoteSearchResult{Items: []model.MediaItem{}}
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return empty, nil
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
			return empty, err
		}
	}
	targets = a.filterVisibleSources(targets)
	var excluded map[string]map[string]bool
	if !includeHiddenShelves {
		cfg, _ := a.store.GetSettings()
		excluded = excludedShelvesBySource(cfg.SearchHiddenShelves, sourceID)
	}
	type searchResult struct {
		items []model.MediaItem
		err   error
	}
	collect := func(results []searchResult) (model.RemoteSearchResult, error) {
		out := model.RemoteSearchResult{Items: []model.MediaItem{}}
		if err := ctx.Err(); err != nil {
			return out, err
		}
		visible, err := a.visibleBrowseSources()
		if err != nil {
			return out, err
		}
		for i, result := range results {
			if !visible[targets[i].ID] {
				continue
			}
			if result.err != nil {
				out.FailedSources++
				continue
			}
			out.Items = append(out.Items, result.items...)
		}
		return out, nil
	}
	var update func([]searchResult)
	if publish != nil {
		update = func(results []searchResult) {
			out, err := collect(results)
			if err == nil {
				publish(out)
			}
		}
	}

	results := collectBrowseSources(targets, func(src model.MediaSource) searchResult {
		provider, ok := a.registry.AsSearch(src.Type)
		if !ok || !a.isSourceVisible(src) {
			return searchResult{}
		}
		requestCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		items, err := provider.SearchItems(requestCtx, src, keyword)
		cancel()
		if err != nil {
			return searchResult{err: err}
		}
		unique := make([]model.MediaItem, 0, len(items))
		seen := make(map[string]bool, len(items))
		for _, item := range items {
			if !seen[item.ID] {
				seen[item.ID] = true
				item.SourceID = src.ID
				unique = append(unique, item)
			}
		}
		if shelves := excluded[src.ID]; len(shelves) > 0 {
			unique = filterShelfEntriesContext(ctx, a, unique, map[string]map[string]bool{src.ID: shelves}, func(item model.MediaItem) model.MediaItem { return item }, true)
		}
		return searchResult{items: unique}
	}, update)
	return collect(results)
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

// PlayerSetVideoOptions 播放中实时热切换独立画质、色彩、比例与解码开关，并防抖保存为全局默认设置。
func (a *App) PlayerSetVideoOptions(opts model.VideoQualityOptions) error {
	engine, err := a.player.ApplyVideoOptionsLive(opts)
	if err != nil {
		return err
	}
	a.queuePlayerSettingsPatch(func() {
		a.pendingVideoOpts.set(engine, opts)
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

// OpenExternalURL 使用系统协议唤起外部播放器或打开链接。
func (a *App) OpenExternalURL(targetURL string) error {
	return mygo.Shell.OpenExternal(targetURL)
}

// ---- 全局设置与工具 ----

// WarmupPlayEpisode 仅从当前可见来源的详情快照取地址，不接受前端传入的任意 URL。
// 只预热本地 MKV 或自建媒体库的静态直放地址，跳过网盘、插件、转码和动态鉴权。
func (a *App) WarmupPlayEpisode(sourceID, itemID, episodeID string) {
	if a.player == nil || a.stream == nil || !a.warmingEpisode.CompareAndSwap(false, true) {
		return
	}
	defer a.warmingEpisode.Store(false)
	a.detailCacheMu.Lock()
	entry, ok := a.detailCache[playDetailCacheKey(sourceID, itemID)]
	a.detailCacheMu.Unlock()
	if !ok || !time.Now().Before(entry.expiresAt) {
		return
	}
	idx := findEpisodeIndexInSlice(entry.detail.Episodes, episodeID)
	if idx < 0 {
		return
	}
	ep := entry.detail.Episodes[idx]
	if ep.PartCount > 1 || ep.StreamURL == "" && ep.FilePath == "" {
		return
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) || emby.DynamicEndpointEnabled(*src) {
		return
	}
	switch src.Type {
	case model.SourceLocal, model.SourceJellyfin, model.SourceEmby, model.SourcePlex:
	default:
		return
	}
	cfg, err := a.store.GetSettings()
	if err != nil || (src.Type == model.SourceEmby && embyPlaybackBitrate(cfg, ep, false) > 0) {
		return
	}
	if a.downloader != nil && a.downloader.FindCompletedFile(sourceID, itemID, episodeID) != "" {
		return
	}
	if a.player.GetPlaybackState().Active {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if src.Type == model.SourceLocal {
		if player.PreferredEngine(cfg.PlaybackEngine) == model.PlaybackEngineAVPlayer && filepath.IsAbs(ep.FilePath) && strings.EqualFold(filepath.Ext(ep.FilePath), ".mkv") {
			a.player.WarmupMediaProbe(ctx, ep.FilePath, ".mkv")
		}
		return
	}
	hint := episodeFormatHint(ep.StreamURL, ep)
	if !player.ClassifyAVPlayerFormat(hint).UsesRangeProxy() {
		return
	}
	target := a.resolvePlayTarget(ep.StreamURL, hint, cfg, *src, ep.StreamHeaders)
	if strings.HasPrefix(target, a.stream.BaseURL()+"/stream/proxy-range?") {
		a.stream.WarmupRangeHead(ctx, target)
	}
}

// prefetchNextEpisodeAsync 在当前集稳定播放或进入尾声后后台静默预热下一集（解析插件直链/.strm、预热首块、MKV EBML 轨探与弹幕）。
func (a *App) prefetchNextEpisodeAsync(item model.MediaItem, nextEp model.EpisodeItem, cfg model.AppSettings, src model.MediaSource, delay time.Duration) {
	if delay > 0 {
		time.Sleep(delay)
	}
	st := a.player.GetPlaybackState()
	if !st.Active || st.ItemID != item.ID {
		return
	}

	if emby.DynamicEndpointEnabled(src) {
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
