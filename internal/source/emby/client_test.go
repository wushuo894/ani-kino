package emby

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestEmbyClient_AuthListAndDetail(t *testing.T) {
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
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Id":   "series-1",
				"Name": "葬送的芙莉莲",
				"Type": "Series",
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

	items, err := client.ListItems(context.Background(), src)
	if err != nil || len(items) != 1 || items[0].Title != "葬送的芙莉莲" {
		t.Fatalf("unexpected ListItems: err=%v items=%+v", err, items)
	}

	detail, err := client.GetPlayDetail(context.Background(), src, "series-1")
	if err != nil || len(detail.Episodes) != 2 {
		t.Fatalf("expected 2 multi-version episodes, got err=%v count=%d", err, len(detail.Episodes))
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
			gotToken = r.Header.Get("X-Emby-Token")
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
	if gotMethod != http.MethodPost || gotPath != "/Items/lib-anime-1/Refresh" || gotToken != "jf-key" {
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
