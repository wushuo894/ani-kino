package store

import (
	"context"
	"fmt"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

const orphanDeleteBatchSize = 500

// CleanupOrphanRecords 扫描并分批清理已删除播放源残留的无关联（孤儿）数据库记录。
// 严格遵循白名单规则，绝不误删 Emby / Jellyfin / Plex / ANI-RSS 等有效远端播放源的观看历史与收藏。
func (s *Store) CleanupOrphanRecords(ctx context.Context) (model.DBCleanupReport, error) {
	start := time.Now()
	var report model.DBCleanupReport
	if s == nil || s.db == nil {
		return report, nil
	}

	// 1. 只读快路径：先用轻量 EXISTS 探测是否存在孤儿行，库干净时零写锁直接返回
	hasOrphan, err := s.hasAnyOrphanRecord(ctx)
	if err != nil {
		return report, err
	}
	if !hasOrphan {
		report.DurationMs = time.Since(start).Milliseconds()
		return report, nil
	}

	// 2. 按外键依赖顺序分批短事务删除，避免长时间独占 SQLite 单连接
	steps := []struct {
		target *int
		query  string
	}{
		{
			target: &report.LocalItemsRemoved,
			query: `DELETE FROM local_items WHERE rowid IN (
				SELECT rowid FROM local_items
				WHERE source_id NOT IN (SELECT id FROM media_sources)
				LIMIT ?
			)`,
		},
		{
			target: &report.LocalEpisodesRemoved,
			query: `DELETE FROM local_episodes WHERE rowid IN (
				SELECT rowid FROM local_episodes
				WHERE item_id NOT IN (SELECT id FROM local_items)
				LIMIT ?
			)`,
		},
		{
			target: &report.WatchHistoryRemoved,
			query: `DELETE FROM watch_history WHERE rowid IN (
				SELECT rowid FROM watch_history
				WHERE source_id NOT IN (SELECT id FROM media_sources)
				LIMIT ?
			)`,
		},
		{
			target: &report.FavoritesRemoved,
			query: `DELETE FROM favorites WHERE rowid IN (
				SELECT rowid FROM favorites
				WHERE source_id NOT IN (SELECT id FROM media_sources)
				LIMIT ?
			)`,
		},
		{
			target: &report.PlayedItemsRemoved,
			query: `DELETE FROM played_items WHERE rowid IN (
				SELECT rowid FROM played_items
				WHERE source_id NOT IN (SELECT id FROM media_sources)
				LIMIT ?
			)`,
		},
	}

	for _, step := range steps {
		n, err := s.deleteInBatches(ctx, step.query)
		if err != nil {
			return report, err
		}
		*step.target = n
		report.TotalRemoved += n
	}

	// 3. 仅当确实清理了数据时补做轻量统计优化，不做阻塞式全库 VACUUM
	if report.TotalRemoved > 0 {
		_, _ = s.db.ExecContext(ctx, `PRAGMA optimize`)
	}

	report.DurationMs = time.Since(start).Milliseconds()
	return report, nil
}

func (s *Store) hasAnyOrphanRecord(ctx context.Context) (bool, error) {
	checks := []string{
		`SELECT EXISTS(SELECT 1 FROM local_items WHERE source_id NOT IN (SELECT id FROM media_sources))`,
		`SELECT EXISTS(SELECT 1 FROM local_episodes WHERE item_id NOT IN (SELECT id FROM local_items))`,
		`SELECT EXISTS(SELECT 1 FROM watch_history WHERE source_id NOT IN (SELECT id FROM media_sources))`,
		`SELECT EXISTS(SELECT 1 FROM favorites WHERE source_id NOT IN (SELECT id FROM media_sources))`,
		`SELECT EXISTS(SELECT 1 FROM played_items WHERE source_id NOT IN (SELECT id FROM media_sources))`,
	}
	for _, q := range checks {
		var exists int
		if err := s.db.QueryRowContext(ctx, q).Scan(&exists); err != nil {
			return false, fmt.Errorf("检测无效数据库记录失败：%w", err)
		}
		if exists == 1 {
			return true, nil
		}
	}
	return false, nil
}

func (s *Store) deleteInBatches(ctx context.Context, query string) (int, error) {
	total := 0
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return total, err
		}
		res, err := tx.ExecContext(ctx, query, orphanDeleteBatchSize)
		if err != nil {
			_ = tx.Rollback()
			return total, err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			_ = tx.Rollback()
			return total, err
		}
		if err := tx.Commit(); err != nil {
			return total, err
		}
		total += int(affected)
		if affected < orphanDeleteBatchSize {
			break
		}
	}
	return total, nil
}
