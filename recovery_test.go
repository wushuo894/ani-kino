package main

import (
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store"
	"path/filepath"
	"testing"
)

// 用临时数据库覆盖空挂载点、多目录部分掉线和不含设置的备份。
func TestLibraryAndImportProtection(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := App{store: db}
	roots := []string{t.TempDir(), t.TempDir()}
	src := model.MediaSource{ID: "s", Type: model.SourceLocal, Name: "test", LocalPaths: roots}
	result, err := a.restoreBackup(model.ConfigBackup{Sources: []model.MediaSource{src}})
	if err != nil || !result.Partial {
		t.Fatalf("缺少设置应提示部分恢复：%+v %v", result, err)
	}
	items := []model.MediaItem{{ID: "a", SourceID: "s", DirPath: roots[0]}, {ID: "b", SourceID: "s", DirPath: roots[1]}}
	if err := db.ReplaceLocalLibrary("s", items, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.checkScannedRoots("s", roots, items[:1]); err == nil {
		t.Fatal("未阻止部分空目录覆盖")
	}
	if err := db.ReplaceLocalLibrary("s", nil, nil); err == nil {
		t.Fatal("未阻止空索引覆盖")
	}
	if old, err := db.ListLocalItems("s"); err != nil || len(old) != 2 {
		t.Fatalf("原索引未保留：%v %v", old, err)
	}
}
