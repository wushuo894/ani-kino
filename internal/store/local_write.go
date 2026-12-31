package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store/dbgen"
)

// LibraryVersion 仅在本地媒体事务成功提交后递增，使推荐缓存随扫描与元数据变更失效。
func (s *Store) LibraryVersion() uint64 {
	return s.libraryVersion.Load()
}

// commitLibrary 保证回滚或被取消的批次不会使已有缓存失效。
func (s *Store) commitLibrary(tx *sql.Tx) error {
	if err := tx.Commit(); err != nil {
		return err
	}
	s.libraryVersion.Add(1)
	return nil
}

// ReplaceLocalLibrary 事务替换某个本地播放源的全部扫描结果。
func (s *Store) ReplaceLocalLibrary(sourceID string, items []model.MediaItem, episodes map[string][]model.EpisodeItem) error {
	ctx := context.Background()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	qtx := s.q.WithTx(tx)

	// 挂载点掉线后可能仍是可读空目录，事务内禁止清空已有索引。
	if len(items) == 0 {
		has, err := qtx.HasLocalItemsForSource(ctx, sourceID)
		if err != nil {
			return err
		}
		if has != 0 {
			return errors.New("未扫描到作品，已保留原索引，请检查挂载状态和 NFO 文件")
		}
	}
	if err := qtx.DeleteLocalItemsBySource(ctx, sourceID); err != nil {
		return err
	}

	for _, item := range items {
		genresBytes, _ := json.Marshal(item.Genres)
		actorsBytes, _ := json.Marshal(item.Actors)
		var lockedInt int64
		if item.MetadataLocked {
			lockedInt = 1
		}
		if err := qtx.InsertLocalItem(ctx, dbgen.InsertLocalItemParams{
			ID:             item.ID,
			SourceID:       sourceID,
			MediaType:      item.MediaType,
			Title:          item.Title,
			OriginalTitle:  item.OriginalTitle,
			Plot:           item.Plot,
			Tagline:        item.Tagline,
			Director:       item.Director,
			Rating:         item.Rating,
			Year:           int64(item.Year),
			Premiered:      item.Premiered,
			Runtime:        int64(item.Runtime),
			GenresJson:     string(genresBytes),
			CollectionName: item.Collection,
			ActorsJson:     string(actorsBytes),
			DirPath:        item.DirPath,
			PosterPath:     item.PosterPath,
			BackdropPath:   item.BackdropPath,
			LogoPath:       item.LogoPath,
			TotalEpisodes:  int64(item.TotalEpisodes),
			UpdatedAt:      item.UpdatedAt,
			TmdbID:         int64(item.TMDBID),
			ScrapeStatus:   item.ScrapeStatus,
			MetadataLocked: lockedInt,
			Fingerprint:    item.Fingerprint,
			LastScrapedAt:  item.LastScrapedAt,
		}); err != nil {
			return err
		}
		if len(item.BackdropPaths) > 0 {
			if bpBytes, mErr := json.Marshal(item.BackdropPaths); mErr == nil {
				_, _ = tx.ExecContext(ctx, `UPDATE local_items SET backdrop_paths_json = ? WHERE id = ?`, string(bpBytes), item.ID)
			}
		}
		_, _ = tx.ExecContext(ctx, `UPDATE local_items SET episode_group_id = ?, bangumi_id = ? WHERE id = ?`, strings.TrimSpace(item.EpisodeGroupID), item.BangumiID, item.ID)
		for _, ep := range episodes[item.ID] {
			subBytes, _ := json.Marshal(ep.Subtitles)
			if err := qtx.InsertLocalEpisode(ctx, dbgen.InsertLocalEpisodeParams{
				ID:            ep.ID,
				ItemID:        item.ID,
				Season:        int64(ep.Season),
				SeasonTitle:   ep.SeasonTitle,
				Episode:       ep.Episode,
				EpisodeEnd:    ep.EpisodeEnd,
				EpisodeTitle:  ep.EpisodeTitle,
				Overview:      ep.Overview,
				Aired:         ep.Aired,
				Runtime:       ep.Runtime,
				FilePath:      ep.FilePath,
				FileName:      ep.FileName,
				ExtName:       ep.ExtName,
				FileSize:      ep.FileSize,
				ThumbPath:     ep.ThumbPath,
				VersionLabel:  ep.VersionLabel,
				DanmakuPath:   ep.DanmakuPath,
				SubtitlesJson: string(subBytes),
				LastModify:    ep.LastModify,
			}); err != nil {
				return err
			}
		}
	}

	return s.commitLibrary(tx)
}

// UpdateCleanedMetadata 仅更新清理涉及的字段，保留作品、分集及其播放关联。
func (s *Store) UpdateCleanedMetadata(item model.MediaItem, eps []model.EpisodeItem, images bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE local_items SET fingerprint='', scrape_status=? WHERE id=? AND source_id=?`,
		item.ScrapeStatus, item.ID, item.SourceID); err != nil {
		return err
	}
	if images {
		paths, err := json.Marshal(item.BackdropPaths)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE local_items SET poster_path=?, backdrop_path=?, logo_path=?, backdrop_paths_json=?
			WHERE id=? AND source_id=?`, item.PosterPath, item.BackdropPath, item.LogoPath, string(paths), item.ID, item.SourceID); err != nil {
			return err
		}
		// 仅清空已经失效的缩略图，避免重写分集中的字幕和弹幕字段。
		for _, ep := range eps {
			if ep.ThumbPath == "" {
				if _, err := tx.Exec(`UPDATE local_episodes SET thumb_path='' WHERE id=? AND item_id=? AND thumb_path!=''`, ep.ID, item.ID); err != nil {
					return err
				}
			}
		}
	}
	return s.commitLibrary(tx)
}

// LocalItemWithEpisodes 表示单部作品及其完整分集列表，供微批事务落库使用。
type LocalItemWithEpisodes struct {
	Item     model.MediaItem
	Episodes []model.EpisodeItem
}

// upsertLocalItemInTx 在同一事务中写入作品和分集。
func upsertLocalItemInTx(ctx context.Context, tx *sql.Tx, qtx *dbgen.Queries, sourceID string, item model.MediaItem, eps []model.EpisodeItem) error {
	genresBytes, _ := json.Marshal(item.Genres)
	actorsBytes, _ := json.Marshal(item.Actors)
	var lockedInt int64
	if item.MetadataLocked {
		lockedInt = 1
	}
	if err := qtx.UpsertLocalItem(ctx, dbgen.UpsertLocalItemParams{
		ID:             item.ID,
		SourceID:       sourceID,
		MediaType:      item.MediaType,
		Title:          item.Title,
		OriginalTitle:  item.OriginalTitle,
		Plot:           item.Plot,
		Tagline:        item.Tagline,
		Director:       item.Director,
		Rating:         item.Rating,
		Year:           int64(item.Year),
		Premiered:      item.Premiered,
		Runtime:        int64(item.Runtime),
		GenresJson:     string(genresBytes),
		CollectionName: item.Collection,
		ActorsJson:     string(actorsBytes),
		DirPath:        item.DirPath,
		PosterPath:     item.PosterPath,
		BackdropPath:   item.BackdropPath,
		LogoPath:       item.LogoPath,
		TotalEpisodes:  int64(item.TotalEpisodes),
		UpdatedAt:      item.UpdatedAt,
		TmdbID:         int64(item.TMDBID),
		ScrapeStatus:   item.ScrapeStatus,
		MetadataLocked: lockedInt,
		Fingerprint:    item.Fingerprint,
		LastScrapedAt:  item.LastScrapedAt,
	}); err != nil {
		return err
	}

	// 扩展字段与分集一同提交，任一写入失败就回滚整批。
	egID := strings.TrimSpace(item.EpisodeGroupID)
	if len(item.BackdropPaths) > 0 {
		bpBytes, err := json.Marshal(item.BackdropPaths)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE local_items SET backdrop_paths_json = ?, episode_group_id = ?, bangumi_id = ? WHERE id = ?`, string(bpBytes), egID, item.BangumiID, item.ID); err != nil {
			return err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE local_items SET episode_group_id = ?, bangumi_id = ? WHERE id = ?`, egID, item.BangumiID, item.ID); err != nil {
			return err
		}
	}
	if len(eps) > 0 {
		if err := qtx.DeleteLocalEpisodesByItem(ctx, item.ID); err != nil {
			return err
		}
		for _, ep := range eps {
			subBytes, _ := json.Marshal(ep.Subtitles)
			if err := qtx.InsertLocalEpisode(ctx, dbgen.InsertLocalEpisodeParams{
				ID:            ep.ID,
				ItemID:        item.ID,
				Season:        int64(ep.Season),
				SeasonTitle:   ep.SeasonTitle,
				Episode:       ep.Episode,
				EpisodeEnd:    ep.EpisodeEnd,
				EpisodeTitle:  ep.EpisodeTitle,
				Overview:      ep.Overview,
				Aired:         ep.Aired,
				Runtime:       ep.Runtime,
				FilePath:      ep.FilePath,
				FileName:      ep.FileName,
				ExtName:       ep.ExtName,
				FileSize:      ep.FileSize,
				ThumbPath:     ep.ThumbPath,
				VersionLabel:  ep.VersionLabel,
				DanmakuPath:   ep.DanmakuPath,
				SubtitlesJson: string(subBytes),
				LastModify:    ep.LastModify,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// UpsertLocalItemWithEpisodes 原地更新作品，仅传入非空分集列表时替换分集。
func (s *Store) UpsertLocalItemWithEpisodes(sourceID string, item model.MediaItem, eps []model.EpisodeItem) error {
	return s.UpsertLocalItemsBatch(sourceID, []LocalItemWithEpisodes{{Item: item, Episodes: eps}})
}

// UpsertLocalItemsBatch 在单个 SQLite 事务内批量增量更新多部作品与分集，大幅降低扫描/刮削写放大。
func (s *Store) UpsertLocalItemsBatch(sourceID string, batch []LocalItemWithEpisodes) error {
	return s.UpsertLocalItemsBatchContext(context.Background(), sourceID, batch)
}

// UpsertLocalItemsBatchContext 让取消信号中止等待写锁及尚未提交的扫描批次。
func (s *Store) UpsertLocalItemsBatchContext(ctx context.Context, sourceID string, batch []LocalItemWithEpisodes) error {
	if len(batch) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	qtx := s.q.WithTx(tx)
	for _, entry := range batch {
		if err := upsertLocalItemInTx(ctx, tx, qtx, sourceID, entry.Item, entry.Episodes); err != nil {
			return err
		}
	}
	return s.commitLibrary(tx)
}

// PruneLocalItemsNotIn 删除指定源中已不存在于 keepIDs 集合的旧作品（外键级联清理对应分集），避免全表删插重建。
func (s *Store) PruneLocalItemsNotIn(sourceID string, keepIDs map[string]struct{}) error {
	return s.PruneLocalItemsNotInContext(context.Background(), sourceID, keepIDs)
}

// PruneLocalItemsNotInContext 仅清理完整扫描确认过期的条目，拒绝用空结果覆盖已有索引。
func (s *Store) PruneLocalItemsNotInContext(ctx context.Context, sourceID string, keepIDs map[string]struct{}) error {
	if len(keepIDs) == 0 {
		has, err := s.rq.HasLocalItemsForSource(ctx, sourceID)
		if err != nil {
			return err
		}
		if has != 0 {
			return errors.New("未扫描到作品，已保留原索引，请检查挂载状态和 NFO 文件")
		}
		return nil
	}
	rows, err := s.readDB.QueryContext(ctx, `SELECT id FROM local_items WHERE source_id = ?`, sourceID)
	if err != nil {
		return err
	}
	var toDelete []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			if _, ok := keepIDs[id]; !ok {
				toDelete = append(toDelete, id)
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if len(toDelete) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range toDelete {
		if _, err := tx.ExecContext(ctx, `DELETE FROM local_items WHERE id = ? AND source_id = ?`, id, sourceID); err != nil {
			return err
		}
	}
	return s.commitLibrary(tx)
}

// SetLocalItemMetadataLocked 单独切换本地作品的元数据锁定状态（锁定后自动扫描与默认批量强制刮削不会覆盖其元数据）。
func (s *Store) SetLocalItemMetadataLocked(itemID string, locked bool) error {
	val := int64(0)
	if locked {
		val = 1
	}
	_, err := s.db.ExecContext(
		context.Background(),
		`UPDATE local_items SET metadata_locked = ? WHERE id = ?`,
		val, itemID,
	)
	return err
}
