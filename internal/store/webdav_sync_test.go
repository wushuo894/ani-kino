package store

import (
	"path/filepath"
	"testing"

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
		{ID: "emby-1:old-local", SourceID: "emby-1", SourceType: "emby", ItemID: "old-local", Title: "本地较旧", PositionSec: 100, DurationSec: 1400, UpdatedAt: 1000},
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
