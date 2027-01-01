package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	secret "github.com/wushuo894/ani-kino/internal/crypto"
	"github.com/wushuo894/ani-kino/internal/store/dbgen"
	_ "modernc.org/sqlite"
)

// Store 封装 SQLite 数据持久化与凭据加密存储（由 sqlc 生成强类型查询层驱动，零反射零 cgo）。
// 采用 WAL 读写分离：写连接保持单连接串行避免 SQLITE_BUSY，只读连接池并发服务查询。
type Store struct {
	db             *sql.DB
	readDB         *sql.DB
	q              *dbgen.Queries
	rq             *dbgen.Queries
	box            *secret.Box
	sourceVersion  atomic.Uint64
	libraryVersion atomic.Uint64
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
		// 末列 id 与分页的次序一致，主排序值相同也能稳定翻页。
		`CREATE INDEX IF NOT EXISTS idx_local_items_updated ON local_items(source_id, updated_at DESC, id ASC);`,
		`CREATE INDEX IF NOT EXISTS idx_local_items_rating ON local_items(source_id, rating DESC, id ASC);`,
		`CREATE INDEX IF NOT EXISTS idx_local_items_year ON local_items(source_id, year DESC, id ASC);`,
		`CREATE INDEX IF NOT EXISTS idx_local_items_title ON local_items(source_id, title COLLATE NOCASE ASC, id ASC);`,
		// 上述索引均包含 source_id 前缀，旧库无需再维护单列索引。
		`DROP INDEX IF EXISTS idx_local_items_source;`,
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
		createSourceDeletionsSQL,
		createSourceSyncStateSQL,
		createFavoriteDeletionsSQL,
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
