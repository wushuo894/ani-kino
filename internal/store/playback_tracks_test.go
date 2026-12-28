package store

import (
	"path/filepath"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// 验证手动选择跨数据库重开保留，且不会跨源、跨版本或绑定到已更换的文件。
func TestPlaybackTrackSelectionPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := Open(path, nil)
	must(err)
	for _, id := range []string{"a", "b"} {
		must(db.SaveSource(model.MediaSource{ID: id, Name: id, Type: model.SourceLocal}))
	}
	version := model.PlaybackTrackVersion{SourceID: "a", ItemID: "work", EpisodeID: "original", FileSize: 1024, LastModify: 100}
	audio := &model.PlaybackTrackChoice{Track: model.MediaTrack{Type: "audio", Language: "jpn"}, Ordinal: 1}
	must(db.SavePlaybackTrackChoice(version, "audio", audio))
	must(db.SavePlaybackTrackChoice(version, "subtitle", nil))
	must(db.Close())

	db, err = Open(path, nil)
	must(err)
	defer db.Close()
	saved, err := db.GetPlaybackTrackSelection(version)
	must(err)
	if saved == nil || saved.Audio == nil || saved.Audio.Track.Language != "jpn" || !saved.SubtitlesOff {
		t.Fatalf("重开后丢失音轨或字幕关闭状态：%+v", saved)
	}
	for _, other := range []model.PlaybackTrackVersion{
		{SourceID: "b", ItemID: "work", EpisodeID: "original"},
		{SourceID: "a", ItemID: "work", EpisodeID: "alternative"},
		{SourceID: "a", ItemID: "other", EpisodeID: "original"},
	} {
		saved, err = db.GetPlaybackTrackSelection(other)
		must(err)
		if saved != nil {
			t.Fatalf("读到了其他视频的轨道选择：%+v", saved)
		}
	}
	version.LastModify++
	saved, err = db.GetPlaybackTrackSelection(version)
	must(err)
	if saved != nil {
		t.Fatalf("文件更换后仍应用了旧选择：%+v", saved)
	}
	sub := &model.PlaybackTrackChoice{Track: model.MediaTrack{Type: "subtitle", Language: "zh-hans"}}
	must(db.SavePlaybackTrackChoice(version, "subtitle", sub))
	saved, err = db.GetPlaybackTrackSelection(version)
	must(err)
	if saved == nil || saved.Audio != nil || saved.Subtitle == nil || saved.Subtitle.Track.Language != "zh-hans" || saved.SubtitlesOff {
		t.Fatalf("新文件残留旧轨道选择：%+v", saved)
	}
}
