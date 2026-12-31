package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/downloader"
	"github.com/wushuo894/ani-kino/internal/model"
)

func (a *App) initDownloader() {
	a.downloader = downloader.NewManager(
		a.store,
		a.resolveDownloadTarget,
		func(ev model.DownloadSummaryEvent) {
			a.syncDownloadKeepRunning(ev.ActiveCount > 0)
			a.winMu.RLock()
			w := a.mainWin
			a.winMu.RUnlock()
			if w != nil && !w.IsDestroyed() {
				_ = downloadProgressEvent.Emit(w, ev)
			}
		},
		func(task model.DownloadTask) {
			notifyMode := "batch"
			if a.store != nil {
				if cfg, err := a.store.GetSettings(); err == nil && cfg.DownloadNotifyMode != "" {
					notifyMode = cfg.DownloadNotifyMode
				}
			}
			if notifyMode == "off" {
				return
			}
			if notifyMode == "batch" && task.Status == model.DownloadStatusCompleted {
				if task.MediaType == model.MediaMovie {
					a.sendSystemNotification(
						"dl-done-"+task.ID,
						"downloads",
						"下载完成",
						task.Title,
						"已保存至 "+filepath.Base(task.SavePath),
					)
					return
				}
				// 剧集按「整部剧」汇总：仅当该剧所有分集均已下载完成时发送一条通知
				if a.downloader != nil {
					remaining, total := a.downloader.SeriesProgressCounts(task.SourceID, task.ItemID)
					if remaining > 0 {
						return
					}
					body := "已全部下载完成"
					if total > 1 {
						body = fmt.Sprintf("共 %d 集已全部下载完成", total)
					}
					a.sendSystemNotification(
						"dl-series-done-"+task.SourceID+"-"+task.ItemID,
						"downloads",
						"整剧下载完成",
						task.Title,
						body,
					)
					return
				}
			}
			label := task.Title
			if task.MediaType != model.MediaMovie && task.EpisodeTitle != "" {
				label = fmt.Sprintf("%s · %s", task.Title, task.EpisodeTitle)
			}
			if task.Status == model.DownloadStatusCompleted {
				a.sendSystemNotification(
					"dl-done-"+task.ID,
					"downloads",
					"下载完成",
					label,
					"已保存至 "+filepath.Base(task.SavePath),
				)
			} else if task.Status == model.DownloadStatusFailed {
				a.sendSystemNotification(
					"dl-fail-"+task.ID,
					"downloads",
					"下载失败",
					label,
					task.ErrorMsg,
				)
			}
		},
	)
	if a.store != nil {
		if cfg, err := a.store.GetSettings(); err == nil {
			a.syncDownloaderConfig(cfg)
			if cfg.DownloadAutoResume {
				go func() {
					time.Sleep(2 * time.Second)
					if a.downloader != nil {
						a.downloader.ResumeAll()
					}
				}()
			}
		}
	}
}

func (a *App) syncDownloaderConfig(cfg model.AppSettings) {
	if a.downloader == nil {
		return
	}
	a.downloader.ConfigureOptions(downloader.ManagerOptions{
		MaxConcurrent:  cfg.DownloadMaxConcurrent,
		SpeedLimitMB:   cfg.DownloadSpeedLimitMB,
		RootDir:        cfg.DownloadDir,
		MaxRetries:     cfg.DownloadMaxRetries,
		CleanEmptyDirs: cfg.DownloadCleanEmptyDirs,
		ConflictPolicy: cfg.DownloadConflictPolicy,
	})
	a.syncDownloadKeepRunning(a.downloader.ActiveCount() > 0)
}

// pauseDownloadsForPlayback 在开始播放视频时，若开启了「播放时自动暂停下载」，则临时暂停活跃任务并记住其 ID。
func (a *App) pauseDownloadsForPlayback() {
	if a.downloader == nil || a.store == nil {
		return
	}
	cfg, err := a.store.GetSettings()
	if err != nil || !cfg.DownloadPauseOnPlay {
		return
	}
	paused := a.downloader.PauseActiveForPlayback()
	if len(paused) == 0 {
		return
	}
	a.dlPauseMu.Lock()
	a.dlPausedByPlay = append(a.dlPausedByPlay, paused...)
	a.dlPauseMu.Unlock()
}

// resumeDownloadsAfterPlayback 在停止播放并退出播放器后，自动恢复此前因播放而暂停的下载任务。
func (a *App) resumeDownloadsAfterPlayback() {
	if a.downloader == nil {
		return
	}
	a.dlPauseMu.Lock()
	ids := a.dlPausedByPlay
	a.dlPausedByPlay = nil
	a.dlPauseMu.Unlock()
	if len(ids) > 0 {
		a.downloader.ResumeIDs(ids)
	}
}

// resolveDownloadTarget 在下载启动或断点续传时实时解析最新流地址、外挂字幕与服务端下载权限。
func (a *App) resolveDownloadTarget(ctx context.Context, task model.DownloadTask) (downloader.ResolvedTarget, error) {
	src, err := a.store.GetSource(task.SourceID)
	if err != nil || src == nil {
		return downloader.ResolvedTarget{}, errors.New("未找到对应的播放源")
	}
	if !a.isSourceVisible(*src) {
		return downloader.ResolvedTarget{}, errors.New("该播放源已隐藏")
	}
	target, err := a.downloadTargetOnLine(ctx, task, *src)
	if err != nil {
		var recovered downloader.ResolvedTarget
		if a.recoverSourceLine(ctx, *src, err, func(ctx context.Context, candidate model.MediaSource) error {
			resolved, retryErr := a.downloadTargetOnLine(ctx, task, candidate)
			if retryErr == nil && !resolved.CanDownload {
				return errors.New("备用线路未授予下载权限")
			}
			if retryErr == nil {
				recovered = resolved
			}
			return retryErr
		}) {
			return recovered, nil
		}
	}
	return target, err
}

// downloadTargetOnLine 使用同一条线路查询权限、详情和下载地址。
func (a *App) downloadTargetOnLine(ctx context.Context, task model.DownloadTask, src model.MediaSource) (downloader.ResolvedTarget, error) {
	_, permitted, err := a.querySourcePermissions(ctx, src)
	if err != nil {
		return downloader.ResolvedTarget{}, err
	}
	if !permitted {
		return downloader.ResolvedTarget{Source: src}, nil
	}
	var detail model.PlayDetail
	if isLocalIndexedSource(src.Type) {
		detail, err = a.fetchPlayDetail(task.SourceID, task.ItemID)
	} else {
		var providerErr error
		provider, providerErr := a.registry.Get(src.Type)
		if providerErr != nil {
			return downloader.ResolvedTarget{}, providerErr
		}
		var remote *model.PlayDetail
		remote, err = provider.GetPlayDetail(ctx, src, task.ItemID)
		if err == nil && remote == nil {
			err = errors.New("未找到对应的媒体")
		}
		if err == nil {
			detail = *remote
		}
	}
	if err != nil {
		return downloader.ResolvedTarget{}, fmt.Errorf("解析媒体下载信息失败：%w", err)
	}

	var matched *model.EpisodeItem
	for i := range detail.Episodes {
		if detail.Episodes[i].ID == task.EpisodeID {
			matched = &detail.Episodes[i]
			break
		}
	}
	if matched == nil && detail.EpisodeNextStart > 0 {
		// 下载后续分集时也使用直接文件定位，避免回退到首屏的另一集。
		if pager := a.episodePager(src.Type); pager != nil {
			episode, err := pager.GetEpisodeByID(ctx, src, task.ItemID, task.EpisodeID, task.EpisodeTitle)
			if err != nil {
				return downloader.ResolvedTarget{}, err
			}
			if episode.ID != "" {
				matched = &episode
			}
		}
	}
	if matched == nil && len(detail.Episodes) > 0 && task.MediaType == model.MediaMovie {
		matched = &detail.Episodes[0]
	}
	if matched == nil {
		return downloader.ResolvedTarget{}, errors.New("未找到对应的下载分集或版本")
	}
	if matched.CanDownload != nil && !*matched.CanDownload {
		return downloader.ResolvedTarget{Source: src, CanDownload: false}, nil
	}

	withSubs := true
	if cfg, err := a.store.GetSettings(); err == nil {
		withSubs = cfg.DownloadWithSubtitles
	}
	streamURL := matched.StreamURL
	subs := matched.Subtitles
	headers := matched.StreamHeaders
	if mp, ok := a.registry.AsMediaResolve(src.Type); ok {
		rCtx, rCancel := context.WithTimeout(ctx, 15*time.Second)
		resolved, rErr := mp.ResolveStream(rCtx, src, task.ItemID, matched.ID)
		rCancel()
		if rErr == nil && resolved != nil && strings.TrimSpace(resolved.URL) != "" {
			streamURL = resolved.URL
			if len(resolved.Headers) > 0 {
				headers = resolved.Headers
			}
			if len(resolved.Subtitles) > 0 {
				subs = resolved.Subtitles
			}
		}
	}
	if strings.TrimSpace(streamURL) == "" {
		return downloader.ResolvedTarget{}, errors.New("无法解析下载地址")
	}
	if len(headers) > 0 && a.stream != nil && (strings.HasPrefix(streamURL, "http://") || strings.HasPrefix(streamURL, "https://")) {
		streamURL = a.stream.RegisterDownloadProxyWithHeaders(streamURL, 2, src, headers)
	}
	return downloader.ResolvedTarget{
		Source:        src,
		StreamURL:     streamURL,
		Subtitles:     subs,
		CanDownload:   true,
		WithSubtitles: withSubs,
		Recover: func(ctx context.Context, cause error) (downloader.ResolvedTarget, bool) {
			var next downloader.ResolvedTarget
			ok := a.recoverSourceLine(ctx, src, cause, func(ctx context.Context, candidate model.MediaSource) error {
				var err error
				next, err = a.downloadTargetOnLine(ctx, task, candidate)
				if err != nil {
					return err
				}
				if !next.CanDownload {
					return errors.New("备用线路未授予下载权限")
				}
				return a.verifyLineMedia(ctx, candidate, task.ItemID, matched.ID, next.StreamURL, nil)
			})
			return next, ok
		},
	}, nil
}

// CanDownloadSource 供前端查询指定播放源是否允许下载（严格遵循 Emby/Jellyfin/Plex 服务端权限，本地目录源返回 false）。
func (a *App) CanDownloadSource(sourceID string) bool {
	sid := strings.TrimSpace(sourceID)
	if sid == "" {
		return false
	}
	src, err := a.store.GetSource(sid)
	if err != nil || src == nil || !a.isSourceVisible(*src) {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	allowed, _ := a.checkDownloadPermission(ctx, *src)
	return allowed
}

// GetDefaultDownloadDir 返回当前系统下载目录下的 AniKino 子目录。
func (a *App) GetDefaultDownloadDir() string {
	return downloader.DefaultDownloadDir()
}

// PreviewDownloadPath 根据给定的根目录与 ${} 模板实时渲染示例保存路径，供设置页预览。
func (a *App) PreviewDownloadPath(rootDir, tmpl string, isMovie bool) string {
	var vars downloader.TemplateVars
	if isMovie {
		vars = downloader.TemplateVars{
			Source:        "NAS Emby",
			Title:         "沙丘2",
			OriginalTitle: "Dune: Part Two",
			Year:          2024,
			Resolution:    "4K",
			VideoRange:    "DV",
			FileName:      "Dune.Part.Two.2024.2160p.DV.mkv",
			Ext:           "mkv",
		}
	} else {
		vars = downloader.TemplateVars{
			Source:        "NAS Emby",
			Title:         "葬送的芙莉莲",
			OriginalTitle: "Sousou no Frieren",
			Year:          2023,
			Season:        1,
			Episode:       1,
			EpisodeTitle:  "冒险的终点",
			Resolution:    "1080P",
			VideoRange:    "SDR",
			FileName:      "Sousou.no.Frieren.S01E01.1080p.mkv",
			Ext:           "mkv",
		}
	}
	p, err := downloader.ResolveSavePath(rootDir, tmpl, isMovie, vars)
	if err != nil {
		return err.Error()
	}
	return p
}

// PickDownloadDirectory 打开原生系统目录选择器以设置媒体下载根目录。
func (a *App) PickDownloadDirectory() (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:                      "选择媒体下载保存目录",
		Directory:                  true,
		TreatPackagesAsDirectories: true,
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// EnqueueDownloads 将一部电影或一个/多个剧集分集加入持久化下载队列。
func (a *App) EnqueueDownloads(reqs []model.DownloadEnqueueItem) ([]model.DownloadTask, error) {
	if a.downloader == nil {
		return nil, errors.New("下载服务未初始化")
	}
	if len(reqs) == 0 {
		return nil, errors.New("请选择要下载的内容")
	}
	cfg, err := a.store.GetSettings()
	if err != nil {
		cfg = model.DefaultSettings()
	}

	// 按 sourceId:itemId 分组，避免批量下载同一部剧集时重复请求服务端详情
	detailCache := make(map[string]model.PlayDetail)
	srcCache := make(map[string]*model.MediaSource)
	permCache := make(map[string]bool)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	created := make([]model.DownloadTask, 0, len(reqs))
	pendingTasks := make([]model.DownloadTask, 0, len(reqs))
	var estimatedBytes int64
	for _, req := range reqs {
		sid := strings.TrimSpace(req.SourceID)
		itemID := strings.TrimSpace(req.ItemID)
		epID := strings.TrimSpace(req.EpisodeID)
		if sid == "" || itemID == "" {
			continue
		}

		src, ok := srcCache[sid]
		if !ok {
			s, err := a.store.GetSource(sid)
			if err != nil || s == nil {
				return created, errors.New("未找到指定播放源")
			}
			src = s
			srcCache[sid] = s
		}
		if !a.isSourceVisible(*src) {
			return created, errors.New("该播放源已隐藏")
		}

		allowed, ok := permCache[sid]
		if !ok {
			var err error
			allowed, err = a.checkDownloadPermission(ctx, *src)
			if err != nil {
				return created, fmt.Errorf("查询播放源下载权限失败：%w", err)
			}
			permCache[sid] = allowed
		}
		if !allowed {
			return created, fmt.Errorf("播放源「%s」未开启允许下载权限", src.Name)
		}

		dKey := sid + ":" + itemID
		detail, ok := detailCache[dKey]
		if !ok {
			d, err := a.getPlayDetailCached(sid, itemID, true)
			if err != nil {
				return created, fmt.Errorf("获取媒体详情失败：%w", err)
			}
			detail = d
			detailCache[dKey] = d
		}

		// 批量下载只展开本次选择的分卷，并复用已经请求的队列。
		if parts := expandSelectedParts(&detail, epID); len(parts) != 0 {
			detailCache[dKey] = detail
		}
		var ep *model.EpisodeItem
		for i := range detail.Episodes {
			if detail.Episodes[i].ID == epID {
				ep = &detail.Episodes[i]
				break
			}
		}
		if ep == nil && epID == "" && len(detail.Episodes) > 0 {
			ep = &detail.Episodes[0]
		}
		if ep == nil {
			continue
		}
		if ep.CanDownload != nil && !*ep.CanDownload {
			return created, fmt.Errorf("服务端禁止下载「%s」", ep.EpisodeTitle)
		}

		isMovie := detail.Item.MediaType == model.MediaMovie
		tmpl := cfg.DownloadSeriesTemplate
		if isMovie {
			tmpl = cfg.DownloadMovieTemplate
		}
		fileName := ep.FileName
		if strings.TrimSpace(fileName) == "" && ep.FilePath != "" {
			fileName = filepath.Base(ep.FilePath)
		}
		savePath, err := downloader.ResolveSavePath(cfg.DownloadDir, tmpl, isMovie, downloader.TemplateVars{
			Source:        src.Name,
			Title:         detail.Item.Title,
			OriginalTitle: detail.Item.OriginalTitle,
			Year:          detail.Item.Year,
			Season:        ep.Season,
			Episode:       ep.Episode,
			EpisodeTitle:  ep.EpisodeTitle,
			Resolution:    ep.VideoResolution,
			VideoRange:    ep.VideoRange,
			FileName:      fileName,
			Ext:           ep.ExtName,
		})
		if err != nil {
			return created, err
		}

		if ep.FileSize > 0 {
			estimatedBytes += ep.FileSize
		}
		pendingTasks = append(pendingTasks, model.DownloadTask{
			ID:              newID(),
			SourceID:        src.ID,
			SourceName:      src.Name,
			SourceType:      src.Type,
			ItemID:          detail.Item.ID,
			EpisodeID:       ep.ID,
			MediaType:       detail.Item.MediaType,
			Title:           detail.Item.Title,
			OriginalTitle:   detail.Item.OriginalTitle,
			Year:            detail.Item.Year,
			EpisodeTitle:    ep.EpisodeTitle,
			Season:          ep.Season,
			Episode:         ep.Episode,
			PosterURL:       detail.Item.PosterURL,
			VersionLabel:    ep.VersionLabel,
			VideoResolution: ep.VideoResolution,
			VideoRange:      ep.VideoRange,
			SavePath:        savePath,
			TempPath:        savePath + ".anikino.part",
			TotalBytes:      ep.FileSize,
		})
	}

	// 入队前预检下载目录所在分区剩余磁盘空间（预留 512 MB 安全缓冲）
	if estimatedBytes > 0 {
		rootDir := strings.TrimSpace(cfg.DownloadDir)
		if rootDir == "" {
			rootDir = downloader.DefaultDownloadDir()
		}
		if freeBytes, err := downloader.AvailableDiskBytes(rootDir); err == nil {
			const safetyMargin uint64 = 512 * 1024 * 1024
			if uint64(estimatedBytes)+safetyMargin > freeBytes {
				return created, fmt.Errorf(
					"下载目录剩余磁盘空间不足：预计需要 %.1f GB，当前仅剩 %.1f GB",
					float64(estimatedBytes)/(1024*1024*1024),
					float64(freeBytes)/(1024*1024*1024),
				)
			}
		}
	}

	for _, task := range pendingTasks {
		enqueued, err := a.downloader.Enqueue(task)
		if err != nil {
			return created, err
		}
		created = append(created, enqueued)
	}
	return created, nil
}

// ListDownloadTasks 返回当前隐私锁状态下可见的全部下载任务列表。
func (a *App) ListDownloadTasks() ([]model.DownloadTask, error) {
	if a.downloader == nil {
		return []model.DownloadTask{}, nil
	}
	raw := a.downloader.List()
	hiddenSet := a.hiddenSourceIDSet()
	if len(hiddenSet) == 0 {
		return raw, nil
	}
	out := make([]model.DownloadTask, 0, len(raw))
	for _, t := range raw {
		if hiddenSet[t.SourceID] {
			continue
		}
		out = append(out, t)
	}
	return out, nil
}

// PauseDownload 暂停单个下载任务。
func (a *App) PauseDownload(taskID string) error {
	if a.downloader == nil {
		return nil
	}
	return a.downloader.Pause(strings.TrimSpace(taskID))
}

// ResumeDownload 恢复单个下载任务（自动断点续传）。
func (a *App) ResumeDownload(taskID string) error {
	if a.downloader == nil {
		return nil
	}
	return a.downloader.Resume(strings.TrimSpace(taskID))
}

// PauseAllDownloads 暂停全部进行中或排队中的下载任务。
func (a *App) PauseAllDownloads() error {
	if a.downloader == nil {
		return nil
	}
	a.downloader.PauseAll()
	return nil
}

// ResumeAllDownloads 恢复全部已暂停或失败的下载任务。
func (a *App) ResumeAllDownloads() error {
	if a.downloader == nil {
		return nil
	}
	a.downloader.ResumeAll()
	return nil
}

// DeleteDownload 删除指定下载任务；deleteFile=true 时同时删除本地已下载文件。
func (a *App) DeleteDownload(taskID string, deleteFile bool) error {
	if a.downloader == nil {
		return nil
	}
	return a.downloader.Delete(strings.TrimSpace(taskID), deleteFile)
}

// ClearCompletedDownloads 批量清理已完成的下载任务记录（可选连同文件删除）。
func (a *App) ClearCompletedDownloads(deleteFiles bool) error {
	if a.downloader == nil {
		return nil
	}
	a.downloader.ClearCompleted(deleteFiles)
	return nil
}

// OpenDownloadFolder 打开指定任务所在目录；taskID 为空时打开默认下载根目录。
func (a *App) OpenDownloadFolder(taskID string) error {
	tid := strings.TrimSpace(taskID)
	if tid != "" && a.store != nil {
		if t, err := a.store.GetDownloadTask(tid); err == nil && t != nil && t.SavePath != "" {
			if _, statErr := os.Stat(t.SavePath); statErr == nil {
				mygo.Shell.ShowItemInFolder(t.SavePath)
				return nil
			}
			dir := filepath.Dir(t.SavePath)
			if _, statErr := os.Stat(dir); statErr == nil {
				return mygo.Shell.OpenPath(dir)
			}
		}
	}
	root := downloader.DefaultDownloadDir()
	if cfg, err := a.store.GetSettings(); err == nil && strings.TrimSpace(cfg.DownloadDir) != "" {
		root = cfg.DownloadDir
	}
	_ = os.MkdirAll(root, 0o755)
	return mygo.Shell.OpenPath(root)
}
