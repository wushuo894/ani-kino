package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
)

// mapLocalItemFields 统一组装作品字段和观看状态。
func mapLocalItemFields(
	id, sourceID, mediaType, title, originalTitle, plot, tagline, director string,
	rating float64, year int64, premiered string, runtime int64,
	genresJSON, collection, actorsJSON, dirPath, posterPath, backdropPath, logoPath string,
	totalEps, updatedAt, tmdbID int64, scrapeStatus string, lockedInt int64,
	fingerprint string, lastScrapedAt, epCount, fav, played int64,
) model.MediaItem {
	item := model.MediaItem{
		ID:             id,
		SourceID:       sourceID,
		SourceType:     model.SourceLocal,
		MediaType:      mediaType,
		Title:          title,
		OriginalTitle:  originalTitle,
		Plot:           plot,
		Tagline:        tagline,
		Director:       director,
		Rating:         rating,
		Year:           int(year),
		Premiered:      premiered,
		Runtime:        int(runtime),
		Genres:         []string{},
		Collection:     collection,
		Actors:         []model.Actor{},
		DirPath:        dirPath,
		PosterPath:     posterPath,
		BackdropPath:   backdropPath,
		LogoPath:       logoPath,
		TotalEpisodes:  int(totalEps),
		EpisodeCount:   int(epCount),
		UpdatedAt:      updatedAt,
		TMDBID:         int(tmdbID),
		ScrapeStatus:   scrapeStatus,
		MetadataLocked: lockedInt == 1,
		Fingerprint:    fingerprint,
		LastScrapedAt:  lastScrapedAt,
		Favorite:       fav == 1,
		Played:         played == 1,
	}
	_ = json.Unmarshal([]byte(genresJSON), &item.Genres)
	_ = json.Unmarshal([]byte(actorsJSON), &item.Actors)
	return item
}

// ListLocalItems 查询指定本地播放源（或全部本地播放源）下的媒体列表。
func (s *Store) ListLocalItems(sourceID string) ([]model.MediaItem, error) {
	ctx := context.Background()
	items := make([]model.MediaItem, 0)
	if sourceID != "" {
		rows, err := s.rq.ListLocalItemsBySource(ctx, sourceID)
		if err != nil {
			return nil, err
		}
		items = make([]model.MediaItem, 0, len(rows))
		for _, r := range rows {
			items = append(items, mapLocalItemFields(
				r.ID, r.SourceID, r.MediaType, r.Title, r.OriginalTitle, r.Plot, r.Tagline, r.Director,
				r.Rating, r.Year, r.Premiered, r.Runtime,
				r.GenresJson, r.CollectionName, r.ActorsJson, r.DirPath, r.PosterPath, r.BackdropPath, r.LogoPath,
				r.TotalEpisodes, r.UpdatedAt, r.TmdbID, r.ScrapeStatus, r.MetadataLocked,
				r.Fingerprint, r.LastScrapedAt, r.EpCount, r.Fav, r.Played,
			))
		}
	} else {
		rows, err := s.rq.ListLocalItemsAll(ctx)
		if err != nil {
			return nil, err
		}
		items = make([]model.MediaItem, 0, len(rows))
		for _, r := range rows {
			items = append(items, mapLocalItemFields(
				r.ID, r.SourceID, r.MediaType, r.Title, r.OriginalTitle, r.Plot, r.Tagline, r.Director,
				r.Rating, r.Year, r.Premiered, r.Runtime,
				r.GenresJson, r.CollectionName, r.ActorsJson, r.DirPath, r.PosterPath, r.BackdropPath, r.LogoPath,
				r.TotalEpisodes, r.UpdatedAt, r.TmdbID, r.ScrapeStatus, r.MetadataLocked,
				r.Fingerprint, r.LastScrapedAt, r.EpCount, r.Fav, r.Played,
			))
		}
	}
	s.hydrateLocalExtraFields(ctx, sourceID, items)
	return items, nil
}

// hydrateLocalExtraFields 批量回填真实播放源类型（如 openlist/webdav/smb/nfs）及扩展列（剧集组 ID、Bangumi ID），保持与 sqlc 生成查询解耦。
func (s *Store) hydrateLocalExtraFields(ctx context.Context, sourceID string, items []model.MediaItem) {
	if len(items) == 0 {
		return
	}
	// 1. 回填真实播放源类型，避免 OpenList / WebDAV / SMB / NFS 作品被误标为 local。
	var (
		srcRows *sql.Rows
		srcErr  error
	)
	if sourceID != "" {
		srcRows, srcErr = s.readDB.QueryContext(ctx, `SELECT id, type FROM media_sources WHERE id = ?`, sourceID)
	} else {
		srcRows, srcErr = s.readDB.QueryContext(ctx, `SELECT id, type FROM media_sources`)
	}
	if srcErr == nil {
		srcTypeMap := make(map[string]string)
		for srcRows.Next() {
			var sid, stype string
			if srcRows.Scan(&sid, &stype) == nil && sid != "" && stype != "" {
				srcTypeMap[sid] = stype
			}
		}
		_ = srcRows.Close()
		if len(srcTypeMap) > 0 {
			for i := range items {
				if stype, ok := srcTypeMap[items[i].SourceID]; ok {
					items[i].SourceType = stype
				}
			}
		}
	}

	var (
		rows *sql.Rows
		err  error
	)
	if sourceID != "" {
		rows, err = s.readDB.QueryContext(ctx, `SELECT id, COALESCE(episode_group_id, ''), COALESCE(bangumi_id, 0) FROM local_items WHERE source_id = ? AND (episode_group_id != '' OR bangumi_id > 0)`, sourceID)
	} else {
		rows, err = s.readDB.QueryContext(ctx, `SELECT id, COALESCE(episode_group_id, ''), COALESCE(bangumi_id, 0) FROM local_items WHERE episode_group_id != '' OR bangumi_id > 0`)
	}
	if err != nil {
		return
	}
	defer rows.Close()
	type extraRow struct {
		egID  string
		bgmID int
	}
	extraMap := make(map[string]extraRow)
	for rows.Next() {
		var id, egID string
		var bgmID int
		if rows.Scan(&id, &egID, &bgmID) == nil && (egID != "" || bgmID > 0) {
			extraMap[id] = extraRow{egID: egID, bgmID: bgmID}
		}
	}
	if len(extraMap) == 0 {
		return
	}
	for i := range items {
		if ex, ok := extraMap[items[i].ID]; ok {
			if ex.egID != "" {
				items[i].EpisodeGroupID = ex.egID
			}
			if ex.bgmID > 0 {
				items[i].BangumiID = ex.bgmID
			}
		}
	}
}

// FindLocalItemByExternalID 按 TMDB ID 或 Bangumi ID 查找本地库作品（优先匹配指定 mediaType）。
func (s *Store) FindLocalItemByExternalID(tmdbID, bangumiID int, mediaType string) (*model.MediaItem, error) {
	if tmdbID <= 0 && bangumiID <= 0 {
		return nil, sql.ErrNoRows
	}
	ctx := context.Background()
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	var itemID string
	var err error
	if tmdbID > 0 {
		if mt == model.MediaMovie || mt == model.MediaSeries {
			err = s.readDB.QueryRowContext(ctx, `SELECT id FROM local_items WHERE tmdb_id = ? AND media_type = ? ORDER BY updated_at DESC LIMIT 1`, tmdbID, mt).Scan(&itemID)
		}
		if itemID == "" {
			err = s.readDB.QueryRowContext(ctx, `SELECT id FROM local_items WHERE tmdb_id = ? ORDER BY updated_at DESC LIMIT 1`, tmdbID).Scan(&itemID)
		}
	}
	if itemID == "" && bangumiID > 0 {
		if mt == model.MediaMovie || mt == model.MediaSeries {
			err = s.readDB.QueryRowContext(ctx, `SELECT id FROM local_items WHERE bangumi_id = ? AND media_type = ? ORDER BY updated_at DESC LIMIT 1`, bangumiID, mt).Scan(&itemID)
		}
		if itemID == "" {
			err = s.readDB.QueryRowContext(ctx, `SELECT id FROM local_items WHERE bangumi_id = ? ORDER BY updated_at DESC LIMIT 1`, bangumiID).Scan(&itemID)
		}
	}
	if itemID == "" {
		if err == nil {
			err = sql.ErrNoRows
		}
		return nil, err
	}
	return s.GetLocalItem(itemID)
}

// GetLocalItem 获取单个本地媒体主记录。
func (s *Store) GetLocalItem(itemID string) (*model.MediaItem, error) {
	return s.GetLocalItemContext(context.Background(), itemID)
}

// GetLocalItemContext 复用批量投影，单条查询也一次取齐扩展字段。
func (s *Store) GetLocalItemContext(ctx context.Context, itemID string) (*model.MediaItem, error) {
	items, err := readLocalItems(ctx, s.readDB, []string{itemID})
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, sql.ErrNoRows
	}
	return &items[0], nil
}

// ListLocalEpisodesBySource 一次性批量查询指定播放源下全部作品的分集映射，消除扫描预读时的 N+1 查询。
func (s *Store) ListLocalEpisodesBySource(sourceID string) (map[string][]model.EpisodeItem, error) {
	ctx := context.Background()
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT e.id, e.item_id, e.season, e.season_title, e.episode, e.episode_end, e.episode_title,
		       e.overview, e.aired, e.runtime, e.file_path, e.file_name, e.ext_name,
		       e.file_size, e.thumb_path, e.version_label, e.danmaku_path, e.subtitles_json, e.last_modify
		FROM local_episodes e
		INNER JOIN local_items i ON i.id = e.item_id
		WHERE i.source_id = ?
		ORDER BY e.item_id, e.season ASC, e.episode ASC, e.file_name ASC
	`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	grouped := make(map[string][]model.EpisodeItem)
	for rows.Next() {
		var (
			ep      model.EpisodeItem
			subJSON string
		)
		if err := rows.Scan(
			&ep.ID, &ep.ItemID, &ep.Season, &ep.SeasonTitle, &ep.Episode, &ep.EpisodeEnd, &ep.EpisodeTitle,
			&ep.Overview, &ep.Aired, &ep.Runtime, &ep.FilePath, &ep.FileName, &ep.ExtName,
			&ep.FileSize, &ep.ThumbPath, &ep.VersionLabel, &ep.DanmakuPath, &subJSON, &ep.LastModify,
		); err != nil {
			return nil, err
		}
		ep.Subtitles = []model.SubtitleTrack{}
		_ = json.Unmarshal([]byte(subJSON), &ep.Subtitles)
		grouped[ep.ItemID] = append(grouped[ep.ItemID], ep)
	}
	return grouped, rows.Err()
}

// ListLocalEpisodes 查询指定媒体的全部单集列表（附带已看状态与播放进度）。
func (s *Store) ListLocalEpisodes(itemID string) ([]model.EpisodeItem, error) {
	rows, err := s.rq.ListLocalEpisodes(context.Background(), itemID)
	if err != nil {
		return nil, err
	}
	eps := make([]model.EpisodeItem, 0, len(rows))
	for _, r := range rows {
		ep := model.EpisodeItem{
			ID:           r.ID,
			ItemID:       r.ItemID,
			Season:       int(r.Season),
			SeasonTitle:  r.SeasonTitle,
			Episode:      r.Episode,
			EpisodeEnd:   r.EpisodeEnd,
			EpisodeTitle: r.EpisodeTitle,
			Overview:     r.Overview,
			Aired:        r.Aired,
			Runtime:      r.Runtime,
			FilePath:     r.FilePath,
			FileName:     r.FileName,
			ExtName:      r.ExtName,
			FileSize:     r.FileSize,
			ThumbPath:    r.ThumbPath,
			VersionLabel: r.VersionLabel,
			DanmakuPath:  r.DanmakuPath,
			Subtitles:    []model.SubtitleTrack{},
			Played:       r.Played == 1,
			PositionSec:  r.PosSec,
			DurationSec:  r.DurSec,
			LastModify:   r.LastModify,
		}
		_ = json.Unmarshal([]byte(r.SubtitlesJson), &ep.Subtitles)
		eps = append(eps, ep)
	}
	return eps, nil
}

// GetLocalEpisode 按单集 ID 获取单集信息。
func (s *Store) GetLocalEpisode(episodeID string) (*model.EpisodeItem, error) {
	r, err := s.rq.GetLocalEpisode(context.Background(), episodeID)
	if err != nil {
		return nil, err
	}
	ep := model.EpisodeItem{
		ID:           r.ID,
		ItemID:       r.ItemID,
		Season:       int(r.Season),
		SeasonTitle:  r.SeasonTitle,
		Episode:      r.Episode,
		EpisodeEnd:   r.EpisodeEnd,
		EpisodeTitle: r.EpisodeTitle,
		Overview:     r.Overview,
		Aired:        r.Aired,
		Runtime:      r.Runtime,
		FilePath:     r.FilePath,
		FileName:     r.FileName,
		ExtName:      r.ExtName,
		FileSize:     r.FileSize,
		ThumbPath:    r.ThumbPath,
		VersionLabel: r.VersionLabel,
		DanmakuPath:  r.DanmakuPath,
		Subtitles:    []model.SubtitleTrack{},
		LastModify:   r.LastModify,
	}
	_ = json.Unmarshal([]byte(r.SubtitlesJson), &ep.Subtitles)
	return &ep, nil
}
