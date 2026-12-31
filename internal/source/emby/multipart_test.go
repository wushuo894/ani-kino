package emby

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestMovieParts 电影主卷与后续分卷的顺序、时长、流地址和进度上报应相互独立。
func TestMovieParts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Items/movie":
			io.WriteString(w, `{"Id":"movie","Type":"Movie","Name":"电影","PartCount":3,"RunTimeTicks":1000000000,"MediaSources":[{"Id":"ms1","RunTimeTicks":900000000}],"UserData":{"Played":true}}`)
		case "/Videos/movie/AdditionalParts":
			if r.URL.Query().Get("userId") != "u" {
				t.Error("缺少用户 ID")
			}
			io.WriteString(w, `{"Items":[
				{"Id":"movie"},{"Id":"cd3","PartNumber":3,"MediaSources":[{"Id":"ms3"}]},
				{"Id":"cd2","PartNumber":2,"Name":"CD2","Path":"movie-cd2.mkv"},{"Id":"cd2"}]}`)
		case "/Items/cd2":
			io.WriteString(w, `{"Id":"cd2","RunTimeTicks":2000000000,"MediaSources":[{"Id":"ms2","Path":"movie-cd2.mkv"}],"UserData":{"PlaybackPositionTicks":450000000}}`)
		case "/Sessions/Playing":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["ItemId"] != "cd2" || body["MediaSourceId"] != "ms2" {
				t.Errorf("上报到错误的文件：%v, %v", body, err)
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("意外请求：%s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	src := model.MediaSource{ID: "j", Type: model.SourceJellyfin, URL: srv.URL, UserID: "u", Token: "t"}
	c := NewClient(nil)
	detail, err := c.GetPlayDetail(t.Context(), src, "movie")
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Episodes) != 3 || detail.Item.EpisodeCount != 1 || detail.LastEpisodeID != "cd2" || detail.LastPosition != 45 {
		t.Fatalf("分卷数量或续播位置错误：%+v", detail)
	}
	for i, id := range []string{"movie", "cd2", "cd3"} {
		part := detail.Episodes[i]
		if part.ID != id || part.PartGroupID != "movie" || part.PartCount != 3 || part.PartIndex != i+1 || part.ItemID != "movie" {
			t.Fatalf("第 %d 卷错误：%+v", i+1, part)
		}
	}
	if first := detail.Episodes[0]; first.DurationSec != 90 || first.EpisodeTitle != "第 1/3 卷" {
		t.Fatalf("首卷时长或标题错误：%+v", first)
	}
	second := detail.Episodes[1]
	if second.DurationSec != 200 || !strings.Contains(second.StreamURL, "/Videos/cd2/stream?") || !strings.Contains(second.StreamURL, "MediaSourceId=ms2") {
		t.Fatalf("第二卷使用了错误的播放信息：%+v", second)
	}
	if err := c.ReportPlaybackStart(t.Context(), src, PlaybackTarget(second.ID, second.EmbyMediaSourceID), "session", 45); err != nil {
		t.Fatal(err)
	}
}

// TestSeriesVersionParts 同集的两个版本各走自己的分卷，后续普通集不发补充请求。
func TestSeriesVersionParts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Users/u/Items/show":
			io.WriteString(w, `{"Id":"show","Type":"Series","Name":"S"}`)
		case "/Shows/show/Episodes":
			io.WriteString(w, `{"Items":[
				{"Id":"a","Type":"Episode","ParentIndexNumber":2,"IndexNumber":4,"PartCount":2,"UserData":{"Played":true},"MediaSources":[{"Id":"media-a"},{"Id":"media-b","ItemId":"b"}]},
				{"Id":"next","Type":"Episode","ParentIndexNumber":2,"IndexNumber":5,"PartCount":1}]}`)
		case "/Videos/a/AdditionalParts":
			io.WriteString(w, `{"Items":[{"Id":"a2","MediaSources":[{"Id":"a2"}]}]}`)
		case "/Videos/b/AdditionalParts":
			io.WriteString(w, `{"Items":[{"Id":"b2","MediaSources":[{"Id":"media-b2"}]}]}`)
		case "/Users/u/Items/b":
			io.WriteString(w, `{"Id":"b","RunTimeTicks":500000000}`)
		default:
			t.Errorf("意外请求：%s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	src := model.MediaSource{ID: "e", Type: model.SourceEmby, URL: srv.URL, UserID: "u", Token: "t"}
	detail, err := NewClient(nil).GetPlayDetail(t.Context(), src, "show")
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Episodes) != 5 || detail.LastEpisodeID != "a2" || detail.Item.EpisodeCount != 2 {
		t.Fatalf("分集或续播不正确：%+v", detail)
	}
	for i, id := range []string{"a", "a2", "b", "b2", "next"} {
		part := detail.Episodes[i]
		if part.ID != id || part.ItemID != "show" || part.Season != 2 || (i < 4 && (part.Episode != 4 || part.PartGroupID != id[:1])) {
			t.Fatalf("版本或集号不正确：%+v", part)
		}
	}
	if b := detail.Episodes[2]; b.Played || b.DurationSec != 50 || !strings.Contains(b.StreamURL, "/Videos/b/stream?") {
		t.Fatalf("备用版本错误复用主版本：%+v", b)
	}

	// 浏览时只提前展开有进度的版本，选中备用版本后再补齐其专属队列。
	overview, err := NewClient(nil).GetPlayOverview(t.Context(), src, "show")
	if err != nil {
		t.Fatal(err)
	}
	if len(overview.Episodes) != 4 || overview.LastEpisodeID != "a2" || overview.PartIndex == nil {
		t.Fatalf("按需加载后未保留续播位置，集数 %d，目标 %s", len(overview.Episodes), overview.LastEpisodeID)
	}
	if b := overview.Episodes[2]; b.ID != "b" || b.EmbyMediaSourceID != "media-b" || b.PartGroupID != "" || b.Played || !strings.Contains(b.StreamURL, "/Videos/b/stream?") {
		t.Fatal("备用版本首卷未正确指向自身")
	}
	root, parts := overview.PartIndex.Resolve("b")
	if root != "b" || len(parts) != 2 || parts[0].DurationSec != 50 || parts[1].ID != "b2" {
		t.Fatalf("按需选择备用版本失败，首卷 %s，卷数 %d", root, len(parts))
	}
}

// TestPartFallback 接口不可用或未声明多分卷时保留原始播放条目。
func TestPartFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Videos/empty/AdditionalParts":
			io.WriteString(w, `{"Items":[]}`)
		case "/Videos/failed/AdditionalParts":
			http.Error(w, "unavailable", http.StatusNotFound)
		default:
			t.Errorf("普通文件不应探测分卷：%s", r.URL.Path)
		}
	}))
	defer srv.Close()
	src := model.MediaSource{Type: model.SourceJellyfin, URL: srv.URL, UserID: "u", Token: "t"}
	items := []embyItem{{ID: "empty", PartCount: 2}, {ID: "failed", PartCount: 3}, {ID: "ordinary"}}
	eps := NewClient(nil).expandPlaybackItems(t.Context(), srv.Client(), src, "work", items)
	if len(eps) != len(items) {
		t.Fatalf("降级后播放列表不完整：%v", eps)
	}
	for i, ep := range eps {
		if ep.ID != items[i].ID || ep.PartIndex != 0 || ep.StreamURL == "" {
			t.Fatalf("降级失败：%+v", ep)
		}
	}
}
