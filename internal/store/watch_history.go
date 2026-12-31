package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store/dbgen"
)

// UpsertWatchHistory 记录或更新观看进度与作品快照。
func (s *Store) UpsertWatchHistory(item model.WatchHistoryItem) error {
	if item.ID == "" {
		item.ID = item.SourceID + ":" + item.ItemID
	}
	var completed int64
	if item.Completed {
		completed = 1
	}
	// 播放器可能在删除源后才回调。检查和两次写入共用事务，避免重新产生孤立记录。
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM media_sources WHERE id = ?)`, item.SourceID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return nil
	}
	item.UpdatedAt, err = nextHistoryUpdate(ctx, tx, item.SourceID, item.ItemID, item.ID)
	if err != nil {
		return err
	}
	qtx := s.q.WithTx(tx)
	err = qtx.UpsertWatchHistory(ctx, dbgen.UpsertWatchHistoryParams{
		ID:           item.ID,
		SourceID:     item.SourceID,
		SourceType:   item.SourceType,
		ItemID:       item.ItemID,
		EpisodeID:    item.EpisodeID,
		MediaType:    item.MediaType,
		Title:        item.Title,
		PosterUrl:    item.PosterURL,
		BackdropUrl:  item.BackdropURL,
		Season:       int64(item.Season),
		Episode:      item.Episode,
		EpisodeTitle: item.EpisodeTitle,
		PositionSec:  item.PositionSec,
		DurationSec:  item.DurationSec,
		Completed:    completed,
		UpdatedAt:    item.UpdatedAt,
	})
	if err != nil {
		return err
	}
	if item.Completed && item.EpisodeID != "" {
		if err := qtx.UpsertPlayedItem(ctx, dbgen.UpsertPlayedItemParams{
			ID:       item.SourceID + ":" + item.ItemID + ":" + item.EpisodeID,
			SourceID: item.SourceID, ItemID: item.ItemID, EpisodeID: item.EpisodeID, UpdatedAt: item.UpdatedAt,
		}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetPlayed 设置本地作品或单集的已看 / 未看状态（episodeID 为空时在单事务内同步作用到整部作品及全部单集）。
func (s *Store) SetPlayed(sourceID, itemID, episodeID string, played bool) error {
	ctx := context.Background()
	if !played {
		// 历史、已看与同步删除标记一起提交。
		return s.deleteMediaWatchHistory(sourceID, itemID, episodeID)
	}
	var eps []model.EpisodeItem
	if episodeID == "" {
		eps, _ = s.ListLocalEpisodes(itemID)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now, err := nextHistoryUpdate(ctx, tx, sourceID, itemID, "")
	if err != nil {
		return err
	}
	qtx := s.q.WithTx(tx)
	// 整部作品标为已看时，作品和本地单集使用同一个写入时间。
	key := sourceID + ":" + itemID + ":"
	if err := qtx.UpsertPlayedItem(ctx, dbgen.UpsertPlayedItemParams{
		ID: key + episodeID, SourceID: sourceID, ItemID: itemID, EpisodeID: episodeID, UpdatedAt: now,
	}); err != nil {
		return err
	}
	for _, ep := range eps {
		if err := qtx.UpsertPlayedItem(ctx, dbgen.UpsertPlayedItemParams{
			ID: key + ep.ID, SourceID: sourceID, ItemID: itemID, EpisodeID: ep.ID, UpdatedAt: now,
		}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetWatchHistory 获取某部媒体的最新观看记录。
func (s *Store) GetWatchHistory(sourceID, itemID string) (*model.WatchHistoryItem, error) {
	return s.GetWatchHistoryEpisode(sourceID, itemID, "")
}

// GetWatchHistoryEpisode 读取指定集或最近一集的进度与展示元数据。
func (s *Store) GetWatchHistoryEpisode(sourceID, itemID, episodeID string) (*model.WatchHistoryItem, error) {
	query := `SELECT id, source_id, item_id, episode_id, season, episode, episode_title,
		position_sec, duration_sec, completed, updated_at FROM watch_history WHERE source_id = ? AND item_id = ?`
	args := []any{sourceID, itemID}
	if episodeID != "" {
		query += " AND episode_id = ?"
		args = append(args, episodeID)
	}
	var h model.WatchHistoryItem
	var completed int
	err := s.readDB.QueryRowContext(context.Background(), query+" ORDER BY updated_at DESC, id DESC LIMIT 1", args...).Scan(
		&h.ID, &h.SourceID, &h.ItemID, &h.EpisodeID, &h.Season, &h.Episode, &h.EpisodeTitle,
		&h.PositionSec, &h.DurationSec, &completed, &h.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	h.Completed = completed == 1
	return &h, nil
}

// ListWatchHistory 返回本机记录的观看历史（支持按播放源筛选，兼容本地与远端源快照）。
func (s *Store) ListWatchHistory(sourceID string, limit int) ([]model.ContinueWatchingItem, error) {
	return s.listWatchHistory(sourceID, limit, false)
}

// listWatchHistory 聚合时在 SQL 限量前排除服务端快照，原始历史查询仍保留全部源。
func (s *Store) listWatchHistory(sourceID string, limit int, aggregate bool) ([]model.ContinueWatchingItem, error) {
	if limit <= 0 {
		limit = 50
	}
	ctx := context.Background()
	var (
		rawList []dbgen.WatchHistory
		err     error
	)
	if sourceID != "" {
		rawList, err = s.rq.ListWatchHistoryBySource(ctx, dbgen.ListWatchHistoryBySourceParams{
			SourceID: sourceID,
			Limit:    int64(limit),
		})
	} else if aggregate {
		rawList, err = s.rq.ListResumeHistory(ctx, int64(limit))
	} else {
		rawList, err = s.rq.ListWatchHistoryAll(ctx, int64(limit))
	}
	if err != nil {
		return nil, err
	}

	return s.hydrateWatchHistory(rawList), nil
}

// hydrateWatchHistory 补齐记录页的作品和分集元数据。
func (s *Store) hydrateWatchHistory(rawList []dbgen.WatchHistory) []model.ContinueWatchingItem {
	out := make([]model.ContinueWatchingItem, 0, len(rawList))
	// 历史里可能有已删除作品或远端 ID，未命中时仍使用历史快照。
	items, episodes := s.historyMetadata(rawList)
	var sourceTypeMap map[string]string

	for _, r := range rawList {
		var media model.MediaItem
		localItem := items[r.ItemID]

		// 其他播放源可能复用同一个作品 ID，只有所属源匹配时才使用本地索引补全。
		if localItem != nil && localItem.SourceID == r.SourceID {
			media = *localItem
			// 本机索引缺少图片时，仍可使用观看历史携带的图片引用。
			if media.PosterPath == "" && media.PosterURL == "" {
				media.PosterURL = r.PosterUrl
			}
			if media.BackdropPath == "" && media.BackdropURL == "" {
				media.BackdropURL = r.BackdropUrl
			}
		} else {
			if strings.TrimSpace(r.Title) == "" {
				continue
			}
			mType := r.MediaType
			if mType == "" {
				mType = model.MediaSeries
			}
			sType := r.SourceType
			if sType == "" {
				// 历史快照可能缺少类型，按当前播放源恢复，避免误过滤 ANI-RSS（仅首次按需加载一次源映射）。
				if sourceTypeMap == nil {
					sourceTypeMap = make(map[string]string)
					if sources, err := s.ListSources(); err == nil {
						for _, src := range sources {
							sourceTypeMap[src.ID] = src.Type
						}
					}
				}
				sType = sourceTypeMap[r.SourceID]
				if sType == "" {
					continue
				}
			}
			media = model.MediaItem{
				ID:          r.ItemID,
				SourceID:    r.SourceID,
				SourceType:  sType,
				MediaType:   mType,
				Title:       r.Title,
				PosterURL:   r.PosterUrl,
				BackdropURL: r.BackdropUrl,
			}
		}

		entry := model.ContinueWatchingItem{
			HistoryID:    r.ID,
			Item:         media,
			EpisodeID:    r.EpisodeID,
			Season:       int(r.Season),
			Episode:      r.Episode,
			EpisodeTitle: r.EpisodeTitle,
			PositionSec:  r.PositionSec,
			DurationSec:  r.DurationSec,
			Completed:    r.Completed == 1,
			UpdatedAt:    r.UpdatedAt,
		}
		if r.DurationSec > 0 {
			pct := int(r.PositionSec * 100 / r.DurationSec)
			if pct > 100 {
				pct = 100
			}
			entry.ProgressPct = pct
		} else if entry.Completed {
			entry.ProgressPct = 100
		}
		if r.EpisodeID != "" && (media.SourceType == model.SourceLocal || media.SourceType == model.SourceWebDAV || media.SourceType == model.SourceOpenList || media.SourceType == model.SourceSMB || media.SourceType == model.SourceNFS) {
			if ep := episodes[r.EpisodeID]; ep != nil && ep.ItemID == r.ItemID {
				entry.Season = ep.Season
				entry.Episode = ep.Episode
				entry.EpisodeTitle = ep.EpisodeTitle
			}
		}
		out = append(out, entry)
	}
	return out
}

// ListContinueWatchingForSource 按播放源先过滤再限制数量返回继续观看列表，
// 同时兼容本地索引源（local / webdav / openlist / smb / nfs）与依赖观看历史快照的 ANI-RSS 源。
func (s *Store) ListContinueWatchingForSource(sourceID string, limit int) ([]model.ContinueWatchingItem, error) {
	if limit <= 0 {
		limit = 30
	}
	return s.listWatchHistory(strings.TrimSpace(sourceID), limit, true)
}

// DeleteWatchHistory 删除单条观看记录。
func (s *Store) DeleteWatchHistory(historyID string) error {
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 单条删除只覆盖该历史 ID，继续保留对应的已看状态。
	deletion := model.WatchHistoryDeletion{HistoryID: historyID, DeletedAt: time.Now().UnixMilli()}
	err = tx.QueryRowContext(ctx, `SELECT source_id FROM watch_history WHERE id = ?`, historyID).Scan(&deletion.SourceID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := applyWatchHistoryDeletion(ctx, tx, deletion, false); err != nil {
		return err
	}
	return tx.Commit()
}

// HideFromContinueWatching 仅将指定作品从本地继续观看记录中移出，保留其已看状态。
func (s *Store) HideFromContinueWatching(sourceID, itemID string) error {
	if strings.TrimSpace(sourceID) == "" || strings.TrimSpace(itemID) == "" {
		return errors.New("缺少播放源或作品 ID")
	}
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id FROM watch_history WHERE source_id = ? AND item_id = ?`, sourceID, itemID)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	for _, id := range ids {
		// 逐条按 history_id 记录删除，只移除继续观看记录而不清 played_items 已看状态。
		deletion := model.WatchHistoryDeletion{
			SourceID:  sourceID,
			HistoryID: id,
			DeletedAt: now,
		}
		if err := applyWatchHistoryDeletion(ctx, tx, deletion, false); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ClearWatchHistory 清空全部观看记录。
func (s *Store) ClearWatchHistory() error {
	return s.ClearWatchHistoryBySource("")
}

// ClearWatchHistoryBySource 清空指定播放源的本地观看记录（sourceID 为空时清空全部）。
func (s *Store) ClearWatchHistoryBySource(sourceID string) error {
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if strings.TrimSpace(sourceID) == "" {
		// 为所有可同步的源记录清除时刻，包括尚未拉取历史的源。
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO watch_history_deletions (source_id, item_id, episode_id, history_id, deleted_at)
			SELECT id, '', '', '', MAX(?, COALESCE((
				SELECT MAX(updated_at) FROM watch_history WHERE source_id = media_sources.id
			), 0)) FROM media_sources WHERE type != ?
			ON CONFLICT (source_id, item_id, episode_id, history_id)
			DO UPDATE SET deleted_at = MAX(deleted_at, excluded.deleted_at)
		`, time.Now().UnixMilli(), model.SourceLocal); err != nil {
			return err
		}
		if err := s.q.WithTx(tx).ClearWatchHistoryAll(ctx); err != nil {
			return err
		}
		if err := clearPendingPlayback(ctx, tx, "", "", "", time.Now().UnixMilli()); err != nil {
			return err
		}
	} else if err := applyWatchHistoryDeletion(ctx, tx, model.WatchHistoryDeletion{
		SourceID: sourceID, DeletedAt: time.Now().UnixMilli(),
	}, false); err != nil {
		return err
	}
	return tx.Commit()
}
