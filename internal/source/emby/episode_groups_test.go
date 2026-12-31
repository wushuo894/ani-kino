package emby

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestAniKinoEpisodeGroup 用服务端实际的接口形状覆盖链接、目录文件和恢复默认三种操作。
func TestAniKinoEpisodeGroup(t *testing.T) {
	type update struct {
		GroupId      string
		UseLocalFile bool
	}
	updates := make(chan update, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Users/user":
			w.Write([]byte(`{"Policy":{"IsAdministrator":true}}`))
		case "/AniKino/Items/series/EpisodeGroups":
			switch r.Method {
			case http.MethodGet:
				w.Write([]byte(`{"Groups":[{"id":"one","name":"篇章"}],"CurrentGroupId":"","UsesLocalFile":true,"TmdbId":46195}`))
			case http.MethodPut:
				var body update
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				updates <- body
				w.WriteHeader(http.StatusNoContent)
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := NewClient(nil)
	src := model.MediaSource{Type: model.SourceEmby, URL: server.URL, APIKey: "fixture", UserID: "user"}
	info, err := client.GetEpisodeGroupInfo(t.Context(), src, "series")
	if err != nil || !info.Supported || info.CurrentGroupID != model.LocalEpisodeGroupID || info.TMDBID != 46195 || len(info.Groups) != 1 {
		t.Fatalf("info: %+v, %v", info, err)
	}
	for input, want := range map[string]update{
		"https://github.com/example/library/blob/main/group.json": {GroupId: "https://raw.githubusercontent.com/example/library/main/group.json"},
		model.LocalEpisodeGroupID:                                 {UseLocalFile: true}, "": {},
	} {
		if err := client.SetEpisodeGroup(t.Context(), src, "series", input); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-updates:
			if got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		default:
			t.Fatal("missing PUT")
		}
	}
}
