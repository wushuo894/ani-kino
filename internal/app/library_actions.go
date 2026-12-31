package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/source"
)

// ToggleFavorite 切换作品收藏状态：支持远端收藏分页的来源通过服务端更新。
func (a *App) ToggleFavorite(sourceID, itemID string) (bool, error) {
	if sourceID != "" {
		if src, sErr := a.store.GetSource(sourceID); sErr == nil && src != nil && isRemoteFavoriteSource(src.Type) {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			curFav, err := a.emby.GetItemFavorite(ctx, *src, itemID)
			if err != nil {
				return false, err
			}
			nextFav := !curFav
			if err := a.emby.SetFavorite(ctx, *src, itemID, nextFav); err != nil {
				return curFav, err
			}
			a.invalidatePlayDetailCache(sourceID, itemID)
			return nextFav, nil
		}
	}
	if src, err := a.store.GetSource(sourceID); err == nil && src != nil && a.isSourceVisible(*src) && a.pluginShelfFavorites(src.Type) {
		provider, _ := a.registry.AsFavorite(src.Type)
		item, err := a.GetWorkSummary(sourceID, itemID)
		if err != nil {
			return false, err
		}
		local, err := a.store.FindFavoriteIDs(sourceID, []string{itemID})
		if err != nil {
			return false, err
		}
		next := !item.Favorite && !local[itemID]
		_, _, err = requestWithSourceLine(a, *src, 12*time.Second, func(ctx context.Context, candidate model.MediaSource) (struct{}, error) {
			return struct{}{}, provider.SetFavorite(ctx, candidate, itemID, next)
		})
		if err != nil {
			return !next, err
		}
		a.invalidatePlayDetailCache(sourceID, itemID)
		if !next && local[itemID] {
			if err := a.store.RemoveFavorite(sourceID, itemID); err != nil {
				return false, err
			}
			a.scheduleAutoWebDAVPushForSource(sourceID, "remove-favorite")
		}
		return next, nil
	}
	fav, err := a.store.ToggleFavorite(sourceID, itemID)
	if err == nil {
		a.invalidatePlayDetailCache(sourceID, itemID)
		a.scheduleAutoWebDAVPushForSource(sourceID, "toggle-favorite")
	}
	return fav, err
}

// RemoveFavorite 取消指定来源的收藏，避免过期的页面状态把已取消的作品重新收藏。
func (a *App) RemoveFavorite(sourceID, itemID string) error {
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return err
	}
	if src == nil || !a.isSourceVisible(*src) {
		return errors.New("播放源不可用")
	}
	if isRemoteFavoriteSource(src.Type) {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if err := a.emby.SetFavorite(ctx, *src, itemID, false); err != nil {
			return err
		}
	} else if a.pluginShelfFavorites(src.Type) {
		provider, _ := a.registry.AsFavorite(src.Type)
		_, _, err := requestWithSourceLine(a, *src, 12*time.Second, func(ctx context.Context, candidate model.MediaSource) (struct{}, error) {
			return struct{}{}, provider.SetFavorite(ctx, candidate, itemID, false)
		})
		if err != nil {
			return err
		}
		if err := a.store.RemoveFavorite(sourceID, itemID); err != nil {
			return err
		}
		a.scheduleAutoWebDAVPushForSource(sourceID, "remove-favorite")
	} else {
		if err := a.store.RemoveFavorite(sourceID, itemID); err != nil {
			return err
		}
		a.scheduleAutoWebDAVPushForSource(sourceID, "remove-favorite")
	}
	a.invalidatePlayDetailCache(sourceID, itemID)
	return nil
}

// SetPlayed 设置剧集/电影或单集为已看 / 未看（episodeID 为空表示操作整部作品，非空表示操作单集）。
// 标记为未看时同时将远端与本地的观看进度归零。
func (a *App) SetPlayed(sourceID, itemID, episodeID string, played bool) error {
	if !played {
		return a.markUnplayedAndResetProgress(sourceID, itemID, episodeID)
	}
	if sourceID != "" {
		if src, err := a.store.GetSource(sourceID); err == nil && src != nil {
			if rp, ok := a.registry.AsReporter(src.Type); ok {
				targetEp := episodeID
				if src.Type == model.SourcePlex && targetEp != "" {
					// 剥离多版本后缀 ::mediaID 还原 ratingKey
					targetEp = strings.Split(targetEp, "::")[0]
				}
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				if err := rp.SetPlayed(ctx, *src, itemID, targetEp, true); err != nil {
					return err
				}
				a.invalidatePlayDetailCache(sourceID, itemID)
				if err := a.store.SetPlayed(sourceID, itemID, episodeID, true); err != nil {
					return err
				}
				a.scheduleAutoWebDAVPushForSource(sourceID, "set-played")
				return nil
			}
		}
	}
	if err := a.store.SetPlayed(sourceID, itemID, episodeID, true); err != nil {
		return err
	}
	a.invalidatePlayDetailCache(sourceID, itemID)
	a.scheduleAutoWebDAVPushForSource(sourceID, "set-played")
	return nil
}

// markUnplayedAndResetProgress 在标记为未观看时同步重置远端与本地的已看状态、观看进度及离线断点。
func (a *App) markUnplayedAndResetProgress(sourceID, itemID, episodeID string) error {
	if sourceID != "" {
		if src, err := a.store.GetSource(sourceID); err == nil && src != nil {
			if hp, ok := a.registry.AsWatchHistoryClearer(src.Type); ok {
				if err := a.clearRemoteWatchTargets(src, hp, itemID, episodeID); err != nil {
					return err
				}
			} else if rp, ok := a.registry.AsReporter(src.Type); ok {
				targetEp := episodeID
				if src.Type == model.SourcePlex && targetEp != "" {
					targetEp = strings.Split(targetEp, "::")[0]
				}
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				if err := rp.SetPlayed(ctx, *src, itemID, targetEp, false); err != nil {
					return err
				}
				// 对支持进度上报的插件源补发 0 进度停止事件，确保远端续播进度同步归零。
				stopID := targetEp
				if stopID == "" {
					stopID = itemID
				}
				_ = rp.ReportStopped(ctx, *src, stopID, 0, 0, false)
			}
			if episodeID != "" {
				_ = a.store.DeletePlaybackCheckpoint(context.Background(), src.ID, playbackEpisodeKey(src.Type, episodeID))
			} else {
				_ = a.store.DeletePlaybackCheckpointsByItem(context.Background(), src.ID, itemID)
			}
		}
	}
	if err := a.store.SetPlayed(sourceID, itemID, episodeID, false); err != nil {
		return err
	}
	a.invalidatePlayDetailCache(sourceID, itemID)
	a.scheduleAutoWebDAVPushForSource(sourceID, "set-played")
	return nil
}

// clearRemoteWatchTargets 清除远端源指定作品或单集的已看标记与续播进度。
func (a *App) clearRemoteWatchTargets(src *model.MediaSource, hp source.HistoryProvider, itemID, episodeID string) error {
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
		switch src.Type {
		case model.SourceEmby, model.SourceJellyfin, model.SourcePlex:
			id, _, _ = strings.Cut(id, "::")
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if err := hp.ClearWatchHistory(ctx, *src, id); err != nil {
			return fmt.Errorf("未能重置全部选定记录：%w", err)
		}
		_ = a.store.DeletePlaybackCheckpoint(context.Background(), src.ID, playbackEpisodeKey(src.Type, id))
	}
	if episodeID == "" {
		_ = a.store.DeletePlaybackCheckpointsByItem(context.Background(), src.ID, itemID)
	}
	return nil
}
