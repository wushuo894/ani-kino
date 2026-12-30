package emby

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

// 公开接口可达时，已失效的凭据应报错或通过正式登录更新会话。
func TestAuthenticateRejectsInvalidSavedCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/System/Info/Public":
			fmt.Fprint(w, `{"Id":"test-server","Version":"4.9.0.0"}`)
		case "/Users/old":
			w.WriteHeader(http.StatusUnauthorized)
		case "/Users/AuthenticateByName":
			if r.Method != http.MethodPost || r.Header.Get("X-Emby-Token") != "" {
				t.Error("重新登录必须发送不带旧令牌的 POST")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"AccessToken":"new-token","User":{"Id":"new"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewClient(nil)
	for _, dynamic := range []string{"false", "true"} {
		t.Run("dynamic="+dynamic, func(t *testing.T) {
			src := model.MediaSource{
				Type: model.SourceEmby, URL: server.URL, UserID: "old",
				Extra: map[string]string{"embyDynamicEndpoint": dynamic},
			}
			withKey := src
			withKey.APIKey = "invalid-key"
			var status netproxy.HTTPStatusError
			if err := client.Authenticate(context.Background(), &withKey); !errors.As(err, &status) || status.Code != http.StatusUnauthorized {
				t.Fatalf("无效 API Key 应返回 HTTP 401，实际错误：%v", err)
			}

			src.Token, src.Username, src.Password = "expired-token", "viewer", "test-password"
			if err := client.Authenticate(context.Background(), &src); err != nil {
				t.Fatal(err)
			}
			if src.Token != "new-token" || src.UserID != "new" {
				t.Fatal("过期的登录令牌未通过重新登录更新")
			}
		})
	}
}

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
