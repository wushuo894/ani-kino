package store

import (
	"context"
	"errors"

	"path/filepath"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestEpisodePathScoping 验证多个源可交替扫描同一路径，且同一作品内重复路径仍被唯一约束拦截。
func TestEpisodePathScoping(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := Open(path, nil)
	must(err)
	// 不同源对同一路径生成独立的作品和分集 ID。
	scan := func(id string) {
		t.Helper()
		item := model.MediaItem{ID: id, SourceID: id, Title: id}
		ep := model.EpisodeItem{ID: id + "1", ItemID: id, FilePath: "/shared/01.mkv", VersionLabel: "4K", DanmakuPath: "01.xml", Subtitles: []model.SubtitleTrack{{FilePath: "01.ass"}}}
		must(db.ReplaceLocalLibrary(id, []model.MediaItem{item}, map[string][]model.EpisodeItem{id: {ep}}))
	}
	for _, id := range []string{"a", "b"} {
		must(db.SaveSource(model.MediaSource{ID: id, Type: model.SourceLocal, Name: id}))
	}
	scan("a")
	scan("b")
	// 重新打开后不得丢失任一源的数据。
	must(db.Close())
	db, err = Open(path, nil)
	must(err)
	defer db.Close()
	check := func(id string) {
		t.Helper()
		eps, err := db.ListLocalEpisodes(id)
		must(err)
		if len(eps) != 1 || eps[0].ID != id+"1" || eps[0].VersionLabel != "4K" || eps[0].DanmakuPath != "01.xml" || len(eps[0].Subtitles) != 1 || eps[0].Subtitles[0].FilePath != "01.ass" {
			t.Fatalf("%s 分集关联丢失：%+v", id, eps)
		}
	}
	check("a")
	check("b")
	scan("a")
	check("b")
	must(db.UpsertLocalItemWithEpisodes("a", model.MediaItem{ID: "a", SourceID: "a", Title: "新标题"}, nil))
	check("a")
	// 同一作品重复路径仍应报错，不能静默替换原分集。
	_, err = db.db.Exec(`INSERT INTO local_episodes(id,item_id,file_path,file_name) VALUES('dup','a','/shared/01.mkv','01.mkv')`)
	if err == nil {
		t.Fatal("允许同一作品重复插入同一路径")
	}
}

// TestScanProtectsExistingIndex 空扫描和已取消批次都不能破坏原有作品或分集。
func TestScanProtectsExistingIndex(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "index.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveSource(model.MediaSource{ID: "s", Name: "source", Type: model.SourceLocal}); err != nil {
		t.Fatal(err)
	}
	if err := db.PruneLocalItemsNotIn("s", nil); err != nil {
		t.Fatal(err)
	}
	item := model.MediaItem{ID: "old", SourceID: "s", MetadataLocked: true}
	if err := db.UpsertLocalItemWithEpisodes("s", item, []model.EpisodeItem{{ID: "ep", FilePath: "video.mkv"}}); err != nil {
		t.Fatal(err)
	}
	if err := db.PruneLocalItemsNotIn("s", map[string]struct{}{}); err == nil {
		t.Fatal("空扫描未被拦截")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	item.MetadataLocked = false
	if err := db.UpsertLocalItemsBatchContext(ctx, "s", []LocalItemWithEpisodes{{Item: item}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消批次仍被提交：%v", err)
	}
	if err := db.PruneLocalItemsNotInContext(ctx, "s", map[string]struct{}{"new": {}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后仍执行清理：%v", err)
	}
	got, err := db.GetLocalItem("old")
	if err != nil || !got.MetadataLocked || got.EpisodeCount != 1 {
		t.Fatalf("原索引已改变：%v %v", got, err)
	}
}
