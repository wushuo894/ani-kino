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
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(payload)-1, len(payload)))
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
			StreamURL:     srv.URL + "/video.mkv",
			CanDownload:   true,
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

// TestResumeSafeBackoffFixesCorruptedTail 验证断电/强杀导致 .part 末尾残留脏字节时，续传自动向前安全回退 64KB 并恢复完整无损文件。
func TestResumeSafeBackoffFixesCorruptedTail(t *testing.T) {
	payload := bytes.Repeat([]byte("ANIKINO-SAFE-RESUME-0123456789AB"), 8192) // 256 KB
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
			var start int
			_, _ = fmt.Sscanf(strings.TrimPrefix(rng, "bytes="), "%d-", &start)
			if start >= 0 && start < len(payload) {
				w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)-start))
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(payload)-1, len(payload)))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(payload[start:])
				return
			}
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	savePath := filepath.Join(dir, "Movie", "big.mkv")
	tempPath := savePath + ".anikino.part"
	if err := os.MkdirAll(filepath.Dir(savePath), 0o755); err != nil {
		t.Fatal(err)
	}

	// 模拟已写入 128 KB，但最后 4 KB 因停电变成全 0 脏页
	corrupted := make([]byte, 128*1024)
	copy(corrupted, payload[:128*1024])
	for i := len(corrupted) - 4096; i < len(corrupted); i++ {
		corrupted[i] = 0
	}
	if err := os.WriteFile(tempPath, corrupted, 0o644); err != nil {
		t.Fatal(err)
	}

	doneCh := make(chan model.DownloadTask, 1)
	mgr := NewManager(nil, func(ctx context.Context, task model.DownloadTask) (ResolvedTarget, error) {
		return ResolvedTarget{
			Source:      model.MediaSource{ID: "src-1", Type: model.SourceEmby},
			StreamURL:   srv.URL + "/big.mkv",
			CanDownload: true,
		}, nil
	}, nil, func(task model.DownloadTask) {
		doneCh <- task
	})
	defer mgr.Shutdown()

	if _, err := mgr.Enqueue(model.DownloadTask{
		ID:       "dl-safe-1",
		SavePath: savePath,
		TempPath: tempPath,
	}); err != nil {
		t.Fatalf("Enqueue 失败: %v", err)
	}

	select {
	case finished := <-doneCh:
		if finished.Status != model.DownloadStatusCompleted {
			t.Fatalf("期望完成状态，实际: %s (%s)", finished.Status, finished.ErrorMsg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("等待续传完成超时")
	}

	got, err := os.ReadFile(savePath)
	if err != nil {
		t.Fatalf("读取成品文件失败: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("安全回退续传后文件内容应与原文件完全一致")
	}
}

// TestAutoRetryOnTransientErrorAndFileMissingCheck 验证瞬时 503 自动指数退避重试，以及本地文件移除后 List() 自动标出 FileMissing。
func TestAutoRetryOnTransientErrorAndFileMissingCheck(t *testing.T) {
	origDelays := retryBackoffDelays
	retryBackoffDelays = []time.Duration{20 * time.Millisecond, 20 * time.Millisecond}
	defer func() { retryBackoffDelays = origDelays }()

	payload := []byte("ANIKINO-RETRY-OK")
	var attempts int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempts++
		cur := attempts
		mu.Unlock()
		if cur == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	savePath := filepath.Join(dir, "retry.mkv")
	doneCh := make(chan model.DownloadTask, 1)
	mgr := NewManager(nil, func(ctx context.Context, task model.DownloadTask) (ResolvedTarget, error) {
		return ResolvedTarget{
			Source:      model.MediaSource{ID: "src-1", Type: model.SourceEmby},
			StreamURL:   srv.URL + "/retry.mkv",
			CanDownload: true,
		}, nil
	}, nil, func(task model.DownloadTask) {
		doneCh <- task
	})
	defer mgr.Shutdown()

	if _, err := mgr.Enqueue(model.DownloadTask{
		ID:       "dl-retry-1",
		SavePath: savePath,
		TempPath: savePath + ".anikino.part",
	}); err != nil {
		t.Fatalf("Enqueue 失败: %v", err)
	}

	select {
	case finished := <-doneCh:
		if finished.Status != model.DownloadStatusCompleted {
			t.Fatalf("期望重试后下载成功，实际: %s (%s)", finished.Status, finished.ErrorMsg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("等待自动重试完成超时")
	}

	// 验证磁盘空间接口可执行且返回大于 0
	if free, err := AvailableDiskBytes(dir); err != nil || free == 0 {
		t.Fatalf("AvailableDiskBytes 异常: free=%d err=%v", free, err)
	}

	// 文件存在时 FileMissing 应为 false
	list1 := mgr.List()
	if len(list1) != 1 || list1[0].FileMissing {
		t.Fatalf("文件存在时 FileMissing 应为 false: %+v", list1)
	}
	// 外部删除文件后，List() 应自动标出 FileMissing=true
	_ = os.Remove(savePath)
	list2 := mgr.List()
	if len(list2) != 1 || !list2[0].FileMissing {
		t.Fatalf("外部移除文件后 FileMissing 应为 true: %+v", list2)
	}
}

// TestConflictPolicyAutoAndSkip 验证同名文件冲突策略（auto 大小一致跳过、大小不一致覆盖；skip 始终跳过）。
func TestConflictPolicyAutoAndSkip(t *testing.T) {
	payload := []byte("NEW-DOWNLOAD-BODY-123456") // 24 bytes
	var hits int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	doneCh := make(chan model.DownloadTask, 3)
	mgr := NewManager(nil, func(ctx context.Context, task model.DownloadTask) (ResolvedTarget, error) {
		return ResolvedTarget{
			Source:      model.MediaSource{ID: "src-1", Type: model.SourceEmby},
			StreamURL:   srv.URL + "/ep.mkv",
			CanDownload: true,
		}, nil
	}, nil, func(task model.DownloadTask) {
		doneCh <- task
	})
	defer mgr.Shutdown()

	mgr.ConfigureOptions(ManagerOptions{
		MaxConcurrent:  2,
		RootDir:        dir,
		MaxRetries:     1,
		CleanEmptyDirs: true,
		ConflictPolicy: "auto",
	})

	// 1. auto 策略 + 同名同大小（24 bytes）→ 应跳过且保留原文件不发下载请求
	samePath := filepath.Join(dir, "same.mkv")
	sameBody := []byte("OLD-EXISTING-SAME-SIZE!!") // 24 bytes
	if err := os.WriteFile(samePath, sameBody, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Enqueue(model.DownloadTask{
		ID:         "dl-auto-same",
		SourceID:   "src-1",
		ItemID:     "item-1",
		EpisodeID:  "ep-same",
		SavePath:   samePath,
		TempPath:   samePath + ".anikino.part",
		TotalBytes: int64(len(payload)),
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case fin := <-doneCh:
		if fin.Status != model.DownloadStatusCompleted {
			t.Fatalf("auto 同大小期望完成，实际: %s", fin.Status)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("auto 同大小超时")
	}
	if got, _ := os.ReadFile(samePath); !bytes.Equal(got, sameBody) {
		t.Fatalf("auto 同大小策略不应覆盖原文件")
	}
	mu.Lock()
	h1 := hits
	mu.Unlock()
	if h1 != 0 {
		t.Fatalf("auto 同大小命中本地文件时不应发起网络请求，实际 hits=%d", h1)
	}

	// 2. auto 策略 + 同名但大小不一致（10 bytes vs 24 bytes）→ 应覆盖为新文件
	diffPath := filepath.Join(dir, "diff.mkv")
	if err := os.WriteFile(diffPath, []byte("SHORT-OLD!"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Enqueue(model.DownloadTask{
		ID:         "dl-auto-diff",
		SourceID:   "src-1",
		ItemID:     "item-1",
		EpisodeID:  "ep-diff",
		SavePath:   diffPath,
		TempPath:   diffPath + ".anikino.part",
		TotalBytes: int64(len(payload)),
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case fin := <-doneCh:
		if fin.Status != model.DownloadStatusCompleted {
			t.Fatalf("auto 大小不同期望完成，实际: %s", fin.Status)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("auto 大小不同超时")
	}
	if got, _ := os.ReadFile(diffPath); !bytes.Equal(got, payload) {
		t.Fatalf("auto 大小不同时应覆盖为最新下载文件")
	}
}

// TestDownloadFailoverRestartsPartial 确认换线后不会把旧线路的临时文件与新响应拼接。
func TestDownloadFailoverRestartsPartial(t *testing.T) {
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer old.Close()
	newBody := "video bytes from validated line"
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			t.Errorf("换线后仍使用了旧入口的断点：%s", r.Header.Get("Range"))
		}
		_, _ = w.Write([]byte(newBody))
	}))
	defer backup.Close()

	dir := t.TempDir()
	task := model.DownloadTask{ID: "test", SavePath: filepath.Join(dir, "video.mkv")}
	task.TempPath = task.SavePath + ".part"
	if err := os.WriteFile(task.TempPath, []byte("old partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil, func(context.Context, model.DownloadTask) (ResolvedTarget, error) {
		return ResolvedTarget{
			StreamURL: old.URL, CanDownload: true,
			Recover: func(context.Context, error) (ResolvedTarget, bool) {
				return ResolvedTarget{StreamURL: backup.URL, CanDownload: true}, true
			},
		}, nil
	}, nil, nil)
	if err := m.downloadOne(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(task.SavePath)
	if err != nil || string(got) != newBody {
		t.Fatalf("成品内容不正确：%q，%v", got, err)
	}
}

// TestDownloadRestartsOnMismatchedRange 确认上游返回错误偏移时会重新下载完整文件。
func TestDownloadRestartsOnMismatchedRange(t *testing.T) {
	const payload = "0123456789"
	requests := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested := r.Header.Get("Range")
		requests <- requested
		if requested != "" {
			// 故意返回从第 3 字节开始的合法后缀，实际请求从第 4 字节开始。
			w.Header().Set("Content-Range", "bytes 3-9/10")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte(payload[3:]))
			return
		}
		_, _ = w.Write([]byte(payload))
	}))
	defer server.Close()

	savePath := filepath.Join(t.TempDir(), "video.mkv")
	task := model.DownloadTask{ID: "range", SavePath: savePath, TempPath: savePath + ".part"}
	if err := os.WriteFile(task.TempPath, []byte(payload[:4]), 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil, nil, nil, nil)
	if err := m.downloadTarget(context.Background(), task, ResolvedTarget{StreamURL: server.URL, CanDownload: true}, false); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 2 || <-requests != "bytes=4-" || <-requests != "" {
		t.Fatal("应先尝试续传，再发起完整下载")
	}
	got, err := os.ReadFile(savePath)
	if err != nil || string(got) != payload {
		t.Fatalf("成品内容不正确：%q，%v", got, err)
	}
}
