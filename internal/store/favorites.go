package store

import (
	"context"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store/dbgen"
)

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
	return true, s.UpsertFavorite(sourceID, itemID, time.Now().UnixMilli())
}

// RemoveFavorite 同时取消收藏并记录操作时间，保留比现有收藏更晚的删除版本。
func (s *Store) RemoveFavorite(sourceID, itemID string) error {
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO favorite_deletions(source_id,item_id,deleted_at)
		SELECT id, ?2, MAX(?3, COALESCE((SELECT created_at FROM favorites WHERE source_id=?1 AND item_id=?2),0))
		FROM media_sources WHERE id=?1 AND type<>?4
		ON CONFLICT(source_id,item_id) DO UPDATE SET deleted_at=MAX(deleted_at,excluded.deleted_at)`,
		sourceID, itemID, time.Now().UnixMilli(), model.SourceLocal); err != nil {
		return err
	}
	if err := s.q.WithTx(tx).DeleteFavorite(ctx, dbgen.DeleteFavoriteParams{SourceID: sourceID, ItemID: itemID}); err != nil {
		return err
	}
	return tx.Commit()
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
	// 主动重新收藏必须晚于已经见过的取消操作，兼容两台设备时钟不一致。
	_, err := s.db.Exec(`INSERT INTO favorites(id,source_id,item_id,created_at)
		VALUES(?1,?2,?3,MAX(?4,COALESCE((SELECT deleted_at+1 FROM favorite_deletions WHERE source_id=?2 AND item_id=?3),0)))
		ON CONFLICT(source_id,item_id) DO NOTHING`, sourceID+":"+itemID, sourceID, itemID, createdAt)
	return err
}
