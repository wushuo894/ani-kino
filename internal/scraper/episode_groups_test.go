package scraper

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

type customGroupTransport func(*http.Request) (*http.Response, error)

// RoundTrip 仅拦截剧集组文件请求，测试时不访问 GitHub。
func (fn customGroupTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

// TestCustomEpisodeGroupMatchesExplicitSeasons verifies sparse original references and specials.
func TestCustomEpisodeGroupMatchesExplicitSeasons(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tv/123":
			fmt.Fprint(w, `{"name":"Fixture","seasons":[]}`)
		case "/tv/123/season/0":
			fmt.Fprint(w, `{"episodes":[{"episode_number":4,"name":"Special"}]}`)
		case "/tv/123/season/2":
			fmt.Fprint(w, `{"episodes":[{"episode_number":5,"name":"First Arc"},{"episode_number":6,"name":"Second Arc"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fixture.Close)
	c := NewClient(Config{APIKey: "fixture-private", APIBase: fixture.URL})
	c.episodeGroupHTTP = &http.Client{Transport: customGroupTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "raw.githubusercontent.com" || req.URL.Query().Get("api_key") != "" || req.Header.Get("Authorization") != "" {
			t.Fatalf("unexpected custom group request: %s", req.URL.Host)
		}
		raw := `{"groups":[
			{"name":"Arc 1","order":1,"episodes":[{"order":0,"season_number":2,"episode_number":5}]},
			{"name":"Arc 2","order":2,"episodes":[{"order":0,"season_number":2,"episode_number":6}]},
			{"name":"Specials","order":0,"episodes":[{"order":0,"season_number":0,"episode_number":4}]}
		]}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(raw))}, nil
	})}
	source := []model.EpisodeItem{
		{ID: "special", Season: 0, Episode: 1},
		{ID: "first", Season: 1, Episode: 1},
		{ID: "unmatched", Season: 1, Episode: 2, EpisodeTitle: "Keep existing"},
		{ID: "second", Season: 2, Episode: 1},
	}
	out := c.ScrapeOne(context.Background(), ScrapeTask{
		Item:     model.MediaItem{MediaType: "series", TMDBID: 123},
		Episodes: source, EpisodeGroupID: "https://github.com/example/library/blob/main/剧集组.json",
	})
	if out.Err != nil || !out.Matched {
		t.Fatalf("custom scrape failed: %v", out.Err)
	}
	for i, title := range []string{"Special", "First Arc", "Keep existing", "Second Arc"} {
		ep := out.Episodes[i]
		if ep.EpisodeTitle != title || ep.ID != source[i].ID || ep.Season != source[i].Season || ep.Episode != source[i].Episode {
			t.Fatalf("episode %s mapped incorrectly: %+v", source[i].ID, ep)
		}
	}
}

// TestNormalizeEpisodeGroupReference verifies accepted forms and rejects unrelated URL origins.
func TestNormalizeEpisodeGroupReference(t *testing.T) {
	for _, test := range []struct {
		input, expected string
		custom          bool
	}{
		{"fixture", "fixture", false},
		{"https://www.themoviedb.org/tv/123/episode_group/abc-123/group/4", "abc-123", false},
		{"https://github.com/example/library/blob/main/剧集组.json", "https://raw.githubusercontent.com/example/library/main/%E5%89%A7%E9%9B%86%E7%BB%84.json", true},
	} {
		result, custom, err := NormalizeEpisodeGroupReference(test.input)
		if err != nil || result != test.expected || custom != test.custom {
			t.Fatalf("%q: got %q %t %v", test.input, result, custom, err)
		}
	}
	if _, _, err := NormalizeEpisodeGroupReference("https://127.0.0.1/episode-group.json"); err == nil {
		t.Fatal("allowed arbitrary custom group origin")
	}
}
