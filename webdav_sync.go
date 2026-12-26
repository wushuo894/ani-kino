package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"github.com/wushuo894/ani-kino/internal/webdavsync"
)

// GetWebDAVSyncConfig 读取本地 WebDAV 手动同步配置（不随同步包上传）。
func (a *App) GetWebDAVSyncConfig() (model.WebDAVSyncConfig, error) {
	return a.store.GetWebDAVSyncConfig()
}

// SaveWebDAVSyncConfig 保存本地 WebDAV 手动同步配置，同时保留已有同步历史元信息。
func (a *App) SaveWebDAVSyncConfig(cfg model.WebDAVSyncConfig) error {
	prev, err := a.store.GetWebDAVSyncConfig()
	if err == nil {
		if cfg.LastSyncAt == 0 {
			cfg.LastSyncAt = prev.LastSyncAt
		}
		if cfg.LastSyncAction == "" {
			cfg.LastSyncAction = prev.LastSyncAction
		}
		if cfg.LastSyncSummary == "" {
			cfg.LastSyncSummary = prev.LastSyncSummary
		}
		if cfg.LastRemoteUpdatedAt == 0 {
			cfg.LastRemoteUpdatedAt = prev.LastRemoteUpdatedAt
		}
	}
	return a.store.SaveWebDAVSyncConfig(cfg)
}

// TestWebDAVSync 测试 WebDAV 连通性、目录读写权限，并探测远端是否已有同步包及其明文摘要。
func (a *App) TestWebDAVSync(cfg model.WebDAVSyncConfig) (model.WebDAVRemoteInfo, error) {
	client, err := webdavsync.NewClient(cfg)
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
	client, err := webdavsync.NewClient(cfg)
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

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	if err := client.EnsureDir(ctx, ""); err != nil {
		return model.WebDAVSyncResult{}, err
	}

	var warnings []string
	// 上传前尽量将远端旧主文件归档为历史快照，避免误覆盖无法回滚
	if cfg.MaxSnapshots > 0 {
		if oldRaw, gerr := client.Get(ctx, webdavsync.SyncFileName); gerr == nil && len(oldRaw) > 0 {
			if serr := client.EnsureDir(ctx, webdavsync.SnapshotsDirName); serr == nil {
				snapName := fmt.Sprintf("anikino-sync-%s.zip", time.Now().Format("20060102-150405"))
				if perr := client.Put(ctx, webdavsync.SnapshotsDirName+"/"+snapName, oldRaw, "application/zip"); perr != nil {
					warnings = append(warnings, "旧快照归档失败："+perr.Error())
				} else {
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
	cfg.LastRemoteUpdatedAt = env.UpdatedAt
	_ = a.store.SaveWebDAVSyncConfig(cfg)

	log.Printf("[WebDAVSync] 上传成功：%s（加密=%v）", summary, env.Encrypted)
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
	client, err := webdavsync.NewClient(cfg)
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
	client, err := webdavsync.NewClient(cfg)
	if err != nil {
		return model.WebDAVSyncResult{}, err
	}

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
	cfg.LastRemoteUpdatedAt = env.UpdatedAt
	_ = a.store.SaveWebDAVSyncConfig(cfg)

	log.Printf("[WebDAVSync] %s 成功：%s", action, res.Summary)
	return res, nil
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

	return webdavsync.SyncPayload{
		SchemaVersion: webdavsync.CurrentSchemaVersion,
		AppVersion:    a.GetAppVersion(),
		ExportedAt:    time.Now().UnixMilli(),
		Sources:       syncSources,
		Settings:      settings,
		Favorites:     syncFavs,
		WatchHistory:  syncHistory,
		PlayedItems:   syncPlayed,
	}, skippedLocal, nil
}

// applySyncPayload 将解密后的远端载荷安全合并到本地数据库。
func (a *App) applySyncPayload(payload webdavsync.SyncPayload, env webdavsync.Envelope, action string) (model.WebDAVSyncResult, error) {
	var warnings []string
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
		if err := a.store.SaveSource(src); err != nil {
			warnings = append(warnings, fmt.Sprintf("播放源 %q 写入失败：%v", src.Name, err))
			continue
		}
		importedSources++
	}

	// 合并通用设置并保留本机窗口、硬件解码与本地路径专属配置
	localSettings, err := a.GetSettings()
	if err == nil {
		mergedSettings := webdavsync.MergeDeviceLocalSettings(localSettings, payload.Settings)
		if err := a.store.SaveSettings(mergedSettings); err != nil {
			warnings = append(warnings, "全局设置写入失败："+err.Error())
		} else {
			netproxy.Configure(mergedSettings)
		}
	}

	// 合并收藏（仅写入当前有效的非本地源）
	importedFavs := 0
	validSources := make(map[string]struct{})
	if curSources, err := a.store.ListSources(); err == nil {
		for _, s := range curSources {
			if s.Type != model.SourceLocal {
				validSources[s.ID] = struct{}{}
			}
		}
	}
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

	// 按时间戳较新者胜出合并观看历史与已看标记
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
func (a *App) pruneWebDAVSnapshots(ctx context.Context, client *webdavsync.Client, maxKeep int) {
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
