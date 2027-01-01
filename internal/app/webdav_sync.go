package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/webdavsync"
)

// GetICloudDriveStatus 检测当前设备 iCloud Drive 是否可用及同步目录路径。
func (a *App) GetICloudDriveStatus() model.ICloudDriveStatus {
	subDir := "AniKino"
	if a.store != nil {
		if cfg, err := a.store.GetWebDAVSyncConfig(); err == nil && strings.TrimSpace(cfg.ICloudSubDir) != "" {
			subDir = cfg.ICloudSubDir
		}
	}
	return webdavsync.DetectICloudDrive(subDir)
}

// GetWebDAVSyncConfig 读取本地云同步配置（支持 WebDAV 与 iCloud Drive，不随同步包上传）。
func (a *App) GetWebDAVSyncConfig() (model.WebDAVSyncConfig, error) {
	return a.store.GetWebDAVSyncConfig()
}

// syncTargetKey 按实际后端、账号与目录隔离同步状态，不把地址或账号明文写入键名。
func syncTargetKey(cfg model.WebDAVSyncConfig) string {
	provider := webdavsync.NormalizeProvider(cfg.Provider)
	dir := strings.TrimSpace(cfg.RemoteDir)
	if dir == "" {
		dir = "/AniKino"
	}
	target := provider + "\x00" + strings.TrimRight(strings.TrimSpace(cfg.URL), "/") + "\x00" + strings.TrimSpace(cfg.Username) + "\x00" + dir
	if provider == webdavsync.ProviderICloud {
		dir = strings.TrimSpace(cfg.ICloudSubDir)
		if dir == "" {
			dir = "AniKino"
		}
		target = provider + "\x00" + dir
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(target)))
}

// SaveWebDAVSyncConfig 同步期间禁止切换目标，防止旧任务回写配置或把待上传数据发往其他目录。
func (a *App) SaveWebDAVSyncConfig(cfg model.WebDAVSyncConfig) error {
	if !a.webdavSyncRunning.CompareAndSwap(false, true) {
		return errors.New("云同步正在进行，请稍后保存设置")
	}
	defer a.webdavSyncRunning.Store(false)
	foreground := !cfg.AllowBackgroundSync && a.cloudWindowInForeground()
	a.webdavAutoMu.Lock()
	defer a.webdavAutoMu.Unlock()
	prev, err := a.store.GetWebDAVSyncConfig()
	if err != nil {
		return err
	}
	// 只信任数据库中的同步进度，切换目标时也要丢弃前端携带的旧时间戳。
	targetChanged := syncTargetKey(prev) != syncTargetKey(cfg)
	if targetChanged {
		a.webdavPushDue = time.Time{}
		prev = model.WebDAVSyncConfig{}
	}
	cfg.LastSyncAt, cfg.LastSyncAction, cfg.LastSyncSummary = prev.LastSyncAt, prev.LastSyncAction, prev.LastSyncSummary
	cfg.LastSyncError, cfg.LastRemoteUpdatedAt, cfg.LastSnapshotAt = prev.LastSyncError, prev.LastRemoteUpdatedAt, prev.LastSnapshotAt
	if err := a.store.SaveWebDAVSyncConfig(cfg); err != nil {
		return err
	}
	if targetChanged || prev.EncryptionPassword != cfg.EncryptionPassword ||
		prev.Password != cfg.Password || prev.AutoSyncEnabled != cfg.AutoSyncEnabled {
		a.webdavLastPullAt = time.Time{}
		a.webdavPullRevision = ""
		a.webdavPullRetry = false
	}
	a.stopCloudPullTimerLocked()
	a.scheduleCloudPullLocked(foreground)
	a.stopAutoTimerLocked()
	a.resumePendingLocked("config")
	return nil
}

// TestWebDAVSync 测试当前云同步后端（WebDAV 或 iCloud Drive）连通性、目录读写权限，并探测远端同步包摘要。
func (a *App) TestWebDAVSync(cfg model.WebDAVSyncConfig) (model.WebDAVRemoteInfo, error) {
	client, err := webdavsync.NewBackend(cfg)
	if err != nil {
		return model.WebDAVRemoteInfo{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	start := time.Now()
	if err := client.TestReadWrite(ctx); err != nil {
		return model.WebDAVRemoteInfo{}, err
	}
	info := model.WebDAVRemoteInfo{
		Connected: true,
		LatencyMs: time.Since(start).Milliseconds(),
	}

	raw, err := client.Get(ctx, webdavsync.SyncFileName)
	if err == nil {
		info.HasRemoteFile = true
		info.RemoteSize = int64(len(raw))
		if env, perr := webdavsync.PeekEnvelope(raw); perr == nil {
			info.UpdatedAt = env.UpdatedAt
			info.DeviceName = env.DeviceName
			info.AppVersion = env.AppVersion
			info.Encrypted = env.Encrypted
			info.Stats = env.Stats
		} else {
			info.WarningMessage = "远端同步文件存在但格式无法识别"
		}
	} else if !errors.Is(err, webdavsync.ErrNotFound) {
		info.WarningMessage = err.Error()
	}

	if entries, lerr := client.ListDir(ctx, webdavsync.SnapshotsDirName); lerr == nil {
		count := 0
		for _, e := range entries {
			if !e.IsDir && strings.HasSuffix(e.Name, ".zip") {
				count++
			}
		}
		info.SnapshotCount = count
	}
	return info, nil
}

// PushWebDAVSync 手动将本机非本地播放源、跨设备设置、收藏、观看历史与已看标记打包上传到 WebDAV。
func (a *App) PushWebDAVSync() (model.WebDAVSyncResult, error) {
	if !a.webdavSyncRunning.CompareAndSwap(false, true) {
		return model.WebDAVSyncResult{}, errors.New("已有 WebDAV 同步任务正在进行中，请稍候")
	}
	defer a.webdavSyncRunning.Store(false)

	cfg, err := a.store.GetWebDAVSyncConfig()
	if err != nil {
		return model.WebDAVSyncResult{}, err
	}
	client, err := webdavsync.NewBackend(cfg)
	if err != nil {
		return model.WebDAVSyncResult{}, err
	}

	start := time.Now()
	provider := webdavsync.NormalizeProvider(cfg.Provider)
	// 在读取任何待上传数据之前固定版本，后续变更由下一次上传处理。
	version, err := a.store.PendingSyncVersion(syncTargetKey(cfg))
	if err != nil {
		return model.WebDAVSyncResult{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := client.EnsureDir(ctx, ""); err != nil {
		return model.WebDAVSyncResult{}, err
	}

	var warnings []string
	// 手动上传允许换密时覆盖旧包，并继续按已配置的保留数量归档原始快照。
	oldRaw, readErr := client.Get(ctx, webdavsync.SyncFileName)
	if readErr == nil {
		remote, remoteEnv, err := webdavsync.DecodeEnvelope(oldRaw, cfg.EncryptionPassword)
		switch {
		case errors.Is(err, webdavsync.ErrEncryptionPasswordRequired), errors.Is(err, webdavsync.ErrInvalidEncryptionPassword):
			warnings = append(warnings, "旧同步包无法用当前密码读取，已用本机数据覆盖")
		case err != nil:
			return model.WebDAVSyncResult{}, err
		case remoteEnv.UpdatedAt > cfg.LastRemoteUpdatedAt:
			merged, err := a.mergeCloudAppSettings(remote.Settings, syncTargetKey(cfg), nil, true)
			if err != nil {
				return model.WebDAVSyncResult{}, err
			}
			netproxy.Configure(merged)
		}
	} else if !errors.Is(readErr, webdavsync.ErrNotFound) {
		return model.WebDAVSyncResult{}, readErr
	}
	edits, err := a.store.CloudSettingsEdits(syncTargetKey(cfg))
	if err != nil {
		return model.WebDAVSyncResult{}, err
	}
	payload, skippedLocal, err := a.buildSyncPayload()
	if err != nil {
		return model.WebDAVSyncResult{}, err
	}
	encoded, env, err := webdavsync.EncodeEnvelope(payload, a.GetAppVersion(), cfg.EncryptionPassword)
	if err != nil {
		return model.WebDAVSyncResult{}, err
	}

	nowMs := time.Now().UnixMilli()
	// 手动上传前尽量将远端旧主文件归档为历史快照，避免误覆盖无法回滚
	if cfg.MaxSnapshots > 0 {
		if len(oldRaw) > 0 {
			if serr := client.EnsureDir(ctx, webdavsync.SnapshotsDirName); serr == nil {
				snapName := fmt.Sprintf("anikino-sync-%s.zip", time.Now().Format("20060102-150405"))
				if perr := client.Put(ctx, webdavsync.SnapshotsDirName+"/"+snapName, oldRaw, "application/zip"); perr != nil {
					warnings = append(warnings, "旧快照归档失败："+perr.Error())
					log.Printf("[CloudSync] 手动上传旧快照归档失败（provider=%s）：%v", provider, perr)
				} else {
					cfg.LastSnapshotAt = nowMs
					a.pruneWebDAVSnapshots(ctx, client, cfg.MaxSnapshots)
				}
			}
		}
	}

	if err := client.Put(ctx, webdavsync.SyncFileName, encoded, "application/zip"); err != nil {
		return model.WebDAVSyncResult{}, err
	}

	summary := fmt.Sprintf(
		"已上传 %d 个播放源、%d 条观看历史、%d 条收藏、%d 条已看标记",
		env.Stats.Sources, env.Stats.WatchHistory, env.Stats.Favorites, env.Stats.PlayedItems,
	)
	if skippedLocal > 0 {
		summary += fmt.Sprintf("（已自动跳过 %d 个本地目录源）", skippedLocal)
	}

	cfg.LastSyncAt = env.UpdatedAt
	cfg.LastSyncAction = "push"
	cfg.LastSyncSummary = summary
	cfg.LastSyncError = ""
	cfg.LastRemoteUpdatedAt = env.UpdatedAt
	if err := a.store.SaveWebDAVSyncConfig(cfg); err != nil {
		return model.WebDAVSyncResult{}, err
	}
	if err := a.store.ConfirmCloudSettingsEdits(syncTargetKey(cfg), edits); err != nil {
		log.Printf("[CloudSync] 确认主题与代理设置上传失败：%v", err)
	}
	a.confirmUpload(cfg, version)

	log.Printf("[CloudSync] 手动上传成功（provider=%s, encrypted=%v, bytes=%d, cost=%dms）：%s",
		provider, env.Encrypted, len(encoded), time.Since(start).Milliseconds(), summary)
	return model.WebDAVSyncResult{
		Action:          "push",
		Summary:         summary,
		SyncedAt:        env.UpdatedAt,
		Encrypted:       env.Encrypted,
		Stats:           env.Stats,
		SkippedLocalSrc: skippedLocal,
		Warnings:        warnings,
	}, nil
}

// PullWebDAVSync 手动从 WebDAV 拉取远端主同步文件并合并到本地（保留本机本地目录源与硬件/路径专属设置）。
func (a *App) PullWebDAVSync() (model.WebDAVSyncResult, error) {
	return a.pullWebDAVFile(webdavsync.SyncFileName, "pull")
}

// ListWebDAVSnapshots 列出远端 snapshots/ 目录下保留的历史快照（按时间倒序）。
func (a *App) ListWebDAVSnapshots() ([]model.WebDAVSnapshotItem, error) {
	cfg, err := a.store.GetWebDAVSyncConfig()
	if err != nil {
		return nil, err
	}
	client, err := webdavsync.NewBackend(cfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	entries, err := client.ListDir(ctx, webdavsync.SnapshotsDirName)
	if err != nil {
		return nil, err
	}
	out := make([]model.WebDAVSnapshotItem, 0, len(entries))
	for _, e := range entries {
		if e.IsDir || !strings.HasSuffix(e.Name, ".zip") {
			continue
		}
		out = append(out, model.WebDAVSnapshotItem{
			Name:       e.Name,
			Size:       e.Size,
			ModifiedAt: e.ModifiedAt,
		})
	}
	return out, nil
}

// RestoreWebDAVSnapshot 从指定的远端历史快照恢复数据到本地。
func (a *App) RestoreWebDAVSnapshot(snapshotName string) (model.WebDAVSyncResult, error) {
	name := strings.TrimSpace(snapshotName)
	if name == "" || strings.Contains(name, "/") || strings.Contains(name, "\\") || strings.Contains(name, "..") {
		return model.WebDAVSyncResult{}, errors.New("快照文件名无效")
	}
	return a.pullWebDAVFile(webdavsync.SnapshotsDirName+"/"+name, "restore")
}

func (a *App) pullWebDAVFile(relPath, action string) (model.WebDAVSyncResult, error) {
	if active, _ := a.hasActiveScans(); active {
		return model.WebDAVSyncResult{}, errors.New("当前有媒体库正在扫描或刮削，请等待完成后再拉取同步")
	}
	if a.player != nil && a.player.GetPlaybackState().Active {
		return model.WebDAVSyncResult{}, errors.New("当前正在播放视频，请停止播放后再拉取同步")
	}
	if !a.webdavSyncRunning.CompareAndSwap(false, true) {
		return model.WebDAVSyncResult{}, errors.New("已有 WebDAV 同步任务正在进行中，请稍候")
	}
	defer a.webdavSyncRunning.Store(false)

	cfg, err := a.store.GetWebDAVSyncConfig()
	if err != nil {
		return model.WebDAVSyncResult{}, err
	}
	client, err := webdavsync.NewBackend(cfg)
	if err != nil {
		return model.WebDAVSyncResult{}, err
	}

	start := time.Now()
	provider := webdavsync.NormalizeProvider(cfg.Provider)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	raw, err := client.Get(ctx, relPath)
	if err != nil {
		return model.WebDAVSyncResult{}, err
	}
	payload, env, err := webdavsync.DecodeEnvelope(raw, cfg.EncryptionPassword)
	if err != nil {
		return model.WebDAVSyncResult{}, err
	}

	res, err := a.applySyncPayload(payload, env, action)
	if err != nil {
		return model.WebDAVSyncResult{}, err
	}

	cfg.LastSyncAt = res.SyncedAt
	cfg.LastSyncAction = action
	cfg.LastSyncSummary = res.Summary
	cfg.LastSyncError = ""
	cfg.LastRemoteUpdatedAt = env.UpdatedAt
	_ = a.store.SaveWebDAVSyncConfig(cfg)

	log.Printf("[CloudSync] %s 成功（provider=%s, encrypted=%v, bytes=%d, warnings=%d, cost=%dms）：%s",
		action, provider, env.Encrypted, len(raw), len(res.Warnings), time.Since(start).Milliseconds(), res.Summary)
	if len(res.Warnings) > 0 {
		log.Printf("[CloudSync] %s 合并警告：%s", action, strings.Join(res.Warnings, "；"))
	}
	return res, nil
}

// clearMissingHomeSource 仅保留当前可用的默认首页源，失效的 ID 回退到全部播放源。
func clearMissingHomeSource(settings *model.AppSettings, sources []model.MediaSource) {
	if settings.DefaultHomeSourceID == "" {
		return
	}
	for _, src := range sources {
		if src.ID == settings.DefaultHomeSourceID {
			return
		}
	}
	settings.DefaultHomeSourceID = ""
}

// buildSyncPayload 采集所有需要同步的数据，自动剔除本地目录源及其关联的收藏/历史/已看记录。
func (a *App) buildSyncPayload() (webdavsync.SyncPayload, int, error) {
	allSources, err := a.store.ListSources()
	if err != nil {
		return webdavsync.SyncPayload{}, 0, err
	}
	localSourceIDs := make(map[string]struct{})
	syncSources := make([]model.MediaSource, 0, len(allSources))
	skippedLocal := 0
	for _, s := range allSources {
		if s.Type == model.SourceLocal {
			localSourceIDs[s.ID] = struct{}{}
			skippedLocal++
			continue
		}
		syncSources = append(syncSources, s)
	}

	settings, err := a.GetSettings()
	if err != nil {
		return webdavsync.SyncPayload{}, 0, err
	}
	settings = webdavsync.StripLocalShelfSettings(settings, localSourceIDs)
	// 只清理上传副本，避免把已删除或仅在本机存在的目录源 ID 带到其他设备。
	clearMissingHomeSource(&settings, syncSources)

	allFavs, err := a.store.ListFavorites()
	if err != nil {
		return webdavsync.SyncPayload{}, 0, err
	}
	syncFavs := make([]model.FavoriteRecord, 0, len(allFavs))
	for _, f := range allFavs {
		if _, isLocal := localSourceIDs[f.SourceID]; isLocal {
			continue
		}
		syncFavs = append(syncFavs, f)
	}

	allHistory, err := a.store.ListAllWatchHistory()
	if err != nil {
		return webdavsync.SyncPayload{}, 0, err
	}
	syncHistory := make([]model.WatchHistoryItem, 0, len(allHistory))
	for _, h := range allHistory {
		if _, isLocal := localSourceIDs[h.SourceID]; isLocal || h.SourceType == string(model.SourceLocal) {
			continue
		}
		syncHistory = append(syncHistory, h)
	}

	allPlayed, err := a.store.ListAllPlayedItems()
	if err != nil {
		return webdavsync.SyncPayload{}, 0, err
	}
	syncPlayed := make([]model.PlayedItemRecord, 0, len(allPlayed))
	for _, p := range allPlayed {
		if _, isLocal := localSourceIDs[p.SourceID]; isLocal {
			continue
		}
		syncPlayed = append(syncPlayed, p)
	}
	deletions, err := a.store.ListWatchHistoryDeletions()
	if err != nil {
		return webdavsync.SyncPayload{}, 0, err
	}
	sourceDeletions, err := a.store.ListSourceDeletions()
	if err != nil {
		return webdavsync.SyncPayload{}, 0, err
	}

	return webdavsync.SyncPayload{
		SchemaVersion:    webdavsync.CurrentSchemaVersion,
		AppVersion:       a.GetAppVersion(),
		ExportedAt:       time.Now().UnixMilli(),
		Sources:          syncSources,
		Settings:         settings,
		Favorites:        syncFavs,
		WatchHistory:     syncHistory,
		PlayedItems:      syncPlayed,
		HistoryDeletions: deletions,
		SourceDeletions:  sourceDeletions,
	}, skippedLocal, nil
}

// applySyncPayload 将解密后的远端载荷安全合并到本地数据库。
func (a *App) applySyncPayload(payload webdavsync.SyncPayload, env webdavsync.Envelope, action string) (model.WebDAVSyncResult, error) {
	var warnings []string

	// 先合并播放源删除记录并清理本机已同步移除的源，避免后续旧快照或预合并导致已删源复活。
	deletedSourceIDs, err := a.store.MergeSourceDeletions(payload.SourceDeletions)
	if err != nil {
		return model.WebDAVSyncResult{}, fmt.Errorf("合并播放源删除记录失败：%w", err)
	}
	for _, id := range deletedSourceIDs {
		a.lineFailoverMu.Lock()
		delete(a.lineFailovers, id)
		a.lineFailoverMu.Unlock()
		a.countMu.Lock()
		delete(a.remoteCounts, id)
		a.countMu.Unlock()
		a.invalidatePlayDetailCache(id, "")
		a.invalidateStreams(id)
		a.invalidateSourceAdminCache(id)
	}

	importedSources := 0
	skippedLocal := 0
	for _, src := range payload.Sources {
		if src.Type == model.SourceLocal {
			skippedLocal++
			continue
		}
		if strings.TrimSpace(src.Name) == "" {
			continue
		}
		if src.ID == "" {
			src.ID = newID()
		}
		// 普通拉取采用删除胜出策略拦截已删除源；历史快照恢复（restore）允许显式恢复并移除对应墓碑。
		if action != "restore" {
			deleted, derr := a.store.IsSourceDeleted(src.ID)
			if derr != nil {
				warnings = append(warnings, fmt.Sprintf("检查播放源 %q 删除状态失败：%v", src.Name, derr))
				continue
			}
			if deleted {
				continue
			}
		}
		// 线路配置随云同步更新，已配置设备保留本机选择的可用入口。
		a.lineFailoverMu.Lock()
		if current, err := a.store.GetSource(src.ID); err == nil && current != nil {
			for _, line := range src.Lines {
				if line.ID == current.ActiveLineID {
					src = sourceOnLine(src, line)
					break
				}
			}
		}
		err := a.store.SaveSource(src)
		delete(a.lineFailovers, src.ID)
		a.lineFailoverMu.Unlock()
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("播放源 %q 写入失败：%v", src.Name, err))
			continue
		}
		a.invalidatePlayDetailCache(src.ID, "")
		a.invalidateStreams(src.ID)
		a.invalidateSourceAdminCache(src.ID)
		importedSources++
	}

	// 旧包可能同时带回已拦截的源及其首页设置，按合并后实际存在的源校验，再一次性写入设置。
	curSources, err := a.store.ListSources()
	if err != nil {
		return model.WebDAVSyncResult{}, fmt.Errorf("读取同步后的播放源失败：%w", err)
	}
	clearMissingHomeSource(&payload.Settings, curSources)
	localSourceIDs := make(map[string]struct{})
	validSources := make(map[string]struct{})
	for _, s := range curSources {
		if s.Type == model.SourceLocal {
			localSourceIDs[s.ID] = struct{}{}
		} else {
			validSources[s.ID] = struct{}{}
		}
	}

	// 保留设备专属设置及尚未上传的本机主题、全局代理编辑。
	syncCfg, err := a.store.GetWebDAVSyncConfig()
	if err == nil {
		var merged model.AppSettings
		merged, err = a.mergeCloudAppSettings(payload.Settings, syncTargetKey(syncCfg), localSourceIDs, false)
		if err == nil {
			netproxy.Configure(merged)
		}
	}
	if err != nil {
		warnings = append(warnings, "全局设置写入失败："+err.Error())
	}

	// 合并收藏（仅写入当前有效的非本地源）
	importedFavs := 0
	for _, fav := range payload.Favorites {
		if strings.TrimSpace(fav.SourceID) == "" || strings.TrimSpace(fav.ItemID) == "" {
			continue
		}
		if _, ok := validSources[fav.SourceID]; !ok {
			continue
		}
		if err := a.store.UpsertFavorite(fav.SourceID, fav.ItemID, fav.CreatedAt); err != nil {
			continue
		}
		importedFavs++
	}

	// 先合并删除范围，随后拦截快照内较旧的历史与已看标记。
	if err := a.store.MergeWatchHistoryDeletions(payload.HistoryDeletions); err != nil {
		return model.WebDAVSyncResult{}, fmt.Errorf("合并观看历史删除记录失败：%w", err)
	}
	mergedHistory, err := a.store.MergeWatchHistoryBatch(payload.WatchHistory)
	if err != nil {
		warnings = append(warnings, "观看历史合并失败："+err.Error())
	}
	mergedPlayed, err := a.store.MergePlayedItemsBatch(payload.PlayedItems)
	if err != nil {
		warnings = append(warnings, "已看标记合并失败："+err.Error())
	}

	summary := fmt.Sprintf(
		"已同步 %d 个播放源、更新 %d 条观看历史、%d 条收藏、%d 条已看标记",
		importedSources, mergedHistory, importedFavs, mergedPlayed,
	)
	if len(deletedSourceIDs) > 0 {
		summary = fmt.Sprintf(
			"已同步 %d 个播放源（移除 %d 个）、更新 %d 条观看历史、%d 条收藏、%d 条已看标记",
			importedSources, len(deletedSourceIDs), mergedHistory, importedFavs, mergedPlayed,
		)
	}
	return model.WebDAVSyncResult{
		Action:          action,
		Summary:         summary,
		SyncedAt:        time.Now().UnixMilli(),
		Encrypted:       env.Encrypted,
		SkippedLocalSrc: skippedLocal,
		Stats: model.SyncPayloadStats{
			Sources:      importedSources,
			Favorites:    importedFavs,
			WatchHistory: mergedHistory,
			PlayedItems:  mergedPlayed,
		},
		Warnings: warnings,
	}, nil
}

// pruneWebDAVSnapshots 清理超出上限的旧历史快照，仅保留最新 maxKeep 份。
func (a *App) pruneWebDAVSnapshots(ctx context.Context, client webdavsync.Backend, maxKeep int) {
	if maxKeep <= 0 {
		return
	}
	entries, err := client.ListDir(ctx, webdavsync.SnapshotsDirName)
	if err != nil {
		return
	}
	var snaps []webdavsync.RemoteEntry
	for _, e := range entries {
		if !e.IsDir && strings.HasSuffix(e.Name, ".zip") {
			snaps = append(snaps, e)
		}
	}
	if len(snaps) <= maxKeep {
		return
	}
	for _, old := range snaps[maxKeep:] {
		_ = client.Delete(ctx, webdavsync.SnapshotsDirName+"/"+old.Name)
	}
}

const (
	autoWebDAVStartupDelay      = 2500 * time.Millisecond
	autoWebDAVPushDebounce      = 60 * time.Second
	autoWebDAVSnapshotThrottle  = 30 * time.Minute
	autoWebDAVShutdownFlushWait = 4 * time.Second
)

// startAutoWebDAVSync 在应用启动完成后延迟后台静默拉取远端同步包。
func (a *App) startAutoWebDAVSync() {
	go func() {
		time.Sleep(autoWebDAVStartupDelay)
		a.checkCloudUpdates()
		a.webdavAutoMu.Lock()
		a.resumePendingLocked("startup")
		a.webdavAutoMu.Unlock()
	}()
}

// PullCloudUpdatesIfIdle 检查到期的云端更新，并在回到窗口时恢复待上传任务。
func (a *App) PullCloudUpdatesIfIdle() {
	go func() {
		a.checkCloudUpdates()
		a.webdavAutoMu.Lock()
		defer a.webdavAutoMu.Unlock()
		a.resumePendingLocked("foreground")
	}()
}

// cloudWindowInForeground 通过原生窗口判断状态，后台计时不依赖 WebView。
func (a *App) cloudWindowInForeground() bool {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	return w != nil && !w.IsDestroyed() && w.IsVisible() && !w.IsMinimized() && w.IsFocused()
}

// cloudSyncAllowed 应用设备的后台同步偏好，调用时不得持有调度锁。
func (a *App) cloudSyncAllowed(cfg model.WebDAVSyncConfig) bool {
	return cfg.AllowBackgroundSync || a.cloudWindowInForeground()
}

// cloudPullInterval 为事件触发模式保留最短检查间隔。
func cloudPullInterval(cfg model.WebDAVSyncConfig) time.Duration {
	if cfg.PullIntervalMinutes == 0 {
		return 30 * time.Second
	}
	return time.Duration(cfg.PullIntervalMinutes) * time.Minute
}

// checkCloudUpdates 让启动、窗口事件和后台定时器共用同一个拉取入口。
func (a *App) checkCloudUpdates() {
	a.runAutoWebDAVPull()
	if a.store == nil {
		return
	}
	// 原生窗口状态查询可能切回主线程，必须在获取调度锁之前完成。
	foreground := a.cloudWindowInForeground()
	a.webdavAutoMu.Lock()
	defer a.webdavAutoMu.Unlock()
	a.stopCloudPullTimerLocked()
	a.scheduleCloudPullLocked(foreground)
}

// stopCloudPullTimerLocked 停止旧计时器，调用时持有 webdavAutoMu。
func (a *App) stopCloudPullTimerLocked() {
	if a.webdavPullTimer != nil {
		a.webdavPullTimer.Stop()
		a.webdavPullTimer = nil
	}
}

// scheduleCloudPullLocked 按上次检查时间安排下一次，忙碌时短暂等待。
func (a *App) scheduleCloudPullLocked(foreground bool) {
	if a.webdavAutoClosing || a.store == nil {
		return
	}
	cfg, err := a.store.GetWebDAVSyncConfig()
	if err != nil || !cfg.AutoSyncEnabled || !webdavsync.IsConfigured(cfg) ||
		(!cfg.AllowBackgroundSync && !foreground) || (cfg.PullIntervalMinutes == 0 && !a.webdavPullRetry) {
		return
	}
	delay := max(5*time.Second, time.Until(a.webdavLastPullAt.Add(cloudPullInterval(cfg))))
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		a.webdavAutoMu.Lock()
		if a.webdavPullTimer != timer {
			a.webdavAutoMu.Unlock()
			return
		}
		a.webdavPullTimer = nil
		a.webdavAutoMu.Unlock()
		a.checkCloudUpdates()
	})
	a.webdavPullTimer = timer
}

// runAutoWebDAVPull 后台静默检查远端是否有更新的同步包并合并到本地。
func (a *App) runAutoWebDAVPull() {
	if a.store == nil {
		return
	}
	if !a.webdavSyncRunning.CompareAndSwap(false, true) {
		return
	}
	defer a.webdavSyncRunning.Store(false)

	cfg, err := a.store.GetWebDAVSyncConfig()
	if err != nil || !cfg.AutoSyncEnabled || !webdavsync.IsConfigured(cfg) {
		return
	}
	if !a.cloudSyncAllowed(cfg) {
		return
	}
	target := syncTargetKey(cfg)
	interval := cloudPullInterval(cfg)
	a.webdavAutoMu.Lock()
	if a.webdavAutoClosing || (a.webdavLastPullTarget == target && time.Since(a.webdavLastPullAt) < interval) {
		a.webdavAutoMu.Unlock()
		return
	}
	a.webdavAutoMu.Unlock()

	// 播放或扫描期间继续保留这次检查，等空闲后再读取远端。
	provider := webdavsync.NormalizeProvider(cfg.Provider)
	activeScan, _ := a.hasActiveScans()
	playing := a.player != nil && a.player.GetPlaybackState().Active
	busy := activeScan || playing
	a.webdavAutoMu.Lock()
	a.webdavPullRetry = busy
	if busy || a.webdavAutoClosing {
		a.webdavAutoMu.Unlock()
		if busy {
			log.Printf("[CloudSync] 自动拉取延后（provider=%s, scanning=%t, playing=%t）", provider, activeScan, playing)
		}
		return
	}
	if a.webdavLastPullTarget != target {
		a.webdavPullRevision = ""
	}
	a.webdavLastPullTarget, a.webdavLastPullAt = target, time.Now()
	revision := a.webdavPullRevision
	a.webdavAutoMu.Unlock()

	start := time.Now()
	client, err := webdavsync.NewBackend(cfg)
	if err != nil {
		a.recordWebDAVSyncError(cfg, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	raw, nextRevision, err := client.GetIfChanged(ctx, webdavsync.SyncFileName, revision)
	if errors.Is(err, webdavsync.ErrNotModified) {
		if cfg.LastSyncError != "" {
			cfg.LastSyncError = ""
			_ = a.store.SaveWebDAVSyncConfig(cfg)
		}
		return
	}
	if err != nil {
		if errors.Is(err, webdavsync.ErrNotFound) {
			// 远端尚未创建同步文件，静默跳过
			return
		}
		a.recordWebDAVSyncError(cfg, err)
		return
	}

	env, err := webdavsync.PeekEnvelope(raw)
	if err != nil {
		a.recordWebDAVSyncError(cfg, err)
		return
	}
	// 仅缓存已读取并成功处理的版本，读取或导入失败留待下次重试。
	rememberRevision := func() {
		a.webdavAutoMu.Lock()
		a.webdavPullRevision = nextRevision
		a.webdavAutoMu.Unlock()
	}
	// 远端时间戳不比上次同步更新时，无需重复合并
	if cfg.LastRemoteUpdatedAt > 0 && env.UpdatedAt <= cfg.LastRemoteUpdatedAt {
		rememberRevision()
		if cfg.LastSyncError != "" {
			cfg.LastSyncError = ""
			_ = a.store.SaveWebDAVSyncConfig(cfg)
		}
		return
	}

	payload, fullEnv, err := webdavsync.DecodeEnvelope(raw, cfg.EncryptionPassword)
	if err != nil {
		a.recordWebDAVSyncError(cfg, err)
		return
	}
	res, err := a.applySyncPayload(payload, fullEnv, "auto-pull")
	if err != nil {
		a.recordWebDAVSyncError(cfg, err)
		return
	}

	cfg.LastSyncAt = res.SyncedAt
	cfg.LastSyncAction = "auto-pull"
	cfg.LastSyncSummary = res.Summary
	cfg.LastSyncError = ""
	cfg.LastRemoteUpdatedAt = fullEnv.UpdatedAt
	if err := a.store.SaveWebDAVSyncConfig(cfg); err == nil {
		rememberRevision()
	}

	log.Printf("[CloudSync] 自动拉取完成（provider=%s, encrypted=%v, bytes=%d, warnings=%d, cost=%dms）：%s",
		provider, fullEnv.Encrypted, len(raw), len(res.Warnings), time.Since(start).Milliseconds(), res.Summary)
	if len(res.Warnings) > 0 {
		log.Printf("[CloudSync] 自动拉取合并警告：%s", strings.Join(res.Warnings, "；"))
	}
	a.emitWebDAVSynced(res)
}

// scheduleAutoWebDAVPush 标记有待上传的变更并重置 60 秒防抖定时器（合并短时间内的多次修改）。
func (a *App) scheduleAutoWebDAVPush(reason string) {
	if a.store == nil {
		return
	}
	a.webdavAutoMu.Lock()
	defer a.webdavAutoMu.Unlock()
	cfg, err := a.store.GetWebDAVSyncConfig()
	if err != nil || !cfg.AutoSyncEnabled || !webdavsync.IsConfigured(cfg) {
		return
	}
	// 每次变更分配独立版本，避免重启后计数器从零开始与旧任务冲突。
	if err := a.store.MarkSyncPending(syncTargetKey(cfg), newID()); err != nil {
		log.Printf("[CloudSync] 保存待上传版本失败：%v", err)
		return
	}
	log.Printf("[CloudSync] 已加入自动上传防抖队列（provider=%s, reason=%s, delay=%ds）",
		webdavsync.NormalizeProvider(cfg.Provider), reason, int(autoWebDAVPushDebounce.Seconds()))
	a.webdavPushDue = time.Now().Add(autoWebDAVPushDebounce)
	a.stopAutoTimerLocked()
	a.resumePendingLocked(reason)
}

// scheduleAutoWebDAVPushForSource 仅在目标播放源不是本地目录源时才触发自动同步防抖上传。
func (a *App) scheduleAutoWebDAVPushForSource(sourceID, reason string) {
	if a.store == nil {
		return
	}
	if strings.TrimSpace(sourceID) != "" {
		if src, err := a.store.GetSource(sourceID); err == nil && src != nil && src.Type == model.SourceLocal {
			return
		}
	}
	a.scheduleAutoWebDAVPush(reason)
}

// stopAutoTimerLocked 取消定时器但保留数据库中的待上传版本，调用时持有 webdavAutoMu。
func (a *App) stopAutoTimerLocked() {
	if a.webdavAutoTimer != nil {
		a.webdavAutoTimer.Stop()
		a.webdavAutoTimer = nil
	}
}

// resumePendingLocked 恢复待同步任务，忙碌、断网或失败时延时重试，不覆盖新变更的防抖时间。
func (a *App) resumePendingLocked(reason string) {
	if a.webdavAutoClosing || a.webdavAutoTimer != nil || a.store == nil {
		return
	}
	cfg, err := a.store.GetWebDAVSyncConfig()
	if err != nil || !cfg.AutoSyncEnabled || !webdavsync.IsConfigured(cfg) {
		return
	}
	version, err := a.store.PendingSyncVersion(syncTargetKey(cfg))
	if err != nil || version == "" {
		return
	}
	if a.webdavPushDue.IsZero() {
		a.webdavPushDue = time.Now().Add(autoWebDAVPushDebounce)
	}
	var timer *time.Timer
	timer = time.AfterFunc(max(0, time.Until(a.webdavPushDue)), func() {
		a.webdavAutoMu.Lock()
		if a.webdavAutoTimer != timer {
			a.webdavAutoMu.Unlock()
			return
		}
		a.webdavAutoTimer = nil
		a.webdavAutoMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if paused := a.runAutoWebDAVPush(ctx, reason); paused {
			// 保留原截止时间，回到前台时继续处理。
			return
		}
		a.webdavAutoMu.Lock()
		// 失败或被其他同步占用时限速重试，保留并发变更设置的期限。
		if !a.webdavPushDue.After(time.Now()) {
			a.webdavPushDue = time.Now().Add(autoWebDAVPushDebounce)
		}
		a.resumePendingLocked("retry")
		a.webdavAutoMu.Unlock()
	})
	a.webdavAutoTimer = timer
}

// confirmUpload 上传成功只清除对应版本，手动拉取不消费本地待上传任务。
func (a *App) confirmUpload(cfg model.WebDAVSyncConfig, version string) {
	a.webdavAutoMu.Lock()
	defer a.webdavAutoMu.Unlock()
	target := syncTargetKey(cfg)
	if err := a.store.ConfirmSyncVersion(target, version); err != nil {
		log.Printf("[CloudSync] 确认上传失败：%v", err)
	}
	if pending, err := a.store.PendingSyncVersion(target); err == nil && pending == "" {
		a.webdavPushDue = time.Time{}
		a.stopAutoTimerLocked()
	} else {
		a.resumePendingLocked("pending")
	}
}

// flushAutoWebDAVSyncOnShutdown 限时提交，未完成的版本下次启动继续处理。
func (a *App) flushAutoWebDAVSyncOnShutdown() {
	a.webdavAutoMu.Lock()
	a.webdavAutoClosing = true
	a.stopCloudPullTimerLocked()
	a.stopAutoTimerLocked()
	a.webdavAutoMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), autoWebDAVShutdownFlushWait)
	defer cancel()
	a.runAutoWebDAVPush(ctx, "shutdown")
}

// runAutoWebDAVPush 执行自动上传：先探测远端时间戳，若远端更新则先合并防多设备互相覆盖，再节流归档快照并上传。返回值表示任务因处于后台而暂停。
func (a *App) runAutoWebDAVPush(ctx context.Context, reason string) (paused bool) {
	if a.store == nil {
		return
	}
	if !a.webdavSyncRunning.CompareAndSwap(false, true) {
		return
	}
	defer a.webdavSyncRunning.Store(false)

	cfg, err := a.store.GetWebDAVSyncConfig()
	if err != nil || !cfg.AutoSyncEnabled || !webdavsync.IsConfigured(cfg) {
		return
	}
	provider := webdavsync.NormalizeProvider(cfg.Provider)
	if reason != "shutdown" && !a.cloudSyncAllowed(cfg) {
		log.Printf("[CloudSync] 自动上传因窗口位于后台已暂停（provider=%s, reason=%s）", provider, reason)
		return true
	}
	version, err := a.store.PendingSyncVersion(syncTargetKey(cfg))
	if err != nil || version == "" {
		return
	}

	start := time.Now()
	client, err := webdavsync.NewBackend(cfg)
	if err != nil {
		a.recordWebDAVSyncError(cfg, err)
		return
	}
	if err := client.EnsureDir(ctx, ""); err != nil {
		a.recordWebDAVSyncError(cfg, err)
		return
	}

	// 1. 探测远端现有同步包：若另一台设备更新过，先合并再上传，避免盲目覆盖
	var oldRaw []byte
	if existingRaw, gerr := client.Get(ctx, webdavsync.SyncFileName); gerr == nil {
		// 只允许明确不存在的文件直接新建。即使时间戳没变化，也要完整校验旧包。
		oldRaw = existingRaw
		remotePayload, decodedEnv, derr := webdavsync.DecodeEnvelope(existingRaw, cfg.EncryptionPassword)
		if derr != nil {
			a.recordWebDAVSyncError(cfg, fmt.Errorf("远端同步包校验失败，已阻止覆盖：%w", derr))
			return
		}
		if decodedEnv.UpdatedAt > cfg.LastRemoteUpdatedAt {
			activeScan, _ := a.hasActiveScans()
			playing := a.player != nil && a.player.GetPlaybackState().Active
			if activeScan || playing {
				log.Printf("[CloudSync] 上传前发现远端更新，但本机忙碌暂缓预合并（provider=%s, scanning=%t, playing=%t）",
					provider, activeScan, playing)
				return
			}
			log.Printf("[CloudSync] 上传前检测到远端更新，先执行预合并（provider=%s, remoteUpdatedAt=%d, localUpdatedAt=%d, remoteDevice=%q）",
				provider, decodedEnv.UpdatedAt, cfg.LastRemoteUpdatedAt, decodedEnv.DeviceName)
			res, aerr := a.applySyncPayload(remotePayload, decodedEnv, "auto-pull")
			if aerr != nil {
				a.recordWebDAVSyncError(cfg, aerr)
				return
			}
			if len(res.Warnings) > 0 {
				a.recordWebDAVSyncError(cfg, fmt.Errorf("远端数据合并不完整，已阻止覆盖：%s", strings.Join(res.Warnings, "；")))
				return
			}
			log.Printf("[CloudSync] 上传前预合并完成（provider=%s）：%s", provider, res.Summary)
			a.emitWebDAVSynced(res)
		}
	} else if !errors.Is(gerr, webdavsync.ErrNotFound) {
		a.recordWebDAVSyncError(cfg, gerr)
		return
	}

	edits, err := a.store.CloudSettingsEdits(syncTargetKey(cfg))
	if err != nil {
		a.recordWebDAVSyncError(cfg, err)
		return
	}
	// 2. 打包最新本地状态并编码为 ZIP
	payload, skippedLocal, err := a.buildSyncPayload()
	if err != nil {
		a.recordWebDAVSyncError(cfg, err)
		return
	}
	encoded, env, err := webdavsync.EncodeEnvelope(payload, a.GetAppVersion(), cfg.EncryptionPassword)
	if err != nil {
		a.recordWebDAVSyncError(cfg, err)
		return
	}

	// 3. 自动上传快照节流：距离上次归档满 30 分钟才写新快照，避免刷爆历史快照
	nowMs := time.Now().UnixMilli()
	if cfg.MaxSnapshots > 0 && len(oldRaw) > 0 && (cfg.LastSnapshotAt <= 0 || time.Duration(nowMs-cfg.LastSnapshotAt)*time.Millisecond >= autoWebDAVSnapshotThrottle) {
		if serr := client.EnsureDir(ctx, webdavsync.SnapshotsDirName); serr == nil {
			snapName := fmt.Sprintf("anikino-sync-%s.zip", time.Now().Format("20060102-150405"))
			if perr := client.Put(ctx, webdavsync.SnapshotsDirName+"/"+snapName, oldRaw, "application/zip"); perr == nil {
				cfg.LastSnapshotAt = nowMs
				a.pruneWebDAVSnapshots(ctx, client, cfg.MaxSnapshots)
			} else {
				log.Printf("[CloudSync] 自动上传旧快照归档失败（provider=%s）：%v", provider, perr)
			}
		} else {
			log.Printf("[CloudSync] 创建快照目录失败（provider=%s）：%v", provider, serr)
		}
	}

	if err := client.Put(ctx, webdavsync.SyncFileName, encoded, "application/zip"); err != nil {
		a.recordWebDAVSyncError(cfg, err)
		return
	}

	summary := fmt.Sprintf(
		"自动上传 %d 个播放源、%d 条观看历史、%d 条收藏、%d 条已看标记",
		env.Stats.Sources, env.Stats.WatchHistory, env.Stats.Favorites, env.Stats.PlayedItems,
	)
	if skippedLocal > 0 {
		summary += fmt.Sprintf("（跳过 %d 个本地源）", skippedLocal)
	}

	cfg.LastSyncAt = env.UpdatedAt
	cfg.LastSyncAction = "auto-push"
	cfg.LastSyncSummary = summary
	cfg.LastSyncError = ""
	cfg.LastRemoteUpdatedAt = env.UpdatedAt
	if err := a.store.SaveWebDAVSyncConfig(cfg); err != nil {
		log.Printf("[CloudSync] 保存进度失败（provider=%s）：%v", provider, err)
		return
	}
	if err := a.store.ConfirmCloudSettingsEdits(syncTargetKey(cfg), edits); err != nil {
		log.Printf("[CloudSync] 确认主题与代理设置上传失败：%v", err)
	}
	a.confirmUpload(cfg, version)
	log.Printf("[CloudSync] 自动上传成功（provider=%s, reason=%s, encrypted=%v, bytes=%d, cost=%dms）：%s",
		provider, reason, env.Encrypted, len(encoded), time.Since(start).Milliseconds(), summary)
	return false
}

func (a *App) recordWebDAVSyncError(cfg model.WebDAVSyncConfig, err error) {
	if err == nil || a.store == nil {
		return
	}
	log.Printf("[CloudSync] 自动同步异常（provider=%s）：%v", webdavsync.NormalizeProvider(cfg.Provider), err)
	cfg.LastSyncError = err.Error()
	_ = a.store.SaveWebDAVSyncConfig(cfg)
	a.emitWebDAVSynced(model.WebDAVSyncResult{
		Action:   "auto-error",
		Error:    err.Error(),
		SyncedAt: time.Now().UnixMilli(),
	})
}

func (a *App) emitWebDAVSynced(res model.WebDAVSyncResult) {
	a.winMu.RLock()
	w := a.mainWin
	a.winMu.RUnlock()
	if w != nil {
		_ = webdavSyncEvent.Emit(w, res)
		// 仅在桌面窗口已初始化时调用原生通知，避免等待尚未启动的 UI 事件循环。
		if res.Action == "auto-error" {
			a.sendSystemNotification("cloud-sync-error", "sync", "自动云同步失败", "", res.Error)
		}
	}
}
