package mediafs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

func TestOpenListFSTokenOnlyListAndDirectStream(t *testing.T) {
	const validToken = "openlist-static-token"

	// 校验未填写 Token 时直接报错
	if _, err := NewOpenListFS(model.MediaSource{
		ID:       "ol-no-tok",
		Type:     model.SourceOpenList,
		URL:      "http://127.0.0.1:5244",
		Username: "admin",
		Password: "secret",
	}); err == nil {
		t.Fatalf("期望未填写 Token 时 NewOpenListFS 返回错误")
	}

	// 模拟独立网盘直链服务器，验证 302 / raw_url 播放与自定义 Header 透传且不泄露 Token
	cdnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Referer") != "https://pan.example.com/" {
			http.Error(w, "missing referer", http.StatusForbidden)
			return
		}
		if r.Header.Get("Authorization") != "" {
			http.Error(w, "unexpected auth header leaked to cdn", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("fake-mp4-video-stream"))
	}))
	defer cdnSrv.Close()

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/fs/list":
			if r.Header.Get("Authorization") != validToken {
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 401, "message": "unauthorized"})
				return
			}
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["path"] == "/Anime" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 200,
					"data": map[string]any{
						"total": 2,
						"content": []map[string]any{
							{"name": "Frieren", "is_dir": true, "size": 0, "modified": "2026-01-01T00:00:00Z"},
							{"name": "S01E01.mp4", "is_dir": false, "size": 21, "modified": "2026-01-01T00:00:00Z"},
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 500, "message": "not found"})
		case "/api/fs/get":
			if r.Header.Get("Authorization") != validToken {
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 401, "message": "unauthorized"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{
					"name":    "S01E01.mp4",
					"is_dir":  false,
					"size":    21,
					"raw_url": cdnSrv.URL + "/video.mp4",
					"header":  `{"Referer":"https://pan.example.com/"}`,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer apiSrv.Close()

	ol, err := NewOpenListFS(model.MediaSource{
		ID:     "ol1",
		Type:   model.SourceOpenList,
		URL:    apiSrv.URL,
		APIKey: validToken,
	})
	if err != nil {
		t.Fatalf("NewOpenListFS failed: %v", err)
	}

	ctx := context.Background()
	if err := ol.Test(ctx, "/Anime"); err != nil {
		t.Fatalf("Test failed: %v", err)
	}
	entries, err := ol.ReadDir(ctx, "/Anime")
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	if len(entries) != 2 || !entries[0].IsDir || entries[0].Path != "openlist://ol1/Anime/Frieren" {
		t.Fatalf("unexpected entries: %+v", entries)
	}

	// 直链只读取指定前缀，后续通用读取仍可获取完整内容。
	prefix, err := ol.ReadFilePrefix(ctx, entries[1].Path, 4)
	if err != nil || string(prefix) != "fake" {
		t.Fatalf("OpenList 限量读取失败: %q %v", prefix, err)
	}
	raw, err := ol.ReadFile(ctx, entries[1].Path)
	if err != nil {
		t.Fatalf("ReadFile via direct raw_url failed: %v", err)
	}
	if string(raw) != "fake-mp4-video-stream" {
		t.Fatalf("unexpected stream content: %q", string(raw))
	}
	if !strings.HasPrefix(ol.Join(entries[0].Path, "ep01.mkv"), "openlist://ol1/Anime/Frieren/ep01.mkv") {
		t.Fatalf("unexpected Join result")
	}
}
