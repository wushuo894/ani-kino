package emby

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestListShelfItemsPageSortsBeforePaging(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if query.Get("ParentId") != "library" || query.Get("Limit") != "50" ||
			query.Get("SortOrder") != "Ascending" || query.Get("SortBy") != "LastContentPremiereDate,SortName" {
			http.Error(w, "unexpected library page request", http.StatusBadRequest)
			return
		}
		switch query.Get("StartIndex") {
		case "0":
			items := make([]embyItem, 50)
			for i := range items {
				items[i] = embyItem{ID: fmt.Sprint(i), Type: "Series"}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"Items": items, "TotalRecordCount": 51})
		case "50":
			_, _ = io.WriteString(w, `{"TotalRecordCount":51,"Items":[{"Id":"50","Type":"Series"}]}`)
		default:
			http.Error(w, "unexpected page", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	src := model.MediaSource{URL: srv.URL, Type: model.SourceEmby, UserID: "u", Token: "token"}
	c := NewClient(nil)
	first, err := c.QueryShelfPage(context.Background(), src, "library", "lastEpisodeReleased", true, 0, model.ShelfFilter{})
	if err != nil || len(first.Items) != 50 || first.Total != 51 || first.NextStart != 50 {
		t.Fatalf("首屏分页不正确：%d, %d, %d, %v", len(first.Items), first.Total, first.NextStart, err)
	}
	last, err := c.QueryShelfPage(context.Background(), src, "library", "lastEpisodeReleased", true, first.NextStart, model.ShelfFilter{})
	if err != nil || len(last.Items) != 1 || last.Items[0].ID != "50" || last.NextStart != 0 {
		t.Fatalf("最后一页不正确：%+v, %v", last, err)
	}
}

func TestShelfTitlePrefixesAndJump(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("ParentId") != "library" || q.Get("IncludeItemTypes") != "Series,Movie" {
			http.Error(w, "unexpected library scope", http.StatusBadRequest)
			return
		}
		switch {
		case r.URL.Path == "/Items/Prefixes":
			_, _ = io.WriteString(w, `[{"Name":"#"},{"Name":"A"},{"Name":"M"}]`)
		case q.Get("Limit") == "0" && q.Get("NameLessThan") == "M":
			_, _ = io.WriteString(w, `{"TotalRecordCount":120,"Items":[]}`)
		default:
			http.Error(w, "unexpected title jump query", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	src := model.MediaSource{URL: srv.URL, Type: model.SourceEmby, UserID: "u", Token: "token"}
	c := NewClient(nil)
	prefixes, err := c.ListShelfTitlePrefixes(context.Background(), src, "library", true)
	if err != nil || len(prefixes) != 3 || prefixes[2] != "M" {
		t.Fatalf("标题索引错误：%v, %v", prefixes, err)
	}
	offset, err := c.GetShelfTitleOffset(context.Background(), src, "library", "M", true)
	if err != nil || offset != 120 {
		t.Fatalf("标题跳转位置不正确：%d, %v", offset, err)
	}
}

func TestEmbyClient_AuthSearchAndDetail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Users/AuthenticateByName":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"AccessToken": "tok-123",
				"User":        map[string]string{"Id": "u-1"},
			})
		case "/Users/u-1/Items":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{{
					"Id":              "series-1",
					"Name":            "葬送的芙莉莲",
					"Type":            "Series",
					"ProductionYear":  2023,
					"CommunityRating": 9.3,
					"ImageTags":       map[string]string{"Primary": "p1"},
				}},
			})
		case "/Users/u-1/Items/series-1":
			// 模拟导演排在详情页可展示的 24 位演员之后。
			people := make([]map[string]string, 0, 25)
			for i := 1; i <= 24; i++ {
				people = append(people, map[string]string{"Name": fmt.Sprintf("演员 %d", i), "Type": "Actor"})
			}
			people = append(people, map[string]string{"Name": "测试导演", "Type": "Director"})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Id":     "series-1",
				"Name":   "葬送的芙莉莲",
				"Type":   "Series",
				"People": people,
			})
		case "/Shows/series-1/Episodes":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{{
					"Id":                "ep-1",
					"Name":              "冒险的终点",
					"ParentIndexNumber": 1,
					"IndexNumber":       1,
					"MediaSources": []map[string]any{
						{"Id": "ms-4k", "Name": "4K HDR", "Container": "mkv", "Size": 2048},
						{"Id": "ms-1080", "Name": "1080P", "Container": "mkv", "Size": 1024},
					},
				}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient(func(sourceID, rawURL string) string { return "cached://" + rawURL })
	src := model.MediaSource{
		ID:       "src-emby",
		Name:     "Test Emby",
		Type:     model.SourceEmby,
		URL:      srv.URL,
		Username: "admin",
		Password: "secret",
	}

	if err := client.Authenticate(context.Background(), &src); err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	if src.Token != "tok-123" || src.UserID != "u-1" {
		t.Fatalf("unexpected auth result: %+v", src)
	}

	items, err := client.SearchItems(context.Background(), src, "芙莉莲")
	if err != nil || len(items) != 1 || items[0].Title != "葬送的芙莉莲" {
		t.Fatalf("unexpected SearchItems: err=%v items=%+v", err, items)
	}

	detail, err := client.GetPlayDetail(context.Background(), src, "series-1")
	if err != nil || len(detail.Episodes) != 2 {
		t.Fatalf("expected 2 multi-version episodes, got err=%v count=%d", err, len(detail.Episodes))
	}
	if detail.Item.Director != "测试导演" || len(detail.Item.Actors) != 24 {
		t.Fatalf("导演或演职员列表不正确：导演 %q，演职员 %d 人", detail.Item.Director, len(detail.Item.Actors))
	}
}

func TestExpandSpecialsSeasonZero(t *testing.T) {
	client := NewClient(nil)
	src := model.MediaSource{ID: "src-emby", Type: model.SourceEmby, URL: "http://example.com", Token: "tok"}
	s0, s1 := 0, 1
	epS00 := client.expandEpisodeVersions(src, "series-1", embyItem{
		ID:                "ep-sp-1",
		Type:              "Episode",
		Name:              "特别篇 OVA",
		ParentIndexNumber: &s0,
		IndexNumber:       1,
	})
	epS01 := client.expandEpisodeVersions(src, "series-1", embyItem{
		ID:                "ep-1",
		Type:              "Episode",
		Name:              "第一话",
		ParentIndexNumber: &s1,
		IndexNumber:       1,
	})
	if len(epS00) != 1 || epS00[0].Season != 0 || epS00[0].SeasonTitle != "特别篇" {
		t.Fatalf("expected S00E01 to keep season=0 特别篇, got %+v", epS00)
	}
	if len(epS01) != 1 || epS01[0].Season != 1 {
		t.Fatalf("expected S01E01 to keep season=1, got %+v", epS01)
	}
}

// 同一剧集的不同分集不能因按作品聚合而被遗漏。
func TestHistoryTargetsPages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Users/u/Items/Resume" {
			w.Write([]byte(`{"Items":[{"Id":"1"}]}`))
			return
		}
		if r.URL.Query().Get("StartIndex") == "0" {
			w.Write([]byte(`{"TotalRecordCount":2,"Items":[{"Id":"1","SeriesId":"s"}]}`))
			return
		}
		w.Write([]byte(`{"TotalRecordCount":2,"Items":[{"Id":"2","SeriesId":"s"}]}`))
	}))
	defer srv.Close()
	ids, err := NewClient(nil).HistoryTargets(context.Background(), model.MediaSource{URL: srv.URL, UserID: "u", Token: "t"})
	if err != nil || len(ids) != 2 || ids[1] != "2" {
		t.Fatalf("分页目标异常 %v %v", ids, err)
	}
}

func TestReportPlaybackLifecycle(t *testing.T) {
	type call struct {
		path string
		body map[string]any
		auth string
	}
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		calls = append(calls, call{
			path: r.URL.Path,
			body: payload,
			auth: r.Header.Get("Authorization"),
		})
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	cli := NewClient(nil)
	src := model.MediaSource{Type: model.SourceEmby, URL: srv.URL, UserID: "u1", Token: "tok1"}
	ctx := context.Background()
	sessionID := "anikino-test-session"

	if err := cli.ReportPlaybackStart(ctx, src, "ep100::ms200", sessionID, 12); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if err := cli.ReportPlaybackProgress(ctx, src, "ep100::ms200", sessionID, 45, false); err != nil {
		t.Fatalf("progress failed: %v", err)
	}
	if err := cli.ReportPlaybackStopped(ctx, src, "ep100::ms200", sessionID, 120, 1440, false); err != nil {
		t.Fatalf("stopped failed: %v", err)
	}

	if len(calls) != 3 {
		t.Fatalf("expected 3 session calls, got %d", len(calls))
	}
	wantPaths := []string{"/Sessions/Playing", "/Sessions/Playing/Progress", "/Sessions/Playing/Stopped"}
	for i, wantPath := range wantPaths {
		if calls[i].path != wantPath {
			t.Fatalf("call %d path = %q, want %q", i, calls[i].path, wantPath)
		}
		if calls[i].auth == "" {
			t.Fatalf("call %d missing Authorization header", i)
		}
		if calls[i].body["ItemId"] != "ep100" || calls[i].body["MediaSourceId"] != "ms200" || calls[i].body["PlaySessionId"] != sessionID {
			t.Fatalf("call %d invalid body: %#v", i, calls[i].body)
		}
	}
}

func TestRefreshLibrary(t *testing.T) {
	var gotMethod, gotPath, gotQuery, gotToken string
	isAdmin := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Users/u1":
			w.Header().Set("Content-Type", "application/json")
			if isAdmin {
				_, _ = w.Write([]byte(`{"Policy":{"IsAdministrator":true}}`))
			} else {
				_, _ = w.Write([]byte(`{"Policy":{"IsAdministrator":false}}`))
			}
		case "/Library/VirtualFolders":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"ItemId":"lib-anime-1","Name":"番剧","RefreshStatus":"Active","RefreshProgress":63.4}]`))
		case "/ScheduledTasks":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"Key":"RefreshLibrary","Name":"Scan Media Library","State":"Running","CurrentProgressPercentage":42.6}]`))
		default:
			gotMethod = r.Method
			gotPath = r.URL.Path
			gotQuery = r.URL.RawQuery
			gotToken = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	c := NewClient(nil)
	src := model.MediaSource{
		Type:   model.SourceJellyfin,
		URL:    srv.URL,
		APIKey: "jf-key",
		UserID: "u1",
	}
	if err := c.RefreshLibrary(context.Background(), src, "lib-anime-1"); err != nil {
		t.Fatalf("RefreshLibrary failed: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/Items/lib-anime-1/Refresh" || !strings.Contains(gotToken, `Token="jf-key"`) {
		t.Fatalf("unexpected request: method=%q path=%q token=%q", gotMethod, gotPath, gotToken)
	}
	if !strings.Contains(gotQuery, "Recursive=true") {
		t.Fatalf("expected Recursive=true in query, got %q", gotQuery)
	}

	prog, err := c.GetLibraryScanProgress(context.Background(), src, "lib-anime-1")
	if err != nil || !prog.Running || prog.Progress < 63 || prog.Progress > 64 {
		t.Fatalf("unexpected scan progress: %+v err=%v", prog, err)
	}

	// 普通非管理员账号应被拒绝扫描
	isAdmin = false
	if err := c.RefreshLibrary(context.Background(), src, "lib-anime-1"); err == nil {
		t.Fatal("expected error for non-admin account")
	}
}

func TestUploadLibraryPrimaryImage(t *testing.T) {
	var gotMethod, gotPath, gotContentType, gotBody, gotToken string
	isAdmin := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Users/u1":
			w.Header().Set("Content-Type", "application/json")
			if isAdmin {
				_, _ = w.Write([]byte(`{"Policy":{"IsAdministrator":true}}`))
			} else {
				_, _ = w.Write([]byte(`{"Policy":{"IsAdministrator":false}}`))
			}
		default:
			gotMethod = r.Method
			gotPath = r.URL.Path
			gotContentType = r.Header.Get("Content-Type")
			gotToken = r.Header.Get("X-Emby-Token")
			raw, _ := io.ReadAll(r.Body)
			gotBody = string(raw)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	c := NewClient(nil)
	src := model.MediaSource{
		Type:   model.SourceEmby,
		URL:    srv.URL,
		APIKey: "emby-admin-key",
		UserID: "u1",
	}
	sampleImg := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10}
	if err := c.UploadLibraryPrimaryImage(context.Background(), src, "lib-movie-1", sampleImg, "image/jpeg"); err != nil {
		t.Fatalf("UploadLibraryPrimaryImage failed: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/Items/lib-movie-1/Images/Primary" {
		t.Fatalf("unexpected request: method=%q path=%q", gotMethod, gotPath)
	}
	if gotContentType != "image/jpeg" || gotToken != "emby-admin-key" {
		t.Fatalf("unexpected headers: content-type=%q token=%q", gotContentType, gotToken)
	}
	wantBody := base64.StdEncoding.EncodeToString(sampleImg)
	if gotBody != wantBody {
		t.Fatalf("body = %q, want base64 %q", gotBody, wantBody)
	}

	// 普通非管理员账号应被拒绝更换封面
	isAdmin = false
	if err := c.UploadLibraryPrimaryImage(context.Background(), src, "lib-movie-1", sampleImg, "image/jpeg"); err == nil {
		t.Fatal("expected error for non-admin account")
	}
}

func TestRefreshItemForceAndEpisodeGroup(t *testing.T) {
	isAdmin := true
	var lastRefreshQuery string
	var savedItem map[string]any
	var appliedTMDB string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/Users/u1":
			if isAdmin {
				_, _ = w.Write([]byte(`{"Policy":{"IsAdministrator":true}}`))
			} else {
				_, _ = w.Write([]byte(`{"Policy":{"IsAdministrator":false}}`))
			}
		case r.URL.Path == "/Items/ep-1/Refresh" && r.Method == http.MethodPost:
			lastRefreshQuery = r.URL.RawQuery
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/Items/series-1/Refresh" && r.Method == http.MethodPost:
			lastRefreshQuery = r.URL.RawQuery
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/Items/RemoteSearch/Apply/series-1" && r.Method == http.MethodPost:
			var body struct {
				ProviderIds map[string]string `json:"ProviderIds"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			appliedTMDB = body.ProviderIds["Tmdb"]
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/Items/series-1/ExternalIdInfos":
			_, _ = w.Write([]byte(`[{"Name":"TheMovieDb Episode Group","Key":"TmdbEpisodeGroup","UrlFormatString":"https://www.themoviedb.org/episode_group/{0}"}]`))
		case r.URL.Path == "/Users/u1/Items/series-1" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"Id":"series-1","Name":"测试番剧","DisplayOrder":"dvd","ProviderIds":{"Tmdb":"12345","TmdbEpisodeGroup":"oldgrp"}}`))
		case r.URL.Path == "/Items/series-1" && r.Method == http.MethodPost:
			_ = json.NewDecoder(r.Body).Decode(&savedItem)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient(nil)
	src := model.MediaSource{
		Type:   model.SourceEmby,
		URL:    srv.URL,
		APIKey: "emby-key",
		UserID: "u1",
	}

	// 1. 单集强制刮削应带 Recursive=false & FullRefresh & ReplaceAllMetadata=true
	if err := c.RefreshItem(context.Background(), src, "ep-1", false, true); err != nil {
		t.Fatalf("RefreshItem(force) failed: %v", err)
	}
	if !strings.Contains(lastRefreshQuery, "Recursive=false") ||
		!strings.Contains(lastRefreshQuery, "MetadataRefreshMode=FullRefresh") ||
		!strings.Contains(lastRefreshQuery, "ReplaceAllMetadata=true") {
		t.Fatalf("unexpected force refresh query: %q", lastRefreshQuery)
	}

	// 2. 更改匹配 TMDB
	if err := c.RematchItem(context.Background(), src, "series-1", model.MediaSeries, 99887, "测试番剧", 2025); err != nil {
		t.Fatalf("RematchItem failed: %v", err)
	}
	if appliedTMDB != "99887" {
		t.Fatalf("appliedTMDB = %q, want 99887", appliedTMDB)
	}

	// 3. 神医助手剧集组探测与写入
	info, err := c.GetEpisodeGroupInfo(context.Background(), src, "series-1")
	if err != nil {
		t.Fatalf("GetEpisodeGroupInfo failed: %v", err)
	}
	if !info.Supported || info.ProviderKey != "TmdbEpisodeGroup" || info.CurrentGroupID != "oldgrp" || info.TMDBID != 12345 {
		t.Fatalf("unexpected episode group info: %+v", info)
	}
	if err := c.SetEpisodeGroup(context.Background(), src, "series-1", "5eb730dfca7ec6001f7beb51"); err != nil {
		t.Fatalf("SetEpisodeGroup failed: %v", err)
	}
	pids, _ := savedItem["ProviderIds"].(map[string]any)
	if pids["TmdbEpisodeGroup"] != "5eb730dfca7ec6001f7beb51" {
		t.Fatalf("saved ProviderIds = %+v", pids)
	}
	if savedItem["DisplayOrder"] != "" {
		t.Fatalf("expected DisplayOrder reset to empty, got %v", savedItem["DisplayOrder"])
	}

	// 4. 非管理员账号全部拒绝
	isAdmin = false
	if err := c.RefreshItem(context.Background(), src, "ep-1", false, true); err == nil {
		t.Fatal("expected error for non-admin RefreshItem")
	}
	if err := c.RematchItem(context.Background(), src, "series-1", model.MediaSeries, 99887, "测试番剧", 2025); err == nil {
		t.Fatal("expected error for non-admin RematchItem")
	}
	if err := c.SetEpisodeGroup(context.Background(), src, "series-1", "5eb730dfca7ec6001f7beb51"); err == nil {
		t.Fatal("expected error for non-admin SetEpisodeGroup")
	}
}

func TestDetectEmbyVideoSpecs(t *testing.T) {
	cases := []struct {
		name        string
		msName      string
		msPath      string
		msBitrate   int64
		streams     []embyMediaStream
		wantRes     string
		wantCodec   string
		wantRange   string
		wantBitrate int64
	}{
		{
			name:      "4K 杜比视界 + 容器总码率",
			msName:    "Dune.2160p.DV.mkv",
			msBitrate: 32500000,
			streams: []embyMediaStream{
				{Type: "Video", Width: 3840, Height: 1600, Codec: "hevc", ExtendedVideoType: "DolbyVision", VideoRange: "HDR"},
			},
			wantRes:     "4K",
			wantCodec:   "HEVC",
			wantRange:   "DV",
			wantBitrate: 32500000,
		},
		{
			name:      "4K HDR10+ + 视频流码率回退",
			msName:    "Movie.2160p.HDR10Plus.mkv",
			msBitrate: 0,
			streams: []embyMediaStream{
				{Type: "Video", Width: 3840, Height: 2160, Codec: "hevc", VideoRangeType: "HDR10Plus", BitRate: 24800000},
			},
			wantRes:     "4K",
			wantCodec:   "HEVC",
			wantRange:   "HDR10+",
			wantBitrate: 24800000,
		},
		{
			name:      "4K HDR Vivid 文件名兜底识别",
			msName:    "流浪地球2.2160p.HDR.Vivid.mkv",
			msBitrate: 18600000,
			streams: []embyMediaStream{
				{Type: "Video", Width: 3840, Height: 2160, Codec: "hevc", VideoRange: "HDR", ColorTransfer: "smpte2084"},
			},
			wantRes:     "4K",
			wantCodec:   "HEVC",
			wantRange:   "HDR Vivid",
			wantBitrate: 18600000,
		},
		{
			name:      "1080P SDR",
			msName:    "Anime.1080p.mkv",
			msBitrate: 8400000,
			streams: []embyMediaStream{
				{Type: "Video", Width: 1920, Height: 1080, Codec: "h264", VideoRange: "SDR"},
			},
			wantRes:     "1080P",
			wantCodec:   "H.264",
			wantRange:   "SDR",
			wantBitrate: 8400000,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, _, _, codec, vr, br := detectEmbyVideoSpecs(tc.msName, tc.msPath, tc.msBitrate, tc.streams)
			if res != tc.wantRes || codec != tc.wantCodec || vr != tc.wantRange || br != tc.wantBitrate {
				t.Fatalf("got (%q,%q,%q,%d), want (%q,%q,%q,%d)", res, codec, vr, br, tc.wantRes, tc.wantCodec, tc.wantRange, tc.wantBitrate)
			}
		})
	}
}

func TestListRandomShelfItemsUsesBatchLimitAndCurrentFilters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("SortBy") != "Random" || q.Get("Limit") != "20" || q.Get("StartIndex") != "0" ||
			q.Get("ParentId") != "library" || q.Get("Genres") != "动画" || q.Get("Years") != "2026" ||
			q.Get("Filters") != "IsUnplayed" {
			http.Error(w, "unexpected random query", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"Items":[{"Id":"first","Type":"Series"},{"Id":"second","Type":"Movie"}]}`)
	}))
	defer srv.Close()
	src := model.MediaSource{URL: srv.URL, Type: model.SourceEmby, UserID: "u", Token: "token"}
	items, err := NewClient(nil).ListRandomShelfItems(context.Background(), src, "library", model.ShelfFilter{
		Genre: "动画", Year: 2026, Played: "unwatched",
	}, 20)
	if err != nil || len(items) != 2 || items[0].ID != "first" || items[1].ID != "second" {
		t.Fatalf("unexpected random result: %+v, %v", items, err)
	}
}

func TestFindMatchingWorksByIDRejectsConflictingAndMissingIDs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("AnyProviderIdEquals") != "tmdb.10,bangumi.20,bgm.20" || q.Get("Limit") != "12" || q.Get("IncludeItemTypes") != "Series" {
			http.Error(w, "unexpected external ID query", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"Items":[
			{"Id":"other-title","Name":"Different title","Type":"Series","ProviderIds":{"Tmdb":"10","Bangumi":"20"}},
			{"Id":"conflict","Name":"Title","Type":"Series","ProviderIds":{"Tmdb":"10","Bangumi":"21"}},
			{"Id":"no-id","Name":"Title","Type":"Series","ProductionYear":2026}
		]}`)
	}))
	defer srv.Close()
	src := model.MediaSource{Type: model.SourceEmby, URL: srv.URL, UserID: "u", Token: "token"}
	items, err := NewClient(nil).FindMatchingWorksByID(context.Background(), src, model.WorkIdentity{
		MediaType: model.MediaSeries, Title: "Title", Year: 2026, TMDBID: 10, BangumiID: 20,
	}, 12)
	if err != nil || len(items) != 1 || items[0].ID != "other-title" {
		t.Fatalf("unexpected external ID matches: %+v, %v", items, err)
	}
}

// TestListHistoryKeepsEpisodes verifies that played history starts before resume returns, with episode-level deduplication.
func TestListHistoryKeepsEpisodes(t *testing.T) {
	playedRequested := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		episode := func(id string) map[string]any {
			return map[string]any{"Id": id, "Name": id, "Type": "Episode", "SeriesId": "show", "SeriesName": "Show"}
		}
		var items []map[string]any
		switch r.URL.Path {
		case "/Users/user/Items/Resume":
			select {
			case <-playedRequested:
			case <-r.Context().Done():
				return
			}
			items = []map[string]any{episode("ep-1")}
		case "/Users/user/Items":
			close(playedRequested)
			items = []map[string]any{episode("ep-1"), episode("ep-2")}
		default:
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Items": items})
	}))
	defer srv.Close()
	src := model.MediaSource{ID: "source", Type: model.SourceEmby, URL: srv.URL, UserID: "user", Token: "token"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	items, err := NewClient(nil).ListHistory(ctx, src, 10)
	if err != nil || len(items) != 2 || items[0].EpisodeID != "ep-1" || items[1].EpisodeID != "ep-2" {
		t.Fatalf("unexpected episode history: %+v, err=%v", items, err)
	}
}

// TestListShelvesPublishesBeforeMetadata verifies preview delivery before policy and total count are ready.
func TestListShelvesPublishesBeforeMetadata(t *testing.T) {
	published := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Users/user/Views":
			_, _ = io.WriteString(w, `{"Items":[{"Id":"library","Name":"Movies","CollectionType":"movies"}]}`)
		case "/Users/user/Items/Latest":
			_, _ = io.WriteString(w, `[{"Id":"movie","Type":"Movie","Name":"Movie"}]`)
		case "/Users/user", "/Users/user/Items":
			select {
			case <-published:
			case <-r.Context().Done():
				return
			}
			if r.URL.Path == "/Users/user" {
				_, _ = io.WriteString(w, `{"Policy":{"IsAdministrator":true}}`)
			} else {
				_, _ = io.WriteString(w, `{"TotalRecordCount":120}`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	src := model.MediaSource{ID: "source", Type: model.SourceEmby, URL: server.URL, UserID: "user", Token: "token"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var preview []model.MediaShelf
	shelves, err := NewClient(nil).ListShelvesWithPreview(ctx, src, 1, func(items []model.MediaShelf) {
		preview = items
		close(published)
	})
	if len(preview) != 1 || len(preview[0].Items) != 1 || preview[0].Items[0].ID != "movie" {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	if err != nil || len(shelves) != 1 || !shelves[0].CanScan || shelves[0].TotalCount != 120 {
		t.Fatalf("unexpected final result: %+v, %v", shelves, err)
	}
}

// TestWorkCollectionValidatesMembership guards the bounded fallback on an older server.
func TestWorkCollectionValidatesMembership(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Items/current/Collections" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path != "/Users/user/Items" {
			t.Errorf("unexpected collection endpoint: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		query := r.URL.Query()
		var items []map[string]any
		switch query.Get("ParentId") {
		case "":
			if query.Get("Limit") != "6" || query.Get("SearchTerm") != "Movie" {
				t.Errorf("unbounded BoxSet lookup: %s", r.URL.RawQuery)
			}
			items = []map[string]any{
				{"Id": "unrelated", "Name": "Movie lookalikes", "Type": "BoxSet"},
				{"Id": "confirmed", "Name": "Movie series", "Type": "BoxSet"},
			}
		case "unrelated":
			items = []map[string]any{
				{"Id": "wrong-1", "Name": "Movie", "Type": "Movie"},
				{"Id": "wrong-2", "Name": "Movie II", "Type": "Movie"},
			}
		case "confirmed":
			items = []map[string]any{
				{"Id": "current", "Name": "Movie", "Type": "Movie"},
				{"Id": "sequel", "Name": "Movie II", "Type": "Movie"},
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Items": items, "TotalRecordCount": len(items)})
	}))
	defer srv.Close()
	src := model.MediaSource{ID: "source", Type: model.SourceEmby, URL: srv.URL, UserID: "user", Token: "token"}
	name, items, err := NewClient(nil).ListWorkCollection(context.Background(), src, model.MediaItem{ID: "current", Title: "Movie"}, 25)
	if err != nil || name != "Movie series" || len(items) != 2 || items[1].ID != "sequel" {
		t.Fatalf("unexpected collection: %q, %+v, %v", name, items, err)
	}
}

// TestCollectionsAreScoped verifies BoxSets and children even when the server prioritizes Ids over ParentId.
func TestCollectionsAreScoped(t *testing.T) {
	movie := func(id, parent string) map[string]any {
		return map[string]any{"Id": id, "Name": id, "Type": "Movie", "ParentId": parent}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var items []map[string]any
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/Items/nested/Ancestors":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"Id": "main", "Type": "CollectionFolder"}})
			return
		case r.URL.Path == "/Items/foreign/Ancestors":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"Id": "other", "Type": "CollectionFolder"}})
			return
		case r.URL.Path != "/Users/user/Items" && (r.URL.Path != "/Items" || q.Get("userId") != "user"):
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		case q.Get("IncludeItemTypes") == "BoxSet":
			items = []map[string]any{
				{"Id": "mixed", "Name": "Mixed collection", "Type": "BoxSet"},
				{"Id": "unrelated", "Name": "Foreign collection", "Type": "BoxSet"},
			}
		case q.Get("ParentId") == "mixed":
			items = []map[string]any{movie("one", "main"), movie("two", "nested"), movie("not-here", "foreign")}
		case q.Get("ParentId") == "unrelated":
			items = []map[string]any{movie("not-here", "foreign")}
		case q.Get("ParentId") == "main" && q.Get("Ids") != "":
			for _, id := range strings.Split(q.Get("Ids"), ",") {
				switch id {
				case "one":
					items = append(items, movie(id, "main"))
				case "two":
					items = append(items, movie(id, "nested"))
				case "not-here":
					items = append(items, movie(id, "foreign"))
				}
			}
		default:
			t.Errorf("unsafe collection request: %s", r.URL.RawQuery)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Items": items, "TotalRecordCount": len(items)})
	}))
	defer srv.Close()
	for _, sourceType := range []string{model.SourceEmby, model.SourceJellyfin} {
		t.Run(sourceType, func(t *testing.T) {
			client := NewClient(nil)
			src := model.MediaSource{ID: "source", Type: sourceType, URL: srv.URL, UserID: "user", Token: "token"}
			directory, err := client.ListCollections(context.Background(), src, "main", "", 0)
			if err != nil || len(directory.Entries) != 1 || directory.Entries[0].ID != "mixed" || directory.Entries[0].ItemCount != 2 {
				t.Fatalf("unexpected directory: %+v, %v", directory, err)
			}
			page, err := client.ListScopedCollectionPage(context.Background(), src, "main", "mixed", "", 0)
			if err != nil || len(page.Items) != 2 || page.Items[1].ID != "two" || page.Items[1].LibraryID != "main" {
				t.Fatalf("unexpected members: %+v, %v", page, err)
			}
		})
	}
}

func TestJellyfinShelfTitlePrefixesAndOffsets(t *testing.T) {
	// 构造跨分页（>50 条）的模拟媒体库：3 条 '#'（数字开头）、60 条 'A'、12 条 'M'、5 条 'Z'，其余字母为空。
	var titles []string
	for i := 0; i < 3; i++ {
		titles = append(titles, fmt.Sprintf("86-%02d", i))
	}
	for i := 0; i < 60; i++ {
		titles = append(titles, fmt.Sprintf("Alpha-%02d", i))
	}
	for i := 0; i < 12; i++ {
		titles = append(titles, fmt.Sprintf("Mono-%02d", i))
	}
	for i := 0; i < 5; i++ {
		titles = append(titles, fmt.Sprintf("Zeta-%02d", i))
	}

	var emptyReqCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Items/Prefixes" {
			// Jellyfin 12.2.0 实测此路径会返回 400
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`The value 'Prefixes' is not valid.`))
			return
		}
		if r.URL.Path != "/Items" || r.URL.Query().Get("userId") != "u1" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		q := r.URL.Query()
		if q.Get("ParentId") == "empty-lib" {
			emptyReqCount++
			_ = json.NewEncoder(w).Encode(map[string]any{"Items": []any{}, "TotalRecordCount": 0})
			return
		}
		lessThan := strings.ToUpper(q.Get("NameLessThan"))
		startsWithOrGreater := strings.ToUpper(q.Get("NameStartsWithOrGreater"))
		matched := 0
		for _, title := range titles {
			upper := strings.ToUpper(title)
			if lessThan != "" && !(upper < lessThan) {
				continue
			}
			if startsWithOrGreater != "" && !(upper >= startsWithOrGreater) {
				continue
			}
			matched++
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Items": []any{}, "TotalRecordCount": matched})
	}))
	defer srv.Close()

	cli := NewClient(nil)
	src := model.MediaSource{ID: "jf", Type: model.SourceJellyfin, URL: srv.URL, UserID: "u1", Token: "tok"}
	ctx := context.Background()

	// 升序：只返回实际存在的前缀，跳过空首字母
	ascPrefixes, err := cli.ListShelfTitlePrefixes(ctx, src, "anime", true)
	if err != nil {
		t.Fatalf("ListShelfTitlePrefixes asc failed: %v", err)
	}
	wantAsc := []string{"#", "A", "M", "Z"}
	if strings.Join(ascPrefixes, ",") != strings.Join(wantAsc, ",") {
		t.Fatalf("asc prefixes = %v, want %v", ascPrefixes, wantAsc)
	}

	// 降序：与升序严格逆序
	descPrefixes, err := cli.ListShelfTitlePrefixes(ctx, src, "anime", false)
	if err != nil {
		t.Fatalf("ListShelfTitlePrefixes desc failed: %v", err)
	}
	wantDesc := []string{"Z", "M", "A", "#"}
	if strings.Join(descPrefixes, ",") != strings.Join(wantDesc, ",") {
		t.Fatalf("desc prefixes = %v, want %v", descPrefixes, wantDesc)
	}

	// 升序偏移：# -> 0, A -> 3, M -> 63（跨 50 条分页）, Z -> 75
	for _, tc := range []struct {
		prefix string
		asc    bool
		want   int
	}{
		{"#", true, 0},
		{"A", true, 3},
		{"M", true, 63},
		{"Z", true, 75},
		// 降序偏移：Z -> 0, M -> 5, A -> 17, # -> 77
		{"Z", false, 0},
		{"M", false, 5},
		{"A", false, 17},
		{"#", false, 77},
	} {
		got, err := cli.GetShelfTitleOffset(ctx, src, "anime", tc.prefix, tc.asc)
		if err != nil || got != tc.want {
			t.Fatalf("GetShelfTitleOffset(%q, asc=%v) = (%d, %v), want (%d, nil)", tc.prefix, tc.asc, got, err, tc.want)
		}
	}

	// 空媒体库应提前返回且不发起 26 次字母边界请求
	emptyPrefixes, err := cli.ListShelfTitlePrefixes(ctx, src, "empty-lib", true)
	if err != nil || len(emptyPrefixes) != 0 {
		t.Fatalf("empty lib prefixes = (%v, %v), want ([], nil)", emptyPrefixes, err)
	}
	if emptyReqCount != 1 {
		t.Fatalf("empty lib should only issue 1 total count request, got %d", emptyReqCount)
	}
}

func TestEmbyShelfTitlePrefixesUnchanged(t *testing.T) {
	var hitPrefixes bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Items/Prefixes" {
			hitPrefixes = true
			_ = json.NewEncoder(w).Encode([]map[string]string{{"Name": "#"}, {"Name": "A"}, {"Name": "C"}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	cli := NewClient(nil)
	src := model.MediaSource{ID: "emby", Type: model.SourceEmby, URL: srv.URL, UserID: "u1", Token: "tok"}
	got, err := cli.ListShelfTitlePrefixes(context.Background(), src, "anime", true)
	if err != nil || !hitPrefixes {
		t.Fatalf("Emby should keep using /Items/Prefixes, got (%v, %v, hit=%v)", got, err, hitPrefixes)
	}
	if strings.Join(got, ",") != "#,A,C" {
		t.Fatalf("emby prefixes = %v, want [#, A, C]", got)
	}
}
