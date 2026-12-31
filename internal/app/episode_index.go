package app

import (
	"context"
	"slices"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

// 播放器可继续复用稳定的 Emby 选集地址；进度、收藏和作品详情仍按原来的时间刷新。
const episodeIndexTTL = 5 * time.Minute

// expirePlaybackProgress 只让用户状态过期。线路、账号和媒体库变更仍会清空整个索引。
func (a *App) expirePlaybackProgress(sourceID, itemID string) {
	key := playDetailCacheKey(sourceID, itemID)
	a.detailCacheMu.Lock()
	defer a.detailCacheMu.Unlock()
	delete(a.detailFlights, key)
	if entry, ok := a.detailCache[key]; ok {
		if entry.episodesUntil.IsZero() {
			delete(a.detailCache, key)
			return
		}
		entry.expiresAt = time.Time{}
		a.detailCache[key] = entry
	}
}

// expandSelectedParts 只替换实际选中的版本。直接从历史打开子卷时也能找到其所属队列。
func expandSelectedParts(detail *model.PlayDetail, episodeID string) []model.EpisodeItem {
	if detail.PartIndex == nil || episodeID == "" {
		return nil
	}
	i := findEpisodeIndexInSlice(detail.Episodes, episodeID)
	if i >= 0 {
		ep := detail.Episodes[i]
		if ep.PartCount < 2 {
			return nil
		}
		if ep.PartGroupID != "" {
			first := i - ep.PartIndex + 1
			if first >= 0 && first+ep.PartCount <= len(detail.Episodes) {
				return detail.Episodes[first : first+ep.PartCount]
			}
			return nil
		}
	}
	root, parts := detail.PartIndex.Resolve(episodeID)
	if len(parts) == 0 {
		return nil
	}
	i = findEpisodeIndexInSlice(detail.Episodes, root)
	if i < 0 || detail.Episodes[i].PartGroupID != "" {
		return nil
	}
	// 每个请求持有独立的切片，播放器和下载器可修改轨道与代理信息。
	files := clonePlayDetail(model.PlayDetail{Episodes: parts}).Episodes
	detail.Episodes = slices.Replace(detail.Episodes, i, i+1, files...)
	return files
}

// cachedEpisodeIndex 不延长有效期，避免客户端长时间持有已过期的媒体地址。
func (a *App) cachedEpisodeIndex(sourceID, itemID string) (playDetailCacheEntry, bool) {
	key := playDetailCacheKey(sourceID, itemID)
	a.detailCacheMu.Lock()
	entry, ok := a.detailCache[key]
	a.detailCacheMu.Unlock()
	return entry, ok && time.Now().Before(entry.episodesUntil)
}

// GetEpisodeParts 详情选段与播放器切集共享首卷索引，不为其他集发起网络请求。
func (a *App) GetEpisodeParts(sourceID, itemID, episodeID string) ([]model.EpisodeItem, error) {
	var detail model.PlayDetail
	if entry, ok := a.cachedEpisodeIndex(sourceID, itemID); ok {
		detail = clonePlayDetail(entry.detail)
	} else {
		var err error
		detail, err = a.getPlayDetailCached(sourceID, itemID, true)
		if err != nil {
			return nil, err
		}
	}
	files := expandSelectedParts(&detail, episodeID)
	if len(files) == 0 {
		return nil, nil
	}
	detail.Episodes = files
	return a.resumeDetail(detail, sourceID, false).Episodes, nil
}

// playbackDetail 详情过期后只取目标集的最新进度。单集已删除或服务端不可用时重新走完整详情与换线。
func (a *App) playbackDetail(sourceID, itemID, episodeID string) (model.PlayDetail, error) {
	if entry, ok := a.cachedEpisodeIndex(sourceID, itemID); ok && episodeID != "" && !time.Now().Before(entry.expiresAt) {
		if src, err := a.store.GetSource(sourceID); err == nil && src != nil && a.isSourceVisible(*src) && a.emby != nil {
			detail := clonePlayDetail(entry.detail)
			expandSelectedParts(&detail, episodeID)
			if i := findEpisodeIndexInSlice(detail.Episodes, episodeID); i >= 0 {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				bookmark, err := a.emby.GetPlaybackBookmark(ctx, *src, episodeID)
				cancel()
				if err == nil {
					ep := &detail.Episodes[i]
					ep.Played, ep.PositionSec, ep.PlaybackUpdatedAt = bookmark.Played, bookmark.PositionSec, bookmark.UpdatedAt
					return detail, nil
				}
			}
		}
	}
	return a.getPlayDetailCached(sourceID, itemID, true)
}

// GetQuickPlayDetail 续播按钮只需要选集快照，复用同步起播正在读取的同一份详情。
func (a *App) GetQuickPlayDetail(sourceID, itemID, episodeID string) (model.PlayDetail, error) {
	var detail model.PlayDetail
	if entry, ok := a.cachedEpisodeIndex(sourceID, itemID); ok && episodeID != "" {
		detail = clonePlayDetail(entry.detail)
	} else {
		var err error
		detail, err = a.getPlayDetailCached(sourceID, itemID, true)
		if err != nil {
			return model.PlayDetail{}, err
		}
	}
	expandSelectedParts(&detail, episodeID)
	return a.resumeDetail(detail, sourceID, false), nil
}
