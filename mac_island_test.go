package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestFormatNowPlayingEpisode(t *testing.T) {
	item := model.MediaItem{Title: "葬送的芙莉莲", MediaType: model.MediaSeries}
	ep := model.EpisodeItem{Season: 1, Episode: 4, EpisodeTitle: "魂之眠地"}

	title, artist, album := formatNowPlayingEpisode(item, ep)
	if title != "第 04 集 · 魂之眠地" {
		t.Fatalf("unexpected title: %q", title)
	}
	if artist != "葬送的芙莉莲" {
		t.Fatalf("unexpected artist: %q", artist)
	}
	if album != "第 1 季 · AniKino" {
		t.Fatalf("unexpected album: %q", album)
	}

	movie := model.MediaItem{Title: "铃芽之旅", MediaType: model.MediaMovie}
	mTitle, mArtist, mAlbum := formatNowPlayingEpisode(movie, model.EpisodeItem{})
	if mTitle != "铃芽之旅" || mArtist != "AniKino" || mAlbum != "电影" {
		t.Fatalf("unexpected movie metadata: %q / %q / %q", mTitle, mArtist, mAlbum)
	}
}

func TestFindPrevEpisodeInSlice(t *testing.T) {
	eps := []model.EpisodeItem{
		{ID: "e1", Season: 1, Episode: 1},
		{ID: "e2-v1", Season: 1, Episode: 2},
		{ID: "e2-v2", Season: 1, Episode: 2},
		{ID: "e3", Season: 1, Episode: 3},
	}

	prev := findPrevEpisodeInSlice(eps, "e2-v2")
	if prev == nil || prev.ID != "e1" {
		t.Fatalf("expected e1 skipping same-episode variant, got %+v", prev)
	}
	if findPrevEpisodeInSlice(eps, "e1") != nil {
		t.Fatalf("expected nil before first episode")
	}
}

func TestLoadArtworkBytesLocal(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "poster.png")
	want := []byte("fake-png-bytes")
	if err := os.WriteFile(p, want, 0o600); err != nil {
		t.Fatalf("write temp artwork: %v", err)
	}
	got := loadArtworkBytes(p)
	if string(got) != string(want) {
		t.Fatalf("unexpected artwork bytes: got %q, want %q", string(got), string(want))
	}
	if loadArtworkBytes(filepath.Join(dir, "missing.png")) != nil {
		t.Fatalf("expected nil for missing file")
	}
}
