package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

const createWatchHistoryDeletionsSQL = `CREATE TABLE IF NOT EXISTS watch_history_deletions (
	source_id TEXT NOT NULL REFERENCES media_sources(id) ON DELETE CASCADE,
	item_id TEXT NOT NULL,
	episode_id TEXT NOT NULL,
	history_id TEXT NOT NULL,
	deleted_at INTEGER NOT NULL,
	PRIMARY KEY (source_id, item_id, episode_id, history_id)
);`

const watchHistoryDeletionScope = `source_id = ?
	AND (? = '' OR id = ?) AND (? = '' OR item_id = ?) AND (? = '' OR episode_id = ?)`

const playedDeletionScope = `source_id = ? AND item_id = ? AND (? = '' OR episode_id IN ('', ?))`

// nextHistoryUpdate 让明确发生在删除之后的本机播放或已看操作取得更晚时间。
func nextHistoryUpdate(ctx context.Context, tx *sql.Tx, sourceID, itemID, historyID string) (int64, error) {
	var deletedAt int64
	if err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(MAX(deleted_at), 0) FROM watch_history_deletions
		WHERE source_id = ? AND item_id IN ('', ?) AND history_id IN ('', ?)
	`, sourceID, itemID, historyID).Scan(&deletedAt); err != nil {
		return 0, err
	}
	return max(time.Now().UnixMilli(), deletedAt+1), nil
}

// deleteMediaWatchHistory 清除一部作品或单集的历史与已看标记，并记录同步删除时间。
func (s *Store) deleteMediaWatchHistory(sourceID, itemID, episodeID string) error {
	if strings.TrimSpace(sourceID) == "" || strings.TrimSpace(itemID) == "" {
		return errors.New("缺少播放源或作品 ID")
	}
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	deletion := model.WatchHistoryDeletion{
		SourceID: sourceID, ItemID: itemID, EpisodeID: episodeID, DeletedAt: time.Now().UnixMilli(),
	}
	if err := applyWatchHistoryDeletion(ctx, tx, deletion, false); err != nil {
		return err
	}
	return tx.Commit()
}

// applyWatchHistoryDeletion 持久化同步范围并删除对应记录。远端删除只影响较旧的本机记录。
func applyWatchHistoryDeletion(ctx context.Context, tx *sql.Tx, d model.WatchHistoryDeletion, remote bool) error {
	historyArgs := []any{d.SourceID, d.HistoryID, d.HistoryID, d.ItemID, d.ItemID, d.EpisodeID, d.EpisodeID}
	playedArgs := []any{d.SourceID, d.ItemID, d.EpisodeID, d.EpisodeID}
	if !remote {
		// 兼顾设备间时钟偏差，保证本机主动清除能覆盖已经看到的同步记录。
		var latest int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(updated_at), 0) FROM watch_history WHERE `+
			watchHistoryDeletionScope, historyArgs...).Scan(&latest); err != nil {
			return err
		}
		d.DeletedAt = max(d.DeletedAt, latest)
		if d.ItemID != "" {
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(updated_at), 0) FROM played_items WHERE `+
				playedDeletionScope, playedArgs...).Scan(&latest); err != nil {
				return err
			}
			d.DeletedAt = max(d.DeletedAt, latest)
		}
	}
	result, err := tx.ExecContext(ctx, `
		INSERT INTO watch_history_deletions (source_id, item_id, episode_id, history_id, deleted_at)
		SELECT id, ?, ?, ?, ? FROM media_sources WHERE id = ? AND type != ?
		ON CONFLICT (source_id, item_id, episode_id, history_id)
		DO UPDATE SET deleted_at = MAX(deleted_at, excluded.deleted_at)
	`, d.ItemID, d.EpisodeID, d.HistoryID, d.DeletedAt, d.SourceID, model.SourceLocal)
	if err != nil {
		return err
	}
	if remote {
		affected, err := result.RowsAffected()
		if err != nil || affected == 0 {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM watch_history WHERE `+watchHistoryDeletionScope+
		` AND updated_at <= ?`, append(historyArgs, d.DeletedAt)...); err != nil {
		return err
	}
	if d.ItemID != "" {
		// 清除单集时也取消整部作品的已看标记。
		_, err = tx.ExecContext(ctx, `DELETE FROM played_items WHERE `+playedDeletionScope+
			` AND updated_at <= ?`, append(playedArgs, d.DeletedAt)...)
	}
	if err != nil || d.HistoryID != "" {
		return err
	}
	cutoff := d.DeletedAt
	if !remote {
		cutoff = math.MaxInt64
	}
	return clearPendingPlayback(ctx, tx, d.SourceID, d.ItemID, d.EpisodeID, cutoff)
}

// ListWatchHistoryDeletions 导出仍有效的非本地源删除记录。
func (s *Store) ListWatchHistoryDeletions() ([]model.WatchHistoryDeletion, error) {
	rows, err := s.readDB.QueryContext(context.Background(), `
		SELECT d.source_id, d.item_id, d.episode_id, d.history_id, d.deleted_at
		FROM watch_history_deletions d JOIN media_sources s ON s.id = d.source_id
		WHERE s.type != ? ORDER BY d.source_id, d.item_id, d.episode_id, d.history_id
	`, model.SourceLocal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.WatchHistoryDeletion
	for rows.Next() {
		var d model.WatchHistoryDeletion
		if err := rows.Scan(&d.SourceID, &d.ItemID, &d.EpisodeID, &d.HistoryID, &d.DeletedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// MergeWatchHistoryDeletions 合并其他设备的删除操作，忽略无法确定作用范围的标记。
func (s *Store) MergeWatchHistoryDeletions(deletions []model.WatchHistoryDeletion) error {
	if len(deletions) == 0 {
		return nil
	}
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, d := range deletions {
		if strings.TrimSpace(d.SourceID) == "" || d.DeletedAt <= 0 ||
			(d.EpisodeID != "" && d.ItemID == "") || (d.HistoryID != "" && d.ItemID != "") {
			continue
		}
		if err := applyWatchHistoryDeletion(ctx, tx, d, true); err != nil {
			return err
		}
	}
	return tx.Commit()
}
