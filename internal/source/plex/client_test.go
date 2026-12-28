package plex

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestPlexClient_AuthShelvesAndDetail(t *testing.T) {
	scrobbled := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Token") != "plex-secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`{"MediaContainer":{"friendlyName":"HomePlex","machineIdentifier":"mach-1","version":"1.40"}}`))
		case "/library/sections":
			_, _ = w.Write([]byte(`{"MediaContainer":{"Directory":[{"key":"1","type":"show","title":"番剧"}]}}`))
		case "/library/sections/1/all":
			_, _ = w.Write([]byte(`{"MediaContainer":{"totalSize":1,"Metadata":[{"ratingKey":"100","type":"show","title":"葬送的芙莉莲","year":2023,"thumb":"/library/metadata/100/thumb","art":"/library/metadata/100/art","leafCount":28,"Guid":[{"id":"tmdb://209867"}]}]}}`))
		case "/library/metadata/100":
			_, _ = w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"100","type":"show","title":"葬送的芙莉莲","summary":"魔法之旅","year":2023,"guid":"com.plexapp.agents.themoviedb://209867?lang=ja","Role":[{"tag":"种崎敦美","role":"芙莉莲"}]}]}}`))
		case "/library/metadata/100/allLeaves":
			_, _ = w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"101","type":"episode","title":"冒险的终点","parentIndex":1,"index":1,"duration":1440000,"Media":[{"id":1,"videoResolution":"1080","videoCodec":"hevc","container":"mkv","Part":[{"id":11,"key":"/library/parts/11/file.mkv","file":"/anime/ep01.mkv","size":500000000,"container":"mkv","Stream":[{"id":31,"streamType":3,"languageCode":"chi","displayTitle":"简体中文","codec":"ass","key":"/library/streams/31"}]}]}]}]}}`))
		case "/:/scrobble":
			scrobbled = true
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := NewClient(nil)
	src := model.MediaSource{
		ID:    "src-plex",
		Type:  model.SourcePlex,
		URL:   srv.URL,
		Token: "plex-secret",
	}

	if err := cli.Authenticate(context.Background(), &src); err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	if src.Name != "HomePlex" || !src.Online {
		t.Fatalf("unexpected auth result: %+v", src)
	}

	shelves, err := cli.ListShelves(context.Background(), src, 12)
	if err != nil || len(shelves) != 1 || len(shelves[0].Items) != 1 {
		t.Fatalf("ListShelves failed: err=%v shelves=%+v", err, shelves)
	}
	// 新版 Guid 列表与旧版代理的 guid 字段应得出同一个 TMDB ID。
	if shelves[0].Items[0].TMDBID != 209867 {
		t.Fatalf("unexpected shelf TMDB ID: %d", shelves[0].Items[0].TMDBID)
	}

	detail, err := cli.GetPlayDetail(context.Background(), src, "100")
	if err != nil {
		t.Fatalf("GetPlayDetail failed: %v", err)
	}
	if detail.Item.TMDBID != 209867 {
		t.Fatalf("unexpected detail TMDB ID: %d", detail.Item.TMDBID)
	}
	if len(detail.Episodes) != 1 || !strings.Contains(detail.Episodes[0].StreamURL, "/library/parts/11/file.mkv") {
		t.Fatalf("unexpected episodes: %+v", detail.Episodes)
	}
	if len(detail.Episodes[0].Subtitles) != 1 || detail.Episodes[0].Subtitles[0].Title != "简体中文" {
		t.Fatalf("unexpected subtitles: %+v", detail.Episodes[0].Subtitles)
	}

	if err := cli.SetPlayed(context.Background(), src, "101", true); err != nil || !scrobbled {
		t.Fatalf("SetPlayed failed: err=%v scrobbled=%v", err, scrobbled)
	}
}

// 捕获周期与停止请求，确认服务端错误不会被吞掉。
func TestProgressStatesAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("key") != "42" || q.Get("time") != "12500" {
			t.Errorf("进度参数错误：%s", r.URL.Path)
		}
		switch q.Get("state") {
		case "playing":
			w.WriteHeader(500)
		case "stopped":
			w.WriteHeader(204)
		default:
			t.Error("未知播放状态")
		}
	}))
	defer srv.Close()
	c := NewClient(nil)
	src := model.MediaSource{Type: model.SourcePlex, URL: srv.URL, Token: "test"}
	if err := c.ReportPlaying(context.Background(), src, "42::1", 12.5); err == nil {
		t.Fatal("未返回 HTTP 500")
	}
	if err := c.ReportProgress(context.Background(), src, "42::1", 12.5, 60, false); err != nil {
		t.Fatal(err)
	}
}

func TestReportTimeline(t *testing.T) {
	var gotPath, gotSession, gotState, gotKey, gotDur string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotSession = r.Header.Get("X-Plex-Session-Identifier")
		gotState = r.URL.Query().Get("state")
		gotKey = r.URL.Query().Get("ratingKey")
		gotDur = r.URL.Query().Get("duration")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := NewClient(nil)
	src := model.MediaSource{Type: model.SourcePlex, URL: srv.URL, Token: "test"}
	if err := c.ReportTimeline(context.Background(), src, "42::1", "sess-1", 15, 1440, "playing"); err != nil {
		t.Fatalf("ReportTimeline failed: %v", err)
	}
	if gotPath != "/:/timeline" || gotSession != "sess-1" || gotState != "playing" || gotKey != "42" || gotDur != "1440000" {
		t.Fatalf("unexpected timeline request: path=%q session=%q state=%q key=%q dur=%q", gotPath, gotSession, gotState, gotKey, gotDur)
	}
}

func TestRefreshLibrary(t *testing.T) {
	var gotMethod, gotPath, gotToken string
	isAdmin := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/activities" {
			if !isAdmin {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"MediaContainer":{"Activity":[{"type":"library.refresh.items","subtitle":"青之箱","progress":68.0,"Context":{"librarySectionID":"3"}}]}}`))
			return
		}
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotToken = r.Header.Get("X-Plex-Token")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := NewClient(nil)
	src := model.MediaSource{Type: model.SourcePlex, URL: srv.URL, Token: "plex-tok"}
	if err := c.RefreshLibrary(context.Background(), src, "3"); err != nil {
		t.Fatalf("RefreshLibrary failed: %v", err)
	}
	if gotMethod != http.MethodGet || gotPath != "/library/sections/3/refresh" || gotToken != "plex-tok" {
		t.Fatalf("unexpected plex refresh request: method=%q path=%q token=%q", gotMethod, gotPath, gotToken)
	}

	prog, err := c.GetLibraryScanProgress(context.Background(), src, "3")
	if err != nil || !prog.Running || prog.Progress != 68 {
		t.Fatalf("unexpected plex scan progress: %+v err=%v", prog, err)
	}

	// 普通共享账号无 /activities 权限时应拒绝扫描
	isAdmin = false
	if err := c.RefreshLibrary(context.Background(), src, "3"); err == nil {
		t.Fatal("expected error for non-admin plex account")
	}
	if err := c.RefreshItem(context.Background(), src, "42"); err == nil {
		t.Fatal("expected error for non-admin plex item refresh")
	}

	// 管理员单作品刷新应调用 PUT /library/metadata/42/refresh
	isAdmin = true
	if err := c.RefreshItem(context.Background(), src, "42"); err != nil {
		t.Fatalf("RefreshItem failed: %v", err)
	}
	if gotMethod != http.MethodPut || gotPath != "/library/metadata/42/refresh" {
		t.Fatalf("unexpected plex item refresh: method=%q path=%q", gotMethod, gotPath)
	}
}

func TestListRandomShelfItemsRequestsBoundedRandomBatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/library/sections/section/all" || q.Get("sort") != "random:desc" ||
			q.Get("X-Plex-Container-Start") != "0" || q.Get("X-Plex-Container-Size") != "20" {
			http.Error(w, "unexpected random batch query", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"MediaContainer":{"totalSize":300,"Metadata":[{"ratingKey":"movie","title":"Movie","type":"movie"}]}}`))
	}))
	defer srv.Close()
	src := model.MediaSource{Type: model.SourcePlex, URL: srv.URL, Token: "test"}
	items, err := NewClient(nil).ListRandomShelfItems(context.Background(), src, "section", 20)
	if err != nil || len(items) != 1 || items[0].ID != "movie" {
		t.Fatalf("unexpected random batch: %+v, %v", items, err)
	}
}

func TestScopedCollectionPageStopsAtFirstMatch(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Query().Get("X-Plex-Container-Start") {
		case "0":
			_, _ = w.Write([]byte(`{"MediaContainer":{"totalSize":3,"Metadata":[{"ratingKey":"1","title":"Other","type":"movie"}]}}`))
		case "1":
			_, _ = w.Write([]byte(`{"MediaContainer":{"totalSize":3,"Metadata":[{"ratingKey":"2","title":"Needle","type":"movie","librarySectionID":7}]}}`))
		default:
			http.Error(w, "unexpected collection page", http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	src := model.MediaSource{Type: model.SourcePlex, URL: srv.URL, Token: "test"}
	page, err := NewClient(nil).ListScopedCollectionPage(context.Background(), src, "7", "collection", "needle", 0)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "2" || page.NextStart != 2 || requests.Load() != 2 {
		t.Fatalf("unexpected collection search: %+v, %v, requests=%d", page, err, requests.Load())
	}
}

// TestPlexCollectionKeepsItsSection covers a foreign entry and a child whose section needs a metadata lookup.
func TestPlexCollectionKeepsItsSection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/library/sections/7/collections":
			_, _ = w.Write([]byte(`{"MediaContainer":{"totalSize":2,"Metadata":[{"ratingKey":"mixed","title":"Mixed","librarySectionID":7},{"ratingKey":"foreign","title":"Foreign","librarySectionID":8}]}}`))
		case "/library/collections/mixed/children":
			_, _ = w.Write([]byte(`{"MediaContainer":{"totalSize":3,"Metadata":[{"ratingKey":"one","title":"One","type":"movie","librarySectionID":7},{"ratingKey":"two","title":"Two","type":"movie"},{"ratingKey":"foreign","title":"Other","type":"movie","librarySectionID":8}]}}`))
		case "/library/metadata/two":
			_, _ = w.Write([]byte(`{"MediaContainer":{"librarySectionID":7,"Metadata":[{"ratingKey":"two","title":"Two","type":"movie"}]}}`))
		default:
			t.Errorf("unexpected Plex collection request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	src := model.MediaSource{Type: model.SourcePlex, URL: srv.URL, Token: "test"}
	client := NewClient(nil)
	directory, err := client.ListCollections(context.Background(), src, "7", 0)
	if err != nil || len(directory.Entries) != 1 || directory.Entries[0].ID != "mixed" {
		t.Fatalf("unexpected section directory: %+v, %v", directory, err)
	}
	page, err := client.ListScopedCollectionPage(context.Background(), src, "7", "mixed", "", 0)
	if err != nil || len(page.Items) != 2 || page.Items[1].ID != "two" || page.Items[1].LibraryID != "7" {
		t.Fatalf("unexpected section members: %+v, %v", page, err)
	}
}

// TestFindByExternalID verifies that ignored GUID filters and title matches cannot cause misplays.
func TestFindByExternalID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/library/sections":
			_, _ = w.Write([]byte(`{"MediaContainer":{"Directory":[{"key":"1","type":"movie"},{"key":"2","type":"show"}]}}`))
		case "/library/sections/1/all":
			// A server can ignore an unsupported filter and return another work.
			_, _ = w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"wrong","title":"Same title","type":"movie","Guid":[{"id":"tmdb://9"}]}]}}`))
		case "/library/sections/2/all":
			got := r.URL.Query().Get("guid")
			if got == "tmdb://7" {
				_, _ = w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"series","title":"Series","type":"show","Guid":[{"id":"tmdb://7"}]}]}}`))
			}
		case "/hubs/search":
			if got := r.URL.Query().Get("limit"); got != "20" {
				t.Errorf("unbounded Plex search: limit=%q", got)
			}
			_, _ = w.Write([]byte(`{"MediaContainer":{"Hub":[{"type":"movie","Metadata":[
				{"ratingKey":"wrong","title":"Same title","type":"movie","Guid":[{"id":"tmdb://9"}]},
				{"ratingKey":"right","title":"Same title","type":"movie","Guid":[{"id":"tmdb://42"},{"id":"bangumi://55"}]},
				{"ratingKey":"unmapped","title":"Same title","type":"movie"}
			]}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	src := model.MediaSource{Type: model.SourcePlex, URL: srv.URL, Token: "test"}
	c := NewClient(nil)
	for _, tc := range []struct {
		work   model.WorkIdentity
		want   string
		direct bool
	}{
		{work: model.WorkIdentity{TMDBID: 7}, want: "series", direct: true},
		{work: model.WorkIdentity{TMDBID: 42, MediaType: model.MediaMovie}, want: "right"},
		{work: model.WorkIdentity{BangumiID: 55}, want: "right"},
		{work: model.WorkIdentity{BangumiID: 99}},
	} {
		item, err := c.FindByExternalID(context.Background(), src, tc.work, func() []string {
			if tc.direct {
				t.Error("direct GUID lookup should not resolve titles")
			}
			return []string{"Same title"}
		})
		if err != nil || (item == nil && tc.want != "") || (item != nil && item.ID != tc.want) {
			t.Fatalf("lookup %+v: result=%+v err=%v", tc.work, item, err)
		}
	}
}
