package mediafs

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

const propfindBody = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:">
  <d:prop>
    <d:resourcetype/>
    <d:getcontentlength/>
    <d:getlastmodified/>
  </d:prop>
</d:propfind>`

// WebDAVFS 纯 Go 标准库实现的 WebDAV 文件系统（支持 Basic 认证、302 直链跟随、代理、自签证书与请求流控）。
type WebDAVFS struct {
	sourceID    string
	baseURL     *url.URL
	basePath    string
	username    string
	password    string
	httpClient  *http.Client
	reqInterval time.Duration

	rateMu      sync.Mutex
	lastReqTime time.Time
}

// NewWebDAV 根据播放源配置构造 WebDAV 文件系统实例。
func NewWebDAV(src model.MediaSource) (*WebDAVFS, error) {
	rawURL := strings.TrimSpace(src.URL)
	if rawURL == "" {
		return nil, errors.New("WebDAV 地址不能为空")
	}
	if !strings.Contains(rawURL, "://") {
		rawURL = "http://" + rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("无效的 WebDAV 地址：%s", src.URL)
	}
	basePath := CleanRemoteRelPath(u.Path)
	if basePath == "/" {
		basePath = ""
	} else {
		basePath = strings.TrimRight(basePath, "/")
	}

	skipTLS := src.SkipTLSVerifyForActiveLine()
	tr := netproxy.SharedTransport(skipTLS)

	originHost := strings.ToLower(u.Host)
	client := &http.Client{
		Transport: tr,
		Timeout:   30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("WebDAV 重定向次数过多")
			}
			// 跟随 302 跳转到网盘直链（如 Alist / 115 / OSS）时，跨域剥离 Authorization 避免 403，同时保留 Range 头
			if len(via) > 0 {
				if r := via[0].Header.Get("Range"); r != "" && req.Header.Get("Range") == "" {
					req.Header.Set("Range", r)
				}
				if strings.ToLower(req.URL.Host) != originHost {
					req.Header.Del("Authorization")
				} else if auth := via[0].Header.Get("Authorization"); auth != "" && req.Header.Get("Authorization") == "" {
					req.Header.Set("Authorization", auth)
				}
			}
			return nil
		},
	}

	var interval time.Duration
	if src.ScrapeDelayMs > 0 {
		delay := src.ScrapeDelayMs
		if delay > 30000 {
			delay = 30000
		}
		interval = time.Duration(delay) * time.Millisecond
	}

	return &WebDAVFS{
		sourceID:    src.ID,
		baseURL:     u,
		basePath:    basePath,
		username:    src.Username,
		password:    src.Password,
		httpClient:  client,
		reqInterval: interval,
	}, nil
}

func (w *WebDAVFS) Scheme() string { return model.SourceWebDAV }

func (w *WebDAVFS) throttle(ctx context.Context) error {
	if w.reqInterval <= 0 {
		return ctx.Err()
	}
	w.rateMu.Lock()
	now := time.Now()
	var wait time.Duration
	if !w.lastReqTime.IsZero() {
		next := w.lastReqTime.Add(w.reqInterval)
		if next.After(now) {
			wait = next.Sub(now)
			w.lastReqTime = next
		} else {
			w.lastReqTime = now
		}
	} else {
		w.lastReqTime = now
	}
	w.rateMu.Unlock()

	if wait <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *WebDAVFS) extractRelPath(p string) string {
	if _, _, rel, ok := ParseRemotePath(p); ok {
		return rel
	}
	return CleanRemoteRelPath(p)
}

func (w *WebDAVFS) formatPath(rel string) string {
	if w.sourceID == "" {
		return CleanRemoteRelPath(rel)
	}
	return FormatRemotePath(model.SourceWebDAV, w.sourceID, rel)
}

func (w *WebDAVFS) buildHTTPURL(p string, trailingSlash bool) string {
	rel := w.extractRelPath(p)
	fullPath := w.basePath + rel
	if fullPath == "" {
		fullPath = "/"
	}
	encoded := encodeWebDAVPath(fullPath)
	if trailingSlash && !strings.HasSuffix(encoded, "/") {
		encoded += "/"
	}
	u := *w.baseURL
	u.Path = fullPath
	u.RawPath = encoded
	u.RawQuery = ""
	u.Fragment = ""
	return u.Scheme + "://" + u.Host + encoded
}

func encodeWebDAVPath(cleanPath string) string {
	if cleanPath == "" || cleanPath == "/" {
		return "/"
	}
	parts := strings.Split(cleanPath, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	return strings.Join(parts, "/")
}

func (w *WebDAVFS) applyAuth(req *http.Request) {
	req.Header.Set("User-Agent", model.UserAgent())
	if w.username != "" || w.password != "" {
		req.SetBasicAuth(w.username, w.password)
	}
}

// TestConnection 校验 WebDAV 服务连通性与认证是否有效。
func (w *WebDAVFS) TestConnection(ctx context.Context) error {
	_, err := w.propfind(ctx, "/", "0")
	return err
}

func (w *WebDAVFS) Stat(ctx context.Context, p string) (Entry, error) {
	entries, err := w.propfind(ctx, p, "0")
	if err != nil {
		return Entry{}, err
	}
	if len(entries) == 0 {
		return Entry{}, osErrNotExist(p)
	}
	return entries[0], nil
}

func (w *WebDAVFS) ReadDir(ctx context.Context, dir string) ([]Entry, error) {
	if err := w.throttle(ctx); err != nil {
		return nil, err
	}
	return w.propfind(ctx, dir, "1")
}

// ListSubDirs 列出指定远程目录下的全部子目录（供前端远程目录浏览器使用）。
func (w *WebDAVFS) ListSubDirs(ctx context.Context, dir string) ([]Entry, error) {
	entries, err := w.propfind(ctx, dir, "1")
	if err != nil {
		return nil, err
	}
	dirs := make([]Entry, 0)
	for _, e := range entries {
		if e.IsDir {
			dirs = append(dirs, e)
		}
	}
	sort.Slice(dirs, func(i, j int) bool {
		return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name)
	})
	return dirs, nil
}

// ReadFile 按媒体附属文件的通用上限读取。
func (w *WebDAVFS) ReadFile(ctx context.Context, p string) ([]byte, error) {
	return w.ReadFilePrefix(ctx, p, maxReadFileBytes)
}

// ReadFilePrefix 在读取流时限制字节数，不依赖目录清单中的文件大小。
func (w *WebDAVFS) ReadFilePrefix(ctx context.Context, p string, limit int64) ([]byte, error) {
	limit = min(limit, maxReadFileBytes)
	if err := w.throttle(ctx); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.buildHTTPURL(p, false), nil)
	if err != nil {
		return nil, err
	}
	w.applyAuth(req)
	resp, err := w.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, osErrNotExist(p)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("WebDAV 读取失败（HTTP %d）", resp.StatusCode)}
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

func (w *WebDAVFS) WriteFile(ctx context.Context, p string, data []byte) error {
	if err := w.throttle(ctx); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, w.buildHTTPURL(p, false), bytes.NewReader(data))
	if err != nil {
		return err
	}
	w.applyAuth(req)
	req.ContentLength = int64(len(data))
	resp, err := w.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusMethodNotAllowed {
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("WebDAV 目录无写入权限（HTTP %d）", resp.StatusCode)}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("WebDAV 写入失败（HTTP %d）", resp.StatusCode)}
	}
	return nil
}

func (w *WebDAVFS) Remove(ctx context.Context, p string) error {
	if err := w.throttle(ctx); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, w.buildHTTPURL(p, false), nil)
	if err != nil {
		return err
	}
	w.applyAuth(req)
	resp, err := w.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("WebDAV 删除失败（HTTP %d）", resp.StatusCode)}
	}
	return nil
}

// DoRangeRequest 发起流式 Range 请求（不设总超时，供本地流服务透传视频给 libmpv 与外置播放器）。
func (w *WebDAVFS) DoRangeRequest(ctx context.Context, p, rangeHeader string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.buildHTTPURL(p, false), nil)
	if err != nil {
		return nil, err
	}
	w.applyAuth(req)
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	streamClient := &http.Client{
		Transport:     w.httpClient.Transport,
		CheckRedirect: w.httpClient.CheckRedirect,
	}
	return streamClient.Do(req)
}

func (w *WebDAVFS) Join(elem ...string) string {
	if len(elem) == 0 {
		return w.formatPath("/")
	}
	firstRel := w.extractRelPath(elem[0])
	parts := append([]string{firstRel}, elem[1:]...)
	joined := CleanRemoteRelPath(path.Join(parts...))
	return w.formatPath(joined)
}

func (w *WebDAVFS) Dir(p string) string {
	rel := w.extractRelPath(p)
	return w.formatPath(CleanRemoteRelPath(path.Dir(rel)))
}

func (w *WebDAVFS) Base(p string) string {
	rel := w.extractRelPath(p)
	if rel == "/" {
		return "/"
	}
	return path.Base(rel)
}

func (w *WebDAVFS) Clean(p string) string {
	return w.formatPath(w.extractRelPath(p))
}

type davMultistatus struct {
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href      string        `xml:"href"`
	Propstats []davPropstat `xml:"propstat"`
}

type davPropstat struct {
	Status string  `xml:"status"`
	Prop   davProp `xml:"prop"`
}

type davProp struct {
	ResourceType  davResourceType `xml:"resourcetype"`
	ContentLength string          `xml:"getcontentlength"`
	LastModified  string          `xml:"getlastmodified"`
}

type davResourceType struct {
	Collection *struct{} `xml:"collection"`
}

func (w *WebDAVFS) propfind(ctx context.Context, target, depth string) ([]Entry, error) {
	targetRel := w.extractRelPath(target)
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", w.buildHTTPURL(targetRel, depth == "1"), strings.NewReader(propfindBody))
	if err != nil {
		return nil, err
	}
	w.applyAuth(req)
	req.Header.Set("Depth", depth)
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")

	resp, err := w.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接 WebDAV 失败：%w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("WebDAV 认证失败或无访问权限（HTTP %d）", resp.StatusCode)}
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, osErrNotExist(target)
	}
	if resp.StatusCode != http.StatusMultiStatus && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return nil, netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("WebDAV PROPFIND 失败（HTTP %d）", resp.StatusCode)}
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil {
		return nil, err
	}
	var ms davMultistatus
	if err := xml.Unmarshal(raw, &ms); err != nil {
		return nil, fmt.Errorf("解析 WebDAV 响应 XML 失败：%w", err)
	}

	targetFullClean := CleanRemoteRelPath(w.basePath + targetRel)
	out := make([]Entry, 0, len(ms.Responses))
	for _, r := range ms.Responses {
		hrefPath := decodeDAVHrefPath(r.Href)
		hrefClean := CleanRemoteRelPath(hrefPath)

		// Depth: 1 时跳过当前请求目录自身，防止递归死循环
		if depth == "1" && strings.EqualFold(hrefClean, targetFullClean) {
			continue
		}

		// 剥离 WebDAV 基础路径前缀，得到相对路径
		rel := hrefClean
		if w.basePath != "" {
			if strings.EqualFold(rel, w.basePath) {
				rel = "/"
			} else if len(rel) > len(w.basePath) && strings.EqualFold(rel[:len(w.basePath)], w.basePath) && rel[len(w.basePath)] == '/' {
				rel = rel[len(w.basePath):]
			}
		}
		rel = CleanRemoteRelPath(rel)

		var (
			isDir   bool
			size    int64
			modTime time.Time
		)
		for _, ps := range r.Propstats {
			if ps.Status != "" && !strings.Contains(ps.Status, "200") {
				continue
			}
			if ps.Prop.ResourceType.Collection != nil {
				isDir = true
			}
			if v := strings.TrimSpace(ps.Prop.ContentLength); v != "" {
				if n, convErr := strconv.ParseInt(v, 10, 64); convErr == nil && n >= 0 {
					size = n
				}
			}
			if lm := strings.TrimSpace(ps.Prop.LastModified); lm != "" {
				for _, layout := range []string{time.RFC1123, time.RFC1123Z, time.RFC3339, time.RFC850} {
					if t, parseErr := time.Parse(layout, lm); parseErr == nil {
						modTime = t
						break
					}
				}
			}
		}
		if strings.HasSuffix(strings.TrimSpace(r.Href), "/") {
			isDir = true
		}

		name := path.Base(rel)
		if rel == "/" {
			name = "/"
		}
		out = append(out, Entry{
			Name:    name,
			Path:    w.formatPath(rel),
			IsDir:   isDir,
			Size:    size,
			ModTime: modTime,
		})
	}
	return out, nil
}

func decodeDAVHrefPath(href string) string {
	h := strings.TrimSpace(href)
	if h == "" {
		return "/"
	}
	if strings.Contains(h, "://") {
		if u, err := url.Parse(h); err == nil {
			h = u.EscapedPath()
		}
	}
	if unescaped, err := url.PathUnescape(h); err == nil {
		return unescaped
	}
	return h
}

type notExistErr struct{ path string }

func (e notExistErr) Error() string { return "文件或目录不存在：" + e.path }
func (e notExistErr) Is(target error) bool {
	return target == ErrNotExist
}

// ErrNotExist 表示远程文件或目录不存在。
var ErrNotExist = errors.New("not exist")

func osErrNotExist(p string) error {
	return notExistErr{path: p}
}
