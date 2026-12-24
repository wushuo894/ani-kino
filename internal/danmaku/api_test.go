package danmaku

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestClient_FetchToASSFile(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/api/v2/search/episodes":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"animes":[{"animeTitle":"葬送的芙莉莲","episodes":[{"episodeId":10001,"episodeTitle":"第1集"}]}]}`))
		case "/api/v2/comment/10001":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"count":2,"comments":[{"p":"12.5,1,16777215,u1","m":"前方高能"},{"p":"20.0,5,16711680,u2","m":"名场面"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := NewClient(srv.URL+"/api/v2/", "secret-token")
	if err := cli.TestConnection(context.Background()); err != nil {
		t.Fatalf("TestConnection failed: %v", err)
	}
	if gotAuth != "Bearer secret-token" {
		t.Fatalf("expected Bearer auth header, got %q", gotAuth)
	}

	outDir := t.TempDir()
	assPath, count, err := cli.FetchToASSFile(context.Background(), FetchQuery{
		Title:   "葬送的芙莉莲",
		Season:  1,
		Episode: 1,
	}, outDir, Options{FontSize: 38, Opacity: 80})
	if err != nil {
		t.Fatalf("FetchToASSFile failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected 2 comments, got %d", count)
	}
	raw, err := os.ReadFile(assPath)
	if err != nil {
		t.Fatalf("read ass file: %v", err)
	}
	if !strings.Contains(string(raw), "前方高能") || !strings.Contains(string(raw), "名场面") {
		t.Fatalf("unexpected ass content: %s", string(raw))
	}
}
