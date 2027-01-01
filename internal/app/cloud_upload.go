package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/webdavsync"
)

var errCloudBusy = errors.New("当前正在播放或扫描，请空闲后再合并云端数据")

// syncDigest 记录已经完整处理过的主文件，文件时间只用于显示。
func syncDigest(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }

// resetCloudRevision 手动操作或写入主文件后清空旧的条件请求缓存。
func (a *App) resetCloudRevision() {
	a.webdavAutoMu.Lock()
	a.webdavPullRevision = ""
	a.webdavAutoMu.Unlock()
}

// PushWebDAVSync 手动上传前合并云端数据，避免离线设备覆盖新版本。
func (a *App) PushWebDAVSync() (model.WebDAVSyncResult, error) {
	return a.manualCloudUpload(false)
}

// ForcePushWebDAVSync 仅供用户明确确认后使用，先归档旧主文件，再用本机数据替换。
func (a *App) ForcePushWebDAVSync() (model.WebDAVSyncResult, error) {
	return a.manualCloudUpload(true)
}

// manualCloudUpload 与后台同步共用任务锁和上传确认机制。
func (a *App) manualCloudUpload(force bool) (model.WebDAVSyncResult, error) {
	if !a.webdavSyncRunning.CompareAndSwap(false, true) {
		return model.WebDAVSyncResult{}, errors.New("已有云同步任务正在进行中，请稍候")
	}
	defer a.webdavSyncRunning.Store(false)
	cfg, err := a.store.GetWebDAVSyncConfig()
	if err != nil {
		return model.WebDAVSyncResult{}, err
	}
	version, err := a.store.PendingSyncVersion(syncTargetKey(cfg))
	if err != nil {
		return model.WebDAVSyncResult{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return a.uploadCloud(ctx, cfg, version, false, force)
}

// mergeBeforeUpload 只有用户明确要求覆盖时才允许跳过旧包校验及合并。
func (a *App) mergeBeforeUpload(raw []byte, cfg model.WebDAVSyncConfig, retry bool) (webdavsync.SyncPayload, error) {
	remote, env, err := webdavsync.DecodeEnvelope(raw, cfg.EncryptionPassword)
	if err != nil {
		return webdavsync.SyncPayload{}, fmt.Errorf("云端文件无法读取，已停止上传：%w", err)
	}
	if !retry && syncDigest(raw) == cfg.LastRemoteDigest {
		return remote, nil
	}
	if active, _ := a.hasActiveScans(); active || (a.player != nil && a.player.GetPlaybackState().Active) {
		return webdavsync.SyncPayload{}, errCloudBusy
	}
	result, err := a.applySyncPayload(remote, env, "auto-pull")
	if err != nil {
		return webdavsync.SyncPayload{}, fmt.Errorf("云端合并未完成，已停止上传：%w", err)
	}
	a.emitWebDAVSynced(result)
	return remote, nil
}

// archiveCloudFile 将本次实际读取的原始包留作快照，避免同秒上传覆盖之前的快照。
func (a *App) archiveCloudFile(ctx context.Context, client webdavsync.Backend, raw []byte) error {
	if err := client.EnsureDir(ctx, webdavsync.SnapshotsDirName); err != nil {
		return err
	}
	path := webdavsync.SnapshotsDirName + "/anikino-sync-" + time.Now().Format("20060102-150405") + "-" + newID() + ".zip"
	if err := client.Put(ctx, path, raw, "application/zip"); err != nil {
		return err
	}
	return nil
}

// uploadCloud 每次冲突均重新下载、合并和打包。只有条件写入成功才能确认本机待传版本。
func (a *App) uploadCloud(ctx context.Context, cfg model.WebDAVSyncConfig, version string, auto, force bool) (model.WebDAVSyncResult, error) {
	var empty model.WebDAVSyncResult
	client, err := webdavsync.NewBackend(cfg)
	if err != nil {
		return empty, err
	}
	if err = client.EnsureDir(ctx, ""); err != nil {
		return empty, err
	}
	target := syncTargetKey(cfg)
	archived := false
	for attempt := 0; attempt < 3; attempt++ {
		var remote webdavsync.SyncPayload
		old, revision, err := client.GetIfChanged(ctx, webdavsync.SyncFileName, "")
		switch {
		case errors.Is(err, webdavsync.ErrNotFound):
			old = nil
		case err != nil:
			return empty, err
		case !force:
			remote, err = a.mergeBeforeUpload(old, cfg, attempt > 0)
			if err != nil {
				return empty, err
			}
		}
		edits, err := a.store.CloudSettingsEdits(target)
		if err != nil {
			return empty, err
		}
		// 在采集源列表之前固定编辑版本。传输期间的再次修改必须留给下一次上传。
		pending, restores, err := a.store.SourceSyncState()
		if err != nil {
			return empty, err
		}
		payload, skipped, err := a.collectSyncPayload(restores, remote)
		if err != nil {
			return empty, err
		}
		encoded, env, err := webdavsync.EncodeEnvelope(payload, a.GetAppVersion(), cfg.EncryptionPassword)
		if err != nil {
			return empty, err
		}

		var warnings []string
		if old != nil && (!auto || cfg.LastSnapshotAt == 0 || time.Since(time.UnixMilli(cfg.LastSnapshotAt)) >= autoWebDAVSnapshotThrottle) {
			if err := a.archiveCloudFile(ctx, client, old); err != nil {
				if force {
					return empty, fmt.Errorf("无法归档旧文件，已取消覆盖：%w", err)
				}
				warnings = append(warnings, "旧快照归档失败："+err.Error())
				log.Printf("[CloudSync] 归档快照失败：%v", err)
			} else {
				archived = true
				cfg.LastSnapshotAt = time.Now().UnixMilli()
			}
		}
		err = client.PutIfUnchanged(ctx, webdavsync.SyncFileName, encoded, old, revision)
		if errors.Is(err, webdavsync.ErrConflict) && !force {
			continue
		}
		if err != nil {
			return empty, err
		}
		a.resetCloudRevision()
		action, label := "push", "已合并并上传"
		if auto {
			action, label = "auto-push", "自动上传"
		} else if force {
			label = "已覆盖上传"
		}
		summary := fmt.Sprintf("%s %d 个播放源、%d 条观看历史、%d 条收藏、%d 条已看标记", label, env.Stats.Sources, env.Stats.WatchHistory, env.Stats.Favorites, env.Stats.PlayedItems)
		if skipped > 0 {
			summary += fmt.Sprintf("（跳过 %d 个本地源）", skipped)
		}
		cfg.LastSyncAt, cfg.LastRemoteUpdatedAt = env.UpdatedAt, env.UpdatedAt
		cfg.LastSyncAction, cfg.LastSyncSummary, cfg.LastSyncError = action, summary, ""
		cfg.LastRemoteDigest = syncDigest(encoded)
		if err := a.store.ConfirmSourceEdits(pending); err != nil {
			return empty, err
		}
		if err := a.store.ConfirmCloudSettingsEdits(target, edits); err != nil {
			return empty, err
		}
		if err := a.store.SaveWebDAVSyncConfig(cfg); err != nil {
			return empty, err
		}
		a.confirmUpload(cfg, version)
		// 只有主文件成功提交才淘汰旧快照，冲突重试不能提前消耗用户的回滚历史。
		if archived {
			a.pruneWebDAVSnapshots(ctx, client, cfg.MaxSnapshots)
		}
		log.Printf("[CloudSync] %s，重试 %d 次", summary, attempt)
		return model.WebDAVSyncResult{Action: action, Summary: summary, SyncedAt: env.UpdatedAt, Encrypted: env.Encrypted, Stats: env.Stats, SkippedLocalSrc: skipped, Warnings: warnings}, nil
	}
	return empty, fmt.Errorf("多次写入冲突，已保留本机改动：%w", webdavsync.ErrConflict)
}
