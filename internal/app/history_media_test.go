package app

import (
	"context"
	"encoding/base64"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/paths"
	"github.com/wushuo894/ani-kino/internal/source"
	"github.com/wushuo894/ani-kino/internal/store"
	"github.com/wushuo894/ani-kino/internal/stream"
)

// TestWatchHistoryShelfVisibility 验证观看记录独立于海报行设置，并保留原始进度。
func TestWatchHistoryShelfVisibility(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "history.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	app := &App{store: st, registry: source.NewRegistry()}
	root := t.TempDir()
	src := model.MediaSource{ID: "disk", Type: model.SourceLocal, LocalPaths: []string{root, filepath.Join(root, "nested")}}
	if err := st.SaveSource(src); err != nil {
		t.Fatal(err)
	}
	for _, item := range []model.MediaItem{
		{ID: "visible", Title: "Visible", DirPath: filepath.Join(root, "visible")},
		{ID: "hidden", Title: "Hidden", DirPath: filepath.Join(root, "nested", "hidden")},
	} {
		if err := st.UpsertLocalItemWithEpisodes(src.ID, item, nil); err != nil {
			t.Fatal(err)
		}
		if err := st.UpsertWatchHistory(model.WatchHistoryItem{
			SourceID: src.ID, SourceType: src.Type, ItemID: item.ID, Title: item.Title, PositionSec: 60,
		}); err != nil {
			t.Fatal(err)
		}
	}

	cfg := model.DefaultSettings()
	cfg.HomeHiddenShelves = []string{"disk:local-dir:disk:0"}
	cfg.HistoryHiddenShelves = []string{"disk:local-dir:disk:1"}
	if err := st.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	for _, sourceID := range []string{"", src.ID} {
		list, err := app.RefreshWatchHistory(sourceID, 1, 0)
		if err != nil || len(list) != 1 || list[0].Item.ID != "visible" {
			t.Fatalf("scope %q: expected the visible library record, got %+v (%v)", sourceID, list, err)
		}
	}
	cfg.HistoryHiddenShelves = nil
	if err := st.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	list, err := app.RefreshWatchHistory("", 10, 0)
	if err != nil || len(list) != 2 {
		t.Fatalf("expected both records after restoring visibility, got %+v (%v)", list, err)
	}

	// 续播和搜索的隐藏范围各自保存，搜索可以临时恢复被排除的结果。
	cfg.ContinueHiddenShelves = []string{"disk:local-dir:disk:0"}
	cfg.SearchHiddenShelves = []string{"disk:local-dir:disk:1"}
	if err := st.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	resume, err := app.ListContinueWatching(src.ID, 10)
	if err != nil || len(resume) != 1 || resume[0].Item.ID != "hidden" {
		t.Fatalf("continue excluded the wrong library: %+v (%v)", resume, err)
	}
	for _, tt := range []struct {
		includeHidden bool
		count         int
	}{{false, 0}, {true, 1}} {
		page, err := app.SearchIndexedPage(context.Background(), src.ID, "Hidden", "", 0, tt.includeHidden)
		if err != nil || len(page.Items) != tt.count {
			t.Fatalf("search includeHidden=%v: got %+v (%v)", tt.includeHidden, page.Items, err)
		}
	}
}

// TestContinueWatchingKeepsSourceIdentity 验证同 ID 的作品仍按源保留各自的播放进度。
func TestContinueWatchingKeepsSourceIdentity(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	app := &App{store: st, registry: source.NewRegistry()}
	for _, src := range []model.MediaSource{
		{ID: "disk", Type: model.SourceLocal},
		{ID: "rss", Type: model.SourceAniRSS},
	} {
		if err := st.SaveSource(src); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.UpsertLocalItemWithEpisodes("disk", model.MediaItem{ID: "shared", Title: "同一作品"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []model.WatchHistoryItem{
		{SourceID: "disk", SourceType: model.SourceLocal, ItemID: "shared", EpisodeID: "disk-ep", Title: "同一作品", PositionSec: 60},
		{SourceID: "rss", SourceType: model.SourceAniRSS, ItemID: "shared", EpisodeID: "rss-ep", Title: "同一作品", PositionSec: 120},
	} {
		if err := st.UpsertWatchHistory(entry); err != nil {
			t.Fatal(err)
		}
	}
	items, err := app.ListContinueWatching("", 24)
	if err != nil || len(items) != 2 {
		t.Fatalf("应返回两个来源的续播记录：%+v, %v", items, err)
	}
	positions := make(map[string]float64)
	for _, item := range items {
		positions[item.Item.SourceID] = item.PositionSec
	}
	if positions["disk"] != 60 || positions["rss"] != 120 {
		t.Fatalf("续播进度归属有误：%v", positions)
	}
}

func TestRemapStreamURLAndHydrateHistoryItemMedia(t *testing.T) {
	tmpDir := t.TempDir()
	st, err := store.Open(filepath.Join(tmpDir, "test.db"), nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cacheDir := filepath.Join(tmpDir, "images")
	srv, err := stream.Start(st, cacheDir)
	if err != nil {
		t.Fatalf("start stream server: %v", err)
	}
	defer srv.Close()

	app := &App{
		paths:  &paths.AppPaths{CacheDir: cacheDir},
		store:  st,
		stream: srv,
	}

	// 1. ANI-RSS 跨设备同步过来的旧端口 remote-image URL 应重映射到本机当前端口
	oldRemoteImg := "http://127.0.0.1:51234/stream/remote-image?src=anirss-1&u=aHR0cHM6Ly9leGFtcGxlLmNvbS9jb3Zlci5qcGc"
	gotRemoteImg := app.remapStreamURL(oldRemoteImg)
	wantRemoteImg := srv.BaseURL() + "/stream/remote-image?src=anirss-1&u=aHR0cHM6Ly9leGFtcGxlLmNvbS9jb3Zlci5qcGc"
	if gotRemoteImg != wantRemoteImg {
		t.Fatalf("remote-image 端口重映射失败:\ngot:  %s\nwant: %s", gotRemoteImg, wantRemoteImg)
	}
	// 新版同步包只携带相对引用，打开历史时由本机流服务生成地址。
	remoteRef := model.PortableHistoryImageURL(oldRemoteImg)
	if remoteRef == oldRemoteImg || app.remapStreamURL(remoteRef) != wantRemoteImg {
		t.Fatalf("远端图片引用未使用本机代理：%q", remoteRef)
	}

	// 2. 其他设备（如 Windows）同步过来的 TMDB 本地缓存路径应重定位到本机 CacheDir/tmdb/<file>
	winTMDBPath := `C:\Users\Alice\AppData\Local\AniKino\images\tmdb\w500_poster123.jpg`
	encodedWin := base64.RawURLEncoding.EncodeToString([]byte(winTMDBPath))
	oldWinURL := "http://127.0.0.1:59876/stream/file?p=" + url.QueryEscape(encodedWin) + "&v=123"
	gotTMDBURL := app.remapStreamURL(oldWinURL)
	parsed, err := url.Parse(gotTMDBURL)
	if err != nil {
		t.Fatalf("parse remapped url: %v", err)
	}
	decoded, err := base64.RawURLEncoding.DecodeString(parsed.Query().Get("p"))
	if err != nil {
		t.Fatalf("decode p: %v", err)
	}
	wantLocalPath := filepath.Join(cacheDir, "tmdb", "w500_poster123.jpg")
	if string(decoded) != wantLocalPath {
		t.Fatalf("跨设备 TMDB 缓存路径未重定位到本机:\ngot:  %s\nwant: %s", string(decoded), wantLocalPath)
	}
	if !strings.HasPrefix(gotTMDBURL, srv.BaseURL()+"/stream/file?") {
		t.Fatalf("未重映射为当前流服务地址: %s", gotTMDBURL)
	}
	tmdbRef := model.PortableHistoryImageURL(oldWinURL)
	if tmdbRef == oldWinURL || app.remapStreamURL(tmdbRef) != gotTMDBURL {
		t.Fatalf("TMDB 图片引用未指向本机缓存：%q", tmdbRef)
	}

	// 3. 同步后的 WebDAV 源在未扫描 local_items（PosterPath 为空）时，不应清空 watch_history 的 PosterURL
	webdavItem := model.MediaItem{
		SourceType: model.SourceWebDAV,
		PosterURL:  oldWinURL,
	}
	app.hydrateHistoryItemMedia(&webdavItem)
	if webdavItem.PosterURL == "" || !strings.HasPrefix(webdavItem.PosterURL, srv.BaseURL()) {
		t.Fatalf("WebDAV 同步历史封面被误清空或未重映射: %q", webdavItem.PosterURL)
	}
}

// TestSetPlayedUnwatchedResetsProgress 验证标记为未看时同步清零观看进度与离线断点。
func TestSetPlayedUnwatchedResetsProgress(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	app := &App{store: st, registry: source.NewRegistry()}
	if err := st.SaveSource(model.MediaSource{ID: "rss", Type: model.SourceAniRSS}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertWatchHistory(model.WatchHistoryItem{
		SourceID: "rss", SourceType: model.SourceAniRSS, ItemID: "show1", EpisodeID: "ep1",
		Title: "测试番剧", PositionSec: 420, DurationSec: 1440, Completed: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SavePendingPlayback(context.Background(), store.PendingPlayback{
		History: model.WatchHistoryItem{
			SourceID: "rss", SourceType: model.SourceAniRSS, ItemID: "show1", EpisodeID: "ep1",
			Title: "测试番剧", PositionSec: 420, DurationSec: 1440,
		},
		EpisodeKey: playbackEpisodeKey(model.SourceAniRSS, "ep1"),
		Revision:   "r1",
	}); err != nil {
		t.Fatal(err)
	}

	if err := app.SetPlayed("rss", "show1", "ep1", false); err != nil {
		t.Fatalf("SetPlayed(false) failed: %v", err)
	}
	if hist, err := st.GetWatchHistoryEpisode("rss", "show1", "ep1"); err != nil || hist != nil {
		t.Fatalf("watch history should be cleared on unplayed: hist=%+v err=%v", hist, err)
	}
	if cp, err := st.GetPlaybackCheckpoint(context.Background(), "rss", playbackEpisodeKey(model.SourceAniRSS, "ep1")); err != nil || cp != nil {
		t.Fatalf("playback checkpoint should be cleared on unplayed: cp=%+v err=%v", cp, err)
	}
}
