package downloader

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestManagerDownloadResumeAndUA(t *testing.T) {
	payload := bytes.Repeat([]byte("ANIKINO-DATA-0123456789"), 2048) // ~47KB
	subPayload := []byte("1\n00:00:01,000 --> 00:00:03,000\n你好世界\n")

	var (
		mu          sync.Mutex
		gotUA       string
		gotRange    string
		gotEmbyAuth string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotUA = r.Header.Get("User-Agent")
		if r.URL.Path == "/video.mkv" {
			gotRange = r.Header.Get("Range")
			gotEmbyAuth = r.Header.Get("X-Emby-Authorization")
		}
		mu.Unlock()

		if r.URL.Path == "/sub.srt" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(subPayload)
			return
		}
		if r.URL.Path == "/video.mkv" {
			if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
				var start int
				_, _ = fmt.Sscanf(strings.TrimPrefix(rng, "bytes="), "%d-", &start)
				if start > 0 && start < len(payload) {
					w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)-start))
					w.WriteHeader(http.StatusPartialContent)
					_, _ = w.Write(payload[start:])
					return
				}
			}
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	dir := t.TempDir()
	savePath := filepath.Join(dir, "TestMovie", "movie.mkv")
	tempPath := savePath + ".anikino.part"
	if err := os.MkdirAll(filepath.Dir(savePath), 0o755); err != nil {
		t.Fatal(err)
	}
	// 预先写入前 1024 字节模拟断点续传场景
	if err := os.WriteFile(tempPath, payload[:1024], 0o644); err != nil {
		t.Fatal(err)
	}

	doneCh := make(chan model.DownloadTask, 1)
	mgr := NewManager(nil, func(ctx context.Context, task model.DownloadTask) (ResolvedTarget, error) {
		return ResolvedTarget{
			Source: model.MediaSource{
				ID:    "src-emby",
				Type:  model.SourceEmby,
				Token: "tok-123",
			},
			StreamURL:   srv.URL + "/video.mkv",
			CanDownload: true,
			WithSubtitles: true,
			Subtitles: []model.SubtitleTrack{
				{Language: "zh", Format: "srt", URL: srv.URL + "/sub.srt"},
			},
		}, nil
	}, nil, func(task model.DownloadTask) {
		doneCh <- task
	})
	defer mgr.Shutdown()

	_, err := mgr.Enqueue(model.DownloadTask{
		ID:        "dl-1",
		SourceID:  "src-emby",
		ItemID:    "item-1",
		EpisodeID: "ep-1",
		SavePath:  savePath,
		TempPath:  tempPath,
	})
	if err != nil {
		t.Fatalf("Enqueue 失败: %v", err)
	}

	select {
	case finished := <-doneCh:
		if finished.Status != model.DownloadStatusCompleted {
			t.Fatalf("期望完成状态，实际: %s (%s)", finished.Status, finished.ErrorMsg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("等待下载完成超时")
	}

	gotBytes, err := os.ReadFile(savePath)
	if err != nil {
		t.Fatalf("读取成品文件失败: %v", err)
	}
	if !bytes.Equal(gotBytes, payload) {
		t.Fatalf("断点续传拼接内容不一致: got %d bytes, want %d bytes", len(gotBytes), len(payload))
	}

	subBytes, err := os.ReadFile(filepath.Join(dir, "TestMovie", "movie.zh.srt"))
	if err != nil || !bytes.Equal(subBytes, subPayload) {
		t.Fatalf("外挂字幕同步下载失败: err=%v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if !strings.HasPrefix(gotUA, model.DownloadClientName+"/") {
		t.Fatalf("未使用独立下载 UA: %q", gotUA)
	}
	if gotRange != "bytes=1024-" {
		t.Fatalf("未发送预期 Range 头: %q", gotRange)
	}
	if !strings.Contains(gotEmbyAuth, model.DownloadClientName) {
		t.Fatalf("Emby 授权头未标识下载客户端: %q", gotEmbyAuth)
	}
}
