package scraper

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

	outcomes := cli.ScrapeBatch(context.Background(), tasks, 4, nil)
	if len(outcomes) != 2 {
		t.Fatalf("expected 2 outcomes, got %d", len(outcomes))
	}
	if !outcomes[0].Matched || outcomes[0].Item.TMDBID != 19995 || outcomes[0].Item.Director != "James Cameron" {
		t.Fatalf("unexpected movie outcome: %+v", outcomes[0])
	}
	if !outcomes[1].Matched || outcomes[1].Item.Title != "葬送的芙莉莲" || outcomes[1].Episodes[0].EpisodeTitle != "冒险的终点" {
		t.Fatalf("unexpected tv outcome: %+v", outcomes[1])
	}

	// 验证 Engine 统一抽象层支持链式调度与多线程批量刮削
	eng := NewEngine(cli)
	engOutcomes := eng.ScrapeBatch(context.Background(), tasks, 2, nil)
	if len(engOutcomes) != 2 || !engOutcomes[0].Matched || !engOutcomes[1].Matched {
		t.Fatalf("unexpected engine batch outcomes: %+v", engOutcomes)
	}
}
