package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store/dbgen"
)

// readLocalItems 用 JSON 数组作为有序 ID 表，避免动态占位符上限及逐条回查。
// 允许历史记录缺失，分页调用方则要求条目完整。CROSS JOIN 让 SQLite 先遍历小表再按主键查找。
func readLocalItems(ctx context.Context, db dbgen.DBTX, ids []string) ([]model.MediaItem, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := make([]model.MediaItem, 0, len(ids))
	if len(ids) == 0 {
		return items, nil
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT li.id, li.source_id, li.media_type, li.title, li.original_title, li.plot, li.tagline, li.director,
       li.rating, li.year, li.premiered, li.runtime, li.genres_json,
       li.collection_name, li.actors_json, li.dir_path,
       li.poster_path, li.backdrop_path, li.logo_path, li.total_episodes, li.updated_at,
       COALESCE(li.tmdb_id, 0) AS tmdb_id,
       COALESCE(li.scrape_status, '') AS scrape_status,
       COALESCE(li.metadata_locked, 0) AS metadata_locked,
       COALESCE(li.fingerprint, '') AS fingerprint,
       COALESCE(li.last_scraped_at, 0) AS last_scraped_at,
       CAST((SELECT COUNT(1) FROM local_episodes le WHERE le.item_id = li.id) AS INTEGER) AS ep_count,
       CAST(EXISTS(SELECT 1 FROM favorites f WHERE f.source_id = li.source_id AND f.item_id = li.id) AS INTEGER) AS fav,
       CAST(EXISTS(SELECT 1 FROM played_items p WHERE p.source_id = li.source_id AND p.item_id = li.id AND p.episode_id = '' AND p.played = 1) AS INTEGER) AS played,
       COALESCE(li.backdrop_paths_json, '[]'), COALESCE(li.episode_group_id, ''),
       COALESCE(li.bangumi_id, 0), COALESCE(ms.type, '')
FROM json_each(?) requested
CROSS JOIN local_items li ON li.id = requested.value
LEFT JOIN media_sources ms ON ms.id = li.source_id
ORDER BY requested.key`, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r dbgen.GetLocalItemRow
		var bpRaw, groupID, sourceType string
		var bangumiID int
		if err := rows.Scan(
			&r.ID, &r.SourceID, &r.MediaType, &r.Title, &r.OriginalTitle, &r.Plot, &r.Tagline, &r.Director,
			&r.Rating, &r.Year, &r.Premiered, &r.Runtime, &r.GenresJson, &r.CollectionName, &r.ActorsJson,
			&r.DirPath, &r.PosterPath, &r.BackdropPath, &r.LogoPath, &r.TotalEpisodes, &r.UpdatedAt,
			&r.TmdbID, &r.ScrapeStatus, &r.MetadataLocked, &r.Fingerprint, &r.LastScrapedAt,
			&r.EpCount, &r.Fav, &r.Played, &bpRaw, &groupID, &bangumiID, &sourceType,
		); err != nil {
			return nil, err
		}
		item := mapLocalItemFields(
			r.ID, r.SourceID, r.MediaType, r.Title, r.OriginalTitle, r.Plot, r.Tagline, r.Director,
			r.Rating, r.Year, r.Premiered, r.Runtime,
			r.GenresJson, r.CollectionName, r.ActorsJson, r.DirPath, r.PosterPath, r.BackdropPath, r.LogoPath,
			r.TotalEpisodes, r.UpdatedAt, r.TmdbID, r.ScrapeStatus, r.MetadataLocked,
			r.Fingerprint, r.LastScrapedAt, r.EpCount, r.Fav, r.Played,
		)

		_ = json.Unmarshal([]byte(bpRaw), &item.BackdropPaths)
		item.EpisodeGroupID = strings.TrimSpace(groupID)
		item.BangumiID = max(0, bangumiID)
		if st := strings.TrimSpace(sourceType); st != "" {
			item.SourceType = st
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// readShelfItems 校验整页归属，避免作品被并发移除后文件夹预览错位。
func readShelfItems(ctx context.Context, db dbgen.DBTX, src model.MediaSource, ids []string) ([]model.MediaItem, error) {
	items, err := readLocalItems(ctx, db, ids)
	if err != nil {
		return nil, err
	}
	if len(items) != len(ids) {
		return nil, sql.ErrNoRows
	}
	for i := range items {
		if items[i].SourceID != src.ID {
			return nil, sql.ErrNoRows
		}
		items[i].SourceType = src.Type
	}
	return items, nil
}

// historyMetadata 按页去重，分集只读取继续观看所需的季、集和标题。
func (s *Store) historyMetadata(records []dbgen.WatchHistory) (map[string]*model.MediaItem, map[string]*model.EpisodeItem) {
	items := make(map[string]*model.MediaItem)
	episodes := make(map[string]*model.EpisodeItem)
	var ids, episodeIDs []string
	for _, r := range records {
		if _, seen := items[r.ItemID]; !seen && r.ItemID != "" {
			items[r.ItemID] = nil
			ids = append(ids, r.ItemID)
		}
		if _, seen := episodes[r.EpisodeID]; !seen && r.EpisodeID != "" {
			episodes[r.EpisodeID] = nil
			episodeIDs = append(episodeIDs, r.EpisodeID)
		}
	}
	ctx := context.Background()
	loaded, _ := readLocalItems(ctx, s.readDB, ids)
	for i := range loaded {
		items[loaded[i].ID] = &loaded[i]
	}
	if len(episodeIDs) == 0 {
		return items, episodes
	}
	raw, _ := json.Marshal(episodeIDs)
	rows, err := s.readDB.QueryContext(ctx, `SELECT id, item_id, season, episode, episode_title
		FROM local_episodes WHERE id IN (SELECT value FROM json_each(?))`, string(raw))
	if err != nil {
		return items, episodes
	}
	defer rows.Close()
	for rows.Next() {
		var ep model.EpisodeItem
		if rows.Scan(&ep.ID, &ep.ItemID, &ep.Season, &ep.Episode, &ep.EpisodeTitle) == nil {
			episodes[ep.ID] = &ep
		}
	}
	return items, episodes
}
