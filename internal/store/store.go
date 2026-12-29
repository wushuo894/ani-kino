package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"

	secret "github.com/wushuo894/ani-kino/internal/crypto"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store/dbgen"
)

// Store 封装 SQLite 数据持久化与凭据加密存储（由 sqlc 生成强类型查询层驱动，零反射零 cgo）。
// 采用 WAL 读写分离：写连接保持单连接串行避免 SQLITE_BUSY，只读连接池并发服务查询。
type Store struct {
	db            *sql.DB
	readDB        *sql.DB
	q             *dbgen.Queries
	rq            *dbgen.Queries
	box           *secret.Box
	sourceVersion atomic.Uint64
}

// Open 打开或初始化 SQLite 数据库并执行表结构迁移。
func Open(dbFile string, box *secret.Box) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)", dbFile)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开 SQLite 失败：%w", err)
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("连接 SQLite 失败：%w", err)
	}

	s := &Store{
		db:     db,
		readDB: db,
		q:      dbgen.New(db),
		rq:     dbgen.New(db),
		box:    box,
	}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}

	// 文件库启用独立只读连接池，充分发挥 SQLite WAL 多读与单写并发能力
	if dbFile != ":memory:" && !strings.HasPrefix(dbFile, "file::memory:") {
		readDSN := fmt.Sprintf("file:%s?mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(ON)", dbFile)
		if rdb, rErr := sql.Open("sqlite", readDSN); rErr == nil {
			rdb.SetMaxOpenConns(4)
			rdb.SetMaxIdleConns(4)
			if pErr := rdb.Ping(); pErr == nil {
				s.readDB = rdb
				s.rq = dbgen.New(rdb)
			} else {
				_ = rdb.Close()
			}
		}
	}
	return s, nil
}

// SourceVersion 返回播放源配置版本号（每次 SaveSource/DeleteSource 成功递增），供流服务安全缓存本地目录白名单。
func (s *Store) SourceVersion() uint64 {
	if s == nil {
		return 0
	}
	return s.sourceVersion.Load()
}

// Close 关闭数据库连接。
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	var err1, err2 error
	if s.readDB != nil && s.readDB != s.db {
		err1 = s.readDB.Close()
	}
	if s.db != nil {
		err2 = s.db.Close()
	}
	return errors.Join(err1, err2)
}

// 新库与旧库重建共用表定义，视频路径仅在同一作品内唯一。
const createEpisodesSQL = `CREATE TABLE IF NOT EXISTS local_episodes (
			id TEXT PRIMARY KEY,
			item_id TEXT NOT NULL,
			season INTEGER DEFAULT 1,
			season_title TEXT DEFAULT '',
			episode REAL DEFAULT 1,
			episode_end REAL NOT NULL DEFAULT 0,
			episode_title TEXT DEFAULT '',
			overview TEXT DEFAULT '',
			aired TEXT DEFAULT '',
			runtime TEXT DEFAULT '',
			file_path TEXT NOT NULL,
			file_name TEXT NOT NULL,
			ext_name TEXT DEFAULT '',
			file_size INTEGER DEFAULT 0,
			thumb_path TEXT DEFAULT '',
			version_label TEXT DEFAULT '',
			danmaku_path TEXT DEFAULT '',
			subtitles_json TEXT DEFAULT '[]',
			last_modify INTEGER DEFAULT 0,
			UNIQUE (item_id, file_path),
			FOREIGN KEY (item_id) REFERENCES local_items(id) ON DELETE CASCADE
		);`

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
			tagline TEXT NOT NULL DEFAULT '',
			director TEXT NOT NULL DEFAULT '',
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
			tmdb_id INTEGER DEFAULT 0,
			scrape_status TEXT DEFAULT '',
			metadata_locked INTEGER DEFAULT 0,
			fingerprint TEXT DEFAULT '',
			last_scraped_at INTEGER DEFAULT 0,
			backdrop_paths_json TEXT DEFAULT '[]',
			episode_group_id TEXT DEFAULT '',
			bangumi_id INTEGER DEFAULT 0,
			FOREIGN KEY (source_id) REFERENCES media_sources(id) ON DELETE CASCADE
		);`,
		`CREATE INDEX IF NOT EXISTS idx_local_items_source ON local_items(source_id);`,
		`CREATE INDEX IF NOT EXISTS idx_local_items_tmdb ON local_items(tmdb_id);`,
		`CREATE INDEX IF NOT EXISTS idx_local_items_bangumi ON local_items(bangumi_id);`,
		createEpisodesSQL,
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
		`CREATE INDEX IF NOT EXISTS idx_watch_history_item_ep ON watch_history(item_id, episode_id);`,
		`CREATE INDEX IF NOT EXISTS idx_watch_history_updated ON watch_history(updated_at DESC);`,
		createWatchHistoryDeletionsSQL,
		createPlaybackOutboxSQL,
		createPlaybackTracksSQL,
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
		`CREATE INDEX IF NOT EXISTS idx_played_items_item_ep ON played_items(item_id, episode_id);`,
		`CREATE TABLE IF NOT EXISTS app_kv (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS download_tasks (
			id TEXT PRIMARY KEY,
			source_id TEXT NOT NULL,
			source_name TEXT DEFAULT '',
			source_type TEXT DEFAULT '',
			item_id TEXT NOT NULL,
			episode_id TEXT NOT NULL,
			media_type TEXT DEFAULT '',
			title TEXT DEFAULT '',
			original_title TEXT DEFAULT '',
			year INTEGER DEFAULT 0,
			episode_title TEXT DEFAULT '',
			season INTEGER DEFAULT 0,
			episode REAL DEFAULT 0,
			poster_url TEXT DEFAULT '',
			version_label TEXT DEFAULT '',
			video_resolution TEXT DEFAULT '',
			video_range TEXT DEFAULT '',
			save_path TEXT NOT NULL,
			temp_path TEXT DEFAULT '',
			total_bytes INTEGER DEFAULT 0,
			downloaded_bytes INTEGER DEFAULT 0,
			status TEXT NOT NULL,
			error_msg TEXT DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_download_tasks_source ON download_tasks(source_id, item_id, episode_id);`,
		`CREATE INDEX IF NOT EXISTS idx_download_tasks_updated ON download_tasks(updated_at DESC);`,
	}

	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("数据库初始化失败：%w", err)
		}
	}
	// 兼容已有媒体库，为已有作品补齐缺少的文本字段。
	for _, column := range []string{"tagline", "director"} {
		var exists bool
		if err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM pragma_table_info('local_items') WHERE name = ?)`, column).Scan(&exists); err != nil {
			return fmt.Errorf("检查作品字段 %s 失败：%w", column, err)
		}
		if !exists {
			if _, err := s.db.Exec(`ALTER TABLE local_items ADD COLUMN ` + column + ` TEXT NOT NULL DEFAULT ''`); err != nil {
				return fmt.Errorf("添加作品字段 %s 失败：%w", column, err)
			}
		}
	}
	// 兼容已有媒体库，为 local_episodes 补齐多集单文件结束集号字段。
	var hasEpEnd bool
	if err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM pragma_table_info('local_episodes') WHERE name = 'episode_end')`).Scan(&hasEpEnd); err != nil {
		return fmt.Errorf("检查分集字段 episode_end 失败：%w", err)
	}
	if !hasEpEnd {
		if _, err := s.db.Exec(`ALTER TABLE local_episodes ADD COLUMN episode_end REAL NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("添加分集字段 episode_end 失败：%w", err)
		}
	}
	return s.migratePlaybackOutbox()
}

type sourceAuthPayload struct {
	Username             string             `json:"username,omitempty"`
	Password             string             `json:"password,omitempty"`
	APIKey               string             `json:"apiKey,omitempty"`
	Token                string             `json:"token,omitempty"`
	UserID               string             `json:"userId,omitempty"`
	AvatarTag            string             `json:"avatarTag,omitempty"`
	PlexAvatarURL        string             `json:"plexAvatarUrl,omitempty"`
	SkipTLSVerify        bool               `json:"skipTlsVerify,omitempty"`
	ProxyURL             string             `json:"proxyUrl,omitempty"`
	ScrapeEnabled        *bool              `json:"scrapeEnabled,omitempty"`
	ScrapeProviders      []string           `json:"scrapeProviders,omitempty"`
	ScrapeLanguage       string             `json:"scrapeLanguage,omitempty"`
	ScrapeThreads        int                `json:"scrapeThreads,omitempty"`
	ScrapeDelayMs        int                `json:"scrapeDelayMs,omitempty"`
	ScrapeSkipExisting   *bool              `json:"scrapeSkipExisting,omitempty"`
	ScrapeWriteNFO       bool               `json:"scrapeWriteNfo,omitempty"`
	ScrapeDownloadImages bool               `json:"scrapeDownloadImages,omitempty"`
	ScrapeMaxBackdrops   int                `json:"scrapeMaxBackdrops,omitempty"`
	LocalPathTypes       map[string]string  `json:"localPathTypes,omitempty"`
	Hidden               bool               `json:"hidden,omitempty"`
	Lines                []model.SourceLine `json:"lines,omitempty"`
	ActiveLineID         string             `json:"activeLineId,omitempty"`
	AutoFailover         bool               `json:"autoFailover,omitempty"`
	Extra                map[string]string  `json:"extra,omitempty"`
}

// NormalizeSourceLines 清理线路配置并保留有效的激活线路。
func NormalizeSourceLines(raw []model.SourceLine, activeID string) ([]model.SourceLine, string) {
	if len(raw) == 0 {
		return nil, ""
	}
	act := strings.TrimSpace(activeID)
	out := make([]model.SourceLine, 0, len(raw))
	seenID := make(map[string]struct{}, len(raw))
	seenURL := make(map[string]string, len(raw)) // 归一化 URL → 保留的线路 ID
	for i, l := range raw {
		u := strings.TrimRight(strings.TrimSpace(l.URL), "/")
		if u == "" {
			continue
		}
		urlKey := u
		if parsed, err := url.Parse(u); err == nil && parsed.Host != "" {
			parsed.Scheme = strings.ToLower(parsed.Scheme)
			parsed.Host = strings.ToLower(parsed.Host)
			urlKey = parsed.String()
		}
		if keptID, dupURL := seenURL[urlKey]; dupURL {
			// 若被去重的重复项恰好是当前激活线路，则把激活态迁移到保留的那条线路
			if strings.TrimSpace(l.ID) == act && act != "" {
				act = keptID
			}
			continue
		}
		id := strings.TrimSpace(l.ID)
		if id == "" {
			id = fmt.Sprintf("line-%d", i+1)
		}
		for suffix := i + 1; ; suffix++ {
			if _, dup := seenID[id]; !dup {
				break
			}
			id = fmt.Sprintf("%s-%d", id, suffix)
		}
		seenID[id] = struct{}{}
		seenURL[urlKey] = id
		name := strings.TrimSpace(l.Name)
		if name == "" {
			name = fmt.Sprintf("线路 %d", len(out)+1)
		}
		out = append(out, model.SourceLine{
			ID:            id,
			Name:          name,
			URL:           u,
			ProxyURL:      strings.TrimSpace(l.ProxyURL),
			SkipTLSVerify: l.SkipTLSVerify,
		})
	}
	if len(out) == 0 {
		return nil, ""
	}
	matched := false
	for _, l := range out {
		if l.ID == act {
			matched = true
			break
		}
	}
	if !matched {
		act = out[0].ID
	}
	return out, act
}

func normalizeScrapeProviders(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, id := range raw {
		v := strings.TrimSpace(id)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeLocalPathTypes(paths []string, raw map[string]string) map[string]string {
	if len(raw) == 0 || len(paths) == 0 {
		return nil
	}
	allowed := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		allowed[p] = struct{}{}
	}
	out := make(map[string]string)
	for p, mt := range raw {
		if _, ok := allowed[p]; !ok {
			continue
		}
		if mt == model.MediaMovie || mt == model.MediaSeries {
			out[p] = mt
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *Store) decodeSourceExtras(src *model.MediaSource, authCipher, pathsJSON string) error {
	src.LocalPaths = []string{}
	src.ScrapeEnabled = true
	src.ScrapeSkipExisting = true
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
				src.PlexAvatarURL = auth.PlexAvatarURL
				src.SkipTLSVerify = auth.SkipTLSVerify
				src.ProxyURL = auth.ProxyURL
				if auth.ScrapeEnabled != nil {
					src.ScrapeEnabled = *auth.ScrapeEnabled
				}
				if len(auth.ScrapeProviders) > 0 {
					src.ScrapeProviders = append([]string(nil), auth.ScrapeProviders...)
				}
				src.ScrapeLanguage = auth.ScrapeLanguage
				src.ScrapeThreads = auth.ScrapeThreads
				src.ScrapeDelayMs = auth.ScrapeDelayMs
				if auth.ScrapeSkipExisting != nil {
					src.ScrapeSkipExisting = *auth.ScrapeSkipExisting
				}
				src.ScrapeWriteNFO = auth.ScrapeWriteNFO
				src.ScrapeDownloadImages = auth.ScrapeDownloadImages
				src.ScrapeMaxBackdrops = auth.ScrapeMaxBackdrops
				src.Hidden = auth.Hidden
				if model.SupportsSourceLines(src.Type) {
					src.Lines, src.ActiveLineID = NormalizeSourceLines(auth.Lines, auth.ActiveLineID)
					src.AutoFailover = auth.AutoFailover && len(src.Lines) > 1
				}
				if len(auth.Extra) > 0 {
					extraCopy := make(map[string]string, len(auth.Extra))
					for k, v := range auth.Extra {
						extraCopy[k] = v
					}
					src.Extra = extraCopy
				}
				if len(auth.LocalPathTypes) > 0 {
					cleaned := make(map[string]string, len(auth.LocalPathTypes))
					for k, v := range auth.LocalPathTypes {
						if v == model.MediaMovie || v == model.MediaSeries {
							cleaned[k] = v
						}
					}
					if len(cleaned) > 0 {
						src.LocalPathTypes = cleaned
					}
				}
			}
		}
	}
	return nil
}

// ListSources 返回全部播放源列表（按排序权重与创建时间排列）。
func (s *Store) ListSources() ([]model.MediaSource, error) {
	rows, err := s.rq.ListSources(context.Background())
	if err != nil {
		return nil, err
	}
	list := make([]model.MediaSource, 0, len(rows))
	for _, r := range rows {
		src := model.MediaSource{
			ID:        r.ID,
			Name:      r.Name,
			Type:      r.Type,
			URL:       r.Url,
			SortOrder: int(r.SortOrder),
			CreatedAt: r.CreatedAt,
			UpdatedAt: r.UpdatedAt,
			ItemCount: int(r.ItemCount),
			Online:    r.Type == model.SourceLocal || r.Type == model.SourceWebDAV || r.Type == model.SourceOpenList || r.Type == model.SourceSMB || r.Type == model.SourceNFS,
		}
		if err := s.decodeSourceExtras(&src, r.AuthJson, r.LocalPathsJson); err != nil {
			return nil, err
		}
		list = append(list, src)
	}
	return list, nil
}

// GetSource 按 ID 读取单个播放源。
func (s *Store) GetSource(id string) (*model.MediaSource, error) {
	r, err := s.rq.GetSource(context.Background(), id)
	if err != nil {
		return nil, err
	}
	src := model.MediaSource{
		ID:        r.ID,
		Name:      r.Name,
		Type:      r.Type,
		URL:       r.Url,
		SortOrder: int(r.SortOrder),
		CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
		ItemCount: int(r.ItemCount),
		Online:    r.Type == model.SourceLocal || r.Type == model.SourceWebDAV || r.Type == model.SourceOpenList || r.Type == model.SourceSMB || r.Type == model.SourceNFS,
	}
	if err := s.decodeSourceExtras(&src, r.AuthJson, r.LocalPathsJson); err != nil {
		return nil, err
	}
	return &src, nil
}

// SaveSource 新增或更新播放源。
func (s *Store) SaveSource(src model.MediaSource) error {
	now := time.Now().UnixMilli()
	if src.CreatedAt == 0 {
		src.CreatedAt = now
		// 新建播放源默认排在末尾，避免插队到已手动排序的播放源之前
		if src.SortOrder == 0 {
			var maxOrder int64
			_ = s.readDB.QueryRowContext(context.Background(), `SELECT COALESCE(MAX(sort_order), 0) FROM media_sources`).Scan(&maxOrder)
			src.SortOrder = int(maxOrder) + 10
		}
	}
	src.UpdatedAt = now
	if src.LocalPaths == nil {
		src.LocalPaths = []string{}
	}
	if model.SupportsSourceLines(src.Type) {
		src.Lines, src.ActiveLineID = NormalizeSourceLines(src.Lines, src.ActiveLineID)
	} else {
		src.Lines, src.ActiveLineID = nil, ""
	}
	src.AutoFailover = src.AutoFailover && len(src.Lines) > 1
	if len(src.Lines) > 0 {
		for _, l := range src.Lines {
			if l.ID == src.ActiveLineID {
				src.URL = l.URL
				break
			}
		}
	}

	pathsBytes, err := json.Marshal(src.LocalPaths)
	if err != nil {
		return err
	}
	scrapeEnabled := src.ScrapeEnabled
	skipExisting := src.ScrapeSkipExisting
	authBytes, err := json.Marshal(sourceAuthPayload{
		Username:             src.Username,
		Password:             src.Password,
		APIKey:               src.APIKey,
		Token:                src.Token,
		UserID:               src.UserID,
		AvatarTag:            src.AvatarTag,
		PlexAvatarURL:        src.PlexAvatarURL,
		SkipTLSVerify:        src.SkipTLSVerify,
		ProxyURL:             src.ProxyURL,
		ScrapeEnabled:        &scrapeEnabled,
		ScrapeProviders:      normalizeScrapeProviders(src.ScrapeProviders),
		ScrapeLanguage:       strings.TrimSpace(src.ScrapeLanguage),
		ScrapeThreads:        src.ScrapeThreads,
		ScrapeDelayMs:        src.ScrapeDelayMs,
		ScrapeSkipExisting:   &skipExisting,
		ScrapeWriteNFO:       src.ScrapeWriteNFO,
		ScrapeDownloadImages: src.ScrapeDownloadImages,
		ScrapeMaxBackdrops:   src.ScrapeMaxBackdrops,
		LocalPathTypes:       normalizeLocalPathTypes(src.LocalPaths, src.LocalPathTypes),
		Hidden:               src.Hidden,
		Lines:                src.Lines,
		ActiveLineID:         src.ActiveLineID,
		AutoFailover:         src.AutoFailover,
		Extra:                src.Extra,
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

	err = s.q.UpsertSource(context.Background(), dbgen.UpsertSourceParams{
		ID:             src.ID,
		Name:           src.Name,
		Type:           src.Type,
		Url:            src.URL,
		AuthJson:       authCipher,
		LocalPathsJson: string(pathsBytes),
		SortOrder:      int64(src.SortOrder),
		CreatedAt:      src.CreatedAt,
		UpdatedAt:      src.UpdatedAt,
	})
	if err == nil {
		s.sourceVersion.Add(1)
	}
	return err
}

// ReorderSources 按指定 ID 顺序批量更新播放源排序权重（未包含的隐藏源按原序顺延在后）。
func (s *Store) ReorderSources(sourceIDs []string) error {
	ctx := context.Background()
	existing, err := s.ListSources()
	if err != nil {
		return err
	}
	if len(existing) == 0 {
		return nil
	}

	known := make(map[string]struct{}, len(existing))
	for _, src := range existing {
		known[src.ID] = struct{}{}
	}

	ordered := make([]string, 0, len(existing))
	seen := make(map[string]struct{}, len(existing))
	for _, raw := range sourceIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := known[id]; !ok {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ordered = append(ordered, id)
	}
	// 保留未出现在传入列表中的源（如隐私模式下未解锁的隐藏源）
	for _, src := range existing {
		if _, ok := seen[src.ID]; !ok {
			ordered = append(ordered, src.ID)
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	now := time.Now().UnixMilli()
	for idx, id := range ordered {
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE media_sources SET sort_order = ?, updated_at = ? WHERE id = ?`,
			(idx+1)*10,
			now,
			id,
		); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.sourceVersion.Add(1)
	return nil
}

// DeleteSource 在事务内删除播放源及其关联的观看历史、收藏、已看标记与本地媒体索引，避免残留失效记录。
func (s *Store) DeleteSource(id string) error {
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	qtx := s.q.WithTx(tx)

	if err := qtx.ClearWatchHistoryBySource(ctx, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM favorites WHERE source_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM played_items WHERE source_id = ?`, id); err != nil {
		return err
	}
	if err := qtx.DeleteSource(ctx, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.sourceVersion.Add(1)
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

	return tx.Commit()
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
	return tx.Commit()
}

// LocalItemWithEpisodes 表示单部作品及其完整分集列表，供微批事务落库使用。
type LocalItemWithEpisodes struct {
	Item     model.MediaItem
	Episodes []model.EpisodeItem
}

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
	return tx.Commit()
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
	return tx.Commit()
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
	r, err := s.rq.GetLocalItem(context.Background(), itemID)
	if err != nil {
		return nil, err
	}
	item := mapLocalItemFields(
		r.ID, r.SourceID, r.MediaType, r.Title, r.OriginalTitle, r.Plot, r.Tagline, r.Director,
		r.Rating, r.Year, r.Premiered, r.Runtime,
		r.GenresJson, r.CollectionName, r.ActorsJson, r.DirPath, r.PosterPath, r.BackdropPath, r.LogoPath,
		r.TotalEpisodes, r.UpdatedAt, r.TmdbID, r.ScrapeStatus, r.MetadataLocked,
		r.Fingerprint, r.LastScrapedAt, r.EpCount, r.Fav, r.Played,
	)
	var bpRaw, egID, srcType string
	var bgmID int
	if scanErr := s.readDB.QueryRowContext(
		context.Background(),
		`SELECT COALESCE(li.backdrop_paths_json, '[]'), COALESCE(li.episode_group_id, ''), COALESCE(li.bangumi_id, 0), COALESCE(ms.type, '') FROM local_items li LEFT JOIN media_sources ms ON ms.id = li.source_id WHERE li.id = ?`,
		itemID,
	).Scan(&bpRaw, &egID, &bgmID, &srcType); scanErr == nil {
		if bpRaw != "" {
			_ = json.Unmarshal([]byte(bpRaw), &item.BackdropPaths)
		}
		item.EpisodeGroupID = strings.TrimSpace(egID)
		if bgmID > 0 {
			item.BangumiID = bgmID
		}
		if st := strings.TrimSpace(srcType); st != "" {
			item.SourceType = st
		}
	}
	return &item, nil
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
	localItemCache := make(map[string]*model.MediaItem, len(rawList))
	localItemMissed := make(map[string]bool, len(rawList))
	localEpCache := make(map[string]*model.EpisodeItem, len(rawList))
	localEpMissed := make(map[string]bool, len(rawList))
	var sourceTypeMap map[string]string

	for _, r := range rawList {
		var media model.MediaItem
		var localItem *model.MediaItem
		if cached, ok := localItemCache[r.ItemID]; ok {
			localItem = cached
		} else if !localItemMissed[r.ItemID] {
			if loaded, err := s.GetLocalItem(r.ItemID); err == nil && loaded != nil {
				localItem = loaded
				localItemCache[r.ItemID] = loaded
			} else {
				localItemMissed[r.ItemID] = true
			}
		}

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
			var ep *model.EpisodeItem
			if cachedEp, ok := localEpCache[r.EpisodeID]; ok {
				ep = cachedEp
			} else if !localEpMissed[r.EpisodeID] {
				if loadedEp, err := s.GetLocalEpisode(r.EpisodeID); err == nil && loadedEp != nil {
					ep = loadedEp
					localEpCache[r.EpisodeID] = loadedEp
				} else {
					localEpMissed[r.EpisodeID] = true
				}
			}
			if ep != nil {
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

// ToggleFavorite 切换收藏状态并返回切换后的结果。
func (s *Store) ToggleFavorite(sourceID, itemID string) (bool, error) {
	ctx := context.Background()
	cnt, err := s.q.CountFavorite(ctx, dbgen.CountFavoriteParams{SourceID: sourceID, ItemID: itemID})
	if err != nil {
		return false, err
	}
	if cnt > 0 {
		return false, s.RemoveFavorite(sourceID, itemID)
	}
	err = s.q.InsertFavorite(ctx, dbgen.InsertFavoriteParams{
		ID:        sourceID + ":" + itemID,
		SourceID:  sourceID,
		ItemID:    itemID,
		CreatedAt: time.Now().UnixMilli(),
	})
	return true, err
}

// RemoveFavorite 按来源和作品幂等删除单条收藏。
func (s *Store) RemoveFavorite(sourceID, itemID string) error {
	return s.q.DeleteFavorite(context.Background(), dbgen.DeleteFavoriteParams{SourceID: sourceID, ItemID: itemID})
}

// ListFavorites 返回全部本地收藏记录（用于配置备份导出）。
func (s *Store) ListFavorites() ([]model.FavoriteRecord, error) {
	rows, err := s.rq.ListFavorites(context.Background())
	if err != nil {
		return nil, err
	}
	out := make([]model.FavoriteRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, model.FavoriteRecord{
			SourceID:  r.SourceID,
			ItemID:    r.ItemID,
			CreatedAt: r.CreatedAt,
		})
	}
	return out, nil
}

// UpsertFavorite 幂等写入一条收藏记录（用于配置备份导入）。
func (s *Store) UpsertFavorite(sourceID, itemID string, createdAt int64) error {
	if createdAt <= 0 {
		createdAt = time.Now().UnixMilli()
	}
	return s.q.UpsertFavorite(context.Background(), dbgen.UpsertFavoriteParams{
		ID:        sourceID + ":" + itemID,
		SourceID:  sourceID,
		ItemID:    itemID,
		CreatedAt: createdAt,
	})
}

// GetSettings 读取全局应用设置。
func (s *Store) GetSettings() (model.AppSettings, error) {
	cfg := model.DefaultSettings()
	raw, err := s.rq.GetAppKV(context.Background(), "settings")
	if errors.Is(err, sql.ErrNoRows) {
		cfg.HomeHiddenMediaShelves = []string{}
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	_ = json.Unmarshal([]byte(raw), &cfg)
	normalizeStoredSettings(&cfg)
	return cfg, nil
}

// normalizeStoredSettings 统一处理本机读取、备份恢复和云同步写入的正式版设置。
func normalizeStoredSettings(cfg *model.AppSettings) {
	// 旧版首页隐藏同时控制两处展位；显式空列表仍代表全部展示。
	if cfg.HomeHiddenMediaShelves == nil {
		cfg.HomeHiddenMediaShelves = append([]string{}, cfg.HomeHiddenShelves...)
	}
	if cfg.HomeShelfOrder == nil {
		cfg.HomeShelfOrder = []string{}
	}
	if cfg.HomeHiddenShelves == nil {
		cfg.HomeHiddenShelves = []string{}
	}
	if cfg.HistoryHiddenShelves == nil {
		cfg.HistoryHiddenShelves = []string{}
	}
	if cfg.ContinueHiddenShelves == nil {
		cfg.ContinueHiddenShelves = []string{}
	}
	if cfg.SearchHiddenShelves == nil {
		cfg.SearchHiddenShelves = []string{}
	}
	if cfg.RelatedHiddenShelves == nil {
		cfg.RelatedHiddenShelves = []string{}
	}
	if cfg.HeroExcludedShelves == nil {
		cfg.HeroExcludedShelves = []string{}
	}
	cfg.PlaybackEngine = model.NormalizePlaybackEngine(cfg.PlaybackEngine)
	cfg.HDRMode = model.NormalizeHDRMode(cfg.HDRMode)
}

// SaveSettings 持久化全局应用设置。
func (s *Store) SaveSettings(cfg model.AppSettings) error {
	return writeSettings(s.q, cfg)
}

// writeSettings 统一普通保存与云同步待上传标记事务中的设置写入。
func writeSettings(q *dbgen.Queries, cfg model.AppSettings) error {
	normalizeStoredSettings(&cfg)
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return q.UpsertAppKV(context.Background(), dbgen.UpsertAppKVParams{
		Key:       "settings",
		Value:     string(raw),
		UpdatedAt: time.Now().UnixMilli(),
	})
}

const donatePromptKVKey = "donate_prompt_state"

// GetDonatePromptState 读取捐赠提示频控与累计观影里程碑状态。
func (s *Store) GetDonatePromptState() (model.DonatePromptState, error) {
	var st model.DonatePromptState
	raw, err := s.rq.GetAppKV(context.Background(), donatePromptKVKey)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	_ = json.Unmarshal([]byte(raw), &st)
	return st, nil
}

// SaveDonatePromptState 持久化捐赠提示频控状态。
func (s *Store) SaveDonatePromptState(st model.DonatePromptState) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return s.q.UpsertAppKV(context.Background(), dbgen.UpsertAppKVParams{
		Key:       donatePromptKVKey,
		Value:     string(raw),
		UpdatedAt: time.Now().UnixMilli(),
	})
}

const privacyPinHashKVKey = "privacy_pin_hash"

// GetPrivacyPinHash 读取隐私锁 PIN 码的加盐哈希值；未设置时返回空字符串。
func (s *Store) GetPrivacyPinHash() (string, error) {
	raw, err := s.rq.GetAppKV(context.Background(), privacyPinHashKVKey)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(raw), nil
}

// SetPrivacyPinHash 持久化隐私锁 PIN 码哈希；传空字符串表示关闭隐私锁。
func (s *Store) SetPrivacyPinHash(hash string) error {
	return s.q.UpsertAppKV(context.Background(), dbgen.UpsertAppKVParams{
		Key:       privacyPinHashKVKey,
		Value:     strings.TrimSpace(hash),
		UpdatedAt: time.Now().UnixMilli(),
	})
}

// IncrementCompletedEpisodes 累计记录完整看完一集（供克制型观影里程碑捐赠提示使用）。
func (s *Store) IncrementCompletedEpisodes() (model.DonatePromptState, error) {
	st, err := s.GetDonatePromptState()
	if err != nil {
		return st, err
	}
	st.CompletedEpisodes++
	if err := s.SaveDonatePromptState(st); err != nil {
		return st, err
	}
	return st, nil
}
