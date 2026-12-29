CREATE TABLE media_sources (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	type TEXT NOT NULL,
	url TEXT NOT NULL DEFAULT '',
	auth_json TEXT NOT NULL DEFAULT '',
	local_paths_json TEXT NOT NULL DEFAULT '[]',
	sort_order INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE local_items (
	id TEXT PRIMARY KEY,
	source_id TEXT NOT NULL,
	media_type TEXT NOT NULL,
	title TEXT NOT NULL,
	original_title TEXT NOT NULL DEFAULT '',
	plot TEXT NOT NULL DEFAULT '',
	tagline TEXT NOT NULL DEFAULT '',
	director TEXT NOT NULL DEFAULT '',
	rating REAL NOT NULL DEFAULT 0,
	year INTEGER NOT NULL DEFAULT 0,
	premiered TEXT NOT NULL DEFAULT '',
	runtime INTEGER NOT NULL DEFAULT 0,
	genres_json TEXT NOT NULL DEFAULT '[]',
	collection_name TEXT NOT NULL DEFAULT '',
	actors_json TEXT NOT NULL DEFAULT '[]',
	dir_path TEXT NOT NULL,
	poster_path TEXT NOT NULL DEFAULT '',
	backdrop_path TEXT NOT NULL DEFAULT '',
	logo_path TEXT NOT NULL DEFAULT '',
	total_episodes INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL,
	tmdb_id INTEGER NOT NULL DEFAULT 0,
	scrape_status TEXT NOT NULL DEFAULT '',
	metadata_locked INTEGER NOT NULL DEFAULT 0,
	fingerprint TEXT NOT NULL DEFAULT '',
	last_scraped_at INTEGER NOT NULL DEFAULT 0,
	FOREIGN KEY (source_id) REFERENCES media_sources(id) ON DELETE CASCADE
);

CREATE TABLE local_episodes (
	id TEXT PRIMARY KEY,
	item_id TEXT NOT NULL,
	season INTEGER NOT NULL DEFAULT 1,
	season_title TEXT NOT NULL DEFAULT '',
	episode REAL NOT NULL DEFAULT 1,
	episode_end REAL NOT NULL DEFAULT 0,
	episode_title TEXT NOT NULL DEFAULT '',
	overview TEXT NOT NULL DEFAULT '',
	aired TEXT NOT NULL DEFAULT '',
	runtime TEXT NOT NULL DEFAULT '',
	file_path TEXT NOT NULL,
	file_name TEXT NOT NULL,
	ext_name TEXT NOT NULL DEFAULT '',
	file_size INTEGER NOT NULL DEFAULT 0,
	thumb_path TEXT NOT NULL DEFAULT '',
	version_label TEXT NOT NULL DEFAULT '',
	danmaku_path TEXT NOT NULL DEFAULT '',
	subtitles_json TEXT NOT NULL DEFAULT '[]',
	last_modify INTEGER NOT NULL DEFAULT 0,
	UNIQUE (item_id, file_path),
	FOREIGN KEY (item_id) REFERENCES local_items(id) ON DELETE CASCADE
);

CREATE TABLE watch_history (
	id TEXT PRIMARY KEY,
	source_id TEXT NOT NULL,
	source_type TEXT NOT NULL DEFAULT '',
	item_id TEXT NOT NULL,
	episode_id TEXT NOT NULL DEFAULT '',
	media_type TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL DEFAULT '',
	poster_url TEXT NOT NULL DEFAULT '',
	backdrop_url TEXT NOT NULL DEFAULT '',
	season INTEGER NOT NULL DEFAULT 0,
	episode REAL NOT NULL DEFAULT 0,
	episode_title TEXT NOT NULL DEFAULT '',
	position_sec REAL NOT NULL DEFAULT 0,
	duration_sec REAL NOT NULL DEFAULT 0,
	completed INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL
);

CREATE TABLE watch_history_deletions (
	source_id TEXT NOT NULL REFERENCES media_sources(id) ON DELETE CASCADE,
	item_id TEXT NOT NULL,
	episode_id TEXT NOT NULL,
	history_id TEXT NOT NULL,
	deleted_at INTEGER NOT NULL,
	PRIMARY KEY (source_id, item_id, episode_id, history_id)
);

CREATE TABLE playback_outbox (
	source_id TEXT NOT NULL REFERENCES media_sources(id) ON DELETE CASCADE,
	episode_key TEXT NOT NULL,
	item_id TEXT NOT NULL,
	revision TEXT NOT NULL,
	saved_at INTEGER NOT NULL,
	payload TEXT NOT NULL,
	pending INTEGER NOT NULL DEFAULT 1,
	PRIMARY KEY (source_id, episode_key)
);

CREATE TABLE favorites (
	id TEXT PRIMARY KEY,
	source_id TEXT NOT NULL,
	item_id TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	UNIQUE(source_id, item_id)
);

CREATE TABLE played_items (
	id TEXT PRIMARY KEY,
	source_id TEXT NOT NULL,
	item_id TEXT NOT NULL,
	episode_id TEXT NOT NULL DEFAULT '',
	played INTEGER NOT NULL DEFAULT 1,
	updated_at INTEGER NOT NULL
);

CREATE TABLE playback_tracks (
	source_id TEXT NOT NULL REFERENCES media_sources(id) ON DELETE CASCADE,
	item_id TEXT NOT NULL,
	episode_id TEXT NOT NULL,
	file_size INTEGER NOT NULL DEFAULT 0,
	last_modify INTEGER NOT NULL DEFAULT 0,
	audio_choice TEXT NOT NULL DEFAULT '',
	subtitle_choice TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (source_id, item_id, episode_id)
);

CREATE TABLE app_kv (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
