package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store/dbgen"
)

const webdavSyncKVKey = "webdav_sync_config"

// storedWebDAVSyncConfig 在 app_kv 中落盘的结构，敏感密码字段经 s.box 加密。
type storedWebDAVSyncConfig struct {
	Provider            string `json:"provider,omitempty"`
	URL                 string `json:"url"`
	Username            string `json:"username"`
	PasswordCipher      string `json:"passwordCipher,omitempty"`
	RemoteDir           string `json:"remoteDir"`
	ICloudSubDir        string `json:"icloudSubDir,omitempty"`
	SkipTLSVerify       bool   `json:"skipTlsVerify"`
	EncPasswordCipher   string `json:"encPasswordCipher,omitempty"`
	AutoSyncEnabled     bool   `json:"autoSyncEnabled"`
	PullIntervalMinutes *int   `json:"pullIntervalMinutes,omitempty"`
	AllowBackgroundSync *bool  `json:"allowBackgroundSync,omitempty"`
	MaxSnapshots        int    `json:"maxSnapshots"`
	LastSyncAt          int64  `json:"lastSyncAt"`
	LastSyncAction      string `json:"lastSyncAction"`
	LastSyncSummary     string `json:"lastSyncSummary"`
	LastSyncError       string `json:"lastSyncError,omitempty"`
	LastRemoteDigest    string `json:"lastRemoteDigest,omitempty"`
	LastRemoteUpdatedAt int64  `json:"lastRemoteUpdatedAt"`
	LastSnapshotAt      int64  `json:"lastSnapshotAt"`
}

// GetWebDAVSyncConfig 读取本地 WebDAV 同步配置并解密密码字段。
func (s *Store) GetWebDAVSyncConfig() (model.WebDAVSyncConfig, error) {
	cfg := model.DefaultWebDAVSyncConfig()
	raw, err := s.q.GetAppKV(context.Background(), webdavSyncKVKey)
	if errors.Is(err, sql.ErrNoRows) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	var st storedWebDAVSyncConfig
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return cfg, nil
	}
	cfg.Provider = strings.TrimSpace(st.Provider)
	if cfg.Provider == "" {
		cfg.Provider = "webdav"
	}
	cfg.URL = st.URL
	cfg.Username = st.Username
	cfg.RemoteDir = st.RemoteDir
	if strings.TrimSpace(cfg.RemoteDir) == "" {
		cfg.RemoteDir = "/AniKino"
	}
	cfg.ICloudSubDir = strings.TrimSpace(st.ICloudSubDir)
	if cfg.ICloudSubDir == "" {
		cfg.ICloudSubDir = "AniKino"
	}
	cfg.SkipTLSVerify = st.SkipTLSVerify
	cfg.AutoSyncEnabled = st.AutoSyncEnabled
	// 旧配置缺少这些字段时沿用默认值，显式的 0 和 false 则照常保留。
	if st.PullIntervalMinutes != nil {
		cfg.PullIntervalMinutes = normalizePullInterval(*st.PullIntervalMinutes)
	}
	if st.AllowBackgroundSync != nil {
		cfg.AllowBackgroundSync = *st.AllowBackgroundSync
	}
	cfg.MaxSnapshots = st.MaxSnapshots
	if cfg.MaxSnapshots <= 0 {
		cfg.MaxSnapshots = 5
	}
	cfg.LastSyncAt = st.LastSyncAt
	cfg.LastSyncAction = st.LastSyncAction
	cfg.LastSyncSummary = st.LastSyncSummary
	cfg.LastSyncError = st.LastSyncError
	cfg.LastRemoteDigest = st.LastRemoteDigest
	cfg.LastRemoteUpdatedAt = st.LastRemoteUpdatedAt
	cfg.LastSnapshotAt = st.LastSnapshotAt
	if st.PasswordCipher != "" {
		if s.box != nil {
			if plain, err := s.box.Decrypt(st.PasswordCipher); err == nil {
				cfg.Password = plain
			}
		} else {
			cfg.Password = st.PasswordCipher
		}
	}
	if st.EncPasswordCipher != "" {
		if s.box != nil {
			if plain, err := s.box.Decrypt(st.EncPasswordCipher); err == nil {
				cfg.EncryptionPassword = plain
			}
		} else {
			cfg.EncryptionPassword = st.EncPasswordCipher
		}
	}
	return cfg, nil
}

// normalizePullInterval 限制配置为界面支持的频率。
func normalizePullInterval(minutes int) int {
	switch minutes {
	case 0, 1, 5, 15, 30:
		return minutes
	default:
		return model.DefaultWebDAVSyncConfig().PullIntervalMinutes
	}
}

// SaveWebDAVSyncConfig 加密敏感密码字段并持久化 WebDAV 同步配置。
func (s *Store) SaveWebDAVSyncConfig(cfg model.WebDAVSyncConfig) error {
	if strings.TrimSpace(cfg.Provider) == "" {
		cfg.Provider = "webdav"
	}
	if strings.TrimSpace(cfg.RemoteDir) == "" {
		cfg.RemoteDir = "/AniKino"
	}
	if strings.TrimSpace(cfg.ICloudSubDir) == "" {
		cfg.ICloudSubDir = "AniKino"
	}
	if cfg.MaxSnapshots <= 0 {
		cfg.MaxSnapshots = 5
	} else if cfg.MaxSnapshots > 20 {
		cfg.MaxSnapshots = 20
	}
	cfg.PullIntervalMinutes = normalizePullInterval(cfg.PullIntervalMinutes)
	st := storedWebDAVSyncConfig{
		Provider:            strings.TrimSpace(cfg.Provider),
		URL:                 strings.TrimSpace(cfg.URL),
		Username:            strings.TrimSpace(cfg.Username),
		RemoteDir:           strings.TrimSpace(cfg.RemoteDir),
		ICloudSubDir:        strings.TrimSpace(cfg.ICloudSubDir),
		SkipTLSVerify:       cfg.SkipTLSVerify,
		AutoSyncEnabled:     cfg.AutoSyncEnabled,
		PullIntervalMinutes: &cfg.PullIntervalMinutes,
		AllowBackgroundSync: &cfg.AllowBackgroundSync,
		MaxSnapshots:        cfg.MaxSnapshots,
		LastSyncAt:          cfg.LastSyncAt,
		LastSyncAction:      cfg.LastSyncAction,
		LastSyncSummary:     cfg.LastSyncSummary,
		LastSyncError:       cfg.LastSyncError,
		LastRemoteDigest:    cfg.LastRemoteDigest,
		LastRemoteUpdatedAt: cfg.LastRemoteUpdatedAt,
		LastSnapshotAt:      cfg.LastSnapshotAt,
	}
	if cfg.Password != "" {
		if s.box != nil {
			cipherText, err := s.box.Encrypt(cfg.Password)
			if err != nil {
				return err
			}
			st.PasswordCipher = cipherText
		} else {
			st.PasswordCipher = cfg.Password
		}
	}
	if cfg.EncryptionPassword != "" {
		if s.box != nil {
			cipherText, err := s.box.Encrypt(cfg.EncryptionPassword)
			if err != nil {
				return err
			}
			st.EncPasswordCipher = cipherText
		} else {
			st.EncPasswordCipher = cfg.EncryptionPassword
		}
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return s.q.UpsertAppKV(context.Background(), dbgen.UpsertAppKVParams{
		Key:       webdavSyncKVKey,
		Value:     string(raw),
		UpdatedAt: time.Now().UnixMilli(),
	})
}

// ListAllWatchHistory 导出全部观看历史记录（供 WebDAV 同步按非本地源过滤）。
func (s *Store) ListAllWatchHistory() ([]model.WatchHistoryItem, error) {
	rows, err := s.db.QueryContext(context.Background(), `
		SELECT id, source_id, source_type, item_id, episode_id, media_type,
		       title, poster_url, backdrop_url, season, episode, episode_title,
		       position_sec, duration_sec, completed, updated_at
		FROM watch_history
		ORDER BY updated_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.WatchHistoryItem, 0)
	for rows.Next() {
		var it model.WatchHistoryItem
		var completed int64
		if err := rows.Scan(
			&it.ID, &it.SourceID, &it.SourceType, &it.ItemID, &it.EpisodeID, &it.MediaType,
			&it.Title, &it.PosterURL, &it.BackdropURL, &it.Season, &it.Episode, &it.EpisodeTitle,
			&it.PositionSec, &it.DurationSec, &completed, &it.UpdatedAt,
		); err != nil {
			return nil, err
		}
		it.Completed = completed != 0
		out = append(out, it)
	}
	return out, rows.Err()
}

// ListAllPlayedItems 导出全部已看标记记录（供 WebDAV 同步使用）。
func (s *Store) ListAllPlayedItems() ([]model.PlayedItemRecord, error) {
	rows, err := s.db.QueryContext(context.Background(), `
		SELECT id, source_id, item_id, episode_id, played, updated_at
		FROM played_items
		ORDER BY updated_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.PlayedItemRecord, 0)
	for rows.Next() {
		var it model.PlayedItemRecord
		var played int64
		if err := rows.Scan(&it.ID, &it.SourceID, &it.ItemID, &it.EpisodeID, &played, &it.UpdatedAt); err != nil {
			return nil, err
		}
		it.Played = played != 0
		out = append(out, it)
	}
	return out, rows.Err()
}

// MergeWatchHistoryBatch 将远端观看历史按 updated_at 较新者胜出的规则合并到本地。
// 仅合并 media_sources 中存在的非本地源记录，防止产生孤儿历史。
func (s *Store) MergeWatchHistoryBatch(items []model.WatchHistoryItem) (int, error) {
	if len(items) == 0 {
		return 0, nil
	}
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	// 先查出当前有效的非本地播放源 ID 集合
	validSources := make(map[string]struct{})
	srcRows, err := tx.QueryContext(ctx, `SELECT id FROM media_sources WHERE type != ?`, string(model.SourceLocal))
	if err != nil {
		return 0, err
	}
	for srcRows.Next() {
		var id string
		if err := srcRows.Scan(&id); err != nil {
			srcRows.Close()
			return 0, err
		}
		validSources[id] = struct{}{}
	}
	if err := srcRows.Err(); err != nil {
		return 0, err
	}
	if err := srcRows.Close(); err != nil {
		return 0, err
	}

	merged := 0
	for _, it := range items {
		if strings.TrimSpace(it.SourceID) == "" || strings.TrimSpace(it.ItemID) == "" {
			continue
		}
		if _, ok := validSources[it.SourceID]; !ok {
			continue
		}
		if it.ID == "" {
			it.ID = it.SourceID + ":" + it.ItemID
		}
		// 即使本机已没有原记录，也要用删除时间拦截旧快照。
		var deleted bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM watch_history_deletions WHERE source_id = ? AND deleted_at >= ?
				  AND (history_id = '' OR history_id = ?) AND (item_id = '' OR item_id = ?)
				  AND (episode_id = '' OR episode_id = ?)
			)
		`, it.SourceID, it.UpdatedAt, it.ID, it.ItemID, it.EpisodeID).Scan(&deleted); err != nil {
			return merged, err
		}
		if deleted {
			continue
		}
		var localUpdatedAt int64
		err := tx.QueryRowContext(ctx, `SELECT updated_at FROM watch_history WHERE id = ?`, it.ID).Scan(&localUpdatedAt)
		if err == nil && localUpdatedAt >= it.UpdatedAt {
			// 本地记录更新或一致，保留本地进度
			continue
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return merged, err
		}
		var completed int64
		if it.Completed {
			completed = 1
		}
		// 同步包省略仅本机可用的图片，更新进度时保留本机已有的图片快照。
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO watch_history (
				id, source_id, source_type, item_id, episode_id, media_type,
				title, poster_url, backdrop_url, season, episode, episode_title,
				position_sec, duration_sec, completed, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				source_type = excluded.source_type,
				episode_id = excluded.episode_id,
				media_type = excluded.media_type,
				title = excluded.title,
				poster_url = COALESCE(NULLIF(excluded.poster_url, ''), watch_history.poster_url),
				backdrop_url = COALESCE(NULLIF(excluded.backdrop_url, ''), watch_history.backdrop_url),
				season = excluded.season,
				episode = excluded.episode,
				episode_title = excluded.episode_title,
				position_sec = excluded.position_sec,
				duration_sec = excluded.duration_sec,
				completed = excluded.completed,
				updated_at = excluded.updated_at
		`,
			it.ID, it.SourceID, it.SourceType, it.ItemID, it.EpisodeID, it.MediaType,
			it.Title, it.PosterURL, it.BackdropURL, it.Season, it.Episode, it.EpisodeTitle,
			it.PositionSec, it.DurationSec, completed, it.UpdatedAt,
		); err != nil {
			return merged, err
		}
		merged++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return merged, nil
}

// MergePlayedItemsBatch 将远端已看标记按 updated_at 较新者胜出的规则合并到本地。
func (s *Store) MergePlayedItemsBatch(items []model.PlayedItemRecord) (int, error) {
	if len(items) == 0 {
		return 0, nil
	}
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	validSources := make(map[string]struct{})
	srcRows, err := tx.QueryContext(ctx, `SELECT id FROM media_sources WHERE type != ?`, string(model.SourceLocal))
	if err != nil {
		return 0, err
	}
	for srcRows.Next() {
		var id string
		if err := srcRows.Scan(&id); err != nil {
			srcRows.Close()
			return 0, err
		}
		validSources[id] = struct{}{}
	}
	if err := srcRows.Err(); err != nil {
		return 0, err
	}
	if err := srcRows.Close(); err != nil {
		return 0, err
	}

	merged := 0
	for _, it := range items {
		if strings.TrimSpace(it.SourceID) == "" || strings.TrimSpace(it.ItemID) == "" {
			continue
		}
		if _, ok := validSources[it.SourceID]; !ok {
			continue
		}
		if it.ID == "" {
			it.ID = it.SourceID + ":" + it.ItemID + ":" + it.EpisodeID
		}
		// 单集删除也覆盖整部作品的旧已看标记。
		var deleted bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM watch_history_deletions WHERE source_id = ? AND item_id = ?
				  AND history_id = '' AND deleted_at >= ? AND (episode_id IN ('', ?) OR ? = '')
			)
		`, it.SourceID, it.ItemID, it.UpdatedAt, it.EpisodeID, it.EpisodeID).Scan(&deleted); err != nil {
			return merged, err
		}
		if deleted {
			continue
		}
		var localUpdatedAt int64
		err := tx.QueryRowContext(ctx, `SELECT updated_at FROM played_items WHERE id = ?`, it.ID).Scan(&localUpdatedAt)
		if err == nil && localUpdatedAt >= it.UpdatedAt {
			continue
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return merged, err
		}
		var played int64
		if it.Played {
			played = 1
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO played_items (id, source_id, item_id, episode_id, played, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				played = excluded.played,
				updated_at = excluded.updated_at
		`, it.ID, it.SourceID, it.ItemID, it.EpisodeID, played, it.UpdatedAt); err != nil {
			return merged, err
		}
		merged++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return merged, nil
}

// PendingSyncVersion 读取指定云端目标尚未上传的变更版本，空字符串表示已同步。
func (s *Store) PendingSyncVersion(target string) (string, error) {
	v, err := s.q.GetAppKV(context.Background(), "sync_pending:"+target)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// MarkSyncPending 持久化最新版本，程序异常退出后仍能恢复待上传任务。
func (s *Store) MarkSyncPending(target, version string) error {
	return s.q.UpsertAppKV(context.Background(), dbgen.UpsertAppKVParams{
		Key: "sync_pending:" + target, Value: version, UpdatedAt: time.Now().UnixMilli(),
	})
}

// ConfirmSyncVersion 只确认打包前记录的版本，保留上传过程中产生的新版本。
func (s *Store) ConfirmSyncVersion(target, version string) error {
	_, err := s.db.Exec("DELETE FROM app_kv WHERE key=? AND value=?", "sync_pending:"+target, version)
	return err
}
