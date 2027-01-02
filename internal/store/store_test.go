package store

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store/dbgen"
)

// TestHomeShelfVisibilityMigration 覆盖旧设置的共享隐藏列表及新版显式空列表。
func TestHomeShelfVisibilityMigration(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "settings.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if err := st.q.UpsertAppKV(context.Background(), dbgen.UpsertAppKVParams{
		Key: "settings", Value: `{"homeHiddenShelves":["disk:nested"]}`,
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err := st.GetSettings()
	if err != nil || len(cfg.HomeHiddenMediaShelves) != 1 || cfg.HomeHiddenMediaShelves[0] != "disk:nested" {
		t.Fatalf("legacy visibility was not inherited: %+v (%v)", cfg.HomeHiddenMediaShelves, err)
	}
	cfg.HomeHiddenMediaShelves = []string{}
	if err := st.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err = st.GetSettings()
	if err != nil || len(cfg.HomeHiddenMediaShelves) != 0 || len(cfg.HomeHiddenShelves) != 1 {
		t.Fatalf("independent visibility was not saved: posters=%v libraries=%v (%v)", cfg.HomeHiddenShelves, cfg.HomeHiddenMediaShelves, err)
	}
}

// TestDanmakuRendererSettings 验证旧配置自动升级，并保留本机明确选择的渲染器。
func TestDanmakuRendererSettings(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "settings.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	for _, tc := range []struct{ raw, want string }{
		{`{}`, "auto"},
		{`{"danmakuRenderer":"unknown"}`, "auto"},
		{`{"danmakuRenderer":"webgl2"}`, "webgl2"},
		{`{"danmakuRenderer":"canvas2d"}`, "canvas2d"},
	} {
		if err := st.q.UpsertAppKV(t.Context(), dbgen.UpsertAppKVParams{Key: "settings", Value: tc.raw}); err != nil {
			t.Fatal(err)
		}
		cfg, err := st.GetSettings()
		if err != nil || cfg.DanmakuRenderer != tc.want {
			t.Fatalf("渲染器设置 %s 读取结果 %q，错误 %v", tc.raw, cfg.DanmakuRenderer, err)
		}
	}
}

// 旧版开关分别迁移到自动 HDR 和色调映射，显式关闭应始终按原样保存。
func TestHDRSettingsMigration(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "settings.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	for _, tt := range []struct {
		raw  string
		mode string
	}{
		{`{"hdrToneMapping":false}`, model.HDRModeAuto},
		{`{"hdrToneMapping":true}`, model.HDRModeToneMap},
		{`{"hdrToneMapping":true,"hdrMode":"off"}`, model.HDRModeOff},
	} {
		if err := st.q.UpsertAppKV(context.Background(), dbgen.UpsertAppKVParams{Key: "settings", Value: tt.raw}); err != nil {
			t.Fatal(err)
		}
		cfg, err := st.GetSettings()
		if err != nil || cfg.HDRMode != tt.mode {
			t.Fatalf("GetSettings(%s): mode=%q err=%v", tt.raw, cfg.HDRMode, err)
		}
	}
	cfg := model.DefaultSettings()
	cfg.HDRMode = model.HDRModeOff
	if err := st.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err = st.GetSettings()
	if err != nil || cfg.HDRMode != model.HDRModeOff {
		t.Fatalf("saved HDR mode=%q, err=%v", cfg.HDRMode, err)
	}
	raw, err := st.rq.GetAppKV(context.Background(), "settings")
	if err != nil || strings.Contains(raw, `"hdrToneMapping"`) {
		t.Fatalf("旧 HDR 字段仍被写入，读取错误：%v", err)
	}
}

// saveHistorySource 为进度测试创建真实播放源，避免被延迟回调保护逻辑忽略。
func saveHistorySource(t *testing.T, st *Store, id, typ string) {
	t.Helper()
	if err := st.SaveSource(model.MediaSource{ID: id, Name: id, Type: typ}); err != nil {
		t.Fatal(err)
	}
}

func TestListContinueWatching_NoDeadlockWithSingleConn(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "test.db")
	st, err := Open(dbFile, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	saveHistorySource(t, st, "src-emby", model.SourceEmby)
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

	list, err := st.ListContinueWatchingForSource("", 20)
	if err != nil {
		t.Fatalf("ListContinueWatchingForSource failed: %v", err)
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

	saveHistorySource(t, st, "src-emby", model.SourceEmby)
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

	saveHistorySource(t, st, "src-anirss", model.SourceAniRSS)
	saveHistorySource(t, st, "src-other", model.SourceEmby)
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

// TestResumeFiltersRemoteBeforeLimit 即使新快照超过原预取窗口，也要返回全部有效的本机记录。
func TestResumeFiltersRemoteBeforeLimit(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "resume.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	saveHistorySource(t, st, "rss", model.SourceAniRSS)
	// 旧版 ANI-RSS 快照缺少类型，仍应使用当前源的类型。
	if err := st.UpsertWatchHistory(model.WatchHistoryItem{SourceID: "rss", ItemID: "show", Title: "番剧"}); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{model.SourceEmby, model.SourceJellyfin, model.SourcePlex} {
		saveHistorySource(t, st, typ, typ)
		for i := 0; i < 30; i++ {
			if err := st.UpsertWatchHistory(model.WatchHistoryItem{SourceID: typ, SourceType: typ, ItemID: fmt.Sprint(i), Title: "远程"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	// 固定先后顺序，避免依赖毫秒级时间戳。
	if _, err := st.db.Exec("UPDATE watch_history SET updated_at=1 WHERE source_id='rss'"); err != nil {
		t.Fatal(err)
	}
	raw, err := st.ListWatchHistory("", 100)
	if err != nil || len(raw) != 91 {
		t.Fatalf("完整快照数=%d, err=%v", len(raw), err)
	}
	list, err := st.ListContinueWatchingForSource("", 24)
	if err != nil || len(list) != 1 || list[0].Item.SourceType != model.SourceAniRSS {
		t.Fatalf("聚合续播=%+v, err=%v", list, err)
	}
}

// TestDeletedSourceLateProgress 删除播放源后，周期进度和播放结束回调均不能恢复历史或已看标记。
func TestDeletedSourceLateProgress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	st, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	saveHistorySource(t, st, "gone", model.SourceLocal)
	saveHistorySource(t, st, "keep", model.SourceAniRSS)
	item := model.WatchHistoryItem{SourceID: "gone", ItemID: "show", EpisodeID: "ep", Title: "作品", Completed: true}
	if err := st.UpsertWatchHistory(item); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteSource("gone"); err != nil {
		t.Fatal(err)
	}
	for _, done := range []bool{false, true} {
		item.Completed = done
		if err := st.UpsertWatchHistory(item); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := st.db.QueryRow("SELECT (SELECT count(*) FROM watch_history)+(SELECT count(*) FROM played_items)").Scan(&count); err != nil || count != 0 {
		t.Fatalf("删除后存在残留记录 %d, err=%v", count, err)
	}
	// 确认正常源在重启后保持不变。
	item.SourceID = "keep"
	if err := st.UpsertWatchHistory(item); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.db.QueryRow("SELECT count(*) FROM watch_history h JOIN played_items p ON p.source_id=h.source_id AND p.item_id=h.item_id AND p.episode_id=h.episode_id WHERE h.source_id='keep'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("有效进度与已看标记异常 %d, err=%v", count, err)
	}
}
