package store

import (
	"fmt"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
)

const createFavoriteDeletionsSQL = `CREATE TABLE IF NOT EXISTS favorite_deletions (
 source_id TEXT NOT NULL REFERENCES media_sources(id) ON DELETE CASCADE,
 item_id TEXT NOT NULL,
 deleted_at INTEGER NOT NULL,
 PRIMARY KEY (source_id, item_id)
);`

// ListFavoriteDeletions 只同步非本地目录源的取消收藏记录。
func (s *Store) ListFavoriteDeletions() ([]model.FavoriteDeletion, error) {
	rows, err := s.readDB.Query(`SELECT source_id,item_id,deleted_at FROM favorite_deletions
 JOIN media_sources ON source_id=id WHERE type<>? ORDER BY source_id,item_id`, model.SourceLocal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.FavoriteDeletion
	for rows.Next() {
		var d model.FavoriteDeletion
		if err := rows.Scan(&d.SourceID, &d.ItemID, &d.DeletedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// MergeFavorites 先应用取消收藏记录，再按时间合并有效源的收藏。相同时间以取消为准。
func (s *Store) MergeFavorites(items []model.FavoriteRecord, deletions []model.FavoriteDeletion) (int, error) {
	if len(items)+len(deletions) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, d := range deletions {
		if d.DeletedAt <= 0 || strings.TrimSpace(d.ItemID) == "" || d.SourceID == "" {
			return 0, fmt.Errorf("取消收藏记录缺少有效的来源、作品或时间")
		}
		result, err := tx.Exec(`INSERT INTO favorite_deletions(source_id,item_id,deleted_at)
   SELECT id,?,? FROM media_sources WHERE id=? AND type<>?
   ON CONFLICT(source_id,item_id) DO UPDATE SET deleted_at=MAX(deleted_at,excluded.deleted_at)`,
			d.ItemID, d.DeletedAt, d.SourceID, model.SourceLocal)
		if err != nil {
			return 0, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		if n == 0 {
			continue
		}
		if _, err := tx.Exec(`DELETE FROM favorites WHERE source_id=? AND item_id=? AND created_at<=?`, d.SourceID, d.ItemID, d.DeletedAt); err != nil {
			return 0, err
		}
	}
	count := 0
	for _, f := range items {
		if strings.TrimSpace(f.SourceID) == "" || strings.TrimSpace(f.ItemID) == "" {
			return 0, fmt.Errorf("收藏缺少有效的来源或作品")
		}
		result, err := tx.Exec(`INSERT INTO favorites(id,source_id,item_id,created_at)
   SELECT ?1,?2,?3,?4 FROM media_sources WHERE id=?2 AND type<>?5
   AND NOT EXISTS(SELECT 1 FROM favorite_deletions WHERE source_id=?2 AND item_id=?3 AND deleted_at>=?4)
   ON CONFLICT(source_id,item_id) DO UPDATE SET created_at=excluded.created_at WHERE excluded.created_at>favorites.created_at`,
			f.SourceID+":"+f.ItemID, f.SourceID, f.ItemID, f.CreatedAt, model.SourceLocal)
		if err != nil {
			return 0, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		count += int(n)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return count, nil
}
