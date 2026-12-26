package mediafs

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

// OpenListFS 基于 OpenList / AList v3 原生 REST API 实现 mediafs.FS，
// 支持自动分页列目录、JWT 登录与自动续期、静态 Token、以及 302 真实网盘直链流式播放。
type OpenListFS struct {
	sourceID   string
	baseURL    *url.URL
	username   string
	password   string
	staticTok  string
	dirPass    string
	httpClient *http.Client

	tokMu      sync.RWMutex
	cachedTok  string
	rawBaseURL string
}

// NewOpenListFS 根据播放源配置构造 OpenList / AList 原生客户端。
// 认证优先级：
// 1) 若填写了 APIKey，则作为静态 Token 使用（此时若同时填写了 Password，将其作为目录访问密码）；
// 2) 否则若填写了 Username，则通过 /api/auth/login 登录换取 JWT；
// 3) 若两者均为空，则以匿名访客模式访问（适用于公开挂载的目录）。
func NewOpenListFS(src model.MediaSource) (*OpenListFS, error) {
	rawBase := strings.TrimSpace(src.URL)
	if rawBase == "" {
		return nil, errors.New("OpenList 服务器地址不能为空")
	}
	if !strings.Contains(rawBase, "://") {
		rawBase = "http://" + rawBase
	}
	u, err := url.Parse(rawBase)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("无效的 OpenList 地址：%s", src.URL)
	}
	u.Path = strings.TrimRight(u.Path, "/")

	tr := &http.Transport{
		Proxy:               netproxy.ProxyFunc(src.ProxyURL),
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     60 * time.Second,
	}
	if src.SkipTLSVerify {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   45 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("重定向次数过多")
			}
			// 302 跳转至真实网盘域名时剥离 OpenList 的 Authorization，避免泄露令牌或触发网盘 400/403
			if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				req.Header.Del("Authorization")
			}
			return nil
		},
	}

	staticTok := strings.TrimSpace(src.APIKey)
	username := strings.TrimSpace(src.Username)
	password := src.Password
	dirPass := ""
	if staticTok != "" && username == "" && password != "" {
		dirPass = password
		password = ""
	}

	return &OpenListFS{
		sourceID:   src.ID,
		baseURL:    u,
		username:   username,
		password:   password,
		staticTok:  staticTok,
		dirPass:    dirPass,
		httpClient: client,
		rawBaseURL: strings.TrimRight(u.String(), "/"),
	}, nil
}

func (o *OpenListFS) Scheme() string { return model.SourceOpenList }

func (o *OpenListFS) apiEndpoint(ep string) string {
	return o.rawBaseURL + ep
}

func (o *OpenListFS) currentToken() string {
	if o.staticTok != "" {
		return o.staticTok
	}
	o.tokMu.RLock()
	tok := o.cachedTok
	o.tokMu.RUnlock()
	return tok
}

func (o *OpenListFS) clearToken() {
	o.tokMu.Lock()
	o.cachedTok = ""
	o.tokMu.Unlock()
}

func (o *OpenListFS) login(ctx context.Context) (string, error) {
	if o.staticTok != "" {
		return o.staticTok, nil
	}
	if o.username == "" {
		return "", nil
	}
	payload := map[string]string{
		"username": o.username,
		"password": o.password,
	}
	bodyBytes, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.apiEndpoint("/api/auth/login"), bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", model.UserAgent())

	resp, err := o.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("OpenList 登录失败（HTTP %d）", resp.StatusCode)
	}
	var out struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("解析 OpenList 登录响应失败：%w", err)
	}
	if out.Code != 200 || strings.TrimSpace(out.Data.Token) == "" {
		msg := strings.TrimSpace(out.Message)
		if msg == "" {
			msg = fmt.Sprintf("错误码 %d", out.Code)
		}
		return "", fmt.Errorf("OpenList 登录失败：%s", msg)
	}
	o.tokMu.Lock()
	o.cachedTok = out.Data.Token
	o.tokMu.Unlock()
	return out.Data.Token, nil
}

func (o *OpenListFS) ensureToken(ctx context.Context) (string, error) {
	if tok := o.currentToken(); tok != "" {
		return tok, nil
	}
	return o.login(ctx)
}

func (o *OpenListFS) postAPI(ctx context.Context, endpoint string, reqBody any, outData any) error {
	tok, err := o.ensureToken(ctx)
	if err != nil {
		return err
	}
	code, msg, err := o.doPostAPI(ctx, endpoint, tok, reqBody, outData)
	if err != nil {
		return err
	}
	// JWT 过期时自动重新登录并重试一次
	if code == 401 && o.staticTok == "" && o.username != "" {
		o.clearToken()
		tok, loginErr := o.login(ctx)
		if loginErr != nil {
			return loginErr
		}
		code, msg, err = o.doPostAPI(ctx, endpoint, tok, reqBody, outData)
		if err != nil {
			return err
		}
	}
	if code != 200 {
		if msg == "" {
			msg = fmt.Sprintf("错误码 %d", code)
		}
		return fmt.Errorf("OpenList 接口 %s 失败（%d）：%s", endpoint, code, msg)
	}
	return nil
}

func (o *OpenListFS) doPostAPI(ctx context.Context, endpoint, token string, reqBody any, outData any) (int, string, error) {
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return 0, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.apiEndpoint(endpoint), bytes.NewReader(bodyBytes))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", model.UserAgent())
	if token != "" {
		req.Header.Set("Authorization", token)
	}
	resp, err := o.httpClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return 401, "未授权或令牌已失效", nil
	}
	if resp.StatusCode >= 400 {
		return resp.StatusCode, fmt.Sprintf("HTTP %d", resp.StatusCode), nil
	}
	var env struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&env); err != nil {
		return 0, "", fmt.Errorf("解析 OpenList 响应失败：%w", err)
	}
	if env.Code == 200 && outData != nil && len(env.Data) > 0 && string(env.Data) != "null" {
		if err := json.Unmarshal(env.Data, outData); err != nil {
			return 0, "", fmt.Errorf("解析 OpenList 数据失败：%w", err)
		}
	}
	return env.Code, strings.TrimSpace(env.Message), nil
}

func (o *OpenListFS) normalizeRel(p string) string {
	if _, _, rel, ok := ParseRemotePath(p); ok {
		return CleanRemoteRelPath(rel)
	}
	return CleanRemoteRelPath(p)
}

func (o *OpenListFS) formatURI(rel string) string {
	return FormatRemotePath(model.SourceOpenList, o.sourceID, rel)
}

type openListEntry struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	IsDir    bool   `json:"is_dir"`
	Modified string `json:"modified"`
	Sign     string `json:"sign"`
	RawURL   string `json:"raw_url"`
	Header   string `json:"header"`
}

func parseOpenListTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t
		}
	}
	return time.Time{}
}

// Test 校验 OpenList 连通性、鉴权状态与指定根目录可达性。
func (o *OpenListFS) Test(ctx context.Context, rootPath string) error {
	rel := o.normalizeRel(rootPath)
	req := map[string]any{
		"path":     rel,
		"password": o.dirPass,
		"page":     1,
		"per_page": 1,
		"refresh":  false,
	}
	var data struct {
		Total int `json:"total"`
	}
	return o.postAPI(ctx, "/api/fs/list", req, &data)
}

// ReadDir 使用 /api/fs/list 自动分页拉取目录全部子项（默认 refresh=false 保护网盘免触发风控）。
func (o *OpenListFS) ReadDir(ctx context.Context, dir string) ([]Entry, error) {
	rel := o.normalizeRel(dir)
	const perPage = 200
	var out []Entry
	for page := 1; page <= 100; page++ {
		req := map[string]any{
			"path":     rel,
			"password": o.dirPass,
			"page":     page,
			"per_page": perPage,
			"refresh":  false,
		}
		var data struct {
			Content []openListEntry `json:"content"`
			Total   int             `json:"total"`
		}
		if err := o.postAPI(ctx, "/api/fs/list", req, &data); err != nil {
			return nil, err
		}
		for _, item := range data.Content {
			name := strings.TrimSpace(item.Name)
			if name == "" || name == "." || name == ".." {
				continue
			}
			childRel := path.Join(rel, name)
			out = append(out, Entry{
				Name:    name,
				Path:    o.formatURI(childRel),
				IsDir:   item.IsDir,
				Size:    item.Size,
				ModTime: parseOpenListTime(item.Modified),
			})
		}
		if len(data.Content) < perPage || (data.Total > 0 && len(out) >= data.Total) {
			break
		}
	}
	return out, nil
}

// ListSubDirs 仅返回指定目录下的子目录列表（按名称排序，供前端远程目录浏览器使用）。
func (o *OpenListFS) ListSubDirs(ctx context.Context, dir string) ([]Entry, error) {
	all, err := o.ReadDir(ctx, dir)
	if err != nil {
		return nil, err
	}
	dirs := make([]Entry, 0, len(all))
	for _, e := range all {
		if e.IsDir {
			dirs = append(dirs, e)
		}
	}
	sort.Slice(dirs, func(i, j int) bool {
		return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name)
	})
	return dirs, nil
}

func (o *OpenListFS) fetchMeta(ctx context.Context, p string) (openListEntry, error) {
	rel := o.normalizeRel(p)
	req := map[string]any{
		"path":     rel,
		"password": o.dirPass,
	}
	var data openListEntry
	if err := o.postAPI(ctx, "/api/fs/get", req, &data); err != nil {
		return openListEntry{}, err
	}
	return data, nil
}

func (o *OpenListFS) Stat(ctx context.Context, p string) (Entry, error) {
	rel := o.normalizeRel(p)
	meta, err := o.fetchMeta(ctx, rel)
	if err != nil {
		return Entry{}, err
	}
	name := meta.Name
	if name == "" {
		name = path.Base(rel)
	}
	return Entry{
		Name:    name,
		Path:    o.formatURI(rel),
		IsDir:   meta.IsDir,
		Size:    meta.Size,
		ModTime: parseOpenListTime(meta.Modified),
	}, nil
}

// GetDirectURL 解析 OpenList 文件的真实播放/下载直链（优先 raw_url，缺省回退 /d/<path>?sign=...）与可选自定义请求头。
func (o *OpenListFS) GetDirectURL(ctx context.Context, p string) (string, map[string]string, error) {
	rel := o.normalizeRel(p)
	meta, err := o.fetchMeta(ctx, rel)
	if err != nil {
		return "", nil, err
	}
	headers := parseOpenListHeader(meta.Header)
	rawURL := strings.TrimSpace(meta.RawURL)
	if rawURL != "" {
		if strings.HasPrefix(rawURL, "/") {
			rawURL = o.rawBaseURL + rawURL
		}
		return rawURL, headers, nil
	}
	// 回退拼接 OpenList 标准下载路由 /d/<encodedPath>?sign=...
	segs := strings.Split(strings.TrimPrefix(rel, "/"), "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	fallback := o.rawBaseURL + "/d/" + strings.Join(segs, "/")
	if meta.Sign != "" {
		fallback += "?sign=" + url.QueryEscape(meta.Sign)
	}
	return fallback, headers, nil
}

func parseOpenListHeader(raw string) map[string]string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(raw), &m); err == nil && len(m) > 0 {
		return m
	}
	return nil
}

func (o *OpenListFS) ReadFile(ctx context.Context, p string) ([]byte, error) {
	resp, err := o.OpenStream(ctx, p, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("OpenList 读取文件失败（HTTP %d）", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 32<<20))
}

// OpenStream 以标准 HTTP Range 打开 OpenList 文件直链，供本地流代理直接转发给 libmpv 播放或缓存静态资源。
func (o *OpenListFS) OpenStream(ctx context.Context, p string, rangeHeader string) (*http.Response, error) {
	directURL, extraHeaders, err := o.GetDirectURL(ctx, p)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, directURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", model.UserAgent())
	for k, v := range extraHeaders {
		if strings.TrimSpace(k) != "" {
			req.Header.Set(k, v)
		}
	}
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	// 若直链仍指向 OpenList 同域（如 /d/ 代理下载），附带当前鉴权令牌
	if parsed, parseErr := url.Parse(directURL); parseErr == nil && strings.EqualFold(parsed.Host, o.baseURL.Host) {
		if tok := o.currentToken(); tok != "" {
			req.Header.Set("Authorization", tok)
		}
	}
	// 视频流播放不设总超时，由上层请求 ctx 控制断开
	streamClient := &http.Client{
		Transport:     o.httpClient.Transport,
		CheckRedirect: o.httpClient.CheckRedirect,
	}
	return streamClient.Do(req)
}

func (o *OpenListFS) WriteFile(_ context.Context, _ string, _ []byte) error {
	return errors.New("OpenList 播放源为只读模式，元数据仅保存于本地索引")
}

func (o *OpenListFS) Remove(_ context.Context, _ string) error {
	return errors.New("OpenList 播放源为只读模式，不支持删除远端文件")
}

func (o *OpenListFS) Join(elem ...string) string {
	if len(elem) == 0 {
		return o.formatURI("/")
	}
	first := o.normalizeRel(elem[0])
	parts := append([]string{first}, elem[1:]...)
	return o.formatURI(path.Join(parts...))
}

func (o *OpenListFS) Dir(p string) string {
	return o.formatURI(path.Dir(o.normalizeRel(p)))
}

func (o *OpenListFS) Base(p string) string {
	return path.Base(o.normalizeRel(p))
}

func (o *OpenListFS) Clean(p string) string {
	return o.formatURI(o.normalizeRel(p))
}
