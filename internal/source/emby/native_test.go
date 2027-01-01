package emby

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestNativeBrowse 验证识别一次后，重建客户端依旧能使用聚合首页、分季加载和逐次观看记录。
func TestNativeBrowse(t *testing.T) {
	var probes atomic.Int32
	var deleted atomic.Bool
	const capabilities = `{"ProductName":"AniKinoServer","ProductVersion":"1.0","ProtocolVersion":1,"ServerId":"ak","UserId":"me","IsAdministrator":true,"Features":{"WatchHistory":true,"SeasonOutline":true,"HomeShelves":true,"Unknown":true}}`
	const ep1 = `{"Type":"Episode","Id":"one","SeriesId":"series","ParentIndexNumber":0,"IndexNumber":1.5,"Overview":"Special"}`
	const ep2 = `{"Type":"Episode","Id":"two","SeriesId":"series","ParentIndexNumber":2,"IndexNumber":1,"Overview":"Next"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "token" || r.Header.Get("X-AniKino-Image-Tags") != "version" {
			t.Error("missing login or version header")
		}
		switch r.URL.Path {
		case "/AniKino/Capabilities":
			probes.Add(1)
			fmt.Fprint(w, capabilities)
		case "/AniKino/Home/Shelves":
			fmt.Fprint(w, `[{"view":{"Id":"tv","Name":"番剧","CollectionType":"tvshows","ImageTags":{"Primary":"cover-v1"}},"items":[{"Id":"series","Name":"Show","Type":"Series","LibraryId":"tv"}],"total":57}]`)
		case "/Users/me/Items/series":
			fmt.Fprint(w, `{"Id":"series","Type":"Series","Name":"Show"}`)
		case "/AniKino/Series/series/Episodes":
			if r.URL.Query().Get("Outline") == "true" {
				fmt.Fprintf(w, `{"Items":[%s],"Queue":[%s,%s],"NextUpId":"two","Total":2}`, ep2, ep1, ep2)
			} else if r.URL.Query().Get("Season") == "0" {
				fmt.Fprintf(w, `{"Items":[%s]}`, ep1)
			} else {
				t.Error("wrong season")
			}
		case "/AniKino/WatchHistory":
			offset, _ := strconv.Atoi(r.URL.Query().Get("StartIndex"))
			count, _ := strconv.Atoi(r.URL.Query().Get("Limit"))
			if count > 100 {
				t.Error("overlarge page")
			}
			var items []map[string]any
			for i := offset; i < min(101, offset+count); i++ {
				items = append(items, map[string]any{"Id": fmt.Sprint(i), "WatchedAt": "2026-03-04T22:33:44Z", "PositionTicks": int64(i) * 10000000, "Completed": i == 0, "Item": json.RawMessage(ep2)})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"Items": items, "TotalRecordCount": 101})
		case "/AniKino/WatchHistory/100":
			deleted.Store(r.Method == http.MethodDelete)
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	src := model.MediaSource{ID: "source", Type: model.SourceEmby, URL: srv.URL, UserID: "me", Token: "token"}
	ctx := t.Context()
	NewClient(nil).DetectNative(ctx, &src)
	if src.Extra["aniKinoServerId"] != "ak" || src.Extra["aniKinoFeatures"] != "HomeShelves,SeasonOutline,WatchHistory" {
		t.Fatal("未正确保存服务器标识和支持的功能")
	}
	// 浏览时使用另一个客户端，不依赖添加时的内存状态。
	c := NewClient(nil)
	sh, err := c.ListShelvesWithPreview(ctx, src, 24, nil)
	if err != nil || len(sh) != 1 || sh[0].TotalCount != 57 || !sh[0].CanScan || !strings.Contains(sh[0].CoverURL, "tag=cover-v1") || sh[0].Items[0].LibraryID != "tv" {
		t.Fatalf("shelves: %v %v", sh, err)
	}
	detail, err := c.GetPlayOverview(ctx, src, "series")
	if err != nil || len(detail.Episodes) != 2 || !detail.Episodes[0].OutlineOnly || detail.Episodes[1].OutlineOnly || detail.LastEpisodeID != "two" || !detail.Episodes[1].MediaPending {
		t.Fatalf("outline: %+v %v", detail, err)
	}
	season, err := c.NativeSeason(ctx, src, "series", 0)
	if err != nil || len(season) != 1 || season[0].Episode != 1.5 || season[0].Overview != "Special" {
		t.Fatalf("season: %+v %v", season, err)
	}
	history, err := c.ListHistory(ctx, src, 101)
	if err != nil || len(history) != 101 || !history[0].Completed || history[100].PositionSec != 100 || history[100].HistoryID != "anikino:source:100" {
		t.Fatalf("history: %d %v", len(history), err)
	}
	if err = c.DeleteNativeEntry(ctx, src, "100"); err != nil || !deleted.Load() || probes.Load() != 1 {
		t.Fatalf("delete: %v probes=%d", err, probes.Load())
	}
}

// TestResumeNegotiation 已协商时只取一次合并结果，其余服务独立请求下一集并按剧去重。
func TestResumeNegotiation(t *testing.T) {
	for _, merged := range []bool{false, true} {
		t.Run(strconv.FormatBool(merged), func(t *testing.T) {
			var resumes, next atomic.Int32
			const episode = `{"Type":"Episode","Id":"one","SeriesId":"series","Name":"one"}`
			const movie = `{"Type":"Movie","Id":"movie","Name":"movie"}`
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/AniKino/Capabilities":
					fmt.Fprintf(w, `{"ProductName":"AniKinoServer","ProtocolVersion":1,"ServerId":"ak","UserId":"me","Features":{"MergedResume":%t}}`, merged)
				case "/Users/me/Items/Resume":
					resumes.Add(1)
					if r.URL.Query().Get("IncludeNextUp") != strconv.FormatBool(merged) {
						t.Errorf("unexpected resume flags: %s", r.URL.RawQuery)
					}
					if merged {
						fmt.Fprintf(w, `{"Items":[%s,%s]}`, episode, movie)
					} else {
						fmt.Fprintf(w, `{"Items":[%s]}`, episode)
					}
				case "/Shows/NextUp":
					next.Add(1)
					fmt.Fprintf(w, `{"Items":[%s,%s]}`, episode, movie)
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
				}
			}))
			defer srv.Close()
			src := model.MediaSource{ID: "source", Type: model.SourceEmby, URL: srv.URL, UserID: "me", Token: "token"}
			c := NewClient(nil)
			c.DetectNative(t.Context(), &src)
			items, err := c.ListResume(t.Context(), src, 2)
			if err != nil || len(items) != 2 || items[0].EpisodeID != "one" || items[1].EpisodeID != "movie" {
				t.Fatalf("resume: %+v %v", items, err)
			}
			if resumes.Load() != 1 || (merged && next.Load() != 0) || (!merged && next.Load() != 1) {
				t.Fatalf("resume=%d next=%d", resumes.Load(), next.Load())
			}
		})
	}
}
