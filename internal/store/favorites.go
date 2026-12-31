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
