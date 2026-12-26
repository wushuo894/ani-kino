package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestCleanupOrphanRecords(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "test_cleanup.db")
	st, err := Open(dbFile, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// 1. 干净库走快路径，返回 0
	rep0, err := st.CleanupOrphanRecords(context.Background())
	if err != nil {
		t.Fatalf("CleanupOrphanRecords on clean db failed: %v", err)
	}
	if rep0.TotalRemoved != 0 {
		t.Fatalf("expected 0 removed on clean db, got %+v", rep0)
	}

	// 2. 保存一个有效远端播放源（Emby，不在 local_items 中），并写入合法观看历史与收藏
	if err := st.SaveSource(model.MediaSource{ID: "src-valid", Name: "有效源", Type: model.SourceEmby}); err != nil {
		t.Fatalf("save valid source: %v", err)
	}
	if err := st.UpsertWatchHistory(model.WatchHistoryItem{
		SourceID:    "src-valid",
		SourceType:  model.SourceEmby,
		ItemID:      "emby-item-1",
		EpisodeID:   "emby-ep-1",
		MediaType:   model.MediaSeries,
		Title:       "葬送的芙莉莲",
		PositionSec: 300,
		DurationSec: 1400,
	}); err != nil {
		t.Fatalf("upsert valid history: %v", err)
	}
	if _, err := st.ToggleFavorite("src-valid", "emby-item-1"); err != nil {
		t.Fatalf("toggle valid favorite: %v", err)
	}

	// 3. 模拟老版本遗留的孤儿记录（指向已不存在的 source_id = "src-ghost"）
	if _, err := st.db.Exec(`INSERT INTO watch_history (id, source_id, source_type, item_id, episode_id, media_type, title, position_sec, duration_sec, completed, updated_at) VALUES ('src-ghost:ghost-item-1', 'src-ghost', 'emby', 'ghost-item-1', 'ghost-ep-1', 'movie', '孤儿作品', 120, 1000, 0, 1000)`); err != nil {
		t.Fatalf("insert ghost history: %v", err)
	}
	if _, err := st.ToggleFavorite("src-ghost", "ghost-item-1"); err != nil {
		t.Fatalf("toggle ghost favorite: %v", err)
	}
	if _, err := st.db.Exec(`INSERT INTO played_items (id, source_id, item_id, episode_id, played, updated_at) VALUES ('p1', 'src-ghost', 'ghost-item-1', 'ghost-ep-1', 1, 1000)`); err != nil {
		t.Fatalf("insert ghost played_item: %v", err)
	}

	// 4. 执行手动清理：应精准删除 3 条孤儿记录，且 100% 保留有效远端源记录
	rep, err := st.CleanupOrphanRecords(context.Background())
	if err != nil {
		t.Fatalf("CleanupOrphanRecords failed: %v", err)
	}
	if rep.WatchHistoryRemoved != 1 || rep.FavoritesRemoved != 1 || rep.PlayedItemsRemoved != 1 || rep.TotalRemoved != 3 {
		t.Fatalf("unexpected cleanup report: %+v", rep)
	}

	validHist, err := st.ListWatchHistory("src-valid", 20)
	if err != nil || len(validHist) != 1 {
		t.Fatalf("expected valid remote history preserved, got %d (err=%v)", len(validHist), err)
	}
	favs, err := st.ListFavorites()
	if err != nil || len(favs) != 1 || favs[0].SourceID != "src-valid" {
		t.Fatalf("expected valid favorite preserved, got %+v (err=%v)", favs, err)
	}
}
