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

func TestContinueWatching_FilterBeforeLimitAndAniRSS(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "test_cw_anirss.db")
	st, err := Open(dbFile, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// 先写入一条 ANI-RSS 观看历史（不在 local_items 表中）
	if err := st.UpsertWatchHistory(model.WatchHistoryItem{
		SourceID:     "src-anirss",
		SourceType:   model.SourceAniRSS,
		ItemID:       "anirss-1",
		EpisodeID:    "ep-5",
		MediaType:    model.MediaSeries,
		Title:        "药屋少女的呢喃",
		Season:       1,
		Episode:      5,
		EpisodeTitle: "暗中蠢动",
		PositionSec:  420,
		DurationSec:  1440,
	}); err != nil {
		t.Fatalf("upsert anirss history: %v", err)
	}

	// 再向另一个源写入 10 条更新的观看历史，确保超出后续查询的 limit=3
	for i := 0; i < 10; i++ {
		if err := st.UpsertWatchHistory(model.WatchHistoryItem{
			SourceID:    "src-other",
			SourceType:  model.SourceEmby,
			ItemID:      "other-" + string(rune('a'+i)),
			EpisodeID:   "ep-1",
			MediaType:   model.MediaMovie,
			Title:       "其他作品",
			PositionSec: 100,
			DurationSec: 1000,
		}); err != nil {
			t.Fatalf("upsert other history: %v", err)
		}
	}

	// 验证问题 4 & 5：按 sourceID 先过滤再限制 limit=3，ANI-RSS 续播不被挤掉且不依赖 local_items
	list, err := st.ListContinueWatchingForSource("src-anirss", 3)
	if err != nil {
		t.Fatalf("ListContinueWatchingForSource failed: %v", err)
	}
	if len(list) != 1 || list[0].Item.Title != "药屋少女的呢喃" || list[0].Item.SourceType != model.SourceAniRSS {
		t.Fatalf("expected 1 anirss continue watching item, got %+v", list)
	}
}

func TestDeleteSource_ClearsWatchHistoryAndFavorites(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "test_delete_source.db")
	st, err := Open(dbFile, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	if err := st.SaveSource(model.MediaSource{ID: "src-del", Name: "待删源", Type: model.SourceAniRSS}); err != nil {
		t.Fatalf("save src-del: %v", err)
	}
	if err := st.SaveSource(model.MediaSource{ID: "src-keep", Name: "保留源", Type: model.SourceAniRSS}); err != nil {
		t.Fatalf("save src-keep: %v", err)
	}
	for _, sid := range []string{"src-del", "src-keep"} {
		if err := st.UpsertWatchHistory(model.WatchHistoryItem{
			SourceID:    sid,
			SourceType:  model.SourceAniRSS,
			ItemID:      "item-" + sid,
			EpisodeID:   "ep-1",
			MediaType:   model.MediaSeries,
			Title:       "作品-" + sid,
			PositionSec: 300,
			DurationSec: 1400,
		}); err != nil {
			t.Fatalf("upsert history for %s: %v", sid, err)
		}
		if _, err := st.ToggleFavorite(sid, "item-"+sid); err != nil {
			t.Fatalf("toggle favorite for %s: %v", sid, err)
		}
	}

	if err := st.DeleteSource("src-del"); err != nil {
		t.Fatalf("DeleteSource failed: %v", err)
	}

	// 验证问题 6：被删除源的观看历史和收藏已彻底清除，保留源不受影响
	delHist, err := st.ListWatchHistory("src-del", 20)
	if err != nil {
		t.Fatalf("ListWatchHistory src-del: %v", err)
	}
	if len(delHist) != 0 {
		t.Fatalf("expected 0 watch history for deleted source, got %d", len(delHist))
	}
	favs, err := st.ListFavorites()
	if err != nil {
		t.Fatalf("ListFavorites failed: %v", err)
	}
	if len(favs) != 1 || favs[0].SourceID != "src-keep" {
		t.Fatalf("expected only src-keep favorite remaining, got %+v", favs)
	}

	keepHist, err := st.ListWatchHistory("src-keep", 20)
	if err != nil || len(keepHist) != 1 {
		t.Fatalf("expected kept source history intact, got %d (err=%v)", len(keepHist), err)
	}
}
