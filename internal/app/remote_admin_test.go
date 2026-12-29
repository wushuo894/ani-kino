package app

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/source"
	"github.com/wushuo894/ani-kino/internal/source/emby"
)

// TestPlayDetailLoadsWithoutSourcePermissions covers a cold detail load and a separate, shared policy lookup.
func TestPlayDetailLoadsWithoutSourcePermissions(t *testing.T) {
	var policyRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Users/user/Items/movie":
			_, _ = w.Write([]byte(`{"Id":"movie","Type":"Movie","Name":"Movie"}`))
		case "/Users/user":
			policyRequests.Add(1)
			_, _ = w.Write([]byte(`{"Policy":{"IsAdministrator":true,"EnableContentDownloading":true}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	a := openLineTestApp(t)
	src := model.MediaSource{ID: "source", Type: model.SourceEmby, URL: server.URL, UserID: "user", Token: "token"}
	if err := a.store.SaveSource(src); err != nil {
		t.Fatal(err)
	}
	a.emby = emby.NewClient(nil)
	a.registry = source.NewDefaultRegistry(a.store, a.emby, nil, nil)

	detail, err := a.GetPlayDetail(src.ID, "movie")
	if err != nil || detail.Item.ID != "movie" {
		t.Fatalf("GetPlayDetail returned %q, %v", detail.Item.ID, err)
	}
	if count := policyRequests.Load(); count != 0 {
		t.Fatalf("loading detail made %d permission requests", count)
	}
	permissions := a.GetSourcePermissions(src.ID)
	if !permissions.IsAdmin || !permissions.CanDownload || policyRequests.Load() != 1 {
		t.Fatalf("permissions = %+v after %d requests", permissions, policyRequests.Load())
	}
	if !a.CanDownloadSource(src.ID) || policyRequests.Load() != 1 {
		t.Fatalf("download permission did not reuse the account policy")
	}
}
