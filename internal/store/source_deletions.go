package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

const (
	// sourceDeletionTTL 播放源删除墓碑保留时长，超过后自动裁剪，避免无限增长。
	sourceDeletionTTL = 180 * 24 * time.Hour
	// sourceDeletionLimit 播放源删除墓碑最大保留条数，按删除时间倒序兜底截断。
	sourceDeletionLimit = 500
)

const createSourceDeletionsSQL = `CREATE TABLE IF NOT EXISTS source_deletions (
	source_id TEXT PRIMARY KEY,
	deleted_at INTEGER NOT NULL
);`

// pruneSourceDeletionsTx 在事务内清理过期或超出数量上限的播放源删除记录。
func pruneSourceDeletionsTx(ctx context.Context, tx *sql.Tx, nowMs int64) error {
	cutoff := nowMs - sourceDeletionTTL.Milliseconds()
	if cutoff > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM source_deletions WHERE deleted_at < ?`, cutoff); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `
		DELETE FROM source_deletions
		WHERE source_id NOT IN (
			SELECT source_id FROM source_deletions
			ORDER BY deleted_at DESC, source_id ASC
			LIMIT ?
		)
	`, sourceDeletionLimit)
	return err
}

// recordSourceDeletionTx 记录一次非本地播放源删除，供跨设备云同步传播与拦截旧快照复活。
func recordSourceDeletionTx(ctx context.Context, tx *sql.Tx, sourceID string, deletedAt int64) error {
	if strings.TrimSpace(sourceID) == "" || deletedAt <= 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO source_deletions (source_id, deleted_at)
		VALUES (?, ?)
		ON CONFLICT (source_id) DO UPDATE SET deleted_at = MAX(deleted_at, excluded.deleted_at)
	`, sourceID, deletedAt); err != nil {
		return err
	}
	return pruneSourceDeletionsTx(ctx, tx, time.Now().UnixMilli())
}

// ListSourceDeletions 导出未过期且在数量上限内的播放源删除记录。
func (s *Store) ListSourceDeletions() ([]model.SourceDeletion, error) {
	cutoff := time.Now().UnixMilli() - sourceDeletionTTL.Milliseconds()
	rows, err := s.readDB.QueryContext(context.Background(), `
		SELECT source_id, deleted_at
		FROM (
			SELECT source_id, deleted_at
			FROM source_deletions
			WHERE deleted_at >= ?
			ORDER BY deleted_at DESC, source_id ASC
			LIMIT ?
		)
		ORDER BY source_id ASC
	`, cutoff, sourceDeletionLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.SourceDeletion
	for rows.Next() {
		var d model.SourceDeletion
		if err := rows.Scan(&d.SourceID, &d.DeletedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// IsSourceDeleted 判断指定播放源 ID 是否已被记录为删除（未过期）。
func (s *Store) IsSourceDeleted(sourceID string) (bool, error) {
	id := strings.TrimSpace(sourceID)
	if id == "" {
		return false, nil
	}
	cutoff := time.Now().UnixMilli() - sourceDeletionTTL.Milliseconds()
	var exists bool
	err := s.readDB.QueryRowContext(context.Background(), `
		SELECT EXISTS (
			SELECT 1 FROM source_deletions WHERE source_id = ? AND deleted_at >= ?
		)
	`, id, cutoff).Scan(&exists)
	return exists, err
}

// MergeSourceDeletions 合并远端播放源删除记录（删除胜出策略），并删除本机对应的非本地播放源及关联数据。
// 返回本机实际被删除的播放源 ID 列表，供上层清理内存缓存。
func (s *Store) MergeSourceDeletions(deletions []model.SourceDeletion) ([]string, error) {
	if len(deletions) == 0 {
		return nil, nil
	}
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	nowMs := time.Now().UnixMilli()
	cutoff := nowMs - sourceDeletionTTL.Milliseconds()
	qtx := s.q.WithTx(tx)
	var deletedIDs []string

	for _, d := range deletions {
		id := strings.TrimSpace(d.SourceID)
		if id == "" || d.DeletedAt <= 0 {
			continue
		}
		if cutoff > 0 && d.DeletedAt < cutoff {
			continue
		}
		// 先核对本机类型与显式恢复版本，旧删除记录不能回滚恢复操作。
		var srcType string
		var restored int64
		err := tx.QueryRowContext(ctx, `SELECT type, COALESCE(restored_at, 0)
			FROM media_sources LEFT JOIN source_sync_state ON source_id = id WHERE id = ?`, id).Scan(&srcType, &restored)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if srcType == model.SourceLocal || restored >= d.DeletedAt {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO source_deletions (source_id, deleted_at)
			VALUES (?, ?)
			ON CONFLICT (source_id) DO UPDATE SET deleted_at = MAX(deleted_at, excluded.deleted_at)
		`, id, d.DeletedAt); err != nil {
			return nil, err
		}
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}

		if err := qtx.ClearWatchHistoryBySource(ctx, id); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM favorites WHERE source_id = ?`, id); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM played_items WHERE source_id = ?`, id); err != nil {
			return nil, err
		}
		if err := qtx.DeleteSource(ctx, id); err != nil {
			return nil, err
		}
		deletedIDs = append(deletedIDs, id)
	}

	if err := pruneSourceDeletionsTx(ctx, tx, nowMs); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if len(deletedIDs) > 0 {
		s.sourceVersion.Add(1)
	}
	return deletedIDs, nil
}
