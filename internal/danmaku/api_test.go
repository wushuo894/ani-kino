package danmaku

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestClientFetchComments 验证现行弹幕客户端的鉴权、匹配和评论读取。
func TestClientFetchComments(t *testing.T) {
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

	cli := NewClientWithTimeout(srv.URL+"/api/v2/", "secret-token", 15*time.Second)
	if err := cli.TestConnection(context.Background()); err != nil {
		t.Fatalf("TestConnection failed: %v", err)
	}
	if gotAuth != "Bearer secret-token" {
		t.Fatalf("expected Bearer auth header, got %q", gotAuth)
	}

	comments, match, err := cli.FetchCommentsWithMatch(context.Background(), FetchQuery{
		Title:   "葬送的芙莉莲",
		Season:  1,
		Episode: 1,
	})
	if err != nil || match.EpisodeID != 10001 || len(comments) != 2 {
		t.Fatalf("unexpected match or comments: %+v %+v %v", match, comments, err)
	}
	if comments[0].Text != "前方高能" || comments[1].Text != "名场面" {
		t.Fatalf("unexpected comment contents: %+v", comments)
	}
}

func TestClient_MatchCompletePayload(t *testing.T) {
	var received []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/match":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode match body: %v", err)
			}
			received = append(received, body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"success":true,"isMatched":true,"matches":[{"episodeId":25000853010001,"animeTitle":"盾之勇者成名录","episodeTitle":"第1集"}]}`))
		case "/api/v2/comment/25000853010001":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"count":1,"comments":[{"p":"5.0,1,16777215,u1","m":"打卡"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := NewClientWithTimeout(srv.URL, "", 15*time.Second)

	// 1. 远程流场景（无本地 FilePath）：必须完整携带 5 个标准参数，且 matchMode 为 fileNameOnly
	comments, match, err := cli.FetchCommentsWithMatch(context.Background(), FetchQuery{
		FileName:      "盾之勇者成名录 - S01E01.mp4",
		FileSize:      104857600,
		VideoDuration: 1440,
	})
	if err != nil || len(comments) != 1 || match.EpisodeID != 25000853010001 {
		t.Fatalf("remote match failed: cnt=%d epID=%d err=%v", len(comments), match.EpisodeID, err)
	}

	// 2. 本地文件场景：自动计算前 16MB MD5、真实 fileSize，并使用 hashAndFileName
	localFile := filepath.Join(t.TempDir(), "盾之勇者成名录 - S01E01.mp4")
	sampleData := []byte("anikino-sample-video-content-for-dandan-hash")
	if err := os.WriteFile(localFile, sampleData, 0o600); err != nil {
		t.Fatalf("write sample file: %v", err)
	}
	wantHashBytes := md5.Sum(sampleData)
	wantHash := hex.EncodeToString(wantHashBytes[:])

	comments, match, err = cli.FetchCommentsWithMatch(context.Background(), FetchQuery{
		FileName:      "盾之勇者成名录 - S01E01.mp4",
		FilePath:      localFile,
		VideoDuration: 1420,
	})
	if err != nil || len(comments) != 1 || match.EpisodeID != 25000853010001 {
		t.Fatalf("local match failed: cnt=%d epID=%d err=%v", len(comments), match.EpisodeID, err)
	}

	if len(received) != 2 {
		t.Fatalf("expected 2 match requests, got %d", len(received))
	}

	// 校验远程请求 5 字段完整性
	r0 := received[0]
	for _, k := range []string{"fileName", "fileHash", "fileSize", "videoDuration", "matchMode"} {
		if _, ok := r0[k]; !ok {
			t.Fatalf("remote match missing field %q: %#v", k, r0)
		}
	}
	if r0["fileHash"] != dandanEmptyFileHash || r0["matchMode"] != "fileNameOnly" {
		t.Fatalf("unexpected remote match payload: %#v", r0)
	}
	if int64(r0["fileSize"].(float64)) != 104857600 || int(r0["videoDuration"].(float64)) != 1440 {
		t.Fatalf("unexpected remote size/duration: %#v", r0)
	}

	// 校验本地文件请求 MD5/大小/模式
	r1 := received[1]
	if r1["fileHash"] != wantHash || r1["matchMode"] != "hashAndFileName" {
		t.Fatalf("unexpected local match hash/mode: got %#v, want hash=%s", r1, wantHash)
	}
	if int64(r1["fileSize"].(float64)) != int64(len(sampleData)) || int(r1["videoDuration"].(float64)) != 1420 {
		t.Fatalf("unexpected local match size/duration: %#v", r1)
	}
}

func TestSearchEpisodesPrefersMatchingSeason(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/search/episodes" {
			w.Header().Set("Content-Type", "application/json")
			// 模拟弹幕源将最新季（第二季）排在第 0 位、第一季排在第 1 位的常见场景
			_, _ = w.Write([]byte(`{
				"animes": [
					{
						"animeTitle": "青之箱 第二季(2026)【TV动画】from dandan",
						"episodes": [{"episodeId": 34307, "episodeTitle": "【dandan】第7话 話したいことがあるから"}]
					},
					{
						"animeTitle": "青之箱(2024)【TV动画】from dandan",
						"episodes": [{"episodeId": 19007, "episodeTitle": "【dandan】第7话 给我吃一个"}]
					}
				]
			}`))
			return
		}
		if r.URL.Path == "/api/v2/comment/19007" || r.URL.Path == "/api/v2/comment/34307" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"comments":[{"p":"10.0,1,16777215,u1","m":"test"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	cli := NewClientWithTimeout(srv.URL, "", 15*time.Second)
	// 第一季应命中 19007（2024 第一季），而非排在首位的 34307（第二季）
	_, m1, err := cli.FetchCommentsWithMatch(context.Background(), FetchQuery{
		Title:     "青之箱",
		Year:      2024,
		Season:    1,
		Episode:   7,
		MediaType: model.MediaSeries,
	})
	if err != nil {
		t.Fatalf("season 1 match failed: %v", err)
	}
	if m1.EpisodeID != 19007 {
		t.Fatalf("season 1 expected episodeId 19007, got %d (%s)", m1.EpisodeID, m1.AnimeTitle)
	}

	// 第二季应命中 34307（2026 第二季）
	_, m2, err := cli.FetchCommentsWithMatch(context.Background(), FetchQuery{
		Title:     "青之箱",
		Year:      2024,
		Season:    2,
		Episode:   7,
		MediaType: model.MediaSeries,
	})
	if err != nil {
		t.Fatalf("season 2 match failed: %v", err)
	}
	if m2.EpisodeID != 34307 {
		t.Fatalf("season 2 expected episodeId 34307, got %d (%s)", m2.EpisodeID, m2.AnimeTitle)
	}
}
