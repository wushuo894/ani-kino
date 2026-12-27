package plugin

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestIPTVIndexSharesImportAcrossBrowseSearchAndPlayback(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		fmt.Fprintln(w, "#EXTM3U")
		for i := 1; i <= 58; i++ {
			fmt.Fprintf(w, "#EXTINF:-1 group-title=\"News\",Channel %02d\nhttps://media.example/channel/%d\n", i, i)
		}
		fmt.Fprintln(w, "#EXTINF:-1 group-title=\"News\",Channel 01")
		fmt.Fprintln(w, "#EXTVLCOPT:http-referrer=https://guide.example/")
		fmt.Fprintln(w, "https://media.example/alternate")
	}))
	defer server.Close()
	src := model.MediaSource{ID: "playlist", Type: "iptv", URL: server.URL}
	adapter := NewSourceAdapter(model.PluginManifest{
		ID: "ani-kino-plugin-iptv", SourceType: "iptv", Permissions: []string{"http"},
	}, t.TempDir(), nil)
	ctx := context.Background()
	shelves, err := adapter.ListHomeShelves(ctx, src)
	if err != nil || len(shelves) != 1 || shelves[0].TotalCount != 58 || len(shelves[0].Items) != 24 {
		t.Fatalf("unexpected shelves: %+v, %v", shelves, err)
	}
	page, err := adapter.ListShelfItemsPage(ctx, src, "News", true, 50)
	if err != nil || len(page.Items) != 8 || page.Items[0].Title != "Channel 51" || page.NextStart != 0 {
		t.Fatalf("unexpected page: %+v, %v", page, err)
	}
	items, err := adapter.SearchItemsLimited(ctx, src, "Channel 0", 3)
	if err != nil || len(items) != 3 {
		t.Fatalf("unexpected search: %+v, %v", items, err)
	}
	detail, err := adapter.GetPlayDetail(ctx, src, shelves[0].Items[0].ID)
	if err != nil || len(detail.Episodes) != 2 {
		t.Fatalf("unexpected detail: %+v, %v", detail, err)
	}
	resolved, err := adapter.ResolveStream(ctx, src, detail.Item.ID, detail.Episodes[1].ID)
	if err != nil || resolved.URL != "https://media.example/alternate" || resolved.Headers["Referer"] != "https://guide.example/" {
		t.Fatalf("unexpected line: %+v, %v", resolved, err)
	}
	if requests.Load() != 1 {
		t.Fatalf("expected one streaming import, got %d", requests.Load())
	}
}
