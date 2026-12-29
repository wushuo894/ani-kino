package anirss

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestListItemsRetriesMalformedListAniResponse(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/listAni" {
			http.NotFound(w, r)
			return
		}
		if calls.Add(1) == 1 {
			_, _ = io.WriteString(w, `{"code":200,"data":{"weekList":[{}{}]}}`)
			return
		}
		_, _ = io.WriteString(w, `{"code":200,"data":{"weekList":[{"items":[{"id":"ani-1","title":"测试番剧"}]}]}}`)
	}))
	defer srv.Close()

	items, err := NewClient(nil).ListItems(context.Background(), model.MediaSource{ID: "ani", URL: srv.URL})
	if err != nil || len(items) != 1 || items[0].ID != "ani-1" || calls.Load() != 2 {
		t.Fatalf("重试未取得订阅列表：items=%+v, calls=%d, err=%v", items, calls.Load(), err)
	}
}

func TestAniRSSClient_ListAndPlayDetail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 校验 API Key 鉴权
		if r.Header.Get("x-api-key") != "my-api-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		switch r.URL.Path {
		case "/api/listAni":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{
					"total": 2,
					"weekList": []map[string]any{
						{
							"weekLabel": "周五",
							"items": []map[string]any{
								{
									"id":                   "ani-001",
									"title":                "葬送的芙莉莲",
									"jpTitle":              "葬送のフリーレン",
									"year":                 2023,
									"bgmUrl":               "https://bgm.tv/subject/400602",
									"tmdb":                 map[string]any{"id": "209867"},
									"season":               1,
									"cover":                "cover/frieren.jpg",
									"subgroup":             "LoliHouse",
									"enable":               true,
									"ova":                  false,
									"score":                9.2,
									"currentEpisodeNumber": 28,
									"totalEpisodeNumber":   28,
									"lastDownloadTime":     1735000000000,
								},
								{
									"id":                   "ani-002",
									"title":                "剧场版测试",
									"releaseDate":          "2024-05-01",
									"season":               1,
									"image":                "https://example.com/movie.jpg",
									"enable":               false,
									"ova":                  true,
									"score":                8.5,
									"currentEpisodeNumber": 1,
									"totalEpisodeNumber":   1,
									"lastDownloadTime":     1734000000000,
								},
							},
						},
					},
				},
			})
		case "/api/playDetail":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{
					"ani": map[string]any{
						"id":                 "ani-001",
						"title":              "葬送的芙莉莲",
						"jpTitle":            "葬送のフリーレン",
						"bgmUrl":             "https://bgm.tv/subject/400602",
						"tmdb":               map[string]any{"id": 209867},
						"season":             1,
						"totalEpisodeNumber": 28,
					},
					"title":       "葬送的芙莉莲",
					"plot":        "打倒魔王之后的旅途",
					"rating":      9.3,
					"year":        2023,
					"premiered":   "2023-09-29",
					"runtime":     24,
					"season":      1,
					"seasonTitle": "第 1 季",
					"genres":      []string{"奇幻", "冒险"},
					"poster":      "/data/frieren/poster.jpg",
					"backdrop":    "/data/frieren/fanart.jpg",
					"items": []map[string]any{
						{
							"title":        "S01E01",
							"filename":     "/data/frieren/S01E01.mkv",
							"name":         "S01E01.mkv",
							"episode":      1,
							"formatSize":   "1.2 GB",
							"extName":      "mkv",
							"episodeTitle": "冒险的终点",
							"thumb":        "/data/frieren/S01E01-thumb.jpg",
						},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewClient(func(sourceID, rawURL string) string {
		return "proxy://" + sourceID + "?" + rawURL
	})

	// 1. 测试 API Key 认证与拉取列表
	src := model.MediaSource{
		ID:     "src-anirss",
		Name:   "我的 ANI-RSS",
		Type:   model.SourceAniRSS,
		URL:    srv.URL,
		APIKey: "my-api-key",
	}
	if err := client.TestConnection(context.Background(), src); err != nil {
		t.Fatalf("TestConnection failed: %v", err)
	}

	items, err := client.ListItems(context.Background(), src)
	if err != nil {
		t.Fatalf("ListItems failed: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}
	if items[0].Title != "葬送的芙莉莲" || items[0].Year != 2023 {
		t.Fatalf("unexpected first item: %+v", items[0])
	}
	// 搜索结果与详情必须分别保留同一组 ID，两个切换方向才能得到一致的身份。
	matches, err := client.SearchItems(context.Background(), src, "葬送のフリーレン")
	if err != nil || len(matches) != 1 || matches[0].Year != 2023 || matches[0].TMDBID != 209867 || matches[0].BangumiID != 400602 {
		t.Fatalf("search result lost cross-source metadata: %+v, %v", matches, err)
	}

	// 2. 测试货架分组
	shelves, err := client.ListShelves(context.Background(), src, 12)
	if err != nil {
		t.Fatalf("ListShelves failed: %v", err)
	}
	if len(shelves) != 4 {
		t.Fatalf("expected 4 shelves (recent/watching/ova/all), got %d", len(shelves))
	}

	// 2.5 测试追番时间表（仅包含启用且非 OVA 的番剧）
	schedule, err := client.ListSchedule(context.Background(), src, time.UnixMilli(1735010000000))
	if err != nil {
		t.Fatalf("ListSchedule failed: %v", err)
	}
	if len(schedule) != 7 {
		t.Fatalf("expected 7 schedule days, got %d", len(schedule))
	}
	// 周五位于索引 4（周一=0..周五=4）
	if len(schedule[4].Items) != 1 || schedule[4].Items[0].Item.ID != "ani-001" || !schedule[4].Items[0].UpdatedToday {
		t.Fatalf("unexpected Friday schedule: %+v", schedule[4])
	}

	// 3. 测试播放详情与流地址编码
	detail, err := client.GetPlayDetail(context.Background(), src, "ani-001")
	if err != nil {
		t.Fatalf("GetPlayDetail failed: %v", err)
	}
	if detail.Item.TMDBID != 209867 || detail.Item.BangumiID != 400602 {
		t.Fatalf("play detail lost cross-source metadata: %+v", detail.Item)
	}
	if len(detail.Episodes) != 1 {
		t.Fatalf("expected 1 episode, got %d", len(detail.Episodes))
	}
	ep := detail.Episodes[0]
	u, err := url.Parse(ep.StreamURL)
	if err != nil {
		t.Fatalf("invalid stream url: %v", err)
	}
	if u.Query().Get("s") != "my-api-key" {
		t.Fatalf("expected auth query s=my-api-key, got %q", u.Query().Get("s"))
	}
	decodedPath, err := base64.StdEncoding.DecodeString(u.Query().Get("filename"))
	if err != nil || string(decodedPath) != "/data/frieren/S01E01.mkv" {
		t.Fatalf("unexpected decoded filename: %q (err=%v)", string(decodedPath), err)
	}

	// 4. 测试缺少 API Key 时拒绝认证
	srcNoKey := model.MediaSource{
		ID:   "src-anirss-nokey",
		Type: model.SourceAniRSS,
		URL:  srv.URL,
	}
	if err := client.Authenticate(context.Background(), &srcNoKey); err == nil {
		t.Fatal("expected error when API Key is empty")
	}
}

// TestRecommendationCandidatesSharesSnapshot verifies recommendations never request hero artwork.
func TestRecommendationCandidatesSharesSnapshot(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/listAni" {
			t.Errorf("unexpected recommendation request: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		requests.Add(1)
		_, _ = io.WriteString(w, `{"code":200,"data":{"weekList":[{"items":[{"id":"ani-1","title":"One","subgroup":"Subtitle group","weekLabel":"Friday"}]}]}}`)
	}))
	defer srv.Close()
	client := NewClient(nil)
	src := model.MediaSource{ID: "test", URL: srv.URL}
	ctx := context.Background()
	if _, err := client.QueryShelfPage(ctx, src, "", "", false, 0, 50, false); err != nil {
		t.Fatal(err)
	}
	items, err := client.RecommendationCandidates(ctx, src)
	if err != nil || len(items) != 1 || items[0].Collection != "" || requests.Load() != 1 {
		t.Fatalf("unexpected recommendation snapshot: %+v, requests=%d, err=%v", items, requests.Load(), err)
	}
	if _, err := client.ListSchedule(ctx, src, time.Now()); err != nil {
		t.Fatal(err)
	}
	matches, err := client.SearchItems(ctx, src, "One")
	if err != nil || len(matches) != 1 || requests.Load() != 1 {
		t.Fatalf("search and schedule did not reuse the subscription response: %+v, requests=%d, err=%v", matches, requests.Load(), err)
	}
}

// TestSubscriptionSnapshotCancelsUnusedRequest verifies the upstream HTTP request is canceled when its last caller leaves.
func TestSubscriptionSnapshotCancelsUnusedRequest(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		select {
		case <-r.Context().Done():
			close(stopped)
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	client := NewClient(nil)
	go func() {
		_, err := client.SearchItems(ctx, model.MediaSource{ID: "test", URL: server.URL}, "One")
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("subscription request did not start")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("search returned %v after cancellation", err)
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream request still running after its last caller was canceled")
	}
}

// TestHomeHeroRestoresArtwork covers a subscription that supplies no list artwork.
func TestHomeHeroRestoresArtwork(t *testing.T) {
	var listCalls, detailCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/listAni":
			listCalls.Add(1)
			_, _ = io.WriteString(w, `{"code":200,"data":{"weekList":[{"items":[{"id":"ani-1","title":"One"}]}]}}`)
		case "/api/playDetail":
			detailCalls.Add(1)
			_, _ = io.WriteString(w, `{"code":200,"data":{"ani":{"id":"ani-1"},"title":"One","backdrop":"hero.jpg"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client := NewClient(nil)
	src := model.MediaSource{ID: "test", Type: model.SourceAniRSS, URL: srv.URL}
	ctx := context.Background()
	if shelves, err := client.ListShelves(ctx, src, 24); err != nil || len(shelves) == 0 || detailCalls.Load() != 0 {
		t.Fatalf("shelves should not wait for hero art: %+v, %v", shelves, err)
	}
	for i := 0; i < 2; i++ {
		items, err := client.ListHomeHero(ctx, src, 8)
		if err != nil || len(items) != 1 || items[0].BackdropURL == "" {
			t.Fatalf("missing home hero artwork: %+v, %v", items, err)
		}
	}
	if listCalls.Load() != 1 || detailCalls.Load() != 1 {
		t.Fatalf("unexpected requests: subscriptions=%d details=%d", listCalls.Load(), detailCalls.Load())
	}
}
