package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

const createPlaybackOutboxSQL = `CREATE TABLE IF NOT EXISTS playback_outbox (
	source_id TEXT NOT NULL REFERENCES media_sources(id) ON DELETE CASCADE,
	episode_key TEXT NOT NULL,
	item_id TEXT NOT NULL,
	revision TEXT NOT NULL,
	saved_at INTEGER NOT NULL,
	payload TEXT NOT NULL,
	pending INTEGER NOT NULL DEFAULT 1,
	PRIMARY KEY (source_id, episode_key)
);`

// migratePlaybackOutbox 保留旧队列的快照。旧表中的记录本来就尚未确认，迁移后仍应参与补传。
func (s *Store) migratePlaybackOutbox() error {
	var hasPending bool
	if err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM pragma_table_info('playback_outbox') WHERE name = 'pending')`).Scan(&hasPending); err != nil {
		return fmt.Errorf("检查播放进度队列表结构失败：%w", err)
	}
	if hasPending {
		return nil
	}
	if _, err := s.db.Exec(`ALTER TABLE playback_outbox ADD COLUMN pending INTEGER NOT NULL DEFAULT 1`); err != nil {
		return fmt.Errorf("迁移播放进度队列表失败：%w", err)
	}
	return nil
}

// PendingPlayback 是尚未确认送达的远端播放进度，保存最新一次本机操作。
type PendingPlayback struct {
	MediaSourceID string `json:",omitempty"` // 分卷的媒体源随待传进度持久化，重试仍上报原文件。
	History       model.WatchHistoryItem
	EpisodeKey    string
	Revision      string
	Account       string
	SessionID     string
	Transcoded    bool `json:",omitempty"`
	Base          *model.PlaybackBookmark
	Failed        bool
}

// SavePendingPlayback 以服务端条目 ID 合并待上传进度，多版本共用一条记录。
func (s *Store) SavePendingPlayback(ctx context.Context, pending PendingPlayback) error {
	if pending.History.UpdatedAt == 0 {
		pending.History.UpdatedAt = time.Now().UnixMilli()
	}
	raw, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO playback_outbox (source_id, episode_key, item_id, revision, saved_at, payload)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (source_id, episode_key) DO UPDATE SET
			item_id = excluded.item_id, revision = excluded.revision,
			saved_at = excluded.saved_at, payload = excluded.payload, pending = 1
	`, pending.History.SourceID, pending.EpisodeKey, pending.History.ItemID, pending.Revision, pending.History.UpdatedAt, string(raw))
	return err
}

// UpdatePendingPlaybackBase 只更新当前版本的比对依据，避免覆盖队列中新保存的位置。
func (s *Store) UpdatePendingPlaybackBase(ctx context.Context, pending PendingPlayback) error {
	raw, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		UPDATE playback_outbox SET payload = ? WHERE source_id = ? AND episode_key = ? AND revision = ?
	`, string(raw), pending.History.SourceID, pending.EpisodeKey, pending.Revision)
	return err
}

// ConfirmPendingPlayback 只处理本次发送的版本，已确认的进度仍可在离线播放时使用。
func (s *Store) ConfirmPendingPlayback(ctx context.Context, pending PendingPlayback, discard bool) (bool, error) {
	query := `UPDATE playback_outbox SET pending = 0 WHERE source_id = ? AND episode_key = ? AND revision = ? AND pending = 1`
	if discard {
		query = `DELETE FROM playback_outbox WHERE source_id = ? AND episode_key = ? AND revision = ?`
	}
	result, err := s.db.ExecContext(ctx, query, pending.History.SourceID, pending.EpisodeKey, pending.Revision)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

// GetPendingPlayback 按服务端条目查找可用于本机续播的未确认进度。
func (s *Store) GetPendingPlayback(ctx context.Context, sourceID, episodeKey string) (*PendingPlayback, error) {
	return s.getPlaybackCheckpoint(ctx, sourceID, episodeKey, true)
}

// GetPlaybackCheckpoint 同时允许读取已经发送成功的离线续播位置。
func (s *Store) GetPlaybackCheckpoint(ctx context.Context, sourceID, episodeKey string) (*PendingPlayback, error) {
	return s.getPlaybackCheckpoint(ctx, sourceID, episodeKey, false)
}

// getPlaybackCheckpoint 按版本共用的服务端条目 ID 查找最新的本地快照。
func (s *Store) getPlaybackCheckpoint(ctx context.Context, sourceID, episodeKey string, onlyPending bool) (*PendingPlayback, error) {
	var raw string
	err := s.readDB.QueryRowContext(ctx, `
		SELECT payload FROM playback_outbox WHERE source_id = ? AND episode_key = ? AND (NOT ? OR pending = 1)
	`, sourceID, episodeKey, onlyPending).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var pending PendingPlayback
	err = json.Unmarshal([]byte(raw), &pending)
	return &pending, err
}

// DeletePendingPlaybackRevision 删除用户在本机历史中移除的一条未确认记录。
func (s *Store) DeletePendingPlaybackRevision(ctx context.Context, revision string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM playback_outbox WHERE revision = ?`, revision)
	return err
}

// DeletePlaybackCheckpoint 清除已经由服务器重置的单集进度。
func (s *Store) DeletePlaybackCheckpoint(ctx context.Context, sourceID, episodeKey string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM playback_outbox WHERE source_id = ? AND episode_key = ?`, sourceID, episodeKey)
	return err
}

// DeletePlaybackCheckpointsByItem 清除指定作品在本地队列中的所有待上报与离线续播断点。
func (s *Store) DeletePlaybackCheckpointsByItem(ctx context.Context, sourceID, itemID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM playback_outbox WHERE source_id = ? AND item_id = ?`, sourceID, itemID)
	return err
}

// ListPendingPlayback 返回尚未确认的播放记录，供后台重传和本机列表读取。
func (s *Store) ListPendingPlayback(ctx context.Context, sourceID string) ([]PendingPlayback, error) {
	return s.listPlaybackCheckpoints(ctx, sourceID, true)
}

// ListPlaybackCheckpoints 包含已确认的位置，供已下载作品离线选择续播集。
func (s *Store) ListPlaybackCheckpoints(ctx context.Context, sourceID string) ([]PendingPlayback, error) {
	return s.listPlaybackCheckpoints(ctx, sourceID, false)
}

// listPlaybackCheckpoints 按本机记录时间倒序读取进度。
func (s *Store) listPlaybackCheckpoints(ctx context.Context, sourceID string, onlyPending bool) ([]PendingPlayback, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT payload FROM playback_outbox WHERE (NOT ? OR pending = 1) AND (? = '' OR source_id = ?) ORDER BY saved_at DESC
	`, onlyPending, sourceID, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingPlayback
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var pending PendingPlayback
		if err := json.Unmarshal([]byte(raw), &pending); err != nil {
			return nil, err
		}
		out = append(out, pending)
	}
	return out, rows.Err()
}

// clearPendingPlayback 在清除历史的同一事务中撤销对应的待上传进度。
func clearPendingPlayback(ctx context.Context, tx *sql.Tx, sourceID, itemID, episodeKey string, cutoff int64) error {
	_, err := tx.ExecContext(ctx, `
		DELETE FROM playback_outbox WHERE (? = '' OR source_id = ?) AND (? = '' OR item_id = ?)
		  AND (? = '' OR episode_key = ? OR json_extract(payload, '$.History.episodeId') = ?)
		  AND saved_at <= ?
	`, sourceID, sourceID, itemID, itemID, episodeKey, episodeKey, episodeKey, cutoff)
	return err
}
