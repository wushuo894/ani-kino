package emby

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestJellyfinLegacyAuthDisabled checks requests against a server that only accepts modern auth and paths.
func TestJellyfinLegacyAuthDisabled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "MediaBrowser ") || r.Header.Get("X-Emby-Authorization") != "" || r.Header.Get("X-Emby-Token") != "" {
			t.Errorf("unexpected Jellyfin auth for %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/jellyfin/Users/AuthenticateByName":
			fmt.Fprint(w, `{"AccessToken":"session","User":{"Id":"user"}}`)
		case "/jellyfin/Users":
			if !strings.Contains(auth, `Token="server-key"`) {
				t.Error("API key was not sent in the standard header")
			}
			fmt.Fprint(w, `[{"Id":"user","Name":"test"}]`)
		case "/jellyfin/Items":
			if r.URL.Query().Get("userId") != "user" || r.URL.Query().Get("SearchTerm") == "" || r.URL.Query().Has("AnyProviderIdEquals") {
				t.Errorf("unexpected Jellyfin search: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"Items":[{"Id":"wrong","Type":"Movie","ProviderIds":{"Tmdb":"77"}},{"Id":"right","Type":"Movie","ProviderIds":{"Tmdb":"42"}}]}`)
		case "/jellyfin/UserFavoriteItems/right", "/jellyfin/UserPlayedItems/right", "/jellyfin/UserItems/right/UserData":
			if r.URL.Query().Get("userId") != "user" || !strings.Contains(auth, `Token="session"`) {
				t.Errorf("user action missing user or session: %s", r.URL.Path)
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected route: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	client := NewClient(nil)
	src := model.MediaSource{Type: model.SourceJellyfin, URL: srv.URL + "/jellyfin", Username: "test", Password: "test-password"}
	if err := client.Authenticate(ctx, &src); err != nil || src.Token != "session" || src.UserID != "user" {
		t.Fatalf("Jellyfin login failed: %v", err)
	}
	keySource := model.MediaSource{Type: src.Type, URL: src.URL, APIKey: "server-key"}
	if err := client.Authenticate(ctx, &keySource); err != nil || keySource.UserID != "user" {
		t.Fatalf("Jellyfin API key validation failed: %v", err)
	}
	for _, tc := range []struct {
		id   int
		want string
	}{{42, "right"}, {999, ""}} {
		item, err := client.FindByExternalID(ctx, src, model.WorkIdentity{TMDBID: tc.id, MediaType: model.MediaMovie}, []string{"Film"})
		if err != nil || (item == nil && tc.want != "") || (item != nil && item.ID != tc.want) {
			t.Fatalf("external ID %d: item=%+v err=%v", tc.id, item, err)
		}
	}
	if err := client.SetFavorite(ctx, src, "right", true); err != nil {
		t.Fatal(err)
	}
	if err := client.ClearWatchRecord(ctx, src, "right"); err != nil {
		t.Fatal(err)
	}
}

// TestMediaAuthQuery verifies that direct media URLs retain each server's parameter spelling and escaping.
func TestMediaAuthQuery(t *testing.T) {
	for sourceType, key := range map[string]string{model.SourceEmby: "api_key", model.SourceJellyfin: "ApiKey"} {
		src := model.MediaSource{Type: sourceType, APIKey: "special+&"}
		q, err := url.ParseQuery(mediaAuthQuery(src))
		if err != nil || q.Get(key) != src.APIKey {
			t.Fatalf("unexpected %s media query: %v", sourceType, err)
		}
	}
}
