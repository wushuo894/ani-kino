package scraper

import (
	"context"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

type stubProvider struct {
	name string
	fn   func(task ScrapeTask) ScrapeOutcome
}

func (s *stubProvider) Name() string { return s.name }
func (s *stubProvider) SearchMedia(_ context.Context, _, _ string, _ int) ([]model.TMDBSearchResult, error) {
	return nil, nil
}
func (s *stubProvider) ScrapeOne(_ context.Context, task ScrapeTask) ScrapeOutcome {
	return s.fn(task)
}

func TestEngineHybridMetadataEnrichment(t *testing.T) {
	// 1 号源（模拟 Bangumi）：提供精准中文标题、单集标题，但背景图仅为海报兜底，且缺 ClearLogo 与单集缩略图
	p1 := &stubProvider{
		name: "bangumi",
		fn: func(task ScrapeTask) ScrapeOutcome {
			it := task.Item
			it.Title = "葬送的芙莉莲"
			it.Plot = "勇者一行打倒魔王之后的故事"
			it.PosterPath = "/cache/bgm-poster.jpg"
			it.BackdropPath = "/cache/bgm-poster.jpg"
			it.BackdropPaths = []string{"/cache/bgm-poster.jpg"}
			eps := append([]model.EpisodeItem(nil), task.Episodes...)
			eps[0].EpisodeTitle = "冒险的终点"
			return ScrapeOutcome{Item: it, Episodes: eps, Matched: true}
		},
	}

	// 2 号源（模拟 TMDB / Fanart.tv）：提供高清横版剧照、ClearLogo 与单集封面，同时带有英文标题（不应覆盖 1 号源中文）
	p2 := &stubProvider{
		name: "tmdb",
		fn: func(task ScrapeTask) ScrapeOutcome {
			it := task.Item
			it.Title = "Frieren"
			it.TMDBID = 209867
			it.Director = "斋藤圭一郎"
			it.PosterPath = "/cache/tmdb-poster.jpg"
			it.BackdropPath = "/cache/tmdb-bd1.jpg"
			it.BackdropPaths = []string{"/cache/tmdb-bd1.jpg", "/cache/tmdb-bd2.jpg"}
			it.LogoPath = "/cache/tmdb-logo.png"
			eps := append([]model.EpisodeItem(nil), task.Episodes...)
			eps[0].EpisodeTitle = "The Journey's End"
			eps[0].ThumbPath = "/cache/ep1-thumb.jpg"
			return ScrapeOutcome{Item: it, Episodes: eps, Matched: true}
		},
	}

	eng := NewEngine(p1, p2)
	out := eng.ScrapeOne(context.Background(), ScrapeTask{
		Item:     model.MediaItem{ID: "it-1", MediaType: "series", Title: "Frieren"},
		Episodes: []model.EpisodeItem{{ID: "ep-1", Season: 1, Episode: 1}},
	})

	if !out.Matched || out.Err != nil {
		t.Fatalf("unexpected outcome: matched=%v err=%v", out.Matched, out.Err)
	}
	if out.Item.Title != "葬送的芙莉莲" {
		t.Fatalf("primary Chinese title should be preserved, got %q", out.Item.Title)
	}
	if out.Episodes[0].EpisodeTitle != "冒险的终点" {
		t.Fatalf("primary episode title should be preserved, got %q", out.Episodes[0].EpisodeTitle)
	}
	if out.Item.LogoPath != "/cache/tmdb-logo.png" {
		t.Fatalf("expected ClearLogo enriched from secondary source, got %q", out.Item.LogoPath)
	}
	if out.Item.BackdropPath != "/cache/tmdb-bd1.jpg" || len(out.Item.BackdropPaths) != 2 {
		t.Fatalf("expected real backdrops to replace poster fallback, got %q %+v", out.Item.BackdropPath, out.Item.BackdropPaths)
	}
	if out.Item.Director != "斋藤圭一郎" || out.Item.TMDBID != 209867 {
		t.Fatalf("expected director & tmdbId enriched, got %+v", out.Item)
	}
	if out.Episodes[0].ThumbPath != "/cache/ep1-thumb.jpg" {
		t.Fatalf("expected episode thumb enriched, got %q", out.Episodes[0].ThumbPath)
	}
}

// TestEnrichmentBudget 验证跳过无关图片源、限制补全请求以及可选字段不触发补全。
func TestEnrichmentBudget(t *testing.T) {
	item := model.MediaItem{ID: "one", PosterPath: "poster", BackdropPath: "wide"}
	primary := &stubProvider{name: "primary", fn: func(task ScrapeTask) ScrapeOutcome {
		return ScrapeOutcome{Matched: true, Item: task.Item}
	}}
	calls := 0
	miss := func(task ScrapeTask) ScrapeOutcome { calls++; return ScrapeOutcome{} }
	images := &stubProvider{name: "ani-kino-plugin-fanart", fn: func(task ScrapeTask) ScrapeOutcome {
		t.Fatal("图片源不应补全文字")
		return ScrapeOutcome{}
	}}
	engine := NewEngine(primary, images, &stubProvider{name: "a", fn: miss}, &stubProvider{name: "b", fn: miss}, &stubProvider{name: "c", fn: miss})
	engine.ScrapeOne(context.Background(), ScrapeTask{Item: item})
	if calls != 2 {
		t.Fatalf("补全调用次数 %d", calls)
	}
	engine.ScrapeOne(context.Background(), ScrapeTask{Item: item})
	if calls != 3 {
		t.Fatalf("重复请求了已尝试的来源: %d", calls)
	}
	item.ID, item.Plot = "two", "简介"
	engine.ScrapeOne(context.Background(), ScrapeTask{Item: item})
	if calls != 3 {
		t.Fatal("仅缺少可选字段时不应补全")
	}
}
