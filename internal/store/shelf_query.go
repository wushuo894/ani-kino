package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
)

// shelfScope limits the query to the original source and the deepest matching configured directory.
func shelfScope(src model.MediaSource, shelfID string) (string, []any) {
	where := "source_id = ?"
	args := []any{src.ID}
	prefix := "local-dir:" + src.ID + ":"
	switch {
	case shelfID == "local-movies-"+src.ID:
		return where + " AND media_type = 'movie'", args
	case shelfID == "local-series-"+src.ID:
		return where + " AND media_type = 'series'", args
	case shelfID == "" || shelfID == prefix+"all":
		return where, args
	case !strings.HasPrefix(shelfID, prefix):
		return where + " AND 0", args
	}
	target := strings.TrimPrefix(shelfID, prefix)
	roots := make([]string, len(src.LocalPaths))
	for i, root := range src.LocalPaths {
		if src.Type == model.SourceLocal {
			roots[i] = filepath.Clean(root)
		} else {
			roots[i] = src.Type + "://" + src.ID + "/" + strings.Trim(filepath.ToSlash(filepath.Clean("/"+root)), "/")
		}
	}
	selected, err := strconv.Atoi(target)
	if target != "other" && (err != nil || selected < 0 || selected >= len(roots)) {
		return where + " AND 0", args
	}
	// Match a complete path component. More specific roots take precedence over their parents.
	for i, root := range roots {
		match := "(dir_path = ? OR substr(dir_path, 1, ?) = ?)"
		dirPrefix := strings.TrimRight(root, "/") + "/"
		if target == "other" || (i != selected && (len(root) > len(roots[selected]) ||
			(root == roots[selected] && i < selected))) {
			where += " AND NOT " + match
		} else if i == selected {
			where += " AND " + match
		} else {
			continue
		}
		args = append(args, root, len([]rune(dirPrefix)), dirPrefix)
	}
	return where, args
}

// QueryLocalShelf selects IDs before loading metadata, so Go only receives one page of works.
func (s *Store) QueryLocalShelf(src model.MediaSource, shelfID, sortKey string, ascending bool, start, limit int, filter model.ShelfFilter) (model.MediaShelfPage, error) {
	return s.QueryLocalShelfContext(context.Background(), src, shelfID, sortKey, ascending, start, limit, filter)
}

// QueryLocalShelfContext 将页面查询取消传给索引事务及结果读取。
func (s *Store) QueryLocalShelfContext(ctx context.Context, src model.MediaSource, shelfID, sortKey string, ascending bool, start, limit int, filter model.ShelfFilter) (model.MediaShelfPage, error) {
	page := model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}
	where, args := shelfScope(src, shelfID)
	if filter.Genre != "" {
		where += " AND EXISTS (SELECT 1 FROM json_each(local_items.genres_json) WHERE value = ?)"
		args = append(args, filter.Genre)
	}
	if filter.Year > 0 {
		where += " AND year = ?"
		args = append(args, filter.Year)
	}
	if filter.MinRating > 0 {
		where += " AND rating >= ?"
		args = append(args, filter.MinRating)
	}
	if filter.Keyword != "" {
		where += " AND (instr(lower(title), lower(?)) > 0 OR instr(lower(original_title), lower(?)) > 0 OR instr(lower(actors_json), lower(?)) > 0)"
		args = append(args, filter.Keyword, filter.Keyword, filter.Keyword)
	}
	if filter.Actor != "" {
		where += " AND EXISTS (SELECT 1 FROM json_each(local_items.actors_json) WHERE lower(json_extract(value, '$.name')) = lower(?))"
		args = append(args, filter.Actor)
	}
	const played = "EXISTS (SELECT 1 FROM played_items p WHERE p.source_id = local_items.source_id AND p.item_id = local_items.id AND p.episode_id = '' AND p.played = 1)"
	if filter.Played == "watched" {
		where += " AND " + played
	} else if filter.Played == "unwatched" {
		where += " AND NOT " + played
	}
	if filter.Favorite {
		where += " AND EXISTS (SELECT 1 FROM favorites f WHERE f.source_id = local_items.source_id AND f.item_id = local_items.id)"
	}
	if filter.Collection != "" {
		where += " AND trim(collection_name) = ? COLLATE NOCASE"
		args = append(args, filter.Collection)
	}
	if filter.Resumable {
		where += ` AND EXISTS (
			SELECT 1 FROM watch_history h
			WHERE h.id = (SELECT recent.id FROM watch_history recent
				WHERE recent.source_id = local_items.source_id AND recent.item_id = local_items.id
				ORDER BY recent.updated_at DESC, recent.id DESC LIMIT 1)
			AND h.position_sec > 0 AND h.completed = 0)`
	}
	tx, err := s.readDB.BeginTx(ctx, nil)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM local_items WHERE "+where, args...).Scan(&page.Total); err != nil {
		return page, err
	}
	orders := map[string]string{
		"updated": "updated_at", "title": "title COLLATE NOCASE", "rating": "rating", "year": "year",
		"premiered": "premiered", "runtime": "runtime", "random": "random()",
		"resume":              "(SELECT max(h.updated_at) FROM watch_history h WHERE h.source_id = local_items.source_id AND h.item_id = local_items.id)",
		"lastEpisodeReleased": "CASE WHEN media_type = 'movie' THEN premiered ELSE (SELECT max(e.aired) FROM local_episodes e WHERE e.item_id = local_items.id AND e.aired <= date('now', 'localtime')) END",
	}
	order := orders[sortKey]
	if order == "" {
		order = orders["updated"]
	}
	direction := " DESC"
	if ascending {
		direction = " ASC"
	}
	// Keep positions stable across requests, including when many works share the same sort value.
	rows, err := tx.QueryContext(ctx, "SELECT id FROM local_items WHERE "+where+" ORDER BY "+order+direction+", id ASC LIMIT ? OFFSET ?", append(args, limit, start)...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	ids := make([]string, 0, limit)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return page, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	if err := tx.Commit(); err != nil {
		return page, err
	}
	for _, id := range ids {
		item, err := s.GetLocalItem(id)
		if err != nil {
			return page, err
		}
		item.SourceType = src.Type
		page.Items = append(page.Items, *item)
	}
	if end := start + len(page.Items); len(page.Items) > 0 && end < page.Total {
		page.NextStart = end
	}
	return page, nil
}

// ListLocalShelfCollections performs name filtering and grouping before paginating collection summaries.
func (s *Store) ListLocalShelfCollections(src model.MediaSource, shelfID, keyword string, start int) (model.FolderBrowseResult, error) {
	ctx := context.Background()
	out := model.FolderBrowseResult{Entries: []model.FolderEntry{}}
	where, args := shelfScope(src, shelfID)
	if keyword != "" {
		where += " AND instr(lower(trim(collection_name)), lower(?)) > 0"
		args = append(args, keyword)
	}
	rows, err := s.readDB.QueryContext(ctx, `SELECT trim(collection_name), count(*)
		FROM local_items WHERE `+where+` AND trim(collection_name) <> ''
		GROUP BY trim(collection_name) ORDER BY count(*) DESC, trim(collection_name) COLLATE NOCASE, trim(collection_name)
		LIMIT 51 OFFSET ?`, append(args, start)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		entry := model.FolderEntry{Kind: "collection"}
		if err := rows.Scan(&entry.Name, &entry.ItemCount); err != nil {
			return out, err
		}
		if len(out.Entries) == 50 {
			out.NextStart = start + 50
			break
		}
		entry.ID = "local-col:" + entry.Name
		out.Entries = append(out.Entries, entry)
	}
	return out, rows.Err()
}

// QueryLocalFolder groups only directory summaries in SQLite before selecting one page of children.
func (s *Store) QueryLocalFolder(src model.MediaSource, shelfID, folderID string, start int) (model.FolderBrowseResult, error) {
	ctx := context.Background()
	out := model.FolderBrowseResult{FolderID: folderID, Entries: []model.FolderEntry{}}
	where, scopeArgs := shelfScope(src, shelfID)
	selected := strings.TrimPrefix(shelfID, "local-dir:"+src.ID+":")
	root := ""
	if i, err := strconv.Atoi(selected); err == nil && i >= 0 && i < len(src.LocalPaths) {
		root = filepath.ToSlash(filepath.Clean(src.LocalPaths[i]))
		if src.Type != model.SourceLocal {
			root = src.Type + "://" + src.ID + "/" + strings.Trim(filepath.ToSlash(filepath.Clean("/"+src.LocalPaths[i])), "/")
		}
	}
	root = strings.TrimRight(root, "/")
	folder := strings.Trim(folderID, "/")
	prefix := ""
	if folder != "" {
		prefix = folder + "/"
	}
	args := []any{root, len([]rune(root)) + 1}
	args = append(args, scopeArgs...)
	args = append(args, len([]rune(prefix))+1, folder, len([]rune(prefix)), prefix, start)
	// Derive the first child segment and aggregate descendants without bringing their artwork into memory.
	rows, err := s.readDB.QueryContext(ctx, `
		WITH scoped AS (
			SELECT id, title,
				trim(CASE WHEN ? <> '' THEN substr(dir_path, ?) ELSE dir_path END, '/') rel
			FROM local_items WHERE `+where+`
		), children AS (
			SELECT id, title, substr(rel, ?) sub FROM scoped
			WHERE rel = ? OR substr(rel, 1, ?) = ?
		), entries AS (
			SELECT substr(sub, 1, instr(sub, '/') - 1) name, 'folder' kind, min(id) item_id, count(*) item_count
			FROM children WHERE instr(sub, '/') > 0 GROUP BY name
			UNION ALL
			SELECT title, 'item', id, 0 FROM children WHERE instr(sub, '/') = 0
		)
		SELECT name, kind, item_id, item_count FROM entries
		ORDER BY kind, name COLLATE NOCASE, item_id LIMIT 51 OFFSET ?`, args...)
	if err != nil {
		return out, err
	}
	type child struct {
		entry  model.FolderEntry
		itemID string
	}
	var children []child
	for rows.Next() {
		var row child
		if err := rows.Scan(&row.entry.Name, &row.entry.Kind, &row.itemID, &row.entry.ItemCount); err != nil {
			rows.Close()
			return out, err
		}
		children = append(children, row)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	if len(children) > 50 {
		out.NextStart = start + 50
		children = children[:50]
	}
	for _, row := range children {
		item, err := s.GetLocalItem(row.itemID)
		if err != nil {
			return out, err
		}
		item.SourceType = src.Type
		row.entry.Item = item
		row.entry.ID = row.itemID
		if row.entry.Kind == "folder" {
			row.entry.ID = prefix + row.entry.Name
		}
		out.Entries = append(out.Entries, row.entry)
	}
	return out, nil
}

// ListFavoriteIDsPage returns a page of recorded favorites for providers without a favorites endpoint.
func (s *Store) ListFavoriteIDsPage(sourceID string, start, limit int) ([]string, int, error) {
	ctx := context.Background()
	var total int
	if err := s.readDB.QueryRowContext(ctx, "SELECT count(*) FROM favorites WHERE source_id = ?", sourceID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.readDB.QueryContext(ctx, "SELECT item_id FROM favorites WHERE source_id = ? ORDER BY created_at DESC, item_id LIMIT ? OFFSET ?", sourceID, limit, start)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, 0, err
		}
		ids = append(ids, id)
	}
	return ids, total, rows.Err()
}

// FindIndexedWorkMatches only loads records matching the original work identity.
func (s *Store) FindIndexedWorkMatches(src model.MediaSource, work model.WorkIdentity, limit int) ([]model.MediaItem, error) {
	ctx := context.Background()
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT id FROM local_items
		WHERE source_id = ? AND media_type = ?
		AND (? <= 0 OR COALESCE(tmdb_id, 0) <= 0 OR tmdb_id = ?)
		AND (? <= 0 OR COALESCE(bangumi_id, 0) <= 0 OR bangumi_id = ?)
		AND ((? > 0 AND tmdb_id = ?) OR (? > 0 AND bangumi_id = ?)
			OR (? <> '' AND ? > 0 AND title = ? AND year = ?))
		ORDER BY (CASE WHEN tmdb_id = ? AND ? > 0 OR bangumi_id = ? AND ? > 0 THEN 1 ELSE 0 END) DESC,
			updated_at DESC, id LIMIT ?`,
		src.ID, work.MediaType, work.TMDBID, work.TMDBID, work.BangumiID, work.BangumiID,
		work.TMDBID, work.TMDBID, work.BangumiID, work.BangumiID, work.Title, work.Year, work.Title, work.Year,
		work.TMDBID, work.TMDBID, work.BangumiID, work.BangumiID, limit)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	items := make([]model.MediaItem, 0, len(ids))
	for _, id := range ids {
		item, err := s.GetLocalItem(id)
		if err != nil {
			return nil, err
		}
		item.SourceType = src.Type
		items = append(items, *item)
	}
	return items, nil
}

// ListIndexedSimilarItems ranks matching genres and cast in SQLite and reads only the resulting works.
func (s *Store) ListIndexedSimilarItems(ctx context.Context, src model.MediaSource, item model.MediaItem, limit int) ([]model.MediaItem, error) {
	genres, err := json.Marshal(item.Genres)
	if err != nil {
		return nil, err
	}
	actors := make([]string, 0, len(item.Actors))
	for _, actor := range item.Actors {
		if actor.Name != "" {
			actors = append(actors, actor.Name)
		}
	}
	actorNames, err := json.Marshal(actors)
	if err != nil {
		return nil, err
	}
	rows, err := s.readDB.QueryContext(ctx, `
		WITH ranked AS (
			SELECT id, rating, updated_at,
				3 * (SELECT count(*) FROM json_each(genres_json) g
					WHERE lower(g.value) IN (SELECT lower(value) FROM json_each(?))) +
				2.5 * (SELECT count(*) FROM json_each(actors_json) a
					WHERE lower(json_extract(a.value, '$.name')) IN (SELECT lower(value) FROM json_each(?))) +
				CASE WHEN media_type = ? THEN 2 ELSE 0 END AS score
			FROM local_items
			WHERE source_id = ? AND id <> ? AND (? = '' OR trim(collection_name) <> ? COLLATE NOCASE)
		)
		SELECT id FROM ranked WHERE score > 2
		ORDER BY score + rating * 0.2 DESC, updated_at DESC, id LIMIT ?`,
		string(genres), string(actorNames), item.MediaType, src.ID, item.ID,
		strings.TrimSpace(item.Collection), strings.TrimSpace(item.Collection), limit)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, limit)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	out := make([]model.MediaItem, 0, len(ids))
	for _, id := range ids {
		item, err := s.GetLocalItem(id)
		if err != nil {
			return nil, err
		}
		item.SourceType = src.Type
		out = append(out, *item)
	}
	return out, nil
}

// FindFavoriteIDs only checks IDs in the page already loaded by the current view.
func (s *Store) FindFavoriteIDs(sourceID string, ids []string) (map[string]bool, error) {
	data, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := s.readDB.QueryContext(context.Background(), `
		SELECT item_id FROM favorites WHERE source_id = ? AND item_id IN (SELECT value FROM json_each(?))
	`, sourceID, string(data))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		found[id] = true
	}
	return found, rows.Err()
}
