package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/source"
	"github.com/wushuo894/ani-kino/internal/source/emby"
	"github.com/wushuo894/ani-kino/internal/source/plex"
)

// TestDetailRecommendations verifies early same-source results, strict cross-source identity and hidden source filtering.
func TestDetailRecommendations(t *testing.T) {
	work := func(id, title, tmdb string) map[string]any {
		return map[string]any{"Id": id, "Name": title, "Type": "Series", "ProductionYear": 2024,
			"ProviderIds": map[string]string{"Tmdb": tmdb}}
	}
	writeItems := func(w http.ResponseWriter, items ...map[string]any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"Items": items, "TotalRecordCount": len(items)})
	}
	var sameCalls, crossCalls, hiddenCalls atomic.Int32
	current := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Items/current/Similar":
			sameCalls.Add(1)
			writeItems(w, work("current", "Current", "1"), work("series", "Sequel", "2"), work("similar", "Similar", "3"))
		case "/Items/current/Collections":
			writeItems(w, map[string]any{"Id": "box", "Name": "The series", "Type": "BoxSet"})
		case "/Users/user/Items":
			if r.URL.Query().Get("ParentId") != "box" {
				t.Errorf("unexpected current source query %s", r.URL.RawQuery)
			}
			writeItems(w, work("series", "Sequel", "2"), work("current", "Current", "1"))
		default:
			t.Errorf("unexpected detail request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer current.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		crossCalls.Add(1)
		switch r.URL.Path {
		case "/Users/user/Items":
			switch r.URL.Query().Get("AnyProviderIdEquals") {
			case "tmdb.1":
				writeItems(w, work("copy", "Localized title", "1"))
			case "tmdb.3":
				writeItems(w, work("similar-copy", "Different title", "3"))
			default:
				writeItems(w)
			}
		case "/Items/copy/Similar":
			writeItems(w, work("new", "New recommendation", "4"), work("similar-copy", "Different title", "3"))
		default:
			t.Errorf("unexpected unverified native recommendation request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer other.Close()
	hidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hiddenCalls.Add(1)
		http.NotFound(w, r)
	}))
	defer hidden.Close()

	app := openLineTestApp(t)
	db := app.store
	for _, src := range []model.MediaSource{
		{ID: "current", Type: model.SourceEmby, URL: current.URL, UserID: "user", Token: "token"},
		{ID: "other", Type: model.SourceEmby, URL: other.URL, UserID: "user", Token: "token"},
		{ID: "hidden", Type: model.SourceEmby, URL: hidden.URL, UserID: "user", Token: "token", Hidden: true},
	} {
		if err := db.SaveSource(src); err != nil {
			t.Fatal(err)
		}
	}
	root := model.MediaItem{ID: "current", SourceID: "current", SourceType: model.SourceEmby,
		MediaType: model.MediaSeries, Title: "Current", Year: 2024, TMDBID: 1}
	app.emby = emby.NewClient(nil)
	app.registry = source.NewRegistry()
	app.detailCache = map[string]playDetailCacheEntry{
		playDetailCacheKey(root.SourceID, root.ID): {detail: model.PlayDetail{Item: root}},
	}
	base, err := app.GetRelatedItems("current", "current", false)
	if err != nil || len(base.CollectionItems) != 1 || base.CollectionItems[0].ID != "series" ||
		len(base.SimilarItems) != 1 || base.SimilarItems[0].ID != "similar" || crossCalls.Load() != 0 {
		t.Fatalf("unexpected same-source recommendations: %+v, %v", base, err)
	}

	expanded, err := app.GetExpandedRelatedItems("current", "current", true)
	if err != nil || len(expanded.SimilarItems) != 3 || expanded.SimilarItems[0].ID != "similar" ||
		expanded.SimilarItems[1].ID != "similar-copy" || expanded.SimilarItems[2].ID != "new" {
		t.Fatalf("unexpected expanded recommendations: %+v, %v", expanded, err)
	}
	if hiddenCalls.Load() != 0 || sameCalls.Load() != 1 {
		t.Fatalf("unexpected hidden or repeated request: hidden=%d current=%d", hiddenCalls.Load(), sameCalls.Load())
	}

	// 推荐缓存保持原始结果，改变媒体库显隐后直接按新设置过滤。
	app.itemLibCache = map[string]string{
		"current:series": "shows", "current:similar": "shows",
		"other:similar-copy": "shows", "other:new": "excluded",
	}
	cfg := model.DefaultSettings()
	cfg.RelatedHiddenShelves = []string{"other:excluded"}
	if err := db.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	filtered, err := app.GetExpandedRelatedItems("current", "current", true)
	if err != nil || len(filtered.CollectionItems) != 1 || len(filtered.SimilarItems) != 2 {
		t.Fatalf("unexpected shelf-filtered recommendations: %+v, %v", filtered, err)
	}
	cfg.RelatedHiddenShelves = nil
	if err := db.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	restored, err := app.GetExpandedRelatedItems("current", "current", true)
	if err != nil || len(restored.SimilarItems) != 3 || sameCalls.Load() != 1 {
		t.Fatalf("raw cache should still contain the original recommendations: %+v, %v", restored, err)
	}

	// Once locked, cached results and late results from that source cannot be returned.
	src, err := db.GetSource("other")
	if err != nil || src == nil {
		t.Fatalf("other source: %v", err)
	}
	src.Hidden = true
	if err := db.SaveSource(*src); err != nil {
		t.Fatal(err)
	}
	locked, err := app.GetExpandedRelatedItems("current", "current", true)
	if err != nil || slices.ContainsFunc(locked.SimilarItems, func(item model.MediaItem) bool {
		return item.SourceID != "current"
	}) {
		t.Fatalf("hidden source remained in recommendations: %+v, %v", locked, err)
	}
}

// TestResolveExternalIDFromPlex covers the deep-link resolver with no Emby or Jellyfin client.
func TestResolveExternalIDFromPlex(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/library/sections":
			_, _ = w.Write([]byte(`{"MediaContainer":{"Directory":[{"key":"1","type":"movie"}]}}`))
		case "/library/sections/1/all":
			_, _ = w.Write([]byte(`{"MediaContainer":{"Metadata":[{"ratingKey":"movie","title":"Movie","type":"movie","Guid":[{"id":"tmdb://42"}]}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	app := openLineTestApp(t)
	app.plex = plex.NewClient(nil)
	src := model.MediaSource{ID: "plex", Type: model.SourcePlex, URL: server.URL, Token: "token"}
	if err := app.store.SaveSource(src); err != nil {
		t.Fatal(err)
	}
	found, err := app.ResolveMediaByExternalID(42, 0, model.MediaMovie)
	if err != nil || found == nil || found.SourceID != src.ID || found.ID != "movie" {
		t.Fatalf("Plex deep-link lookup: %+v, %v", found, err)
	}
	if item, err := app.ResolveMediaByExternalID(999, 0, model.MediaMovie); err == nil || item != nil {
		t.Fatalf("ignored GUID filter produced a false match: %+v, %v", item, err)
	}
}
