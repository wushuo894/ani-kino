package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	secret "github.com/wushuo894/ani-kino/internal/crypto"
	"github.com/wushuo894/ani-kino/internal/model"
)

// Store 封装 SQLite 数据持久化与凭据加密存储。
type Store struct {
	db  *sql.DB
	box *secret.Box
}

// Open 打开或初始化 SQLite 数据库并执行表结构迁移。
func Open(dbFile string, box *secret.Box) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)", dbFile)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)

	s := &Store{db: db, box: box}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close 关闭数据库连接。
func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS media_sources (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			type TEXT NOT NULL,
			url TEXT DEFAULT '',
			auth_json TEXT DEFAULT '',
			local_paths_json TEXT DEFAULT '[]',
			sort_order INTEGER DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS local_items (
			id TEXT PRIMARY KEY,
			source_id TEXT NOT NULL,
			media_type TEXT NOT NULL,
			title TEXT NOT NULL,
			original_title TEXT DEFAULT '',
			plot TEXT DEFAULT '',
			rating REAL DEFAULT 0,
			year INTEGER DEFAULT 0,
			premiered TEXT DEFAULT '',
			runtime INTEGER DEFAULT 0,
			genres_json TEXT DEFAULT '[]',
			collection_name TEXT DEFAULT '',
			actors_json TEXT DEFAULT '[]',
			dir_path TEXT NOT NULL,
			poster_path TEXT DEFAULT '',
			backdrop_path TEXT DEFAULT '',
			logo_path TEXT DEFAULT '',
			total_episodes INTEGER DEFAULT 0,
			updated_at INTEGER NOT NULL,
			FOREIGN KEY (source_id) REFERENCES media_sources(id) ON DELETE CASCADE
		);`,
		`CREATE INDEX IF NOT EXISTS idx_local_items_source ON local_items(source_id);`,
		`CREATE TABLE IF NOT EXISTS local_episodes (
			id TEXT PRIMARY KEY,
			item_id TEXT NOT NULL,
			season INTEGER DEFAULT 1,
			season_title TEXT DEFAULT '',
			episode REAL DEFAULT 1,
			episode_title TEXT DEFAULT '',
			overview TEXT DEFAULT '',
			aired TEXT DEFAULT '',
			runtime TEXT DEFAULT '',
			file_path TEXT NOT NULL UNIQUE,
			file_name TEXT NOT NULL,
			ext_name TEXT DEFAULT '',
			file_size INTEGER DEFAULT 0,
			thumb_path TEXT DEFAULT '',
			version_label TEXT DEFAULT '',
			danmaku_path TEXT DEFAULT '',
			subtitles_json TEXT DEFAULT '[]',
			last_modify INTEGER DEFAULT 0,
			FOREIGN KEY (item_id) REFERENCES local_items(id) ON DELETE CASCADE
		);`,
		`CREATE INDEX IF NOT EXISTS idx_local_episodes_item ON local_episodes(item_id);`,
		`CREATE TABLE IF NOT EXISTS watch_history (
			id TEXT PRIMARY KEY,
			source_id TEXT NOT NULL,
			source_type TEXT DEFAULT '',
			item_id TEXT NOT NULL,
			episode_id TEXT DEFAULT '',
			media_type TEXT DEFAULT '',
			title TEXT DEFAULT '',
			poster_url TEXT DEFAULT '',
			backdrop_url TEXT DEFAULT '',
			season INTEGER DEFAULT 0,
			episode REAL DEFAULT 0,
			episode_title TEXT DEFAULT '',
			position_sec REAL DEFAULT 0,
			duration_sec REAL DEFAULT 0,
			completed INTEGER DEFAULT 0,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_watch_history_item ON watch_history(source_id, item_id);`,
		`CREATE TABLE IF NOT EXISTS favorites (
			id TEXT PRIMARY KEY,
			source_id TEXT NOT NULL,
			item_id TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			UNIQUE(source_id, item_id)
		);`,
		`CREATE TABLE IF NOT EXISTS played_items (
			id TEXT PRIMARY KEY,
			source_id TEXT NOT NULL,
			item_id TEXT NOT NULL,
			episode_id TEXT DEFAULT '',
			played INTEGER DEFAULT 1,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_played_items_lookup ON played_items(source_id, item_id);`,
		`CREATE TABLE IF NOT EXISTS app_kv (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
	}

	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("SQLite 迁移失败：%w", err)
		}
	}
	// 增量补齐老数据库可能缺失的新字段（列已存在时忽略错误）
	alters := []string{
		`ALTER TABLE local_items ADD COLUMN collection_name TEXT DEFAULT ''`,
		`ALTER TABLE local_items ADD COLUMN actors_json TEXT DEFAULT '[]'`,
		`ALTER TABLE local_items ADD COLUMN tmdb_id INTEGER DEFAULT 0`,
		`ALTER TABLE local_items ADD COLUMN scrape_status TEXT DEFAULT ''`,
		`ALTER TABLE local_items ADD COLUMN metadata_locked INTEGER DEFAULT 0`,
		`ALTER TABLE local_items ADD COLUMN fingerprint TEXT DEFAULT ''`,
		`ALTER TABLE local_items ADD COLUMN last_scraped_at INTEGER DEFAULT 0`,
		`ALTER TABLE local_episodes ADD COLUMN version_label TEXT DEFAULT ''`,
		`ALTER TABLE local_episodes ADD COLUMN danmaku_path TEXT DEFAULT ''`,
		`ALTER TABLE watch_history ADD COLUMN source_type TEXT DEFAULT ''`,
		`ALTER TABLE watch_history ADD COLUMN media_type TEXT DEFAULT ''`,
		`ALTER TABLE watch_history ADD COLUMN title TEXT DEFAULT ''`,
		`ALTER TABLE watch_history ADD COLUMN poster_url TEXT DEFAULT ''`,
		`ALTER TABLE watch_history ADD COLUMN backdrop_url TEXT DEFAULT ''`,
		`ALTER TABLE watch_history ADD COLUMN season INTEGER DEFAULT 0`,
		`ALTER TABLE watch_history ADD COLUMN episode REAL DEFAULT 0`,
		`ALTER TABLE watch_history ADD COLUMN episode_title TEXT DEFAULT ''`,
	}
	for _, alt := range alters {
		_, _ = s.db.Exec(alt)
	}
	return nil
}

type sourceAuthPayload struct {
	Username      string `json:"username,omitempty"`
	Password      string `json:"password,omitempty"`
	APIKey        string `json:"apiKey,omitempty"`
	Token         string `json:"token,omitempty"`
	UserID        string `json:"userId,omitempty"`
	AvatarTag     string `json:"avatarTag,omitempty"`
	SkipTLSVerify bool   `json:"skipTlsVerify,omitempty"`
	ProxyURL      string `json:"proxyUrl,omitempty"`
}

// ListSources 返回全部播放源列表（按排序权重与创建时间排列）。
func (s *Store) ListSources() ([]model.MediaSource, error) {
	rows, err := s.db.Query(`
		SELECT ms.id, ms.name, ms.type, ms.url, ms.auth_json, ms.local_paths_json,
		       ms.sort_order, ms.created_at, ms.updated_at,
		       (SELECT COUNT(1) FROM local_items li WHERE li.source_id = ms.id) AS item_count
		FROM media_sources ms
		ORDER BY ms.sort_order ASC, ms.created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]model.MediaSource, 0)
	for rows.Next() {
		var src model.MediaSource
		var authCipher, pathsJSON string
		if err := rows.Scan(
			&src.ID, &src.Name, &src.Type, &src.URL, &authCipher, &pathsJSON,
			&src.SortOrder, &src.CreatedAt, &src.UpdatedAt, &src.ItemCount,
		); err != nil {
			return nil, err
		}
		if err := s.decodeSourceExtras(&src, authCipher, pathsJSON); err != nil {
			return nil, err
		}
		src.Online = src.Type == model.SourceLocal
		list = append(list, src)
	}
	return list, rows.Err()
}

// GetSource 按 ID 读取单个播放源。
func (s *Store) GetSource(id string) (*model.MediaSource, error) {
	var src model.MediaSource
	var authCipher, pathsJSON string
	err := s.db.QueryRow(`
		SELECT ms.id, ms.name, ms.type, ms.url, ms.auth_json, ms.local_paths_json,
		       ms.sort_order, ms.created_at, ms.updated_at,
		       (SELECT COUNT(1) FROM local_items li WHERE li.source_id = ms.id) AS item_count
		FROM media_sources ms WHERE ms.id = ?
	`, id).Scan(
		&src.ID, &src.Name, &src.Type, &src.URL, &authCipher, &pathsJSON,
		&src.SortOrder, &src.CreatedAt, &src.UpdatedAt, &src.ItemCount,
	)
	if err != nil {
		return nil, err
	}
	if err := s.decodeSourceExtras(&src, authCipher, pathsJSON); err != nil {
		return nil, err
	}
	src.Online = src.Type == model.SourceLocal
	return &src, nil
}

func (s *Store) decodeSourceExtras(src *model.MediaSource, authCipher, pathsJSON string) error {
	src.LocalPaths = []string{}
	if pathsJSON != "" {
		_ = json.Unmarshal([]byte(pathsJSON), &src.LocalPaths)
	}
	if authCipher != "" && s.box != nil {
		plain, err := s.box.Decrypt(authCipher)
		if err == nil && plain != "" {
			var auth sourceAuthPayload
			if json.Unmarshal([]byte(plain), &auth) == nil {
				src.Username = auth.Username
				src.Password = auth.Password
				src.APIKey = auth.APIKey
				src.Token = auth.Token
				src.UserID = auth.UserID
				src.AvatarTag = auth.AvatarTag
				src.SkipTLSVerify = auth.SkipTLSVerify
				src.ProxyURL = auth.ProxyURL
			}
		}
	}
	return nil
}

// SaveSource 新增或更新播放源。
func (s *Store) SaveSource(src model.MediaSource) error {
	now := time.Now().UnixMilli()
	if src.CreatedAt == 0 {
		src.CreatedAt = now
	}
	src.UpdatedAt = now
	if src.LocalPaths == nil {
		src.LocalPaths = []string{}
	}

	pathsBytes, err := json.Marshal(src.LocalPaths)
	if err != nil {
		return err
	}
	authBytes, err := json.Marshal(sourceAuthPayload{
		Username:      src.Username,
		Password:      src.Password,
		APIKey:        src.APIKey,
		Token:         src.Token,
		UserID:        src.UserID,
		AvatarTag:     src.AvatarTag,
		SkipTLSVerify: src.SkipTLSVerify,
		ProxyURL:      src.ProxyURL,
	})
	if err != nil {
		return err
	}
	authCipher := ""
	if s.box != nil {
		authCipher, err = s.box.Encrypt(string(authBytes))
		if err != nil {
			return err
		}
	}

	_, err = s.db.Exec(`
		INSERT INTO media_sources (id, name, type, url, auth_json, local_paths_json, sort_order, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			type = excluded.type,
			url = excluded.url,
			auth_json = excluded.auth_json,
			local_paths_json = excluded.local_paths_json,
			sort_order = excluded.sort_order,
			updated_at = excluded.updated_at
	`, src.ID, src.Name, src.Type, src.URL, authCipher, string(pathsBytes), src.SortOrder, src.CreatedAt, src.UpdatedAt)
	return err
}

// DeleteSource 删除播放源及其关联的本地媒体索引。
func (s *Store) DeleteSource(id string) error {
	_, err := s.db.Exec(`DELETE FROM media_sources WHERE id = ?`, id)
	return err
}

// ReplaceLocalLibrary 事务替换某个本地播放源的全部扫描结果。
func (s *Store) ReplaceLocalLibrary(sourceID string, items []model.MediaItem, episodes map[string][]model.EpisodeItem) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// 挂载点掉线后可能仍是可读空目录，事务内禁止清空已有索引。
	if len(items) == 0 {
		var exists bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM local_items WHERE source_id = ?)", sourceID).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return errors.New("未扫描到作品，已保留原索引，请检查挂载状态和 NFO 文件")
		}
	}
	if _, err = tx.Exec(`DELETE FROM local_items WHERE source_id = ?`, sourceID); err != nil {
		return err
	}

	itemStmt, err := tx.Prepare(`
		INSERT INTO local_items (
			id, source_id, media_type, title, original_title, plot, rating, year,
			premiered, runtime, genres_json, collection_name, actors_json, dir_path,
			poster_path, backdrop_path, logo_path, total_episodes, updated_at,
			tmdb_id, scrape_status, metadata_locked, fingerprint, last_scraped_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	defer itemStmt.Close()

	epStmt, err := tx.Prepare(`
		INSERT OR REPLACE INTO local_episodes (
			id, item_id, season, season_title, episode, episode_title, overview,
			aired, runtime, file_path, file_name, ext_name, file_size, thumb_path,
			version_label, danmaku_path, subtitles_json, last_modify
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	defer epStmt.Close()

	for _, item := range items {
		genresBytes, _ := json.Marshal(item.Genres)
		actorsBytes, _ := json.Marshal(item.Actors)
		lockedInt := 0
		if item.MetadataLocked {
			lockedInt = 1
		}
		if _, err = itemStmt.Exec(
			item.ID, sourceID, item.MediaType, item.Title, item.OriginalTitle, item.Plot,
			item.Rating, item.Year, item.Premiered, item.Runtime, string(genresBytes),
			item.Collection, string(actorsBytes), item.DirPath, item.PosterPath,
			item.BackdropPath, item.LogoPath, item.TotalEpisodes, item.UpdatedAt,
			item.TMDBID, item.ScrapeStatus, lockedInt, item.Fingerprint, item.LastScrapedAt,
		); err != nil {
			return err
		}
		for _, ep := range episodes[item.ID] {
			subBytes, _ := json.Marshal(ep.Subtitles)
			if _, err = epStmt.Exec(
				ep.ID, item.ID, ep.Season, ep.SeasonTitle, ep.Episode, ep.EpisodeTitle,
				ep.Overview, ep.Aired, ep.Runtime, ep.FilePath, ep.FileName, ep.ExtName,
				ep.FileSize, ep.ThumbPath, ep.VersionLabel, ep.DanmakuPath, string(subBytes), ep.LastModify,
			); err != nil {
				return err
			}
		}
	}

	err = tx.Commit()
	return err
}

// UpsertLocalItemWithEpisodes 原子更新单个本地媒体的元数据及其全部单集（用于手动重新识别后即时落库）。
func (s *Store) UpsertLocalItemWithEpisodes(sourceID string, item model.MediaItem, eps []model.EpisodeItem) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	genresBytes, _ := json.Marshal(item.Genres)
	actorsBytes, _ := json.Marshal(item.Actors)
	lockedInt := 0
	if item.MetadataLocked {
		lockedInt = 1
	}
	if _, err = tx.Exec(`
		INSERT OR REPLACE INTO local_items (
			id, source_id, media_type, title, original_title, plot, rating, year,
			premiered, runtime, genres_json, collection_name, actors_json, dir_path,
			poster_path, backdrop_path, logo_path, total_episodes, updated_at,
			tmdb_id, scrape_status, metadata_locked, fingerprint, last_scraped_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		item.ID, sourceID, item.MediaType, item.Title, item.OriginalTitle, item.Plot,
		item.Rating, item.Year, item.Premiered, item.Runtime, string(genresBytes),
		item.Collection, string(actorsBytes), item.DirPath, item.PosterPath,
		item.BackdropPath, item.LogoPath, item.TotalEpisodes, item.UpdatedAt,
		item.TMDBID, item.ScrapeStatus, lockedInt, item.Fingerprint, item.LastScrapedAt,
	); err != nil {
		return err
	}

	if len(eps) > 0 {
		if _, err = tx.Exec(`DELETE FROM local_episodes WHERE item_id = ?`, item.ID); err != nil {
			return err
		}
		epStmt, err := tx.Prepare(`
			INSERT OR REPLACE INTO local_episodes (
				id, item_id, season, season_title, episode, episode_title, overview,
				aired, runtime, file_path, file_name, ext_name, file_size, thumb_path,
				version_label, danmaku_path, subtitles_json, last_modify
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`)
		if err != nil {
			return err
		}
		defer epStmt.Close()
		for _, ep := range eps {
			subBytes, _ := json.Marshal(ep.Subtitles)
			if _, err = epStmt.Exec(
				ep.ID, item.ID, ep.Season, ep.SeasonTitle, ep.Episode, ep.EpisodeTitle,
				ep.Overview, ep.Aired, ep.Runtime, ep.FilePath, ep.FileName, ep.ExtName,
				ep.FileSize, ep.ThumbPath, ep.VersionLabel, ep.DanmakuPath, string(subBytes), ep.LastModify,
			); err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}

// ListLocalItems 查询指定本地播放源（或全部本地播放源）下的媒体列表。
func (s *Store) ListLocalItems(sourceID string) ([]model.MediaItem, error) {
	query := `
		SELECT li.id, li.source_id, li.media_type, li.title, li.original_title, li.plot,
		       li.rating, li.year, li.premiered, li.runtime, li.genres_json,
		       li.collection_name, li.actors_json, li.dir_path,
		       li.poster_path, li.backdrop_path, li.logo_path, li.total_episodes, li.updated_at,
		       COALESCE(li.tmdb_id, 0), COALESCE(li.scrape_status, ''), COALESCE(li.metadata_locked, 0),
		       COALESCE(li.fingerprint, ''), COALESCE(li.last_scraped_at, 0),
		       (SELECT COUNT(1) FROM local_episodes le WHERE le.item_id = li.id) AS ep_count,
		       EXISTS(SELECT 1 FROM favorites f WHERE f.source_id = li.source_id AND f.item_id = li.id) AS fav,
		       EXISTS(SELECT 1 FROM played_items p WHERE p.source_id = li.source_id AND p.item_id = li.id AND p.episode_id = '' AND p.played = 1) AS played
		FROM local_items li
	`
	args := []any{}
	if sourceID != "" {
		query += ` WHERE li.source_id = ?`
		args = append(args, sourceID)
	}
	query += ` ORDER BY li.updated_at DESC, li.title ASC`

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]model.MediaItem, 0)
	for rows.Next() {
		var item model.MediaItem
		var genresJSON, actorsJSON string
		var lockedInt, fav, played int
		if err := rows.Scan(
			&item.ID, &item.SourceID, &item.MediaType, &item.Title, &item.OriginalTitle,
			&item.Plot, &item.Rating, &item.Year, &item.Premiered, &item.Runtime,
			&genresJSON, &item.Collection, &actorsJSON, &item.DirPath, &item.PosterPath,
			&item.BackdropPath, &item.LogoPath, &item.TotalEpisodes, &item.UpdatedAt,
			&item.TMDBID, &item.ScrapeStatus, &lockedInt, &item.Fingerprint, &item.LastScrapedAt,
			&item.EpisodeCount, &fav, &played,
		); err != nil {
			return nil, err
		}
		item.SourceType = model.SourceLocal
		item.Genres = []string{}
		item.Actors = []model.Actor{}
		_ = json.Unmarshal([]byte(genresJSON), &item.Genres)
		_ = json.Unmarshal([]byte(actorsJSON), &item.Actors)
		item.MetadataLocked = lockedInt == 1
		item.Favorite = fav == 1
		item.Played = played == 1
		items = append(items, item)
	}
	return items, rows.Err()
}

// GetLocalItem 获取单个本地媒体主记录。
func (s *Store) GetLocalItem(itemID string) (*model.MediaItem, error) {
	var item model.MediaItem
	var genresJSON, actorsJSON string
	var lockedInt, fav, played int
	err := s.db.QueryRow(`
		SELECT li.id, li.source_id, li.media_type, li.title, li.original_title, li.plot,
		       li.rating, li.year, li.premiered, li.runtime, li.genres_json,
		       li.collection_name, li.actors_json, li.dir_path,
		       li.poster_path, li.backdrop_path, li.logo_path, li.total_episodes, li.updated_at,
		       COALESCE(li.tmdb_id, 0), COALESCE(li.scrape_status, ''), COALESCE(li.metadata_locked, 0),
		       COALESCE(li.fingerprint, ''), COALESCE(li.last_scraped_at, 0),
		       (SELECT COUNT(1) FROM local_episodes le WHERE le.item_id = li.id) AS ep_count,
		       EXISTS(SELECT 1 FROM favorites f WHERE f.source_id = li.source_id AND f.item_id = li.id) AS fav,
		       EXISTS(SELECT 1 FROM played_items p WHERE p.source_id = li.source_id AND p.item_id = li.id AND p.episode_id = '' AND p.played = 1) AS played
		FROM local_items li WHERE li.id = ?
	`, itemID).Scan(
		&item.ID, &item.SourceID, &item.MediaType, &item.Title, &item.OriginalTitle,
		&item.Plot, &item.Rating, &item.Year, &item.Premiered, &item.Runtime,
		&genresJSON, &item.Collection, &actorsJSON, &item.DirPath, &item.PosterPath,
		&item.BackdropPath, &item.LogoPath, &item.TotalEpisodes, &item.UpdatedAt,
		&item.TMDBID, &item.ScrapeStatus, &lockedInt, &item.Fingerprint, &item.LastScrapedAt,
		&item.EpisodeCount, &fav, &played,
	)
	if err != nil {
		return nil, err
	}
	item.SourceType = model.SourceLocal
	item.Genres = []string{}
	item.Actors = []model.Actor{}
	_ = json.Unmarshal([]byte(genresJSON), &item.Genres)
	_ = json.Unmarshal([]byte(actorsJSON), &item.Actors)
	item.MetadataLocked = lockedInt == 1
	item.Favorite = fav == 1
	item.Played = played == 1
	return &item, nil
}

// ListLocalEpisodes 查询指定媒体的全部单集列表（附带已看状态与播放进度）。
func (s *Store) ListLocalEpisodes(itemID string) ([]model.EpisodeItem, error) {
	rows, err := s.db.Query(`
		SELECT le.id, le.item_id, le.season, le.season_title, le.episode, le.episode_title, le.overview,
		       le.aired, le.runtime, le.file_path, le.file_name, le.ext_name, le.file_size, le.thumb_path,
		       le.version_label, le.danmaku_path, le.subtitles_json, le.last_modify,
		       EXISTS(SELECT 1 FROM played_items p WHERE p.item_id = le.item_id AND p.episode_id = le.id AND p.played = 1) AS played,
		       COALESCE(wh.position_sec, 0) AS pos_sec,
		       COALESCE(wh.duration_sec, 0) AS dur_sec
		FROM local_episodes le
		LEFT JOIN watch_history wh ON wh.item_id = le.item_id AND wh.episode_id = le.id
		WHERE le.item_id = ?
		ORDER BY le.season ASC, le.episode ASC, le.file_name ASC
	`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	eps := make([]model.EpisodeItem, 0)
	for rows.Next() {
		var ep model.EpisodeItem
		var subJSON string
		var played int
		if err := rows.Scan(
			&ep.ID, &ep.ItemID, &ep.Season, &ep.SeasonTitle, &ep.Episode, &ep.EpisodeTitle,
			&ep.Overview, &ep.Aired, &ep.Runtime, &ep.FilePath, &ep.FileName, &ep.ExtName,
			&ep.FileSize, &ep.ThumbPath, &ep.VersionLabel, &ep.DanmakuPath, &subJSON, &ep.LastModify,
			&played, &ep.PositionSec, &ep.DurationSec,
		); err != nil {
			return nil, err
		}
		ep.Subtitles = []model.SubtitleTrack{}
		_ = json.Unmarshal([]byte(subJSON), &ep.Subtitles)
		ep.Played = played == 1
		eps = append(eps, ep)
	}
	return eps, rows.Err()
}

// GetLocalEpisode 按单集 ID 获取单集信息。
func (s *Store) GetLocalEpisode(episodeID string) (*model.EpisodeItem, error) {
	var ep model.EpisodeItem
	var subJSON string
	err := s.db.QueryRow(`
		SELECT id, item_id, season, season_title, episode, episode_title, overview,
		       aired, runtime, file_path, file_name, ext_name, file_size, thumb_path,
		       version_label, danmaku_path, subtitles_json, last_modify
		FROM local_episodes WHERE id = ?
	`, episodeID).Scan(
		&ep.ID, &ep.ItemID, &ep.Season, &ep.SeasonTitle, &ep.Episode, &ep.EpisodeTitle,
		&ep.Overview, &ep.Aired, &ep.Runtime, &ep.FilePath, &ep.FileName, &ep.ExtName,
		&ep.FileSize, &ep.ThumbPath, &ep.VersionLabel, &ep.DanmakuPath, &subJSON, &ep.LastModify,
	)
	if err != nil {
		return nil, err
	}
	ep.Subtitles = []model.SubtitleTrack{}
	_ = json.Unmarshal([]byte(subJSON), &ep.Subtitles)
	return &ep, nil
}

// UpsertWatchHistory 记录或更新观看进度与作品快照。
func (s *Store) UpsertWatchHistory(item model.WatchHistoryItem) error {
	if item.ID == "" {
		item.ID = item.SourceID + ":" + item.ItemID
	}
	item.UpdatedAt = time.Now().UnixMilli()
	completed := 0
	if item.Completed {
		completed = 1
	}
	_, err := s.db.Exec(`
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
			updated_at = excluded.updated_at
	`,
		item.ID, item.SourceID, item.SourceType, item.ItemID, item.EpisodeID,
		item.MediaType, item.Title, item.PosterURL, item.BackdropURL,
		item.Season, item.Episode, item.EpisodeTitle,
		item.PositionSec, item.DurationSec, completed, item.UpdatedAt,
	)
	if err == nil && item.Completed && item.EpisodeID != "" {
		_ = s.SetPlayed(item.SourceID, item.ItemID, item.EpisodeID, true)
	}
	return err
}

// SetPlayed 设置本地作品或单集的已看 / 未看状态（episodeID 为空时同步作用到整部作品及全部单集）。
func (s *Store) SetPlayed(sourceID, itemID, episodeID string, played bool) error {
	now := time.Now().UnixMilli()
	if episodeID == "" {
		if !played {
			if _, err := s.db.Exec(`DELETE FROM played_items WHERE source_id = ? AND item_id = ?`, sourceID, itemID); err != nil {
				return err
			}
			_, err := s.db.Exec(`DELETE FROM watch_history WHERE source_id = ? AND item_id = ?`, sourceID, itemID)
			return err
		}
		key := sourceID + ":" + itemID + ":"
		if _, err := s.db.Exec(`
			INSERT INTO played_items (id, source_id, item_id, episode_id, played, updated_at)
			VALUES (?, ?, ?, '', 1, ?)
			ON CONFLICT(id) DO UPDATE SET played = 1, updated_at = excluded.updated_at
		`, key, sourceID, itemID, now); err != nil {
			return err
		}
		// 若为本地作品，同步将其下全部单集标记为已看
		eps, err := s.ListLocalEpisodes(itemID)
		if err == nil {
			for _, ep := range eps {
				epKey := sourceID + ":" + itemID + ":" + ep.ID
				_, _ = s.db.Exec(`
					INSERT INTO played_items (id, source_id, item_id, episode_id, played, updated_at)
					VALUES (?, ?, ?, ?, 1, ?)
					ON CONFLICT(id) DO UPDATE SET played = 1, updated_at = excluded.updated_at
				`, epKey, sourceID, itemID, ep.ID, now)
			}
		}
		return nil
	}

	epKey := sourceID + ":" + itemID + ":" + episodeID
	if !played {
		_, err := s.db.Exec(`DELETE FROM played_items WHERE id = ?`, epKey)
		// 取消单集已看时同时移除整部作品的“全部已看”标记与该集残留进度
		_, _ = s.db.Exec(`DELETE FROM played_items WHERE id = ?`, sourceID+":"+itemID+":")
		_, _ = s.db.Exec(`DELETE FROM watch_history WHERE source_id = ? AND item_id = ? AND episode_id = ?`, sourceID, itemID, episodeID)
		return err
	}
	_, err := s.db.Exec(`
		INSERT INTO played_items (id, source_id, item_id, episode_id, played, updated_at)
		VALUES (?, ?, ?, ?, 1, ?)
		ON CONFLICT(id) DO UPDATE SET played = 1, updated_at = excluded.updated_at
	`, epKey, sourceID, itemID, episodeID, now)
	return err
}

// GetWatchHistory 获取某部媒体的最新观看记录。
func (s *Store) GetWatchHistory(sourceID, itemID string) (*model.WatchHistoryItem, error) {
	var h model.WatchHistoryItem
	var completed int
	err := s.db.QueryRow(`
		SELECT id, source_id, item_id, episode_id, position_sec, duration_sec, completed, updated_at
		FROM watch_history WHERE source_id = ? AND item_id = ?
		ORDER BY updated_at DESC LIMIT 1
	`, sourceID, itemID).Scan(
		&h.ID, &h.SourceID, &h.ItemID, &h.EpisodeID, &h.PositionSec, &h.DurationSec, &completed, &h.UpdatedAt,
	)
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
	if limit <= 0 {
		limit = 50
	}
	var (
		rows *sql.Rows
		err  error
	)
	if sourceID != "" {
		rows, err = s.db.Query(`
			SELECT wh.id, wh.source_id, wh.source_type, wh.item_id, wh.episode_id,
			       wh.media_type, wh.title, wh.poster_url, wh.backdrop_url,
			       wh.season, wh.episode, wh.episode_title,
			       wh.position_sec, wh.duration_sec, wh.completed, wh.updated_at
			FROM watch_history wh
			WHERE wh.source_id = ?
			ORDER BY wh.updated_at DESC
			LIMIT ?
		`, sourceID, limit)
	} else {
		rows, err = s.db.Query(`
			SELECT wh.id, wh.source_id, wh.source_type, wh.item_id, wh.episode_id,
			       wh.media_type, wh.title, wh.poster_url, wh.backdrop_url,
			       wh.season, wh.episode, wh.episode_title,
			       wh.position_sec, wh.duration_sec, wh.completed, wh.updated_at
			FROM watch_history wh
			ORDER BY wh.updated_at DESC
			LIMIT ?
		`, limit)
	}
	if err != nil {
		return nil, err
	}

	type rawHistoryRow struct {
		histID       string
		sourceID     string
		sourceType   string
		itemID       string
		epID         string
		mediaType    string
		title        string
		posterURL    string
		backdropURL  string
		season       int
		episode      float64
		episodeTitle string
		pos          float64
		dur          float64
		completed    bool
		updatedAt    int64
	}
	rawList := make([]rawHistoryRow, 0)
	for rows.Next() {
		var r rawHistoryRow
		var completed int
		if err := rows.Scan(
			&r.histID, &r.sourceID, &r.sourceType, &r.itemID, &r.epID,
			&r.mediaType, &r.title, &r.posterURL, &r.backdropURL,
			&r.season, &r.episode, &r.episodeTitle,
			&r.pos, &r.dur, &completed, &r.updatedAt,
		); err != nil {
			_ = rows.Close()
			return nil, err
		}
		r.completed = completed == 1
		rawList = append(rawList, r)
	}
	rowsErr := rows.Err()
	// 必须先关闭 rows 释放单连接池中的唯一连接，再执行后续 GetLocalItem / GetLocalEpisode 查询，避免死锁
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}

	out := make([]model.ContinueWatchingItem, 0, len(rawList))
	for _, r := range rawList {
		var media model.MediaItem
		if localItem, err := s.GetLocalItem(r.itemID); err == nil && localItem != nil {
			media = *localItem
		} else {
			if strings.TrimSpace(r.title) == "" {
				continue
			}
			mType := r.mediaType
			if mType == "" {
				mType = model.MediaSeries
			}
			sType := r.sourceType
			if sType == "" {
				sType = model.SourceEmby
			}
			media = model.MediaItem{
				ID:          r.itemID,
				SourceID:    r.sourceID,
				SourceType:  sType,
				MediaType:   mType,
				Title:       r.title,
				PosterURL:   r.posterURL,
				BackdropURL: r.backdropURL,
			}
		}

		entry := model.ContinueWatchingItem{
			HistoryID:    r.histID,
			Item:         media,
			EpisodeID:    r.epID,
			Season:       r.season,
			Episode:      r.episode,
			EpisodeTitle: r.episodeTitle,
			PositionSec:  r.pos,
			DurationSec:  r.dur,
			Completed:    r.completed,
			UpdatedAt:    r.updatedAt,
		}
		if r.dur > 0 {
			pct := int(r.pos * 100 / r.dur)
			if pct > 100 {
				pct = 100
			}
			entry.ProgressPct = pct
		} else if r.completed {
			entry.ProgressPct = 100
		}
		if r.epID != "" && media.SourceType == model.SourceLocal {
			if ep, err := s.GetLocalEpisode(r.epID); err == nil && ep != nil {
				entry.Season = ep.Season
				entry.Episode = ep.Episode
				entry.EpisodeTitle = ep.EpisodeTitle
			}
		}
		out = append(out, entry)
	}
	return out, nil
}

// ListContinueWatching 返回最近观看记录列表（关联本地作品与单集详情）。
func (s *Store) ListContinueWatching(limit int) ([]model.ContinueWatchingItem, error) {
	if limit <= 0 {
		limit = 30
	}
	rows, err := s.db.Query(`
		SELECT wh.id, wh.item_id, wh.episode_id, wh.position_sec, wh.duration_sec,
		       wh.completed, wh.updated_at
		FROM watch_history wh
		ORDER BY wh.updated_at DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}

	type rawHistoryRow struct {
		histID    string
		itemID    string
		epID      string
		pos       float64
		dur       float64
		completed bool
		updatedAt int64
	}
	rawList := make([]rawHistoryRow, 0)
	for rows.Next() {
		var r rawHistoryRow
		var completed int
		if err := rows.Scan(&r.histID, &r.itemID, &r.epID, &r.pos, &r.dur, &completed, &r.updatedAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		r.completed = completed == 1
		rawList = append(rawList, r)
	}
	rowsErr := rows.Err()
	// 必须先关闭 rows 释放单连接池中的唯一连接，再执行后续 GetLocalItem / GetLocalEpisode 查询，避免死锁
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}

	out := make([]model.ContinueWatchingItem, 0, len(rawList))
	for _, r := range rawList {
		item, err := s.GetLocalItem(r.itemID)
		if err != nil || item == nil {
			continue
		}
		entry := model.ContinueWatchingItem{
			HistoryID:   r.histID,
			Item:        *item,
			EpisodeID:   r.epID,
			PositionSec: r.pos,
			DurationSec: r.dur,
			Completed:   r.completed,
			UpdatedAt:   r.updatedAt,
		}
		if r.dur > 0 {
			pct := int(r.pos * 100 / r.dur)
			if pct > 100 {
				pct = 100
			}
			entry.ProgressPct = pct
		}
		if r.epID != "" {
			if ep, err := s.GetLocalEpisode(r.epID); err == nil && ep != nil {
				entry.Season = ep.Season
				entry.Episode = ep.Episode
				entry.EpisodeTitle = ep.EpisodeTitle
			}
		}
		out = append(out, entry)
	}
	return out, nil
}

// DeleteWatchHistory 删除单条观看记录。
func (s *Store) DeleteWatchHistory(historyID string) error {
	_, err := s.db.Exec(`DELETE FROM watch_history WHERE id = ?`, historyID)
	return err
}

// ClearWatchHistory 清空全部观看记录。
func (s *Store) ClearWatchHistory() error {
	_, err := s.db.Exec(`DELETE FROM watch_history`)
	return err
}

// ClearWatchHistoryBySource 清空指定播放源的本地观看记录（sourceID 为空时清空全部）。
func (s *Store) ClearWatchHistoryBySource(sourceID string) error {
	if strings.TrimSpace(sourceID) == "" {
		return s.ClearWatchHistory()
	}
	_, err := s.db.Exec(`DELETE FROM watch_history WHERE source_id = ?`, sourceID)
	return err
}

// ToggleFavorite 切换收藏状态并返回切换后的结果。
func (s *Store) ToggleFavorite(sourceID, itemID string) (bool, error) {
	var exists int
	err := s.db.QueryRow(`SELECT COUNT(1) FROM favorites WHERE source_id = ? AND item_id = ?`, sourceID, itemID).Scan(&exists)
	if err != nil {
		return false, err
	}
	if exists > 0 {
		_, err = s.db.Exec(`DELETE FROM favorites WHERE source_id = ? AND item_id = ?`, sourceID, itemID)
		return false, err
	}
	_, err = s.db.Exec(`
		INSERT INTO favorites (id, source_id, item_id, created_at) VALUES (?, ?, ?, ?)
	`, sourceID+":"+itemID, sourceID, itemID, time.Now().UnixMilli())
	return true, err
}

// ListFavorites 返回全部本地收藏记录（用于配置备份导出）。
func (s *Store) ListFavorites() ([]model.FavoriteRecord, error) {
	rows, err := s.db.Query(`SELECT source_id, item_id, created_at FROM favorites ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.FavoriteRecord, 0)
	for rows.Next() {
		var r model.FavoriteRecord
		if err := rows.Scan(&r.SourceID, &r.ItemID, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpsertFavorite 幂等写入一条收藏记录（用于配置备份导入）。
func (s *Store) UpsertFavorite(sourceID, itemID string, createdAt int64) error {
	if createdAt <= 0 {
		createdAt = time.Now().UnixMilli()
	}
	_, err := s.db.Exec(`
		INSERT INTO favorites (id, source_id, item_id, created_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(source_id, item_id) DO NOTHING
	`, sourceID+":"+itemID, sourceID, itemID, createdAt)
	return err
}

// GetSettings 读取全局应用设置。
func (s *Store) GetSettings() (model.AppSettings, error) {
	cfg := model.DefaultSettings()
	var raw string
	err := s.db.QueryRow(`SELECT value FROM app_kv WHERE key = 'settings'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	_ = json.Unmarshal([]byte(raw), &cfg)
	return cfg, nil
}

// SaveSettings 持久化全局应用设置。
func (s *Store) SaveSettings(cfg model.AppSettings) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
		INSERT INTO app_kv (key, value, updated_at) VALUES ('settings', ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
	`, string(raw), time.Now().UnixMilli())
	return err
}
