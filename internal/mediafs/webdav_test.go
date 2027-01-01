package mediafs_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/source/local"
)

func TestWebDAV_PropfindScanAndRangeStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "alice" || pass != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method {
		case "PROPFIND":
			w.Header().Set("Content-Type", "application/xml; charset=utf-8")
			w.WriteHeader(http.StatusMultiStatus)
			switch r.URL.Path {
			case "/dav/", "/dav":
				_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:">
  <D:response><D:href>/dav/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
  <D:response><D:href>/dav/%E8%91%AC%E9%80%81%E7%9A%84%E8%8A%99%E8%8E%89%E8%8E%B2/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
</D:multistatus>`))
			case "/dav/葬送的芙莉莲/", "/dav/葬送的芙莉莲":
				_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:">
  <D:response><D:href>/dav/%E8%91%AC%E9%80%81%E7%9A%84%E8%8A%99%E8%8E%89%E8%8E%B2/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
  <D:response><D:href>/dav/%E8%91%AC%E9%80%81%E7%9A%84%E8%8A%99%E8%8E%89%E8%8E%B2/tvshow.nfo</D:href><D:propstat><D:prop><D:getcontentlength>128</D:getcontentlength></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
  <D:response><D:href>/dav/%E8%91%AC%E9%80%81%E7%9A%84%E8%8A%99%E8%8E%89%E8%8E%B2/poster.jpg</D:href><D:propstat><D:prop><D:getcontentlength>512</D:getcontentlength></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
  <D:response><D:href>/dav/%E8%91%AC%E9%80%81%E7%9A%84%E8%8A%99%E8%8E%89%E8%8E%B2/S01E01.mkv</D:href><D:propstat><D:prop><D:getcontentlength>10</D:getcontentlength></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
  <D:response><D:href>/dav/%E8%91%AC%E9%80%81%E7%9A%84%E8%8A%99%E8%8E%89%E8%8E%B2/S01E01.chs.ass</D:href><D:propstat><D:prop><D:getcontentlength>32</D:getcontentlength></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>
</D:multistatus>`))
			default:
				http.NotFound(w, r)
			}
		case http.MethodGet:
			switch r.URL.Path {
			case "/dav/葬送的芙莉莲/tvshow.nfo":
				_, _ = w.Write([]byte(`<tvshow><title>葬送的芙莉莲</title><tmdbid>209867</tmdbid></tvshow>`))
			case "/dav/葬送的芙莉莲/S01E01.mkv":
				if r.Header.Get("Range") == "bytes=0-3" {
					w.Header().Set("Content-Range", "bytes 0-3/10")
					w.WriteHeader(http.StatusPartialContent)
					_, _ = w.Write([]byte("0123"))
					return
				}
				_, _ = w.Write([]byte("0123456789"))
			default:
				http.NotFound(w, r)
			}
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	src := model.MediaSource{
		ID:       "wd1",
		Name:     "测试 WebDAV",
		Type:     model.SourceWebDAV,
		URL:      srv.URL + "/dav",
		Username: "alice",
		Password: "secret",
	}
	dav, err := mediafs.NewWebDAV(src)
	if err != nil {
		t.Fatalf("NewWebDAV: %v", err)
	}
	ctx := context.Background()
	if err := dav.TestConnection(ctx); err != nil {
		t.Fatalf("TestConnection: %v", err)
	}

	dirs, err := dav.ListSubDirs(ctx, "/")
	if err != nil || len(dirs) != 1 || dirs[0].Name != "葬送的芙莉莲" {
		t.Fatalf("ListSubDirs 异常: err=%v dirs=%+v", err, dirs)
	}

	res, err := local.ScanFSWithOptions(ctx, dav, src.ID, model.SourceWebDAV, []string{"/"}, local.ScanOptions{IncludeUnscraped: true}, nil)
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("ScanFSWithOptions 失败: err=%v items=%d", err, len(res.Items))
	}
	it := res.Items[0]
	if it.Title != "葬送的芙莉莲" || it.TMDBID != 209867 || it.SourceType != model.SourceWebDAV || !strings.HasPrefix(it.PosterPath, "webdav://wd1/") {
		t.Fatalf("扫描作品元数据异常: %+v", it)
	}
	eps := res.Episodes[it.ID]
	if len(eps) != 1 || len(eps[0].Subtitles) != 1 {
		t.Fatalf("扫描单集或外挂字幕异常: %+v", eps)
	}

	// 附属文件读取使用调用方传入的上限，即使服务端按完整文件返回。
	prefix, err := dav.ReadFilePrefix(ctx, dav.Join(dirs[0].Path, "tvshow.nfo"), 3)
	if err != nil || string(prefix) != "<tv" {
		t.Fatalf("WebDAV 限量读取失败: %q %v", prefix, err)
	}

	resp, err := dav.DoRangeRequest(ctx, eps[0].FilePath, "bytes=0-3")
	if err != nil {
		t.Fatalf("DoRangeRequest: %v", err)
	}
	defer resp.Body.Close()
	chunk, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusPartialContent || string(chunk) != "0123" {
		t.Fatalf("Range 流异常: status=%d body=%q", resp.StatusCode, string(chunk))
	}
}
