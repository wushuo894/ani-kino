package webdavsync

import (
	"bytes"
	"context"
	"crypto/tls"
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
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

// ErrNotFound 远端文件或目录不存在。
var ErrNotFound = errors.New("远端同步文件不存在")

// Client 面向同步场景的轻量 WebDAV 读写客户端（支持 MKCOL / PUT / GET / DELETE / PROPFIND）。
type Client struct {
	baseURL    string
	remoteDir  string
	username   string
	password   string
	httpClient *http.Client
}

// RemoteEntry PROPFIND 返回的单条远端文件/目录信息。
type RemoteEntry struct {
	Name       string
	IsDir      bool
	Size       int64
	ModifiedAt int64
	ETag       string
}

// NewClient 根据配置创建 WebDAV 同步客户端，自动遵循程序全局代理设置。
func NewClient(cfg model.WebDAVSyncConfig) (*Client, error) {
	rawURL := strings.TrimSpace(cfg.URL)
	if rawURL == "" {
		return nil, errors.New("请先填写 WebDAV 服务地址")
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("WebDAV 地址格式无效，请以 http:// 或 https:// 开头")
	}
	baseURL := strings.TrimRight(rawURL, "/")
	remoteDir := normalizeRemoteDir(cfg.RemoteDir)

	transport := &http.Transport{
		Proxy:                 netproxy.Proxy,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 2 * time.Second,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: cfg.SkipTLSVerify,
		},
	}

	return &Client{
		baseURL:   baseURL,
		remoteDir: remoteDir,
		username:  strings.TrimSpace(cfg.Username),
		password:  cfg.Password,
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   45 * time.Second,
		},
	}, nil
}

func normalizeRemoteDir(raw string) string {
	cleaned := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if cleaned == "" || cleaned == "/" {
		return ""
	}
	cleaned = "/" + strings.Trim(cleaned, "/")
	return cleaned
}

// buildURL 将相对路径（相对于 remoteDir）拼接为正确转义的完整 WebDAV URL。
func (c *Client) buildURL(relPath string, trailingSlash bool) string {
	rel := strings.Trim(strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/"), "/")
	full := strings.Trim(c.remoteDir, "/")
	if rel != "" {
		if full != "" {
			full = full + "/" + rel
		} else {
			full = rel
		}
	}
	if full == "" {
		if trailingSlash {
			return c.baseURL + "/"
		}
		return c.baseURL
	}
	parts := strings.Split(full, "/")
	escaped := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		escaped = append(escaped, url.PathEscape(p))
	}
	out := c.baseURL + "/" + strings.Join(escaped, "/")
	if trailingSlash {
		out += "/"
	}
	return out
}

func (c *Client) newRequest(ctx context.Context, method, targetURL string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, targetURL, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	if c.username != "" || c.password != "" {
		req.SetBasicAuth(c.username, c.password)
	}
	return req, nil
}

// EnsureDir 逐级确保远端目录存在（兼容坚果云 / Nextcloud / Alist / 群晖等不同 MKCOL 状态码）。
func (c *Client) EnsureDir(ctx context.Context, subDir string) error {
	combined := strings.Trim(c.remoteDir, "/")
	sub := strings.Trim(strings.ReplaceAll(strings.TrimSpace(subDir), "\\", "/"), "/")
	if sub != "" {
		if combined != "" {
			combined += "/" + sub
		} else {
			combined = sub
		}
	}
	if combined == "" {
		return nil
	}
	parts := strings.Split(combined, "/")
	var cur []string
	for _, part := range parts {
		if part == "" {
			continue
		}
		cur = append(cur, url.PathEscape(part))
		target := c.baseURL + "/" + strings.Join(cur, "/") + "/"
		req, err := c.newRequest(ctx, "MKCOL", target, nil)
		if err != nil {
			return err
		}
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return fmt.Errorf("创建远端目录失败：%w", err)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusCreated, http.StatusOK, http.StatusNoContent,
			http.StatusMethodNotAllowed, http.StatusMovedPermanently, http.StatusFound:
			// 201 创建成功，405/301/302 通常表示目录已存在
			continue
		case http.StatusUnauthorized, http.StatusForbidden:
			return fmt.Errorf("WebDAV 认证失败或无目录创建权限（HTTP %d）", resp.StatusCode)
		default:
			return fmt.Errorf("创建远端目录 %s 失败（HTTP %d）", part, resp.StatusCode)
		}
	}
	return nil
}

// Put 上传字节内容到远端相对路径。
func (c *Client) Put(ctx context.Context, relPath string, data []byte, contentType string) error {
	return c.put(ctx, relPath, data, contentType, "", "")
}

// ErrConflict 表示自上次读取后主文件已变化，调用方需要重新合并。
var ErrConflict = errors.New("云端文件已变化，请重新同步")

// PutIfUnchanged 用读取主文件时取得的强 ETag 保护替换操作，首次创建要求文件不存在。
func (c *Client) PutIfUnchanged(ctx context.Context, path string, data, previous []byte, revision string) error {
	if previous == nil {
		return c.put(ctx, path, data, "application/zip", "If-None-Match", "*")
	}
	if revision == "" || strings.HasPrefix(revision, "W/") {
		// 无强 ETag 时写前重新比较整个文件，尽量缩短并发覆盖窗口。
		current, tag, err := c.GetIfChanged(ctx, path, "")
		if errors.Is(err, ErrNotFound) || (err == nil && !bytes.Equal(current, previous)) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		revision = tag
	}
	if revision != "" && !strings.HasPrefix(revision, "W/") {
		return c.put(ctx, path, data, "application/zip", "If-Match", revision)
	}
	return c.Put(ctx, path, data, "application/zip")
}

// put 统一处理普通文件写入及主文件的条件写入。
func (c *Client) put(ctx context.Context, relPath string, data []byte, contentType, condition, revision string) error {
	target := c.buildURL(relPath, false)
	req, err := c.newRequest(ctx, http.MethodPut, target, bytes.NewReader(data))
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if condition != "" {
		req.Header.Set(condition, revision)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("上传同步文件失败：%w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	if condition != "" && (resp.StatusCode == http.StatusPreconditionFailed || resp.StatusCode == http.StatusConflict) {
		return ErrConflict
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("WebDAV 认证失败或无写入权限（HTTP %d）", resp.StatusCode)
	}
	return fmt.Errorf("上传同步文件失败（HTTP %d）", resp.StatusCode)
}

// ErrNotModified 表示同步包与上次读取的版本一致。
var ErrNotModified = errors.New("同步文件没有变化")

// Get 下载远端相对路径的完整内容。
func (c *Client) Get(ctx context.Context, relPath string) ([]byte, error) {
	data, _, err := c.GetIfChanged(ctx, relPath, "")
	return data, err
}

// GetIfChanged 使用 ETag 条件请求，服务器不提供 ETag 时读取完整文件。
func (c *Client) GetIfChanged(ctx context.Context, relPath, revision string) ([]byte, string, error) {
	target := c.buildURL(relPath, false)
	req, err := c.newRequest(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, "", err
	}
	if revision != "" {
		req.Header.Set("If-None-Match", revision)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("下载同步文件失败：%w", err)
	}
	defer resp.Body.Close()
	if revision != "" && resp.StatusCode == http.StatusNotModified {
		return nil, revision, ErrNotModified
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, "", ErrNotFound
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, "", fmt.Errorf("WebDAV 认证失败或无读取权限（HTTP %d）", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("下载同步文件失败（HTTP %d）", resp.StatusCode)
	}
	// 限制单次同步文件最大 64 MB，避免误读超大文件占满内存
	data, err := readSyncData(resp.Body, maxSyncBytes)
	if err != nil {
		return nil, "", fmt.Errorf("读取同步文件失败：%w", err)
	}
	return data, resp.Header.Get("ETag"), nil
}

// Delete 删除远端相对路径（404 视为已删除）。
func (c *Client) Delete(ctx context.Context, relPath string) error {
	target := c.buildURL(relPath, false)
	req, err := c.newRequest(ctx, http.MethodDelete, target, nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("删除远端文件失败：%w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if (resp.StatusCode >= 200 && resp.StatusCode < 300) || resp.StatusCode == http.StatusNotFound {
		return nil
	}
	return fmt.Errorf("删除远端文件失败（HTTP %d）", resp.StatusCode)
}

// TestReadWrite 验证连通性以及同步目录的真实读写权限（创建目录并写删极小探测文件）。
func (c *Client) TestReadWrite(ctx context.Context) error {
	if err := c.EnsureDir(ctx, ""); err != nil {
		return err
	}
	probeName := fmt.Sprintf(".anikino-probe-%d", time.Now().UnixNano())
	if err := c.Put(ctx, probeName, []byte("ok"), "text/plain; charset=utf-8"); err != nil {
		return err
	}
	_ = c.Delete(ctx, probeName)
	return nil
}

// ListDir 使用 PROPFIND (Depth: 1) 列出子目录下的文件条目（按修改时间倒序）。
func (c *Client) ListDir(ctx context.Context, subDir string) ([]RemoteEntry, error) {
	target := c.buildURL(subDir, true)
	const propfindBody = `<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:"><d:prop><d:resourcetype/><d:getcontentlength/><d:getlastmodified/><d:getetag/></d:prop></d:propfind>`
	req, err := c.newRequest(ctx, "PROPFIND", target, strings.NewReader(propfindBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", "1")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("列举远端目录失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("WebDAV 认证失败或无访问权限（HTTP %d）", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusMultiStatus && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return nil, fmt.Errorf("列举远端目录失败（HTTP %d）", resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}

	var ms davMultistatus
	if err := xml.Unmarshal(raw, &ms); err != nil {
		return nil, fmt.Errorf("解析 WebDAV 目录响应失败：%w", err)
	}

	reqPath := ""
	if parsed, err := url.Parse(target); err == nil {
		reqPath = strings.TrimRight(unescapePath(parsed.Path), "/")
	}

	entries := make([]RemoteEntry, 0, len(ms.Responses))
	for _, r := range ms.Responses {
		hrefPath := r.Href
		if parsed, err := url.Parse(r.Href); err == nil && parsed.Path != "" {
			hrefPath = parsed.Path
		}
		hrefPath = strings.TrimRight(unescapePath(hrefPath), "/")
		if hrefPath == "" || hrefPath == reqPath {
			continue
		}
		name := path.Base(hrefPath)
		if name == "" || name == "." || name == "/" {
			continue
		}
		var prop davProp
		for _, ps := range r.PropStats {
			if strings.Contains(ps.Status, "200") || prop.GetLastModified == "" {
				prop = ps.Prop
				if strings.Contains(ps.Status, "200") {
					break
				}
			}
		}
		size, _ := strconv.ParseInt(strings.TrimSpace(prop.GetContentLength), 10, 64)
		modMs := parseHTTPTime(prop.GetLastModified)
		entries = append(entries, RemoteEntry{
			Name:       name,
			IsDir:      prop.ResourceType.Collection != nil,
			Size:       size,
			ModifiedAt: modMs,
			ETag:       strings.Trim(strings.TrimSpace(prop.GetETag), `"`),
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].ModifiedAt != entries[j].ModifiedAt {
			return entries[i].ModifiedAt > entries[j].ModifiedAt
		}
		return entries[i].Name > entries[j].Name
	})
	return entries, nil
}

func unescapePath(p string) string {
	if s, err := url.PathUnescape(p); err == nil {
		return s
	}
	return p
}

func parseHTTPTime(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	layouts := []string{
		http.TimeFormat,
		time.RFC1123,
		time.RFC1123Z,
		time.RFC3339,
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

type davMultistatus struct {
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href      string        `xml:"href"`
	PropStats []davPropStat `xml:"propstat"`
}

type davPropStat struct {
	Status string  `xml:"status"`
	Prop   davProp `xml:"prop"`
}

type davProp struct {
	ResourceType     davResourceType `xml:"resourcetype"`
	GetContentLength string          `xml:"getcontentlength"`
	GetLastModified  string          `xml:"getlastmodified"`
	GetETag          string          `xml:"getetag"`
}

type davResourceType struct {
	Collection *struct{} `xml:"collection"`
}
