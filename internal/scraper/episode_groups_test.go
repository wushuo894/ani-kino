package scraper

import (
	"context"
	"errors"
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

// TestEpisodeGroupReferencePaths 兼容中文路径和完整分支名，拒绝无效的路径与附加参数。
func TestEpisodeGroupReferencePaths(t *testing.T) {
	const prefix = "https://raw.githubusercontent.com/example/library/refs/heads/main/"
	ref, custom, err := NormalizeEpisodeGroupReference(prefix + "本地剧集组/物语系列.json")
	if err != nil || !custom || !strings.HasPrefix(ref, prefix) {
		t.Fatalf("中文链接解析失败: %v", err)
	}
	for _, suffix := range []string{"group.json?", "group.json#section", "bad%00name.json", "%ff.json", "bad%5Cname.json"} {
		if _, _, err := NormalizeEpisodeGroupReference(prefix + suffix); !errors.Is(err, ErrEpisodeGroupReference) {
			t.Errorf("应拒绝文件名 %q", suffix)
		}
	}
}

// TestEpisodeGroupInputLimits 在模拟传输层确认无效数据不会触发原始季信息请求。
func TestEpisodeGroupInputLimits(t *testing.T) {
	c := NewClient(Config{APIKey: "fixture"})
	c.http.Transport = customGroupTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("应先完成全部 JSON 校验")
		return nil, nil
	})
	refs := make([]string, maxCustomSeasonRequests+1)
	for i := range refs {
		refs[i] = fmt.Sprintf(`{"season_number":%d,"episode_number":1}`, i)
	}
	for _, episodes := range []string{
		`{"season_number":0,"episode_number":1},{"order":-1,"name":"x"}`,
		`{"name":"a","order":0},{"name":"b","order":0}`,
		`{"name":"a","order":1},{"name":"b"}`,
		`{"name":"a","show_id":456}`,
		`{"season_number":-1,"episode_number":2}`,
		`{"name":"a","still_path":"https://images.example/file.jpg"}`,
		strings.Join(refs, ","),
		strings.Repeat(`{"name":"a"},`, maxCustomEpisodes) + `{"name":"b"}`,
	} {
		raw := `{"groups":[{"order":1,"episodes":[` + episodes + `]}]}`
		if _, err := c.decodeCustomEpisodeGroup(t.Context(), []byte(raw), 123); err == nil {
			t.Errorf("应拒绝无效分集，输入字节数 %d", len(raw))
		}
	}
}

// TestEpisodeGroupSplitReference 同一集可拆分到不同位置，且同一原始季只请求一次。
func TestEpisodeGroupSplitReference(t *testing.T) {
	c := NewClient(Config{APIKey: "fixture"})
	requests := 0
	c.http.Transport = customGroupTransport(func(req *http.Request) (*http.Response, error) {
		requests++
		if !strings.HasSuffix(req.URL.Path, "/tv/123/season/4") {
			t.Fatal("请求了错误的原始季")
		}
		body := `{"episodes":[{"episode_number":1,"name":"第一集"}]}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	raw := `{"groups":[{"order":0,"episodes":[{"name":"特别篇","still_path":"/a_b-123.jpg"}]},
	{"order":6,"episodes":[{"order":0,"season_number":4,"episode_number":1},{"order":1,"season_number":4,"episode_number":1}]}]}`
	detail, err := c.decodeCustomEpisodeGroup(t.Context(), []byte(raw), 123)
	if err != nil || requests != 1 || len(detail.Groups) != 2 || len(detail.Groups[1].Episodes) != 2 || detail.Groups[1].Episodes[1].Name != "第一集" {
		t.Fatalf("拆集映射或季请求次数错误: %d %v", requests, err)
	}
}

// TestEpisodeGroupDownloadLimit 分别覆盖已知长度和流式传输，超限内容均不参与解析。
func TestEpisodeGroupDownloadLimit(t *testing.T) {
	for _, size := range []int64{MaxEpisodeGroupJSONSize + 1, -1} {
		c := NewClient(Config{})
		body := `{"groups":[{"episodes":[{"name":"a"}]}]}`
		if size < 0 {
			body += strings.Repeat(" ", MaxEpisodeGroupJSONSize)
		}
		c.episodeGroupHTTP = &http.Client{Transport: customGroupTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, ContentLength: size, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		_, _, err := c.readEpisodeGroup(t.Context(), "https://raw.githubusercontent.com/example/library/main/group.json", 123)
		if !errors.Is(err, ErrEpisodeGroupUnavailable) {
			t.Fatalf("未拒绝超限内容: %v", err)
		}
	}
}

// TestTMDBRequestPrivacy 只使用模拟传输层，检查错误信息和接口重定向规则。
func TestTMDBRequestPrivacy(t *testing.T) {
	for _, redirect := range []bool{false, true} {
		c := NewClient(Config{APIKey: "fixture-private", APIBase: "https://api.example"})
		requests := 0
		c.http.Transport = customGroupTransport(func(req *http.Request) (*http.Response, error) {
			requests++
			if redirect {
				return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {"https://other.example/"}}, Body: http.NoBody}, nil
			}
			return nil, errors.New("fixture-private")
		})
		err := c.getJSON(t.Context(), "/tv/123", nil, &struct{}{})
		if err == nil || requests != 1 || strings.Contains(err.Error(), "fixture-private") || strings.Contains(err.Error(), "api.example") {
			t.Fatalf("接口请求或错误输出异常: %d %v", requests, err)
		}
	}
}
