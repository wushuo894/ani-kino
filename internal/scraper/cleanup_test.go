package scraper

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestDeleteLocalItemMetadata_FlatSharedMovieSafety(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "剧场版合集")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	files := []string{
		"千与千寻.mkv",
		"千与千寻.ass",
		"千与千寻.nfo",
		"千与千寻-poster.jpg",
		"千与千寻-fanart.jpg",
		"千与千寻-fanart1.jpg",
		"千与千寻-clearlogo.png",
		"天气之子.mkv",
		"天气之子.nfo",
		"天气之子-poster.jpg",
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	item := model.MediaItem{
		MediaType: model.MediaMovie,
		DirPath:   dir,
	}
	eps := []model.EpisodeItem{{FilePath: filepath.Join(dir, "千与千寻.mkv")}}
	res, err := DeleteLocalItemMetadata(item, eps, "千与千寻", true, true)
	if err != nil {
		t.Fatalf("DeleteLocalItemMetadata: %v", err)
	}
	if res.DeletedNFO != 1 || res.DeletedImages != 4 {
		t.Fatalf("删除计数异常: %+v", res)
	}

	// 视频、字幕与同目录另一部电影的元数据必须完好无损
	for _, keep := range []string{"千与千寻.mkv", "千与千寻.ass", "天气之子.mkv", "天气之子.nfo", "天气之子-poster.jpg"} {
		if _, err := os.Stat(filepath.Join(dir, keep)); err != nil {
			t.Fatalf("不应删除的文件丢失: %s", keep)
		}
	}
}

func TestDeleteLocalDirMetadata_PreservesMediaAndSubtitles(t *testing.T) {
	root := t.TempDir()
	s1 := filepath.Join(root, "葬送的芙莉莲", "Season 01")
	if err := os.MkdirAll(s1, 0o700); err != nil {
		t.Fatal(err)
	}
	mustCreate := func(p string) {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// 应删除的元数据
	mustCreate(filepath.Join(root, "葬送的芙莉莲", "tvshow.nfo"))
	mustCreate(filepath.Join(root, "葬送的芙莉莲", "poster.jpg"))
	mustCreate(filepath.Join(root, "葬送的芙莉莲", "fanart.jpg"))
	mustCreate(filepath.Join(root, "葬送的芙莉莲", "fanart1.jpg"))
	mustCreate(filepath.Join(root, "葬送的芙莉莲", "clearlogo.png"))
	mustCreate(filepath.Join(s1, "season.nfo"))
	mustCreate(filepath.Join(s1, "S01E01.nfo"))
	mustCreate(filepath.Join(s1, "S01E01-thumb.jpg"))
	// 绝不能删除的文件
	mustCreate(filepath.Join(s1, "S01E01.mkv"))
	mustCreate(filepath.Join(s1, "S01E01.ass"))
	mustCreate(filepath.Join(s1, "S01E01.xml"))
	mustCreate(filepath.Join(root, "葬送的芙莉莲", "notes.png"))

	res, err := DeleteLocalDirMetadata([]string{root}, true, true)
	if err != nil {
		t.Fatalf("DeleteLocalDirMetadata: %v", err)
	}
	if res.DeletedNFO != 3 || res.DeletedImages != 5 {
		t.Fatalf("整源删除计数异常: %+v", res)
	}
	for _, keep := range []string{
		filepath.Join(s1, "S01E01.mkv"),
		filepath.Join(s1, "S01E01.ass"),
		filepath.Join(s1, "S01E01.xml"),
		filepath.Join(root, "葬送的芙莉莲", "notes.png"),
	} {
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("误删了受保护文件: %s", keep)
		}
	}
}
