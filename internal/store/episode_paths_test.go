package store

import (
	"context"
	"errors"

	"path/filepath"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestEpisodePathMigration 用历史版本的列顺序验证升级及多个源交替扫描。
func TestEpisodePathMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := Open(path, nil)
	must(err)
	// 模拟从旧版升级，version_label 和 danmaku_path 在旧表末尾补齐。
	_, err = db.db.Exec(`DROP TABLE local_episodes;
 CREATE TABLE local_episodes (
 id TEXT PRIMARY KEY, item_id TEXT NOT NULL, season INTEGER, season_title TEXT, episode REAL,
 episode_title TEXT, overview TEXT, aired TEXT, runtime TEXT, file_path TEXT NOT NULL UNIQUE,
 file_name TEXT, ext_name TEXT, file_size INTEGER, thumb_path TEXT, subtitles_json TEXT, last_modify INTEGER,
 FOREIGN KEY(item_id) REFERENCES local_items(id) ON DELETE CASCADE);
 ALTER TABLE local_episodes ADD COLUMN version_label TEXT DEFAULT '';
 ALTER TABLE local_episodes ADD COLUMN danmaku_path TEXT DEFAULT '';`)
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
	must(db.Close())
	db, err = Open(path, nil)
	must(err)
	scan("b")
	// 再次打开时不得重复迁移或丢失任一源的数据。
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
