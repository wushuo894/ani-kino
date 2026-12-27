package mediafs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

// NewHTTPFS 创建 WebDAV 或 OpenList 文件系统，供扫描和线路验证复用。
func NewHTTPFS(src model.MediaSource) (FS, error) {
	switch src.Type {
	case model.SourceWebDAV:
		return NewWebDAV(src)
	case model.SourceOpenList:
		return NewOpenListFS(src)
	default:
		return nil, errors.New("播放源不是 HTTP 文件系统")
	}
}

// VerifyHTTPFile 验证备用入口能读取同一远程文件。
func VerifyHTTPFile(ctx context.Context, src model.MediaSource, path string) error {
	fsys, err := NewHTTPFS(src)
	if err != nil {
		return err
	}
	var resp *http.Response
	switch fsys := fsys.(type) {
	case *WebDAVFS:
		resp, err = fsys.DoRangeRequest(ctx, path, "bytes=0-0")
	case *OpenListFS:
		resp, err = fsys.OpenStream(ctx, path, "bytes=0-0")
	}
	if err != nil {
		return err
	}
	return CheckMediaRangeResponse(resp)
}

// CheckMediaRangeResponse 排除登录页与空正文，并只读取一个字节。
func CheckMediaRangeResponse(resp *http.Response) error {
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("媒体读取失败（HTTP %d）", resp.StatusCode)}
	}
	if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
		return errors.New("线路返回网页，无法读取媒体")
	}
	var sample [1]byte
	_, err := io.ReadFull(resp.Body, sample[:])
	return err
}
