package store

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestQueryLocalShelfFiltersBeforePaging(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "catalog.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src := model.MediaSource{ID: "source", Type: model.SourceLocal, LocalPaths: []string{"/movies", "/movies/foreign"}}
	if err := st.SaveSource(src); err != nil {
		t.Fatal(err)
	}
	var batch []LocalItemWithEpisodes
	for i := 1; i <= 105; i++ {
		dir := "/movies/drama"
		year := 2025
		if i >= 104 {
			dir = "/movies/foreign"
		}
		if i == 103 {
			year = 2024
		}
		id := fmt.Sprintf("%03d", i)
		batch = append(batch, LocalItemWithEpisodes{Item: model.MediaItem{
			ID: id, Title: id, MediaType: model.MediaMovie, DirPath: dir + "/" + id,
			Year: year, Genres: []string{"剧情"}, UpdatedAt: int64(i),
		}})
	}
	if err := st.UpsertLocalItemsBatch(src.ID, batch); err != nil {
		t.Fatal(err)
	}
	filter := model.ShelfFilter{Genre: "剧情", Year: 2025}
	page, err := st.QueryLocalShelf(src, "local-dir:source:0", "updated", true, 50, 50, filter)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 102 || len(page.Items) != 50 || page.Items[0].ID != "051" || page.NextStart != 100 {
		t.Fatalf("unexpected page: total=%d size=%d next=%d", page.Total, len(page.Items), page.NextStart)
	}
	random, err := st.QueryLocalShelf(src, "local-dir:source:0", "random", false, 0, 20, filter)
	if err != nil || len(random.Items) != 20 || random.Total != 102 {
		t.Fatalf("unexpected random batch: total=%d size=%d error=%v", random.Total, len(random.Items), err)
	}
	for _, item := range random.Items {
		if item.Year != filter.Year || item.ID > "102" {
			t.Fatalf("random batch included a work outside the filter: %q", item.ID)
		}
	}

	folders, err := st.QueryLocalFolder(src, "local-dir:source:0", "", 0)
	if err != nil || len(folders.Entries) != 1 || folders.Entries[0].Name != "drama" || folders.Entries[0].ItemCount != 103 {
		t.Fatalf("unexpected folder result: %+v, %v", folders, err)
	}
	children, err := st.QueryLocalFolder(src, "local-dir:source:0", "drama", 50)
	if err != nil || len(children.Entries) != 50 || children.NextStart != 100 || children.Entries[0].ID != "051" {
		t.Fatalf("unexpected child page: %+v, %v", children, err)
	}
}

// TestFindIndexedWorkMatches covers ID matches across titles and rejects conflicting IDs.
func TestFindIndexedWorkMatches(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "catalog.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src := model.MediaSource{ID: "source", Type: model.SourceWebDAV}
	if err := st.SaveSource(src); err != nil {
		t.Fatal(err)
	}
	items := []LocalItemWithEpisodes{
		{Item: model.MediaItem{ID: "by-id", Title: "Alternate title", MediaType: model.MediaSeries, TMDBID: 10, BangumiID: 20}},
		{Item: model.MediaItem{ID: "by-title", Title: "Title", Year: 2026, MediaType: model.MediaSeries}},
		{Item: model.MediaItem{ID: "conflict", Title: "Title", Year: 2026, MediaType: model.MediaSeries, TMDBID: 10, BangumiID: 21}},
		{Item: model.MediaItem{ID: "wrong-year", Title: "Title", Year: 2025, MediaType: model.MediaSeries}},
	}
	if err := st.UpsertLocalItemsBatch(src.ID, items); err != nil {
		t.Fatal(err)
	}
	work := model.WorkIdentity{Title: "Title", Year: 2026, MediaType: model.MediaSeries, TMDBID: 10, BangumiID: 20}
	matches, err := st.FindIndexedWorkMatches(src, work, 12)
	if err != nil || len(matches) != 2 || matches[0].ID != "by-id" || matches[1].ID != "by-title" {
		t.Fatalf("unexpected matches: %+v, %v", matches, err)
	}
}

// TestShelfResumeFiltersBeforeLimit covers the target item falling outside the first 50 source records.
func TestShelfResumeFiltersBeforeLimit(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "resume.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	saveHistorySource(t, st, "source", model.SourceAniRSS)
	for i := 1; i <= 105; i++ {
		id := fmt.Sprintf("%03d", i)
		history := model.WatchHistoryItem{ID: id, SourceID: "source", SourceType: model.SourceAniRSS,
			ItemID: id, EpisodeID: "ep-" + id, Title: id, PositionSec: 30, UpdatedAt: int64(i)}
		if err := st.UpsertWatchHistory(history); err != nil {
			t.Fatal(err)
		}
	}
	// A completed newer episode cancels an older resumable record for the same work.
	if err := st.UpsertWatchHistory(model.WatchHistoryItem{
		ID: "completed", SourceID: "source", SourceType: model.SourceAniRSS, ItemID: "002",
		EpisodeID: "second", Title: "002", Completed: true, UpdatedAt: 200,
	}); err != nil {
		t.Fatal(err)
	}
	entries, next, err := st.ListShelfResumeHistory("source", map[string]bool{"001": true, "002": true}, "", 0)
	if err != nil || len(entries) != 1 || entries[0].Item.ID != "001" || next != 0 {
		t.Fatalf("unexpected scoped resume: %+v, next=%d, err=%v", entries, next, err)
	}
	first, next, err := st.ListShelfResumeHistory("source", nil, "", 0)
	if err != nil || len(first) != 50 || next != 50 {
		t.Fatalf("unexpected first resume page: %d items, next=%d, err=%v", len(first), next, err)
	}
	last, next, err := st.ListShelfResumeHistory("source", nil, "", 100)
	if err != nil || len(last) != 4 || last[3].Item.ID != "001" || next != 0 {
		t.Fatalf("unexpected last resume page: %+v, next=%d, err=%v", last, next, err)
	}
}

// TestLocalCollectionScopeDoesNotFallBack verifies directory boundaries for all indexed sources.
func TestLocalCollectionScopeDoesNotFallBack(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "collections.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, sourceType := range []string{model.SourceLocal, model.SourceWebDAV, model.SourceSMB, model.SourceNFS, model.SourceOpenList} {
		t.Run(sourceType, func(t *testing.T) {
			src := model.MediaSource{ID: sourceType, Type: sourceType, LocalPaths: []string{"/movies", "/shows"}}
			prefix := ""
			if sourceType != model.SourceLocal {
				prefix = sourceType + "://" + src.ID
			}
			if err := st.SaveSource(src); err != nil {
				t.Fatal(err)
			}
			groups := []LocalItemWithEpisodes{
				{Item: model.MediaItem{ID: sourceType + "-one", Title: "One", MediaType: model.MediaMovie,
					DirPath: prefix + "/movies/one", Collection: "Movies"}},
				{Item: model.MediaItem{ID: sourceType + "-two", Title: "Two", MediaType: model.MediaSeries,
					DirPath: prefix + "/shows/two", Collection: "Shows"}},
			}
			if err := st.UpsertLocalItemsBatch(src.ID, groups); err != nil {
				t.Fatal(err)
			}
			page, err := st.ListLocalShelfCollections(src, "local-dir:"+src.ID+":0", "", 0)
			if err != nil || len(page.Entries) != 1 || page.Entries[0].Name != "Movies" {
				t.Fatalf("unexpected scoped local collections: %+v, %v", page, err)
			}
			outside, err := st.ListLocalShelfCollections(src, "local-dir:foreign:0", "", 0)
			if err != nil || len(outside.Entries) != 0 {
				t.Fatalf("foreign shelf widened local scope: %+v, %v", outside, err)
			}
		})
	}
}
