package store

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store/dbgen"
)

// ListShelfResumeHistory selects the latest record per work before applying the shelf and page limits.
func (s *Store) ListShelfResumeHistory(sourceID string, members map[string]bool, keyword string, start int) ([]model.ContinueWatchingItem, int, error) {
	const size = 50
	query := `WITH ranked AS (
		SELECT *, row_number() OVER (PARTITION BY item_id ORDER BY updated_at DESC, id DESC) AS rank
		FROM watch_history WHERE source_id = ?
	)
	SELECT id, source_id, source_type, item_id, episode_id, media_type, title, poster_url, backdrop_url,
		season, episode, episode_title, position_sec, duration_sec, completed, updated_at
	FROM ranked WHERE rank = 1 AND completed = 0 AND position_sec > 0`
	args := []any{sourceID}
	if members != nil {
		ids := make([]string, 0, len(members))
		for id := range members {
			ids = append(ids, id)
		}
		raw, err := json.Marshal(ids)
		if err != nil {
			return nil, 0, err
		}
		query += " AND item_id IN (SELECT value FROM json_each(?))"
		args = append(args, string(raw))
	}
	if keyword != "" {
		query += " AND instr(lower(title), ?) > 0"
		args = append(args, strings.ToLower(keyword))
	}
	rows, err := s.readDB.QueryContext(context.Background(), query+" ORDER BY updated_at DESC, id DESC LIMIT ? OFFSET ?", append(args, size+1, start)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var records []dbgen.WatchHistory
	for rows.Next() {
		var h dbgen.WatchHistory
		if err := rows.Scan(&h.ID, &h.SourceID, &h.SourceType, &h.ItemID, &h.EpisodeID, &h.MediaType, &h.Title, &h.PosterUrl, &h.BackdropUrl,
			&h.Season, &h.Episode, &h.EpisodeTitle, &h.PositionSec, &h.DurationSec, &h.Completed, &h.UpdatedAt); err != nil {
			return nil, 0, err
		}
		records = append(records, h)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()
	next := 0
	if len(records) > size {
		next = start + size
		records = records[:size]
	}
	return s.hydrateWatchHistory(records), next, nil
}
