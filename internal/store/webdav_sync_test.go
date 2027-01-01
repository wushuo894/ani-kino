package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestWebDAVSyncConfigAndHistoryMerge(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "test.db"), nil)
	if err != nil {
		t.Fatalf("打开测试数据库失败：%v", err)
	}
	defer st.Close()

	// 1. 验证同步配置密码加密落盘与正确解密
	wantCfg := model.WebDAVSyncConfig{
		URL:                "https://dav.example.com/dav",
		Username:           "user1",
		Password:           "app-secret-123",
		RemoteDir:          "/AniKino",
		SkipTLSVerify:      true,
		EncryptionPassword: "sync-enc-password",
		AutoSyncEnabled:    true,
		MaxSnapshots:       6,
		LastSyncError:      "timeout",
		LastSnapshotAt:     1700000001234,
	}
	if err := st.SaveWebDAVSyncConfig(wantCfg); err != nil {
		t.Fatalf("保存 WebDAV 同步配置失败：%v", err)
	}
	gotCfg, err := st.GetWebDAVSyncConfig()
	if err != nil {
		t.Fatalf("读取 WebDAV 同步配置失败：%v", err)
	}
	if gotCfg.Password != wantCfg.Password || gotCfg.EncryptionPassword != wantCfg.EncryptionPassword ||
		!gotCfg.SkipTLSVerify || !gotCfg.AutoSyncEnabled || gotCfg.LastSyncError != wantCfg.LastSyncError ||
		gotCfg.LastSnapshotAt != wantCfg.LastSnapshotAt {
		t.Fatalf("WebDAV 同步配置还原不匹配：got=%+v want=%+v", gotCfg, wantCfg)
	}

	// 2. 准备 1 个远程源 + 1 个本地源
	if err := st.SaveSource(model.MediaSource{ID: "emby-1", Name: "Emby", Type: model.SourceEmby, URL: "https://e.test"}); err != nil {
		t.Fatalf("保存 Emby 源失败：%v", err)
	}
	if err := st.SaveSource(model.MediaSource{ID: "local-1", Name: "Local", Type: model.SourceLocal}); err != nil {
		t.Fatalf("保存本地源失败：%v", err)
	}

	// 3. 本地先写入一条较新的 emby-1 历史，以及一条较旧的 emby-1 历史
	if _, err := st.MergeWatchHistoryBatch([]model.WatchHistoryItem{
		{ID: "emby-1:new-local", SourceID: "emby-1", SourceType: "emby", ItemID: "new-local", Title: "本地较新", PositionSec: 900, DurationSec: 1400, UpdatedAt: 2000},
		{ID: "emby-1:old-local", SourceID: "emby-1", SourceType: "emby", ItemID: "old-local", Title: "本地较旧", PositionSec: 100, DurationSec: 1400, UpdatedAt: 1000, PosterURL: "https://e.test/poster.jpg"},
	}); err != nil {
		t.Fatalf("初始化历史失败：%v", err)
	}

	// 4. 模拟远端拉取合并：
	// - new-local 远端较旧（1500 < 2000）应保留本地 900s
	// - old-local 远端较新（3000 > 1000）应更新为 800s
	// - local-1 属于本地源，应自动跳过
	// - ghost-src 不存在，应自动跳过
	merged, err := st.MergeWatchHistoryBatch([]model.WatchHistoryItem{
		{ID: "emby-1:new-local", SourceID: "emby-1", SourceType: "emby", ItemID: "new-local", Title: "远端较旧", PositionSec: 120, DurationSec: 1400, UpdatedAt: 1500},
		{ID: "emby-1:old-local", SourceID: "emby-1", SourceType: "emby", ItemID: "old-local", Title: "远端较新", PositionSec: 800, DurationSec: 1400, UpdatedAt: 3000},
		{ID: "local-1:x", SourceID: "local-1", SourceType: "local", ItemID: "x", Title: "本地源应跳过", PositionSec: 50, DurationSec: 1000, UpdatedAt: 5000},
		{ID: "ghost-src:y", SourceID: "ghost-src", SourceType: "emby", ItemID: "y", Title: "不存在源应跳过", PositionSec: 50, DurationSec: 1000, UpdatedAt: 5000},
	})
	if err != nil {
		t.Fatalf("合并历史失败：%v", err)
	}
	if merged != 1 {
		t.Fatalf("期望仅更新 1 条记录，实际 %d", merged)
	}

	hNew, err := st.GetWatchHistory("emby-1", "new-local")
	if err != nil || hNew == nil || hNew.PositionSec != 900 {
		t.Fatalf("本地较新记录被误覆盖：%+v err=%v", hNew, err)
	}
	hOld, err := st.GetWatchHistory("emby-1", "old-local")
	if err != nil || hOld == nil || hOld.PositionSec != 800 {
		t.Fatalf("远端较新记录未更新：%+v err=%v", hOld, err)
	}
	history, err := st.ListWatchHistory("emby-1", 1)
	if err != nil || len(history) != 1 || history[0].Item.PosterURL != "https://e.test/poster.jpg" {
		t.Fatalf("同步进度时丢失了本机已有封面：%+v (%v)", history, err)
	}

	// 5. 验证已看标记合并与本地源隔离
	mergedPlayed, err := st.MergePlayedItemsBatch([]model.PlayedItemRecord{
		{SourceID: "emby-1", ItemID: "old-local", EpisodeID: "ep-1", Played: true, UpdatedAt: 3000},
		{SourceID: "local-1", ItemID: "x", EpisodeID: "ep-1", Played: true, UpdatedAt: 3000},
	})
	if err != nil {
		t.Fatalf("合并已看标记失败：%v", err)
	}
	if mergedPlayed != 1 {
		t.Fatalf("期望合并 1 条已看标记，实际 %d", mergedPlayed)
	}
}

// TestWatchHistoryDeletionSync 覆盖本机删单集、远端同步以及旧快照重复拉取。
func TestWatchHistoryDeletionSync(t *testing.T) {
	first, err := Open(":memory:", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := Open(":memory:", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	history := []model.WatchHistoryItem{
		{ID: "src:show:e1", SourceID: "src", ItemID: "show", EpisodeID: "e1", UpdatedAt: 100},
		{ID: "src:show:e2", SourceID: "src", ItemID: "show", EpisodeID: "e2", UpdatedAt: 100},
	}
	played := []model.PlayedItemRecord{
		{SourceID: "src", ItemID: "show", Played: true, UpdatedAt: 100},
		{SourceID: "src", ItemID: "show", EpisodeID: "e1", Played: true, UpdatedAt: 100},
		{SourceID: "src", ItemID: "show", EpisodeID: "e2", Played: true, UpdatedAt: 100},
	}
	for _, st := range []*Store{first, second} {
		if err := st.SaveSource(model.MediaSource{ID: "src", Name: "Remote", Type: model.SourceEmby, URL: "https://e.test"}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.MergeWatchHistoryBatch(history); err != nil {
			t.Fatal(err)
		}
		if _, err := st.MergePlayedItemsBatch(played); err != nil {
			t.Fatal(err)
		}
	}
	if err := first.SetPlayed("src", "show", "e1", false); err != nil {
		t.Fatal(err)
	}
	deletions, err := first.ListWatchHistoryDeletions()
	if err != nil || len(deletions) != 1 {
		t.Fatalf("应导出一条删除记录：%+v，错误：%v", deletions, err)
	}
	if err := second.MergeWatchHistoryDeletions(deletions); err != nil {
		t.Fatal(err)
	}
	for _, st := range []*Store{first, second} {
		if n, err := st.MergeWatchHistoryBatch(history); err != nil || n != 0 {
			t.Fatalf("旧进度被恢复：合并 %d 条，错误：%v", n, err)
		}
		if n, err := st.MergePlayedItemsBatch(played); err != nil || n != 0 {
			t.Fatalf("旧已看标记被恢复：合并 %d 条，错误：%v", n, err)
		}
		remaining, err := st.ListAllWatchHistory()
		if err != nil || len(remaining) != 1 || remaining[0].EpisodeID != "e2" {
			t.Fatalf("其他单集应保留：%+v，错误：%v", remaining, err)
		}
		markers, err := st.ListAllPlayedItems()
		if err != nil || len(markers) != 1 || markers[0].EpisodeID != "e2" {
			t.Fatalf("仅应保留其他单集的已看状态：%+v，错误：%v", markers, err)
		}
	}
	history[0].UpdatedAt = deletions[0].DeletedAt + 1
	if n, err := second.MergeWatchHistoryBatch(history[:1]); err != nil || n != 1 {
		t.Fatalf("重新观看产生的新进度应可合并：合并 %d 条，错误：%v", n, err)
	}
	if err := second.MergeWatchHistoryDeletions(deletions); err != nil {
		t.Fatal(err)
	}
	retained, err := second.ListAllWatchHistory()
	if err != nil || len(retained) != 2 {
		t.Fatalf("重新拉取删除记录应保留新进度：%+v，错误：%v", retained, err)
	}
}

// TestSourceDeletionSync 覆盖非本地源删除墓碑写入、跨库合并删除、本地源隔离、TTL 过期裁剪与恢复。
func TestSourceDeletionSync(t *testing.T) {
	first, err := Open(":memory:", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := Open(":memory:", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	for _, st := range []*Store{first, second} {
		if err := st.SaveSource(model.MediaSource{ID: "emby-del", Name: "待删源", Type: model.SourceEmby, URL: "https://a.test"}); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveSource(model.MediaSource{ID: "emby-keep", Name: "保留源", Type: model.SourceEmby, URL: "https://b.test"}); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveSource(model.MediaSource{ID: "local-1", Name: "本地源", Type: model.SourceLocal}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := second.MergeWatchHistoryBatch([]model.WatchHistoryItem{
		{ID: "emby-del:i1", SourceID: "emby-del", SourceType: model.SourceEmby, ItemID: "i1", UpdatedAt: 1000},
	}); err != nil {
		t.Fatal(err)
	}
	if err := second.UpsertFavorite("emby-del", "i1", 1000); err != nil {
		t.Fatal(err)
	}

	// 删除本地源不应写入删除墓碑
	if err := first.DeleteSource("local-1"); err != nil {
		t.Fatal(err)
	}
	// 删除非本地源应记录墓碑
	if err := first.DeleteSource("emby-del"); err != nil {
		t.Fatal(err)
	}

	deletions, err := first.ListSourceDeletions()
	if err != nil || len(deletions) != 1 || deletions[0].SourceID != "emby-del" {
		t.Fatalf("期望仅导出 1 条非本地源删除记录，实际：%+v err=%v", deletions, err)
	}

	// 混入本地源 ID 与过期记录（超过 180 天），验证合并时均被安全忽略
	expired := model.SourceDeletion{
		SourceID:  "emby-keep",
		DeletedAt: time.Now().Add(-(sourceDeletionTTL + time.Hour)).UnixMilli(),
	}
	localAttempt := model.SourceDeletion{
		SourceID:  "local-1",
		DeletedAt: time.Now().UnixMilli(),
	}
	deletedIDs, err := second.MergeSourceDeletions(append(deletions, expired, localAttempt))
	if err != nil {
		t.Fatalf("合并播放源删除记录失败：%v", err)
	}
	if len(deletedIDs) != 1 || deletedIDs[0] != "emby-del" {
		t.Fatalf("期望仅删除 emby-del，实际删除：%v", deletedIDs)
	}
	if _, err := second.GetSource("emby-del"); err == nil {
		t.Fatal("emby-del 应已被同步删除")
	}
	if _, err := second.GetSource("emby-keep"); err != nil {
		t.Fatalf("过期墓碑不应删除 emby-keep：%v", err)
	}
	if _, err := second.GetSource("local-1"); err != nil {
		t.Fatalf("本地目录源不应被同步删除：%v", err)
	}
	if hist, err := second.ListAllWatchHistory(); err != nil || len(hist) != 0 {
		t.Fatalf("已删源的观看历史应一并清理：%+v err=%v", hist, err)
	}
	if favs, err := second.ListFavorites(); err != nil || len(favs) != 0 {
		t.Fatalf("已删源的收藏应一并清理：%+v err=%v", favs, err)
	}
	if deleted, err := second.IsSourceDeleted("emby-del"); err != nil || !deleted {
		t.Fatalf("emby-del 应处于已删除拦截态：deleted=%v err=%v", deleted, err)
	}

	// 主动保存（如历史快照恢复）同 ID 播放源时应清除旧墓碑
	if err := second.SaveSource(model.MediaSource{ID: "emby-del", Name: "已恢复源", Type: model.SourceEmby, URL: "https://a.test"}); err != nil {
		t.Fatal(err)
	}
	if deleted, err := second.IsSourceDeleted("emby-del"); err != nil || deleted {
		t.Fatalf("恢复保存后应清除删除墓碑：deleted=%v err=%v", deleted, err)
	}
}
