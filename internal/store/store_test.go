package store

import (
	"path/filepath"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestListContinueWatching_NoDeadlockWithSingleConn(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "test.db")
	st, err := Open(dbFile, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// 写入一条远端观看历史（不在 local_items 中），模拟单连接池下查询 watch_history + GetLocalItem
	if err := st.UpsertWatchHistory(model.WatchHistoryItem{
		SourceID:    "src-emby",
		ItemID:      "item-1",
		EpisodeID:   "ep-1",
		PositionSec: 120,
		DurationSec: 1400,
		Completed:   false,
	}); err != nil {
		t.Fatalf("upsert watch history: %v", err)
	}

	list, err := st.ListContinueWatching(20)
	if err != nil {
		t.Fatalf("ListContinueWatching failed: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("expected 0 local items, got %d", len(list))
	}

	// 确认连接池未被占用，后续设置读取可立刻返回
	if _, err := st.GetSettings(); err != nil {
		t.Fatalf("GetSettings after ListContinueWatching failed: %v", err)
	}
}
