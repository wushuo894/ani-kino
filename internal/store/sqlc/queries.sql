-- name: ListSources :many
SELECT ms.id, ms.name, ms.type, ms.url, ms.auth_json, ms.local_paths_json,
       ms.sort_order, ms.created_at, ms.updated_at,
       CAST((SELECT COUNT(1) FROM local_items li WHERE li.source_id = ms.id) AS INTEGER) AS item_count
FROM media_sources ms
ORDER BY ms.sort_order ASC, ms.created_at ASC;

-- name: GetSource :one
SELECT ms.id, ms.name, ms.type, ms.url, ms.auth_json, ms.local_paths_json,
       ms.sort_order, ms.created_at, ms.updated_at,
       CAST((SELECT COUNT(1) FROM local_items li WHERE li.source_id = ms.id) AS INTEGER) AS item_count
FROM media_sources ms
WHERE ms.id = ?;

-- name: UpsertSource :exec
INSERT INTO media_sources (id, name, type, url, auth_json, local_paths_json, sort_order, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	name = excluded.name,
	type = excluded.type,
	url = excluded.url,
	auth_json = excluded.auth_json,
	local_paths_json = excluded.local_paths_json,
	sort_order = excluded.sort_order,
	updated_at = excluded.updated_at;

-- name: DeleteSource :exec
DELETE FROM media_sources WHERE id = ?;

-- name: HasLocalItemsForSource :one
SELECT CAST(EXISTS(SELECT 1 FROM local_items WHERE source_id = ?) AS INTEGER) AS has_items;

-- name: DeleteLocalItemsBySource :exec
DELETE FROM local_items WHERE source_id = ?;

-- name: InsertLocalItem :exec
INSERT INTO local_items (
	id, source_id, media_type, title, original_title, plot, tagline, director, rating, year,
	premiered, runtime, genres_json, collection_name, actors_json, dir_path,
	poster_path, backdrop_path, logo_path, total_episodes, updated_at,
	tmdb_id, scrape_status, metadata_locked, fingerprint, last_scraped_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpsertLocalItem :exec
INSERT INTO local_items (
	id, source_id, media_type, title, original_title, plot, tagline, director, rating, year,
	premiered, runtime, genres_json, collection_name, actors_json, dir_path,
	poster_path, backdrop_path, logo_path, total_episodes, updated_at,
	tmdb_id, scrape_status, metadata_locked, fingerprint, last_scraped_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	source_id = excluded.source_id,
	media_type = excluded.media_type,
	title = excluded.title,
	original_title = excluded.original_title,
	plot = excluded.plot,
	tagline = excluded.tagline,
	director = excluded.director,
	rating = excluded.rating,
	year = excluded.year,
	premiered = excluded.premiered,
	runtime = excluded.runtime,
	genres_json = excluded.genres_json,
	collection_name = excluded.collection_name,
	actors_json = excluded.actors_json,
	dir_path = excluded.dir_path,
	poster_path = excluded.poster_path,
	backdrop_path = excluded.backdrop_path,
	logo_path = excluded.logo_path,
	total_episodes = excluded.total_episodes,
	updated_at = excluded.updated_at,
	tmdb_id = excluded.tmdb_id,
	scrape_status = excluded.scrape_status,
	metadata_locked = excluded.metadata_locked,
	fingerprint = excluded.fingerprint,
	last_scraped_at = excluded.last_scraped_at;

-- name: DeleteLocalEpisodesByItem :exec
DELETE FROM local_episodes WHERE item_id = ?;

-- name: InsertLocalEpisode :exec
INSERT INTO local_episodes (
	id, item_id, season, season_title, episode, episode_title, overview,
	aired, runtime, file_path, file_name, ext_name, file_size, thumb_path,
	version_label, danmaku_path, subtitles_json, last_modify
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListLocalItemsAll :many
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
       CAST(EXISTS(SELECT 1 FROM played_items p WHERE p.source_id = li.source_id AND p.item_id = li.id AND p.episode_id = '' AND p.played = 1) AS INTEGER) AS played
FROM local_items li
ORDER BY li.updated_at DESC, li.title ASC;

-- name: ListLocalItemsBySource :many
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
       CAST(EXISTS(SELECT 1 FROM played_items p WHERE p.source_id = li.source_id AND p.item_id = li.id AND p.episode_id = '' AND p.played = 1) AS INTEGER) AS played
FROM local_items li
WHERE li.source_id = ?
ORDER BY li.updated_at DESC, li.title ASC;

-- name: GetLocalItem :one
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
       CAST(EXISTS(SELECT 1 FROM played_items p WHERE p.source_id = li.source_id AND p.item_id = li.id AND p.episode_id = '' AND p.played = 1) AS INTEGER) AS played
FROM local_items li
WHERE li.id = ?;

-- name: ListLocalEpisodes :many
SELECT le.id, le.item_id, le.season, le.season_title, le.episode, le.episode_title, le.overview,
       le.aired, le.runtime, le.file_path, le.file_name, le.ext_name, le.file_size, le.thumb_path,
       le.version_label, le.danmaku_path, le.subtitles_json, le.last_modify,
       CAST(EXISTS(SELECT 1 FROM played_items p WHERE p.item_id = le.item_id AND p.episode_id = le.id AND p.played = 1) AS INTEGER) AS played,
       CAST(COALESCE(wh.position_sec, 0) AS REAL) AS pos_sec,
       CAST(COALESCE(wh.duration_sec, 0) AS REAL) AS dur_sec
FROM local_episodes le
LEFT JOIN watch_history wh ON wh.item_id = le.item_id AND wh.episode_id = le.id
WHERE le.item_id = ?
ORDER BY le.season ASC, le.episode ASC, le.file_name ASC;

-- name: GetLocalEpisode :one
SELECT id, item_id, season, season_title, episode, episode_title, overview,
       aired, runtime, file_path, file_name, ext_name, file_size, thumb_path,
       version_label, danmaku_path, subtitles_json, last_modify
FROM local_episodes
WHERE id = ?;

-- name: UpsertWatchHistory :exec
INSERT INTO watch_history (
	id, source_id, source_type, item_id, episode_id,
	media_type, title, poster_url, backdrop_url,
	season, episode, episode_title,
	position_sec, duration_sec, completed, updated_at
)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	source_type = CASE WHEN excluded.source_type != '' THEN excluded.source_type ELSE watch_history.source_type END,
	episode_id = excluded.episode_id,
	media_type = CASE WHEN excluded.media_type != '' THEN excluded.media_type ELSE watch_history.media_type END,
	title = CASE WHEN excluded.title != '' THEN excluded.title ELSE watch_history.title END,
	poster_url = CASE WHEN excluded.poster_url != '' THEN excluded.poster_url ELSE watch_history.poster_url END,
	backdrop_url = CASE WHEN excluded.backdrop_url != '' THEN excluded.backdrop_url ELSE watch_history.backdrop_url END,
	season = CASE WHEN excluded.season > 0 THEN excluded.season ELSE watch_history.season END,
	episode = CASE WHEN excluded.episode > 0 THEN excluded.episode ELSE watch_history.episode END,
	episode_title = CASE WHEN excluded.episode_title != '' THEN excluded.episode_title ELSE watch_history.episode_title END,
	position_sec = excluded.position_sec,
	duration_sec = excluded.duration_sec,
	completed = excluded.completed,
	updated_at = excluded.updated_at;

-- name: GetWatchHistory :one
SELECT id, source_id, item_id, episode_id, position_sec, duration_sec, completed, updated_at
FROM watch_history
WHERE source_id = ? AND item_id = ?
ORDER BY updated_at DESC
LIMIT 1;

-- name: ListResumeHistory :many
SELECT id, source_id, source_type, item_id, episode_id,
       media_type, title, poster_url, backdrop_url,
       season, episode, episode_title,
       position_sec, duration_sec, completed, updated_at
FROM watch_history
WHERE source_id IN (SELECT id FROM media_sources WHERE type NOT IN ('emby', 'jellyfin', 'plex'))
  AND COALESCE(source_type, '') NOT IN ('emby', 'jellyfin', 'plex')
  AND (TRIM(title) != '' OR EXISTS (
      SELECT 1 FROM local_items WHERE local_items.id = watch_history.item_id
        AND local_items.source_id = watch_history.source_id
  ))
ORDER BY updated_at DESC
LIMIT ?;

-- name: ListWatchHistoryAll :many
SELECT id, source_id, source_type, item_id, episode_id,
       media_type, title, poster_url, backdrop_url,
       season, episode, episode_title,
       position_sec, duration_sec, completed, updated_at
FROM watch_history
ORDER BY updated_at DESC
LIMIT ?;

-- name: ListWatchHistoryBySource :many
SELECT id, source_id, source_type, item_id, episode_id,
       media_type, title, poster_url, backdrop_url,
       season, episode, episode_title,
       position_sec, duration_sec, completed, updated_at
FROM watch_history
WHERE source_id = ?
ORDER BY updated_at DESC
LIMIT ?;

-- name: DeleteWatchHistory :exec
DELETE FROM watch_history WHERE id = ?;

-- name: ClearWatchHistoryAll :exec
DELETE FROM watch_history;

-- name: ClearWatchHistoryBySource :exec
DELETE FROM watch_history WHERE source_id = ?;

-- name: DeleteWatchHistoryByItem :exec
DELETE FROM watch_history WHERE source_id = ? AND item_id = ?;

-- name: DeleteWatchHistoryByEpisode :exec
DELETE FROM watch_history WHERE source_id = ? AND item_id = ? AND episode_id = ?;

-- name: UpsertPlayedItem :exec
INSERT INTO played_items (id, source_id, item_id, episode_id, played, updated_at)
VALUES (?, ?, ?, ?, 1, ?)
ON CONFLICT(id) DO UPDATE SET played = 1, updated_at = excluded.updated_at;

-- name: DeletePlayedByItem :exec
DELETE FROM played_items WHERE source_id = ? AND item_id = ?;

-- name: DeletePlayedByID :exec
DELETE FROM played_items WHERE id = ?;

-- name: CountFavorite :one
SELECT CAST(COUNT(1) AS INTEGER) AS cnt FROM favorites WHERE source_id = ? AND item_id = ?;

-- name: DeleteFavorite :exec
DELETE FROM favorites WHERE source_id = ? AND item_id = ?;

-- name: InsertFavorite :exec
INSERT INTO favorites (id, source_id, item_id, created_at) VALUES (?, ?, ?, ?);

-- name: UpsertFavorite :exec
INSERT INTO favorites (id, source_id, item_id, created_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(source_id, item_id) DO NOTHING;

-- name: ListFavorites :many
SELECT source_id, item_id, created_at FROM favorites ORDER BY created_at DESC;

-- name: GetAppKV :one
SELECT value FROM app_kv WHERE key = ?;

-- name: UpsertAppKV :exec
INSERT INTO app_kv (key, value, updated_at) VALUES (?, ?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at;
