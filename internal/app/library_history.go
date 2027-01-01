package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

// ListContinueWatching 返回首页继续观看列表（Emby/Jellyfin/Plex 纯走服务端，本地/ANI-RSS 走本地存储）。
func (a *App) ListContinueWatching(sourceID string, limit int) ([]model.ContinueWatchingItem, error) {
	if limit <= 0 {
		limit = 24
	}
	if sourceID == "" {
		items, err := a.aggregateHomeContinueWatching(limit, nil, nil, nil)
		return items[:min(len(items), limit)], err
	}
	cfg, _ := a.store.GetSettings()
	excluded := excludedShelvesBySource(cfg.ContinueHiddenShelves, sourceID)
	if len(excluded) == 0 {
		return a.listContinueWatching(sourceID, limit)
	}
	list, err := a.listContinueWatching(sourceID, max(limit, min(limit, 50)*4))
	list = a.filterPlaybackShelves(list, excluded)
	return list[:min(len(list), limit)], err
}

// listContinueWatching 读取续播候选并合并待同步进度，随后再按展示设置筛选。
func (a *App) listContinueWatching(sourceID string, limit int) ([]model.ContinueWatchingItem, error) {
	list := make([]model.ContinueWatchingItem, 0)

	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) {
		return list, nil
	}
	if hp, ok := a.registry.AsHistory(src.Type); ok {
		remote, _, remoteErr := readHistoryWithSourceLine(a, *src, 12*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.ContinueWatchingItem, error) {
			return hp.ListContinueWatching(ctx, candidate, limit)
		})
		local, _ := a.store.ListContinueWatchingForSource(sourceID, limit)
		for i := range local {
			a.hydrateHistoryItemMedia(&local[i].Item)
		}
		list := a.withPendingPlayback(mergePlaybackLists(remote, local, limit, true), sourceID, limit, true)
		if len(list) > 0 {
			remoteErr = nil
		}
		return list, remoteErr
	}
	localList, err := a.store.ListContinueWatchingForSource(sourceID, limit)
	if err != nil {
		return nil, err
	}
	for i := range localList {
		a.hydrateHistoryItemMedia(&localList[i].Item)
		list = append(list, localList[i])
	}
	return a.withPendingPlayback(list, sourceID, limit, true), nil
}

// RefreshWatchHistory 逐源显示已就绪的观看记录，再返回完整历史。
func (a *App) RefreshWatchHistory(sourceID string, limit, revision int) ([]model.ContinueWatchingItem, error) {
	return a.loadWatchHistory(sourceID, limit, func(items []model.ContinueWatchingItem) {
		a.publishBrowseUpdate(model.BrowseUpdate{Revision: revision, History: items})
	})
}

// loadWatchHistory 为隐藏媒体库预留补位空间，发布中间结果时仅展示已确认归属的条目。
func (a *App) loadWatchHistory(sourceID string, limit int, publish func([]model.ContinueWatchingItem)) ([]model.ContinueWatchingItem, error) {
	if limit <= 0 {
		limit = 60
	}
	cfg, _ := a.store.GetSettings()
	excluded := excludedShelvesBySource(cfg.HistoryHiddenShelves, sourceID)
	queryLimit := limit
	if len(excluded) != 0 {
		queryLimit = max(limit, min(limit, 50)*4)
	}
	var update func([]model.ContinueWatchingItem)
	if publish != nil {
		update = func(items []model.ContinueWatchingItem) {
			items = filterShelfEntriesWithLookup(a, items, excluded, func(record model.ContinueWatchingItem) model.MediaItem {
				return record.Item
			}, false)
			if len(items) > 0 {
				publish(items[:min(len(items), limit)])
			}
		}
	}
	list, err := a.listWatchHistory(sourceID, queryLimit, update)
	list = a.filterPlaybackShelves(list, excluded)
	return list[:min(len(list), limit)], err
}

// listWatchHistory 聚合并补齐原始记录，媒体库过滤在待同步进度合并之后执行。
func (a *App) listWatchHistory(sourceID string, limit int, publish func([]model.ContinueWatchingItem)) ([]model.ContinueWatchingItem, error) {
	if sourceID != "" {
		src, err := a.store.GetSource(sourceID)
		if err == nil && src != nil {
			if !a.isSourceVisible(*src) {
				return []model.ContinueWatchingItem{}, nil
			}
			if hp, ok := a.registry.AsHistory(src.Type); ok {
				remote, selected, remoteErr := readHistoryWithSourceLine(a, *src, 15*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.ContinueWatchingItem, error) {
					return hp.ListWatchHistory(ctx, candidate, limit)
				})
				// 服务端逐次记录是完整快照，已删除的历史不能被本地旧缓存恢复。
				if selected.Type == model.SourceEmby && a.emby != nil && a.emby.HasNativeHistory(selected) && remoteErr == nil {
					return a.withPendingPlayback(remote, sourceID, limit, false), nil
				}
				local, _ := a.store.ListWatchHistory(sourceID, limit)
				for i := range local {
					a.hydrateHistoryItemMedia(&local[i].Item)
				}
				list := a.withPendingPlayback(mergePlaybackLists(remote, local, limit, false), sourceID, limit, false)
				if len(list) > 0 {
					remoteErr = nil
				}
				return list, remoteErr
			}
		}
		list, err := a.store.ListWatchHistory(sourceID, limit)
		if err != nil {
			return nil, err
		}
		for i := range list {
			a.hydrateHistoryItemMedia(&list[i].Item)
		}
		return a.withPendingPlayback(list, sourceID, limit, false), nil
	}

	// 全部播放源仍使用本机历史和服务端历史的原有去重、排序与待同步进度合并规则。
	local, _ := a.store.ListContinueWatchingForSource("", limit)
	local = slices.DeleteFunc(local, func(record model.ContinueWatchingItem) bool {
		return isRemoteHistorySource(record.Item.SourceType)
	})
	for i := range local {
		a.hydrateHistoryItemMedia(&local[i].Item)
	}
	rawSources, _ := a.store.ListSources()
	sources := slices.DeleteFunc(a.filterVisibleSources(rawSources), func(src model.MediaSource) bool {
		_, supported := a.registry.AsHistory(src.Type)
		return !supported
	})
	collect := func(remote [][]model.ContinueWatchingItem) []model.ContinueWatchingItem {
		hidden := a.hiddenSourceIDSet()
		out := make([]model.ContinueWatchingItem, 0)
		seen := map[playbackHistoryKey]bool{}
		for _, record := range local {
			if !hidden[record.Item.SourceID] {
				seen[historyKey(record)] = true
				out = append(out, record)
			}
		}
		visible, _ := a.visibleBrowseSources()
		for i, batch := range remote {
			id := sources[i].ID
			if !visible[id] {
				continue
			}
			for _, record := range batch {
				record.Item.SourceID = id
				key := historyKey(record)
				if !seen[key] {
					seen[key] = true
					out = append(out, record)
				}
			}
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
		return a.withPendingPlayback(out[:min(len(out), limit)], sourceID, limit, false)
	}

	var update func([][]model.ContinueWatchingItem)
	if publish != nil {
		publish(collect(nil))
		update = func(remote [][]model.ContinueWatchingItem) { publish(collect(remote)) }
	}
	results := collectBrowseSources(sources, func(src model.MediaSource) []model.ContinueWatchingItem {
		provider, ok := a.registry.AsHistory(src.Type)
		if !ok {
			return nil
		}
		remote, _, _ := readHistoryWithSourceLine(a, src, 12*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.ContinueWatchingItem, error) {
			return provider.ListWatchHistory(ctx, candidate, limit)
		})
		return remote
	}, update)
	return collect(results), nil
}

// DeleteWatchHistory 删除单条观看记录（远端源同步清除服务端记录与续播进度，本地源删除本地记录）。
func (a *App) DeleteWatchHistory(historyID string) error {
	if revision, ok := strings.CutPrefix(historyID, "pending:"); ok {
		return a.store.DeletePendingPlaybackRevision(context.Background(), revision)
	}
	// 原生历史 ID 指向单次观看，不修改相同分集的其他记录或续播进度。
	if strings.HasPrefix(historyID, "anikino:") {
		parts := strings.SplitN(historyID, ":", 3)
		if len(parts) != 3 {
			return errors.New("观看记录无效")
		}
		src, err := a.store.GetSource(parts[1])
		if err != nil || src == nil || src.Type != model.SourceEmby || !a.isSourceVisible(*src) {
			return errors.New("未找到可访问的播放源")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		return a.emby.DeleteNativeEntry(ctx, *src, parts[2])
	}
	if strings.HasPrefix(historyID, "remote:") {
		parts := strings.SplitN(historyID, ":", 3)
		if len(parts) == 3 {
			src, err := a.store.GetSource(parts[1])
			if err != nil || src == nil {
				return errors.New("未找到对应的播放源")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			if hp, ok := a.registry.AsHistory(src.Type); ok {
				a.playbackSendMu.Lock()
				defer a.playbackSendMu.Unlock()
				if err := hp.ClearWatchHistory(ctx, *src, parts[2]); err != nil {
					return err
				}
				return a.store.DeletePlaybackCheckpoint(context.Background(), src.ID, playbackEpisodeKey(src.Type, parts[2]))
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

// CanHideFromContinueWatching 返回指定播放源是否原生支持「移出继续观看」（不清除已看状态）。
func (a *App) CanHideFromContinueWatching(sourceID string) bool {
	if strings.TrimSpace(sourceID) == "" {
		return false
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) {
		return false
	}
	if src.Type == model.SourceJellyfin {
		return false
	}
	if _, ok := a.registry.AsResumeHider(src.Type); ok {
		return true
	}
	if _, isRemoteHistory := a.registry.AsHistory(src.Type); isRemoteHistory {
		return false
	}
	return true
}

// HideFromContinueWatching 将作品移出「继续观看」列表并保留已看记录（仅支持原生移出能力的源，不回退清除播放进度）。
func (a *App) HideFromContinueWatching(sourceID, itemID, episodeID string) error {
	if strings.TrimSpace(sourceID) == "" || strings.TrimSpace(itemID) == "" {
		return errors.New("缺少播放源或作品 ID")
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) {
		return errors.New("未找到可访问的播放源")
	}
	if src.Type == model.SourceJellyfin {
		return errors.New("Jellyfin 暂不支持移出继续观看")
	}
	defer a.invalidatePlayDetailCache(sourceID, itemID)

	if rh, ok := a.registry.AsResumeHider(src.Type); ok {
		a.playbackSendMu.Lock()
		defer a.playbackSendMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := rh.HideFromResume(ctx, *src, itemID, episodeID); err != nil {
			return err
		}
		_ = a.store.DeletePlaybackCheckpointsByItem(context.Background(), src.ID, itemID)
		if episodeID != "" {
			_ = a.store.DeletePlaybackCheckpoint(context.Background(), src.ID, playbackEpisodeKey(src.Type, episodeID))
		}
		return nil
	}
	if _, isRemoteHistory := a.registry.AsHistory(src.Type); isRemoteHistory {
		return errors.New("当前播放源不支持移出继续观看")
	}
	if err := a.store.HideFromContinueWatching(sourceID, itemID); err != nil {
		return err
	}
	_ = a.store.DeletePlaybackCheckpointsByItem(context.Background(), src.ID, itemID)
	a.scheduleAutoWebDAVPushForSource(sourceID, "delete-history")
	return nil
}

// DeleteMediaWatchHistory 清除指定作品或单集的历史、续播进度和已看状态。
func (a *App) DeleteMediaWatchHistory(sourceID, itemID, episodeID string) error {
	if strings.TrimSpace(sourceID) == "" || strings.TrimSpace(itemID) == "" {
		return errors.New("缺少播放源或作品 ID")
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) {
		return errors.New("未找到可访问的播放源")
	}
	defer a.invalidatePlayDetailCache(sourceID, itemID)

	if hp, ok := a.registry.AsHistory(src.Type); ok {
		a.playbackSendMu.Lock()
		defer a.playbackSendMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		targets := []string{episodeID}
		if episodeID == "" {
			provider, err := a.registry.Get(src.Type)
			if err != nil {
				return err
			}
			detail, err := provider.GetPlayDetail(ctx, *src, itemID)
			if err != nil {
				return err
			}
			if detail == nil {
				return errors.New("未找到对应的作品")
			}
			targets = targets[:0]
			bulkSeriesReset := src.Type == model.SourceEmby || src.Type == model.SourceJellyfin || src.Type == model.SourcePlex
			if bulkSeriesReset {
				// Emby/Jellyfin/Plex 对整部剧执行未看操作即可一次性重置全部分集的已看状态，
				// 仅需额外清除仍带有中途续播进度（PositionSec > 0）的分集，避免长篇剧集产生上百次串行请求。
				targets = append(targets, itemID)
				if detail.Item.MediaType == "series" {
					for _, ep := range detail.Episodes {
						if ep.PositionSec > 0 {
							targets = append(targets, ep.ID)
						}
					}
				}
			} else {
				if detail.Item.MediaType == "series" {
					// 其余远端插件可能按分集独立保存状态，重置剧集条目不能代替清除这些记录。
					for _, ep := range detail.Episodes {
						if ep.Played || ep.PositionSec > 0 {
							targets = append(targets, ep.ID)
						}
					}
				}
				targets = append(targets, itemID)
			}
		}

		seen := map[string]bool{}
		for _, id := range targets {
			// Emby/Jellyfin 和 Plex 的多个视频版本共享服务端观看记录。
			switch src.Type {
			case model.SourceEmby, model.SourceJellyfin, model.SourcePlex:
				id, _, _ = strings.Cut(id, "::")
			}
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			if err := hp.ClearWatchHistory(ctx, *src, id); err != nil {
				return fmt.Errorf("未能清除全部选定记录：%w", err)
			}
			_ = a.store.DeletePlaybackCheckpoint(context.Background(), src.ID, playbackEpisodeKey(src.Type, id))
		}
		if episodeID == "" {
			_ = a.store.DeletePlaybackCheckpointsByItem(context.Background(), src.ID, itemID)
		}
	}
	if err := a.store.SetPlayed(sourceID, itemID, episodeID, false); err != nil {
		return err
	}
	a.scheduleAutoWebDAVPushForSource(sourceID, "delete-history")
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
	// 服务端清除成功后，同步清除本机记录，避免旧快照恢复观看历史。
	if err := a.store.ClearWatchHistoryBySource(sourceID); err != nil {
		return err
	}
	a.scheduleAutoWebDAVPushForSource(sourceID, "clear-history")
	return nil
}
