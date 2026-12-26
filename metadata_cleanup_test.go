package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/store"
)

// TestSourceNFOCleanupKeepsEpisodes 仅删除 NFO 时保留分集与背景图列表，无需重新扫描。
func TestSourceNFOCleanupKeepsEpisodes(t *testing.T) {
	root := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "library.db"), nil)
	must(err)
	defer db.Close()
	must(db.SaveSource(model.MediaSource{ID: "s", Name: "本地", Type: model.SourceLocal, LocalPaths: []string{root}}))
	nfo := filepath.Join(root, "tvshow.nfo")
	must(os.WriteFile(nfo, []byte("<tvshow/>"), 0600))
	item := model.MediaItem{ID: "show", SourceID: "s", DirPath: root, Fingerprint: "old", ScrapeStatus: "nfo", BackdropPaths: []string{"fanart.jpg"}}
	eps := []model.EpisodeItem{{ID: "one", FilePath: "1.mkv", DanmakuPath: "1.xml"}, {ID: "two", FilePath: "2.mkv", Subtitles: []model.SubtitleTrack{{FilePath: "2.srt"}}}}
	must(db.UpsertLocalItemWithEpisodes("s", item, eps))
	app := App{store: db}
	_, err = app.DeleteLocalSourceMetadata("s", true, false)
	must(err)
	if _, err := os.Stat(nfo); !os.IsNotExist(err) {
		t.Fatalf("NFO 未清理：%v", err)
	}
	got, err := db.GetLocalItem("show")
	must(err)
	if got.Fingerprint != "" || got.ScrapeStatus != "" || len(got.BackdropPaths) != 1 {
		t.Fatalf("作品字段异常：%+v", got)
	}
	rows, err := db.ListLocalEpisodes("show")
	must(err)
	if len(rows) != 2 || rows[0].DanmakuPath != "1.xml" || len(rows[1].Subtitles) != 1 {
		t.Fatalf("分集关联异常：%+v", rows)
	}
}
