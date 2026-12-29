package stream

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestBlurayHTTPRangeReader 验证读取镜像中段时必须收到对应的 Range 响应。
func TestBlurayHTTPRangeReader(t *testing.T) {
	for _, tt := range []struct {
		name         string
		status       int
		contentRange string
	}{
		{"matching", http.StatusPartialContent, "bytes 5-7/20"},
		{"wrong offset", http.StatusPartialContent, "bytes 0-2/20"},
		{"ignored range", http.StatusOK, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Range") != "bytes=5-7" {
					t.Error("没有按请求的偏移读取镜像")
				}
				w.Header().Set("Content-Range", tt.contentRange)
				w.WriteHeader(tt.status)
				_, _ = fmt.Fprint(w, "m2t")
			}))
			defer server.Close()
			r := httpRangeReaderAt{parent: context.Background(), fetch: func(ctx context.Context, rng string) (*http.Response, error) {
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
				if err != nil {
					return nil, err
				}
				req.Header.Set("Range", rng)
				return server.Client().Do(req)
			}}
			buf := make([]byte, 3)
			n, err := r.ReadAt(buf, 5)
			if tt.name == "matching" {
				if err != nil || n != 3 || string(buf) != "m2t" {
					t.Fatalf("正确区间读取失败：n=%d %q %v", n, buf, err)
				}
			} else if err == nil || n != 0 {
				t.Fatalf("错误区间被接受：n=%d %v", n, err)
			}
		})
	}
}
