package scraper

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestTMDBClient_ScrapeBatchMovieAndTV(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/movie":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"id": 19995, "title": "阿凡达", "original_title": "Avatar", "release_date": "2009-12-18", "vote_average": 7.6, "popularity": 95.0},
				},
			})
		case "/movie/19995":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":             19995,
				"title":          "阿凡达",
				"original_title": "Avatar",
				"overview":       "潘多拉星球的史诗故事",
				"tagline":        "  开启一段新旅程  ",
				"vote_average":   7.6,
				"release_date":   "2009-12-18",
				"runtime":        162,
				"genres":         []map[string]any{{"name": "科幻"}, {"name": "冒险"}},
				"credits": map[string]any{
					"crew": []map[string]any{{"name": "James Cameron", "job": "Director"}},
					"cast": []map[string]any{{"name": "Sam Worthington", "character": "Jake Sully"}},
				},
			})
		case "/tv/209867":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":                 209867,
				"name":               "葬送的芙莉莲",
				"original_name":      "葬送のフリーレン",
				"overview":           "打倒魔王之后的故事",
				"tagline":            "沿着记忆继续前行",
				"vote_average":       8.9,
				"first_air_date":     "2023-09-29",
				"episode_run_time":   []int{24},
				"number_of_episodes": 28,
				"genres":             []map[string]any{{"name": "动画"}},
			})
		case "/tv/209867/season/1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "第 1 季",
				"episodes": []map[string]any{
					{"episode_number": 1, "name": "冒险的终点", "overview": "勇者逝去", "air_date": "2023-09-29", "runtime": 24},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := NewClient(Config{
		APIKey:   "test-key",
		Language: "zh-CN",
		CacheDir: t.TempDir(),
		APIBase:  srv.URL,
	})

	tasks := []ScrapeTask{
		{
			Item:       model.MediaItem{ID: "m1", MediaType: "movie", Title: "阿凡达"},
			CleanTitle: "阿凡达",
		},
		{
			Item: model.MediaItem{ID: "t1", MediaType: "series", Title: "Frieren"},
			Episodes: []model.EpisodeItem{
				{ID: "e1", ItemID: "t1", Season: 1, Episode: 1, EpisodeTitle: "EP01"},
			},
			CleanTitle: "Frieren",
			HintTMDBID: 209867,
		},
	}

	outcomes := NewEngine(cli).ScrapeBatch(context.Background(), tasks, 4, nil)
	if len(outcomes) != 2 {
		t.Fatalf("expected 2 outcomes, got %d", len(outcomes))
	}
	if !outcomes[0].Matched || outcomes[0].Item.TMDBID != 19995 || outcomes[0].Item.Director != "James Cameron" {
		t.Fatalf("unexpected movie outcome: %+v", outcomes[0])
	}
	if !outcomes[1].Matched || outcomes[1].Item.Title != "葬送的芙莉莲" || outcomes[1].Episodes[0].EpisodeTitle != "冒险的终点" {
		t.Fatalf("unexpected tv outcome: %+v", outcomes[1])
	}

	if outcomes[0].Item.Tagline != "开启一段新旅程" || outcomes[1].Item.Tagline != "沿着记忆继续前行" {
		t.Fatalf("宣传语未正确刮削：电影 %q，剧集 %q", outcomes[0].Item.Tagline, outcomes[1].Item.Tagline)
	}

	// 验证 Engine 统一抽象层支持链式调度与多线程批量刮削
	eng := NewEngine(cli)
	engOutcomes := eng.ScrapeBatch(context.Background(), tasks, 2, nil)
	if len(engOutcomes) != 2 || !engOutcomes[0].Matched || !engOutcomes[1].Matched {
		t.Fatalf("unexpected engine batch outcomes: %+v", engOutcomes)
	}
}

func TestTMDBClient_PreDownloadImagesOnlyWhenWriteNFOEnabled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/tv/209867":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"id": 209867,
				"name": "葬送的芙莉莲",
				"poster_path": "/frierenPoster.jpg",
				"backdrop_path": "/frierenBg.jpg",
				"images": {
					"logos": [
						{"file_path": "/frierenEn.png", "iso_639_1": "en", "vote_average": 8.0, "width": 800},
						{"file_path": "/frierenZh.png", "iso_639_1": "zh", "vote_average": 6.0, "width": 600}
					],
					"backdrops": [
						{"file_path": "/frierenBg.jpg", "iso_639_1": "", "vote_average": 8.0, "width": 1920},
						{"file_path": "/frierenBg2.jpg", "iso_639_1": "", "vote_average": 7.5, "width": 1920},
						{"file_path": "/frierenBg3.jpg", "iso_639_1": "", "vote_average": 7.0, "width": 1920},
						{"file_path": "/frierenBg4.jpg", "iso_639_1": "", "vote_average": 6.0, "width": 1920}
					]
				},
				"seasons": [{"season_number": 1, "name": "第 1 季"}]
			}`))
		case r.URL.Path == "/tv/209867/season/1":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"season_number": 1,
				"episodes": [{"episode_number": 1, "name": "冒险的终点", "still_path": "/ep1Still.jpg"}]
			}`))
		case strings.HasPrefix(r.URL.Path, "/img/"):
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("fake-jpg"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. WriteNFO=false 时，即使 DownloadImages=true 也不应下载图片到媒体目录
	mediaDir1 := t.TempDir()
	epPath1 := filepath.Join(mediaDir1, "S01E01.mkv")
	cliLazy := NewClient(Config{
		APIKey:         "test-key",
		CacheDir:       t.TempDir(),
		WriteNFO:       false,
		DownloadImages: true,
		APIBase:        srv.URL,
		ImageBase:      srv.URL + "/img",
	})
	out1 := cliLazy.ScrapeOne(context.Background(), ScrapeTask{
		Item:       model.MediaItem{ID: "t1", MediaType: "series", DirPath: mediaDir1},
		Episodes:   []model.EpisodeItem{{ID: "e1", Season: 1, Episode: 1, FilePath: epPath1}},
		HintTMDBID: 209867,
	})
	if !out1.Matched || out1.Err != nil {
		t.Fatalf("lazy scrape failed: %+v", out1)
	}
	if _, err := os.Stat(filepath.Join(mediaDir1, "poster.jpg")); !os.IsNotExist(err) {
		t.Fatalf("expected no poster.jpg in media dir when WriteNFO=false")
	}

	// 2. WriteNFO=true 且 DownloadImages=true 时，应预先将 poster/fanart/ep-thumb 写入作品目录
	mediaDir2 := t.TempDir()
	epPath2 := filepath.Join(mediaDir2, "S01E01.mkv")
	cliPre := NewClient(Config{
		APIKey:         "test-key",
		CacheDir:       t.TempDir(),
		WriteNFO:       true,
		DownloadImages: true,
		APIBase:        srv.URL,
		ImageBase:      srv.URL + "/img",
	})
	out2 := cliPre.ScrapeOne(context.Background(), ScrapeTask{
		Item:       model.MediaItem{ID: "t2", MediaType: "series", DirPath: mediaDir2},
		Episodes:   []model.EpisodeItem{{ID: "e2", Season: 1, Episode: 1, FilePath: epPath2}},
		HintTMDBID: 209867,
	})
	if !out2.Matched || out2.Err != nil {
		t.Fatalf("pre-download scrape failed: %+v", out2)
	}
	for _, want := range []string{
		filepath.Join(mediaDir2, "tvshow.nfo"),
		filepath.Join(mediaDir2, "poster.jpg"),
		filepath.Join(mediaDir2, "fanart.jpg"),
		filepath.Join(mediaDir2, "fanart1.jpg"),
		filepath.Join(mediaDir2, "fanart2.jpg"),
		filepath.Join(mediaDir2, "clearlogo.png"),
		filepath.Join(mediaDir2, "S01E01-thumb.jpg"),
	} {
		if _, err := os.Stat(want); err != nil {
			t.Fatalf("expected file %s to exist: %v", want, err)
		}
	}
	if _, err := os.Stat(filepath.Join(mediaDir2, "fanart3.jpg")); !os.IsNotExist(err) {
		t.Fatalf("expected default maxBackdrops=3 to cap backdrops at fanart2.jpg")
	}
	if len(out2.Item.BackdropPaths) != 3 {
		t.Fatalf("expected 3 backdropPaths, got %d: %v", len(out2.Item.BackdropPaths), out2.Item.BackdropPaths)
	}
	if out2.Item.PosterPath != filepath.Join(mediaDir2, "poster.jpg") ||
		out2.Item.BackdropPath != filepath.Join(mediaDir2, "fanart.jpg") ||
		out2.Item.LogoPath != filepath.Join(mediaDir2, "clearlogo.png") ||
		out2.Episodes[0].ThumbPath != filepath.Join(mediaDir2, "S01E01-thumb.jpg") {
		t.Fatalf("unexpected local artwork paths: poster=%s backdrop=%s logo=%s thumb=%s",
			out2.Item.PosterPath, out2.Item.BackdropPath, out2.Item.LogoPath, out2.Episodes[0].ThumbPath)
	}
}

func TestTMDBClient_ForceOverwriteImagesAndImagesOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/movie/19995":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"id": 19995,
				"title": "TMDB 新标题",
				"overview": "TMDB 新简介",
				"poster_path": "/avatarNew.jpg",
				"backdrop_path": "/avatarBgNew.jpg"
			}`))
		case strings.HasPrefix(r.URL.Path, "/img/"):
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("new-image-bytes"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mediaDir := t.TempDir()
	posterFile := filepath.Join(mediaDir, "poster.jpg")
	if err := os.WriteFile(posterFile, []byte("old-image-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	cli := NewClient(Config{
		APIKey:    "test-key",
		CacheDir:  t.TempDir(),
		WriteNFO:  false,
		APIBase:   srv.URL,
		ImageBase: srv.URL + "/img",
	})

	// 仅强制覆盖图片（ImagesOnly=true, ForceOverwriteImages=true）：应覆盖旧 poster.jpg 且保留原有自定义标题与简介
	out := cli.ScrapeOne(context.Background(), ScrapeTask{
		Item: model.MediaItem{
			ID:        "m1",
			MediaType: "movie",
			Title:     "我的自定义标题",
			Plot:      "我的自定义简介",
			TMDBID:    19995,
			DirPath:   mediaDir,
		},
		HintTMDBID:           19995,
		ForceOverwriteImages: true,
		ImagesOnly:           true,
	})
	if !out.Matched || out.Err != nil {
		t.Fatalf("force images-only scrape failed: %+v", out)
	}
	if out.Item.Title != "我的自定义标题" || out.Item.Plot != "我的自定义简介" {
		t.Fatalf("expected original text metadata preserved, got title=%q plot=%q", out.Item.Title, out.Item.Plot)
	}
	raw, err := os.ReadFile(posterFile)
	if err != nil || string(raw) != "new-image-bytes" {
		t.Fatalf("expected poster.jpg overwritten with new bytes, got %q err=%v", string(raw), err)
	}
}
