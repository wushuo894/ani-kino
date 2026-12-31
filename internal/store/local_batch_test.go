package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// countingReader 统计批量读取经过的数据库调用，不依赖 SQLite 的内部执行计划。
type countingReader struct {
	*sql.DB
	queries int
}

// QueryContext 记录读取次数后交给真实数据库。
func (r *countingReader) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	r.queries++
	return r.DB.QueryContext(ctx, query, args...)
}

// TestLocalBatchOrderAndMetadata 校验同页顺序、重复 ID、完整字段与请求取消。
func TestLocalBatchOrderAndMetadata(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "batch.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src := model.MediaSource{ID: "source", Type: model.SourceLocal}
	if err := st.SaveSource(src); err != nil {
		t.Fatal(err)
	}
	before := st.LibraryVersion()
	batch := []LocalItemWithEpisodes{
		{Item: model.MediaItem{ID: "a", Title: "A", Genres: []string{"冒险"}}},
		{Item: model.MediaItem{ID: "b", Title: "B", Genres: []string{"冒险"}, EpisodeGroupID: "group", BangumiID: 8,
			BackdropPaths: []string{"image"}, MetadataLocked: true}, Episodes: []model.EpisodeItem{{ID: "ep"}}},
	}
	if err := st.UpsertLocalItemsBatch(src.ID, batch); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertFavorite(src.ID, "b", 1); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPlayed(src.ID, "b", "", true); err != nil {
		t.Fatal(err)
	}
	reader := &countingReader{DB: st.readDB}
	items, err := readShelfItems(t.Context(), reader, src, []string{"b", "a", "b"})
	if err != nil || len(items) != 3 || items[0].ID != "b" || items[1].ID != "a" || items[2].ID != "b" || reader.queries != 1 {
		t.Fatalf("批量顺序或查询次数异常：%v, %d, %v", items, reader.queries, err)
	}
	item := items[0]
	if !item.Favorite || !item.Played || !item.MetadataLocked || item.EpisodeCount != 1 || item.EpisodeGroupID != "group" ||
		item.BangumiID != 8 || len(item.BackdropPaths) != 1 || item.BackdropPaths[0] != "image" {
		t.Fatalf("批量读取丢失字段：%+v", item)
	}
	similar, err := st.ListIndexedSimilarItems(t.Context(), src, item, 12)
	if err != nil || len(similar) != 1 || similar[0].ID != "a" {
		t.Fatalf("仅按类型推荐异常：%v, %v", similar, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := readShelfItems(ctx, reader, src, []string{"a"}); !errors.Is(err, context.Canceled) || reader.queries != 1 {
		t.Fatalf("取消后仍读取数据库：%v, %d", err, reader.queries)
	}
	if err := st.UpsertLocalItemsBatchContext(ctx, src.ID, batch); !errors.Is(err, context.Canceled) || st.LibraryVersion() != before+1 {
		t.Fatalf("取消的批次不应使推荐失效：%v", err)
	}
}

// TestWindowsShelfFolders 覆盖历史反斜杠、正斜杠、中文子目录和更深层的独立媒体库。
func TestWindowsShelfFolders(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "windows.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src := model.MediaSource{ID: "win", Type: model.SourceLocal, LocalPaths: []string{`D:\电影`, `D:\电影\独立`}}
	if err := st.SaveSource(src); err != nil {
		t.Fatal(err)
	}
	batch := []LocalItemWithEpisodes{
		{Item: model.MediaItem{ID: "a", Title: "A", DirPath: `D:\电影\科幻\A`}},
		{Item: model.MediaItem{ID: "b", Title: "B", DirPath: "D:/电影/科幻/B"}},
		{Item: model.MediaItem{ID: "c", Title: "C", DirPath: `D:\电影\独立\C`}},
		{Item: model.MediaItem{ID: "d", Title: "D", DirPath: `D:\电影备份\D`}},
	}
	if err := st.UpsertLocalItemsBatch(src.ID, batch); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]int{"0": 2, "1": 1, "other": 1} {
		page, err := st.QueryLocalShelf(src, "local-dir:win:"+id, "title", true, 0, 50, model.ShelfFilter{})
		if err != nil || page.Total != want {
			t.Fatalf("目录 %s 的作品数为 %d，期望 %d：%v", id, page.Total, want, err)
		}
	}
	root, err := st.QueryLocalFolder(src, "local-dir:win:0", "", 0)
	if err != nil || len(root.Entries) != 1 || root.Entries[0].ID != "科幻" || root.Entries[0].ItemCount != 2 {
		t.Fatalf("根目录异常：%+v, %v", root, err)
	}
	children, err := st.QueryLocalFolder(src, "local-dir:win:0", "科幻", 0)
	if err != nil || len(children.Entries) != 2 || children.Entries[0].Item == nil || children.Entries[0].Item.DirPath != batch[0].Item.DirPath {
		t.Fatalf("文件访问路径未保留：%+v, %v", children, err)
	}
}
