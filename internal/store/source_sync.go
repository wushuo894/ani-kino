package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

// 编辑标识只保留在本机，恢复时间随播放源同步，删除播放源时两者一起清除。
const createSourceSyncStateSQL = `CREATE TABLE IF NOT EXISTS source_sync_state (
 source_id TEXT PRIMARY KEY REFERENCES media_sources(id) ON DELETE CASCADE,
 pending TEXT NOT NULL DEFAULT '',
 restored_at INTEGER NOT NULL DEFAULT 0
);`

type sourceWrite struct {
	remote     bool
	edited     bool
	restore    bool
	restoredAt int64
}

// markSourceEdit 给每次本机编辑分配独立标识，上传期间的再次编辑不会被旧确认清除。
func markSourceEdit(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO source_sync_state (source_id,pending)
 SELECT id, hex(randomblob(16)) FROM media_sources WHERE id=? AND type<>?
 ON CONFLICT(source_id) DO UPDATE SET pending=excluded.pending`, id, model.SourceLocal)
	return err
}

// MergeCloudSource 按删除、恢复和本机编辑状态决定是否导入单个播放源。
func (s *Store) MergeCloudSource(src model.MediaSource, restoredAt int64, restore bool) (bool, error) {
	return s.saveSource(src, sourceWrite{remote: true, restore: restore, restoredAt: restoredAt})
}

// saveSource 让冲突判断、写入与删除记录的处理共享同一事务。
func (s *Store) saveSource(src model.MediaSource, mode sourceWrite) (bool, error) {
	params, err := s.sourceParams(src, mode.remote)
	if err != nil {
		return false, err
	}
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var kind, pending string
	var restored, deleted int64
	err = tx.QueryRowContext(ctx, `SELECT
 COALESCE((SELECT type FROM media_sources WHERE id=?1),''),
 COALESCE((SELECT pending FROM source_sync_state WHERE source_id=?1),''),
 COALESCE((SELECT restored_at FROM source_sync_state WHERE source_id=?1),0),
 COALESCE((SELECT deleted_at FROM source_deletions WHERE source_id=?1 AND deleted_at>=?2),0)`,
		src.ID, time.Now().Add(-sourceDeletionTTL).UnixMilli()).Scan(&kind, &pending, &restored, &deleted)
	if err != nil {
		return false, err
	}
	if mode.remote {
		if kind == model.SourceLocal || src.Type == model.SourceLocal {
			// 历史同 ID 的远端源只在上传时原样保留，不触碰设备目录。
			return false, nil
		}
		if mode.restore {
			// 只有用户主动恢复快照能生成比现有删除记录更新的恢复版本。
			mode.restoredAt = max(time.Now().UnixMilli(), deleted+1, restored+1, mode.restoredAt)
		} else if (deleted > 0 && mode.restoredAt <= deleted) || mode.restoredAt < restored || (pending != "" && mode.restoredAt <= restored) {
			return false, nil
		}
		restored = mode.restoredAt
	}
	if err := s.q.WithTx(tx).UpsertSource(ctx, params); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM source_deletions WHERE source_id=?`, src.ID); err != nil {
		return false, err
	}
	if mode.remote && restored > 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO source_sync_state(source_id,restored_at) VALUES(?,?)
   ON CONFLICT(source_id) DO UPDATE SET restored_at=excluded.restored_at,pending=''`, src.ID, restored); err != nil {
			return false, err
		}
	}
	if mode.edited || mode.restore {
		if err := markSourceEdit(ctx, tx, src.ID); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	s.sourceVersion.Add(1)
	return true, nil
}

// SourceSyncState 在打包时获取待确认的编辑和需要传播的恢复版本。
func (s *Store) SourceSyncState() (map[string]string, map[string]int64, error) {
	rows, err := s.readDB.Query(`SELECT source_id,pending,restored_at FROM source_sync_state
 JOIN media_sources ON source_id=id WHERE type<>? AND (pending<>'' OR restored_at>0)`, model.SourceLocal)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	pending := make(map[string]string)
	restored := make(map[string]int64)
	for rows.Next() {
		var id, token string
		var at int64
		if err := rows.Scan(&id, &token, &at); err != nil {
			return nil, nil, err
		}
		if token != "" {
			pending[id] = token
		}
		if at > 0 {
			restored[id] = at
		}
	}
	return pending, restored, rows.Err()
}

// ConfirmSourceEdits 仅确认成功写入的版本，保留并发编辑及恢复记录。
func (s *Store) ConfirmSourceEdits(edits map[string]string) error {
	if len(edits) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id, token := range edits {
		if _, err := tx.Exec(`UPDATE source_sync_state SET pending='' WHERE source_id=? AND pending=?`, id, token); err != nil {
			return err
		}
	}
	return tx.Commit()
}
