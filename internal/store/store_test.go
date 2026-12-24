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

func TestListWatchHistory_RemoteSnapshotAndClear(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "test_history.db")
	st, err := Open(dbFile, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// 写入两条带快照的远端源本机观看记录
	if err := st.UpsertWatchHistory(model.WatchHistoryItem{
		SourceID:     "src-emby",
		SourceType:   model.SourceEmby,
		ItemID:       "series-1",
		EpisodeID:    "ep-101",
		MediaType:    model.MediaSeries,
		Title:        "葬送的芙莉莲",
		BackdropURL:  "http://127.0.0.1:9999/api/image/proxy?url=a",
		Season:       1,
		Episode:      3,
		EpisodeTitle: "杀人魔法",
		PositionSec:  600,
		DurationSec:  1440,
	}); err != nil {
		t.Fatalf("upsert first history: %v", err)
	}
	if err := st.UpsertWatchHistory(model.WatchHistoryItem{
		SourceID:    "src-emby",
		SourceType:  model.SourceEmby,
		ItemID:      "movie-2",
		EpisodeID:   "movie-2",
		MediaType:   model.MediaMovie,
		Title:       "海街日记",
		PositionSec: 1200,
		DurationSec: 7600,
	}); err != nil {
		t.Fatalf("upsert second history: %v", err)
	}

	list, err := st.ListWatchHistory("src-emby", 20)
	if err != nil {
		t.Fatalf("ListWatchHistory failed: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 history items, got %d", len(list))
	}

	// 单条删除生效
	if err := st.DeleteWatchHistory(list[0].HistoryID); err != nil {
		t.Fatalf("DeleteWatchHistory failed: %v", err)
	}
	listAfterDel, err := st.ListWatchHistory("", 20)
	if err != nil {
		t.Fatalf("ListWatchHistory after delete failed: %v", err)
	}
	if len(listAfterDel) != 1 {
		t.Fatalf("expected 1 item after delete, got %d", len(listAfterDel))
	}

	// 清空全部生效
	if err := st.ClearWatchHistory(); err != nil {
		t.Fatalf("ClearWatchHistory failed: %v", err)
	}
	listAfterClear, err := st.ListWatchHistory("", 20)
	if err != nil {
		t.Fatalf("ListWatchHistory after clear failed: %v", err)
	}
	if len(listAfterClear) != 0 {
		t.Fatalf("expected 0 items after clear, got %d", len(listAfterClear))
	}
}
