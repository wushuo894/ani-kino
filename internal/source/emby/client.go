package emby

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

// ImageURLRewriter 将远端图片 URL 包装为本地磁盘缓存代理 URL。
type ImageURLRewriter func(sourceID, rawURL string) string

// Client 同时适配 Emby 与 Jellyfin REST API。
type Client struct {
	native     nativeCache
	rewriteImg ImageURLRewriter
}

// NewClient 创建 Emby / Jellyfin 适配器客户端。
func NewClient(rewriteImg ImageURLRewriter) *Client {
	return &Client{rewriteImg: rewriteImg}
}

// BuildHTTPClient 构造复用共享连接池、支持自签名 HTTPS 放行与全局代理的客户端。
func BuildHTTPClient(src model.MediaSource) *http.Client {
	skipTLS := src.SkipTLSVerifyForActiveLine()
	client := netproxy.SharedHTTPClient(skipTLS, 20*time.Second)
	if DynamicEndpointEnabled(src) {
		if entry, err := url.Parse(normalizeBaseURL(src.URL)); err == nil {
			client.Transport = dynamicTransport{client.Transport, src, entry}
			// 跳转解析由无凭据探测完成，正式请求不向新的主机转发凭据。
			client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
				previous := req.Response.Request.URL
				if len(via) >= 8 || req.URL.User != nil || (via[0].Method != http.MethodGet && via[0].Method != http.MethodHead) ||
					req.URL.Scheme != previous.Scheme || !strings.EqualFold(req.URL.Host, previous.Host) {
					return http.ErrUseLastResponse
				}
				return nil
			}
		}
	}
	return client
}

// Authenticate 执行登录或校验 API Key，补齐 Token 与 UserID。
func (c *Client) Authenticate(ctx context.Context, src *model.MediaSource) (authErr error) {
	base := normalizeBaseURL(src.URL)
	if base == "" {
		return errors.New("服务器地址不能为空")
	}
	src.URL = base
	stage := "probe"
	if DynamicEndpointEnabled(*src) {
		// 记录失败阶段，避免将服务器地址、令牌或密码写入日志。
		defer func() {
			if authErr != nil {
				log.Printf("[AniKino][Emby] dynamic_auth stage=%s error=%s", stage, netproxy.DiagnosticError(authErr))
			}
		}()
		endpoint, err := resolveDynamicEndpoint(ctx, *src, nil)
		if err != nil {
			return err
		}
		// 保留入口 URL，只持久化服务器身份，后续端口变化时校验同一台服务器。
		src.Extra = maps.Clone(src.Extra)
		src.Extra[dynamicServerID] = endpoint.serverID
	}
	httpClient := BuildHTTPClient(*src)

	// 1. 若提供了用户名与密码且尚无 Token，走 AuthenticateByName 登录
	if src.Token == "" && src.APIKey == "" && src.Username != "" {
		stage = "login"
		return c.authenticateByName(ctx, httpClient, src)
	}

	token := effectiveToken(*src)
	if token == "" {
		return errors.New("请提供用户名/密码或 API Key")
	}

	stage = "verify_token"
	// 2. 校验服务器凭据并补齐 UserID 与用户头像 Tag
	if src.UserID == "" {
		var users []struct {
			ID              string `json:"Id"`
			Name            string `json:"Name"`
			PrimaryImageTag string `json:"PrimaryImageTag"`
		}
		if err := c.getJSON(ctx, httpClient, *src, "/Users", &users); err != nil {
			return fmt.Errorf("校验服务器凭据失败：%w", err)
		}
		if len(users) == 0 {
			return errors.New("未查询到可用用户")
		}
		picked := users[0]
		if src.Username != "" {
			for _, u := range users {
				if strings.EqualFold(u.Name, src.Username) {
					picked = u
					break
				}
			}
		}
		src.UserID = picked.ID
		src.AvatarTag = picked.PrimaryImageTag
		return nil
	}

	var userInfo struct {
		PrimaryImageTag string `json:"PrimaryImageTag"`
	}
	err := c.getJSON(ctx, httpClient, *src, "/Users/"+url.PathEscape(src.UserID), &userInfo)
	if err == nil {
		src.AvatarTag = userInfo.PrimaryImageTag
		return nil
	}
	// 公开接口只能证明服务可达。已保存的账号会话收到 401 时，用账号密码重新登录一次。
	var status netproxy.HTTPStatusError
	if src.APIKey == "" && src.Username != "" && src.Password != "" &&
		errors.As(err, &status) && status.Code == http.StatusUnauthorized {
		stage = "renew_token"
		return c.authenticateByName(ctx, httpClient, src)
	}
	return fmt.Errorf("校验服务器凭据失败：%w", err)
}

// authenticateByName 发送一次账号密码登录，并在成功后更新用户会话。
func (c *Client) authenticateByName(ctx context.Context, httpClient *http.Client, src *model.MediaSource) error {
	payload := map[string]string{
		"Username": src.Username,
		"Pw":       src.Password,
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, src.URL+"/Users/AuthenticateByName", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", model.UserAgent())
	setRequestAuth(req, src.Type, "")

	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("连接服务器失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("登录失败（HTTP %d）：%s", resp.StatusCode, strings.TrimSpace(string(msg)))}
	}
	var authResp struct {
		AccessToken string `json:"AccessToken"`
		User        struct {
			ID              string `json:"Id"`
			PrimaryImageTag string `json:"PrimaryImageTag"`
		} `json:"User"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&authResp); err != nil {
		return fmt.Errorf("解析登录响应失败：%w", err)
	}
	if authResp.AccessToken == "" {
		return errors.New("服务器未返回有效 AccessToken")
	}
	src.Token = authResp.AccessToken
	if authResp.User.ID != "" {
		src.UserID = authResp.User.ID
	}
	src.AvatarTag = authResp.User.PrimaryImageTag
	return nil
}

// VerifyLineUser 确认备用入口接受原账号的令牌并返回同一个用户，避免公开接口误判。
func (c *Client) VerifyLineUser(ctx context.Context, src model.MediaSource) error {
	var user struct {
		ID string `json:"Id"`
	}
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, "/Users/"+url.PathEscape(src.UserID), &user); err != nil {
		return err
	}
	if user.ID != src.UserID {
		return errors.New("线路未返回当前账号的用户信息")
	}
	return nil
}

// BuildAvatarURL 仅在用户设置了头像时构造经本地磁盘缓存代理的头像 URL。
func (c *Client) BuildAvatarURL(src model.MediaSource) string {
	base := normalizeBaseURL(src.URL)
	token := effectiveToken(src)
	tag := strings.TrimSpace(src.AvatarTag)
	if base == "" || src.UserID == "" || token == "" || tag == "" {
		return ""
	}
	raw := fmt.Sprintf("%s/Users/%s/Images/Primary?maxWidth=96&quality=90&%s&tag=%s",
		base, url.PathEscape(src.UserID), mediaAuthQuery(src), url.QueryEscape(tag))
	return c.wrapImage(src, raw)
}

// CountItems 极速查询 Emby / Jellyfin 中电影与剧集的总作品数（Limit=0 仅取 TotalRecordCount）。
func (c *Client) CountItems(ctx context.Context, src model.MediaSource) (int, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return 0, err
	}
	httpClient := BuildHTTPClient(src)
	reqPath := fmt.Sprintf(
		"/Users/%s/Items?IncludeItemTypes=Series,Movie&Recursive=true&Limit=0",
		url.PathEscape(src.UserID),
	)
	var resp struct {
		TotalRecordCount int `json:"TotalRecordCount"`
	}
	if err := c.getJSON(ctx, httpClient, src, reqPath, &resp); err != nil {
		return 0, err
	}
	return resp.TotalRecordCount, nil
}

// CountLibraryItems 极速查询 Emby / Jellyfin 指定媒体库下的真实作品总数（Limit=0 仅取 TotalRecordCount）。
func (c *Client) CountLibraryItems(ctx context.Context, src model.MediaSource, libraryID string) (int, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return 0, err
	}
	libID := strings.TrimSpace(libraryID)
	if libID == "" {
		return c.CountItems(ctx, src)
	}
	httpClient := BuildHTTPClient(src)
	reqPath := fmt.Sprintf(
		"/Users/%s/Items?ParentId=%s&IncludeItemTypes=Series,Movie&Recursive=true&Limit=0",
		url.PathEscape(src.UserID), url.PathEscape(libID),
	)
	var resp struct {
		TotalRecordCount int `json:"TotalRecordCount"`
	}
	if err := c.getJSON(ctx, httpClient, src, reqPath, &resp); err != nil {
		return 0, err
	}
	return resp.TotalRecordCount, nil
}

// SearchItems 调用 Emby / Jellyfin 服务端关键字搜索接口。
func (c *Client) SearchItems(ctx context.Context, src model.MediaSource, query string) ([]model.MediaItem, error) {
	return c.SearchItemsLimited(ctx, src, query, 30)
}

// SearchItemsLimited 将跨源查询的候选上限交给媒体服务器。
func (c *Client) SearchItemsLimited(ctx context.Context, src model.MediaSource, query string, limit int) ([]model.MediaItem, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	if err := c.ensureReady(ctx, &src); err != nil {
		return nil, err
	}
	httpClient := BuildHTTPClient(src)
	path := fmt.Sprintf(
		"/Users/%s/Items?SearchTerm=%s&IncludeItemTypes=Series,Movie&Recursive=true&Fields=Overview,Genres,ProductionYear,PremiereDate,RunTimeTicks,CommunityRating,People,OriginalTitle,RecursiveItemCount,UserData,ProviderIds&Limit=%d",
		url.PathEscape(src.UserID), url.QueryEscape(query), limit,
	)
	var resp struct {
		Items []embyItem `json:"Items"`
	}
	if err := c.getJSON(ctx, httpClient, src, path, &resp); err != nil {
		return nil, err
	}
	out := make([]model.MediaItem, 0, len(resp.Items))
	for _, it := range resp.Items {
		out = append(out, c.convertMediaItem(src, it))
	}
	return out, nil
}

// ListSimilar 调用 Emby / Jellyfin 服务端相似推荐接口（/Items/{id}/Similar）。
func (c *Client) ListSimilar(ctx context.Context, src model.MediaSource, itemID string, limit int) ([]model.MediaItem, error) {
	if itemID == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 12
	}
	if err := c.ensureReady(ctx, &src); err != nil {
		return nil, err
	}
	httpClient := BuildHTTPClient(src)
	path := fmt.Sprintf(
		"/Items/%s/Similar?UserId=%s&Fields=Overview,Genres,ProductionYear,PremiereDate,RunTimeTicks,CommunityRating,OriginalTitle,RecursiveItemCount,UserData,ProviderIds&Limit=%d",
		url.PathEscape(itemID), url.PathEscape(src.UserID), limit,
	)
	var resp struct {
		Items []embyItem `json:"Items"`
	}
	if err := c.getJSON(ctx, httpClient, src, path, &resp); err != nil {
		return nil, err
	}
	out := make([]model.MediaItem, 0, len(resp.Items))
	for _, it := range resp.Items {
		out = append(out, c.convertMediaItem(src, it))
	}
	return out, nil
}

// FetchEpisodeMarkers 尝试拉取 Jellyfin MediaSegments / Intro Skipper 的片头片尾时间段。
func (c *Client) FetchEpisodeMarkers(ctx context.Context, src model.MediaSource, episodeID string) []model.EpisodeMarker {
	if episodeID == "" || c.ensureReady(ctx, &src) != nil {
		return nil
	}
	httpClient := BuildHTTPClient(src)
	// 1. 尝试 Jellyfin 10.10+ 标准 MediaSegments 接口
	var segResp struct {
		Items []struct {
			Type       string `json:"Type"`
			StartTicks int64  `json:"StartTicks"`
			EndTicks   int64  `json:"EndTicks"`
		} `json:"Items"`
	}
	if err := c.getJSON(ctx, httpClient, src, fmt.Sprintf("/MediaSegments/%s", url.PathEscape(episodeID)), &segResp); err == nil && len(segResp.Items) > 0 {
		out := make([]model.EpisodeMarker, 0, len(segResp.Items))
		for _, seg := range segResp.Items {
			low := strings.ToLower(seg.Type)
			var mkType string
			if strings.Contains(low, "intro") {
				mkType = "intro"
			} else if strings.Contains(low, "outro") || strings.Contains(low, "credit") {
				mkType = "credits"
			}
			if mkType != "" && seg.EndTicks > seg.StartTicks {
				out = append(out, model.EpisodeMarker{
					Type:     mkType,
					StartSec: float64(seg.StartTicks) / 10_000_000.0,
					EndSec:   float64(seg.EndTicks) / 10_000_000.0,
				})
			}
		}
		if len(out) > 0 {
			return out
		}
	}

	// 2. 兜底尝试 Intro Skipper 插件接口 (/Episode/{id}/IntroTimestamps)
	var introResp struct {
		Valid      bool    `json:"Valid"`
		IntroStart float64 `json:"IntroStart"`
		IntroEnd   float64 `json:"IntroEnd"`
	}
	if err := c.getJSON(ctx, httpClient, src, fmt.Sprintf("/Episode/%s/IntroTimestamps", url.PathEscape(episodeID)), &introResp); err == nil && introResp.Valid && introResp.IntroEnd > introResp.IntroStart {
		return []model.EpisodeMarker{
			{Type: "intro", StartSec: introResp.IntroStart, EndSec: introResp.IntroEnd},
		}
	}
	return nil
}

// ListResume 拉取 Emby / Jellyfin 的「继续观看」与「接下来观看（NextUp）」列表。
func (c *Client) ListResume(ctx context.Context, src model.MediaSource, limit int) ([]model.ContinueWatchingItem, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	httpClient := BuildHTTPClient(src)
	authQuery := mediaAuthQuery(src)

	var resumeResp struct {
		Items []embyItem `json:"Items"`
	}
	resumePath := fmt.Sprintf(
		"/Users/%s/Items/Resume?Recursive=true&Fields=Overview,ProductionYear,RunTimeTicks,UserData,ImageTags,BackdropImageTags,ProviderIds&MediaTypes=Video&Limit=%d",
		url.PathEscape(src.UserID), limit,
	)
	var nextUpResp struct {
		Items []embyItem `json:"Items"`
	}
	nextUpPath := fmt.Sprintf(
		"/Shows/NextUp?UserId=%s&Fields=Overview,ProductionYear,RunTimeTicks,UserData,ImageTags,BackdropImageTags,ProviderIds&Limit=%d",
		url.PathEscape(src.UserID), limit,
	)
	// 复用已经协商的能力，冷启动不为续播额外等待探测。原生服务按最近活动统一排序和分页。
	caps, _ := c.cachedNative(src)
	if caps.Features["MergedResume"] {
		if err := c.getJSON(ctx, httpClient, src, resumePath+"&IncludeNextUp=true&AniKinoCards=true", &resumeResp); err != nil {
			return nil, err
		}
	} else {
		// 兼容旧服务的双请求路径。单独请求下一集时，避免服务端在续播中重复计算。
		var requests sync.WaitGroup
		requests.Go(func() { _ = c.getJSON(ctx, httpClient, src, resumePath+"&IncludeNextUp=false", &resumeResp) })
		_ = c.getJSON(ctx, httpClient, src, nextUpPath, &nextUpResp)
		requests.Wait()
	}

	combined := append(resumeResp.Items, nextUpResp.Items...)
	out := make([]model.ContinueWatchingItem, 0, len(combined))
	seen := map[string]bool{}

	for _, it := range combined {
		cw, ok := c.convertContinueItem(src, authQuery, it, seen, false)
		if !ok {
			continue
		}
		out = append(out, cw)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// ListHistory 拉取 Emby / Jellyfin 服务端的观看历史（合并正在续播与按最后观看时间排序的已看电影/剧集）。
func (c *Client) ListHistory(ctx context.Context, src model.MediaSource, limit int) ([]model.ContinueWatchingItem, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 60
	}
	// 原生记录按播放会话分页，服务器暂时不可用时保留标准线路重试语义。
	if c.Native(ctx, src).Features["WatchHistory"] {
		return c.nativeHistory(ctx, src, limit)
	}
	httpClient := BuildHTTPClient(src)
	authQuery := mediaAuthQuery(src)

	var resumeResp struct {
		Items []embyItem `json:"Items"`
	}
	resumePath := fmt.Sprintf(
		"/Users/%s/Items/Resume?Recursive=true&Fields=Overview,ProductionYear,RunTimeTicks,UserData,ImageTags,BackdropImageTags,ProviderIds&MediaTypes=Video&Limit=%d",
		url.PathEscape(src.UserID), limit,
	)
	var playedResp struct {
		Items []embyItem `json:"Items"`
	}
	playedPath := fmt.Sprintf(
		"/Users/%s/Items?Recursive=true&Filters=IsPlayed&IncludeItemTypes=Episode,Movie&SortBy=DatePlayed&SortOrder=Descending&Fields=Overview,ProductionYear,RunTimeTicks,UserData,ImageTags,BackdropImageTags,ProviderIds&Limit=%d",
		url.PathEscape(src.UserID), limit,
	)
	// 并行读取续播和已看历史，保留各自的网络错误供线路恢复使用。
	var requests sync.WaitGroup
	var firstErr error
	requests.Go(func() { firstErr = c.getJSON(ctx, httpClient, src, resumePath, &resumeResp) })
	secondErr := c.getJSON(ctx, httpClient, src, playedPath, &playedResp)
	requests.Wait()

	combined := append(resumeResp.Items, playedResp.Items...)
	out := make([]model.ContinueWatchingItem, 0, len(combined))
	seen := map[string]bool{}
	for _, it := range combined {
		cw, ok := c.convertContinueItem(src, authQuery, it, seen, true)
		if !ok {
			continue
		}
		out = append(out, cw)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	if len(out) > limit {
		out = out[:limit]
	}
	// 返回网络失败供宿主尝试备用线路，同时保留已收到的部分历史。
	if netproxy.IsConnectionFailure(firstErr) || secondErr == nil {
		return out, firstErr
	}
	return out, secondErr
}

func (c *Client) convertContinueItem(src model.MediaSource, authQuery string, it embyItem, seen map[string]bool, history bool) (model.ContinueWatchingItem, bool) {
	targetItemID := it.ID
	title := it.Name
	mediaType := model.MediaMovie
	if strings.EqualFold(it.Type, "Episode") && it.SeriesID != "" {
		targetItemID = it.SeriesID
		if it.SeriesName != "" {
			title = it.SeriesName
		}
		mediaType = model.MediaSeries
	}
	// 续播每部作品只取一条，观看记录保留每个不同分集。
	recordKey := targetItemID
	if history {
		recordKey = it.ID
	}
	if targetItemID == "" || recordKey == "" || seen[recordKey] {
		return model.ContinueWatchingItem{}, false
	}
	seen[recordKey] = true

	thumbURL := ""
	if len(it.ParentBackdropImageTags) > 0 && it.ParentBackdropItemID != "" {
		thumbURL = c.wrapImage(src, fmt.Sprintf("%s/Items/%s/Images/Backdrop/0?maxWidth=520&quality=90&tag=%s&%s",
			src.URL, url.PathEscape(it.ParentBackdropItemID), url.QueryEscape(it.ParentBackdropImageTags[0]), authQuery))
	} else if len(it.BackdropImageTags) > 0 {
		thumbURL = c.wrapImage(src, fmt.Sprintf("%s/Items/%s/Images/Backdrop/0?maxWidth=520&quality=90&tag=%s&%s",
			src.URL, url.PathEscape(it.ID), url.QueryEscape(it.BackdropImageTags[0]), authQuery))
	} else if tag := it.ImageTags["Primary"]; tag != "" {
		thumbURL = c.wrapImage(src, fmt.Sprintf("%s/Items/%s/Images/Primary?maxWidth=520&quality=90&tag=%s&%s",
			src.URL, url.PathEscape(it.ID), url.QueryEscape(tag), authQuery))
	} else if it.SeriesID != "" && it.SeriesPrimaryImageTag != "" {
		thumbURL = c.wrapImage(src, fmt.Sprintf("%s/Items/%s/Images/Primary?maxWidth=520&quality=90&tag=%s&%s",
			src.URL, url.PathEscape(it.SeriesID), url.QueryEscape(it.SeriesPrimaryImageTag), authQuery))
	}

	durSec := float64(it.RunTimeTicks) / 10_000_000.0
	posSec := float64(it.UserData.PlaybackPositionTicks) / 10_000_000.0
	pct := 0
	if durSec > 0 && posSec > 0 {
		pct = int(posSec * 100 / durSec)
		if pct > 100 {
			pct = 100
		}
	} else if it.UserData.Played {
		pct = 100
	}

	updatedAt := parseEmbyTimestamp(it.UserData.LastPlayedDate)

	seasonVal := 0
	if it.ParentIndexNumber != nil {
		seasonVal = *it.ParentIndexNumber
	}

	// 剧集的续播快照来自单集，使用首页作品索引补全剧集 ID。
	var tmdbID, bangumiID int
	if strings.EqualFold(it.Type, "Movie") {
		tmdbID, bangumiID = extractProviderIDs(it.ProviderIds)
	}

	return model.ContinueWatchingItem{
		HistoryID: "remote:" + src.ID + ":" + it.ID,
		Item: model.MediaItem{
			ID:          targetItemID,
			LibraryID:   it.LibraryID,
			SourceID:    src.ID,
			SourceType:  src.Type,
			MediaType:   mediaType,
			TMDBID:      tmdbID,
			BangumiID:   bangumiID,
			Title:       title,
			BackdropURL: thumbURL,
			PosterURL:   thumbURL,
		},
		EpisodeID:    it.ID,
		Season:       seasonVal,
		Episode:      float64(it.IndexNumber),
		EpisodeTitle: it.Name,
		PositionSec:  posSec,
		DurationSec:  durSec,
		ProgressPct:  pct,
		Completed:    it.UserData.Played,
		UpdatedAt:    updatedAt,
	}, true
}

func parseEmbyTimestamp(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UnixMilli()
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UnixMilli()
	}
	return 0
}

// ListShelves 拉取 Emby / Jellyfin 的真实媒体库（Views）及其下最新条目，用于首页按库分排展示。
func (c *Client) ListShelves(ctx context.Context, src model.MediaSource, perShelfLimit int) ([]model.MediaShelf, error) {
	return c.ListShelvesWithPreview(ctx, src, perShelfLimit, nil)
}

// ListShelvesWithPreview 在查询管理权限和精确总数的结果返回前发布海报行。
func (c *Client) ListShelvesWithPreview(ctx context.Context, src model.MediaSource, perShelfLimit int, publish func([]model.MediaShelf)) ([]model.MediaShelf, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return nil, err
	}
	if perShelfLimit <= 0 {
		perShelfLimit = 24
	}
	// 聚合响应已经包含封面、数量和权限，无需再次发布同一份预览。
	if c.Native(ctx, src).Features["HomeShelves"] && perShelfLimit <= 48 {
		if shelves, err := c.NativeShelves(ctx, src, "", perShelfLimit); err == nil {
			return shelves, nil
		}
	}
	httpClient := BuildHTTPClient(src)
	authQuery := mediaAuthQuery(src)

	// 权限读取与视图、海报请求独立。失败退出时取消权限请求。
	permissionCtx, cancelPermission := context.WithCancel(ctx)
	defer cancelPermission()
	permission := make(chan bool, 1)
	go func() { permission <- c.IsAdministrator(permissionCtx, src) }()

	var viewsResp struct {
		Items []struct {
			ID             string            `json:"Id"`
			Name           string            `json:"Name"`
			CollectionType string            `json:"CollectionType"`
			ImageTags      map[string]string `json:"ImageTags"`
		}
	}
	viewsPath := fmt.Sprintf("/Users/%s/Views", url.PathEscape(src.UserID))
	if err := c.getJSON(ctx, httpClient, src, viewsPath, &viewsResp); err != nil {
		return nil, err
	}

	// 限并发读取各媒体库最新入库列表，保持服务端视图的原始顺序。
	slotShelves := make([]*model.MediaShelf, len(viewsResp.Items))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup

	for idx, v := range viewsResp.Items {
		// 跳过音乐、相册、书籍、直播等非影视库
		ct := strings.ToLower(v.CollectionType)
		if ct == "music" || ct == "photos" || ct == "books" || ct == "livetv" || ct == "playlists" {
			continue
		}
		wg.Add(1)
		go func(i int, viewID, viewName, collType, primaryTag string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			coverURL := ""
			if primaryTag != "" {
				// 媒体库封面不传 maxWidth/quality，避免 Emby/Jellyfin 服务端静态重编码丢弃 GIF/动态 WebP 动画帧。
				coverURL = c.wrapImage(src, fmt.Sprintf("%s/Items/%s/Images/Primary?tag=%s&%s",
					src.URL, url.PathEscape(viewID), url.QueryEscape(primaryTag), authQuery))
			}

			// 优先使用 Emby / Jellyfin 官方 /Items/Latest?GroupItems=true，按「最新一集更新/入库时间」自动把追更番剧顶到最前
			latestPath := fmt.Sprintf(
				"/Users/%s/Items/Latest?ParentId=%s&GroupItems=true&IncludeItemTypes=Series,Movie&Fields=Overview,Genres,ProductionYear,PremiereDate,RunTimeTicks,CommunityRating,CriticRating,OfficialRating,DateCreated,DateLastMediaAdded,People,OriginalTitle,RecursiveItemCount,UserData&Limit=%d",
				url.PathEscape(src.UserID), url.PathEscape(viewID), perShelfLimit,
			)
			var latestItems []embyItem
			if err := c.getJSON(ctx, httpClient, src, latestPath, &latestItems); err != nil || len(latestItems) == 0 {
				fallbackPath := fmt.Sprintf(
					"/Users/%s/Items?ParentId=%s&IncludeItemTypes=Series,Movie&Recursive=true&Fields=Overview,Genres,ProductionYear,PremiereDate,RunTimeTicks,CommunityRating,CriticRating,OfficialRating,DateCreated,DateLastMediaAdded,People,OriginalTitle,RecursiveItemCount,UserData,ProviderIds&SortBy=DateLastContentAdded,DateCreated,SortName&SortOrder=Descending&Limit=%d",
					url.PathEscape(src.UserID), url.PathEscape(viewID), perShelfLimit,
				)
				var itemsResp struct {
					Items []embyItem `json:"Items"`
				}
				if err := c.getJSON(ctx, httpClient, src, fallbackPath, &itemsResp); err != nil || len(itemsResp.Items) == 0 {
					return
				}
				latestItems = itemsResp.Items
			}

			converted := make([]model.MediaItem, 0, len(latestItems))
			for _, it := range latestItems {
				converted = append(converted, c.convertMediaItem(src, it))
			}

			slotShelves[i] = &model.MediaShelf{
				ID:         viewID,
				SourceID:   src.ID,
				SourceType: src.Type,
				Title:      viewName,
				CoverURL:   coverURL,
				Collection: collType,
				TotalCount: len(converted),
				Items:      converted,
			}
		}(idx, v.ID, v.Name, v.CollectionType, v.ImageTags["Primary"])
	}
	wg.Wait()

	shelves := make([]model.MediaShelf, 0, len(viewsResp.Items))
	for _, sh := range slotShelves {
		if sh != nil {
			shelves = append(shelves, *sh)
		}
	}
	if publish != nil && len(shelves) > 0 {
		publish(slices.Clone(shelves))
	}

	// 只给取满预览条数的媒体库补查总数，避免阻塞首批海报。
	var counts errgroup.Group
	counts.SetLimit(4)
	for i, shelf := range shelves {
		if len(shelf.Items) >= perShelfLimit {
			counts.Go(func() error {
				if total, err := c.CountLibraryItems(ctx, src, shelf.ID); err == nil && total > shelf.TotalCount {
					shelves[i].TotalCount = total
				}
				return nil
			})
		}
	}
	_ = counts.Wait()
	canScan := <-permission
	for i := range shelves {
		shelves[i].CanScan = canScan
	}
	return shelves, nil
}

// shelfItemsPath 让首屏分页和完整列表使用相同的海报字段与图像限制。
func shelfItemsPath(src model.MediaSource, parentID, order string, ascending bool) string {
	direction := "Descending"
	if ascending {
		direction = "Ascending"
	}
	return fmt.Sprintf(
		"/Users/%s/Items?ParentId=%s&IncludeItemTypes=Series,Movie&Recursive=true&Fields=SortName,Overview,Genres,ProductionYear,PremiereDate,RunTimeTicks,CommunityRating,CriticRating,OfficialRating,DateCreated,DateLastMediaAdded,People,OriginalTitle,RecursiveItemCount,UserData,ProviderIds&SortBy=%s&SortOrder=%s&EnableImageTypes=Primary,Backdrop,Thumb,Logo,Banner&ImageTypeLimit=1",
		url.PathEscape(src.UserID), url.QueryEscape(parentID), order, direction,
	)
}

// QueryShelfPage 让服务端先筛选和排序，再返回请求位置附近的一页作品。
func (c *Client) QueryShelfPage(ctx context.Context, src model.MediaSource, parentID, sortKey string, ascending bool, start int, filter model.ShelfFilter) (model.MediaShelfPage, error) {
	out := model.MediaShelfPage{Items: []model.MediaItem{}}
	var order string
	switch sortKey {
	case "updated":
		order = "DateCreated,SortName"
	case "rating":
		order = "CommunityRating,SortName"
	case "year":
		order = "ProductionYear,SortName"
	case "premiered":
		order = "PremiereDate,SortName"
	case "officialRating":
		order = "OfficialRating,SortName"
	case "criticRating":
		order = "CriticRating,SortName"
	case "lastPlayed":
		order = "DatePlayed,SortName"
	case "runtime":
		order = "Runtime,SortName"
	case "title":
		order = "SortName"
	case "lastEpisodeAdded":
		order = "DateLastContentAdded,DateCreated,SortName"
	case "lastEpisodeReleased":
		if src.Type != model.SourceEmby {
			return out, errors.New("当前播放源不支持服务端发布日期排序")
		}
		order = "LastContentPremiereDate,SortName"
	default:
		return out, errors.New("不支持此媒体库分页排序")
	}
	return c.queryShelfItems(ctx, src, parentID, order, ascending, start, 50, filter)
}

// ListGenreCandidates selects a small set of shows and films from the supplied genre.
func (c *Client) ListGenreCandidates(ctx context.Context, src model.MediaSource, genre string, limit int) ([]model.MediaItem, error) {
	page, err := c.queryShelfItems(ctx, src, "", "CommunityRating,SortName", false, 0, limit, model.ShelfFilter{Genre: genre})
	return page.Items[:min(len(page.Items), limit)], err
}

// ListRandomShelfItems 一次返回少量随机作品，供前端连续选片时复用。
func (c *Client) ListRandomShelfItems(ctx context.Context, src model.MediaSource, parentID string, filter model.ShelfFilter, limit int) ([]model.MediaItem, error) {
	page, err := c.queryShelfItems(ctx, src, parentID, "Random", true, 0, limit, filter)
	if err != nil {
		return nil, err
	}
	return page.Items[:min(len(page.Items), limit)], nil
}

// queryShelfItems 复用媒体库的筛选参数和海报字段，调用方决定排序及返回条数。
func (c *Client) queryShelfItems(ctx context.Context, src model.MediaSource, parentID, order string, ascending bool, start, limit int, filter model.ShelfFilter) (model.MediaShelfPage, error) {
	out := model.MediaShelfPage{Items: []model.MediaItem{}}
	if start < 0 {
		return out, errors.New("媒体库分页起点不能为负数")
	}
	if err := c.ensureReady(ctx, &src); err != nil {
		return out, err
	}
	out.Start = start
	path := fmt.Sprintf("%s&StartIndex=%d&Limit=%d", shelfItemsPath(src, parentID, order, ascending), start, limit)
	query := url.Values{}
	if parentID == "" {
		// 全源查询不带父目录，收藏首页也使用相同的分页路径。
		path = strings.Replace(path, "?ParentId=&", "?", 1)
	}
	// Jellyfin Web 将字母作为分页筛选条件，# 使用 A 之前的标题范围。
	if src.Type == model.SourceJellyfin && filter.TitleInitial != "" {
		initial := filter.TitleInitial
		switch {
		case initial == "#":
			query.Set("NameLessThan", "A")
		case len(initial) == 1 && initial[0] >= 'A' && initial[0] <= 'Z':
			query.Set("NameStartsWith", initial)
		default:
			return out, errors.New("无效的标题首字母")
		}
	}
	if filter.Genre != "" {
		query.Set("Genres", filter.Genre)
	}
	if filter.Year > 0 {
		query.Set("Years", strconv.Itoa(filter.Year))
	}
	if filter.Keyword != "" {
		query.Set("SearchTerm", filter.Keyword)
	}
	if filter.Actor != "" {
		query.Set("Person", filter.Actor)
	}
	if filter.MinRating > 0 {
		query.Set("MinCommunityRating", strconv.FormatFloat(filter.MinRating, 'f', -1, 64))
	}
	flags := make([]string, 0, 3)
	if filter.Played == "watched" {
		flags = append(flags, "IsPlayed")
	} else if filter.Played == "unwatched" {
		flags = append(flags, "IsUnplayed")
	}
	if filter.Favorite {
		flags = append(flags, "IsFavorite")
	}
	if filter.Resumable {
		flags = append(flags, "IsResumable")
	}
	if len(flags) > 0 {
		query.Set("Filters", strings.Join(flags, ","))
	}
	if len(query) > 0 {
		path += "&" + query.Encode()
	}
	var page struct {
		Items            []embyItem `json:"Items"`
		TotalRecordCount int        `json:"TotalRecordCount"`
	}
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &page); err != nil {
		return out, err
	}
	out.Total = page.TotalRecordCount
	for _, item := range page.Items {
		out.Items = append(out.Items, c.convertMediaItem(src, item))
	}
	next := start + len(page.Items)
	if len(page.Items) > 0 && (next < out.Total || out.Total == 0 && len(page.Items) >= limit) {
		out.NextStart = next
	}
	return out, nil
}

// ListShelfTitlePrefixes 读取 Emby 对当前媒体库实际存在的标题索引前缀。
func (c *Client) ListShelfTitlePrefixes(ctx context.Context, src model.MediaSource, shelfID string, ascending bool) ([]string, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return nil, err
	}
	direction := "Descending"
	if ascending {
		direction = "Ascending"
	}
	path := fmt.Sprintf("/Items/Prefixes?IncludeItemTypes=Series,Movie&Recursive=true&ParentId=%s&UserId=%s&SortOrder=%s",
		url.QueryEscape(shelfID), url.QueryEscape(src.UserID), direction)
	var response []struct{ Name string }
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &response); err != nil {
		return nil, err
	}
	prefixes := make([]string, 0, len(response))
	for _, entry := range response {
		prefixes = append(prefixes, entry.Name)
	}
	return prefixes, nil
}

// GetShelfTitleOffset 只统计目标前缀之前的作品数，不读取海报数据。
func (c *Client) GetShelfTitleOffset(ctx context.Context, src model.MediaSource, shelfID, prefix string, ascending bool) (int, error) {
	if prefix != "#" && (len(prefix) != 1 || prefix[0] < 'A' || prefix[0] > 'Z') {
		return 0, errors.New("无效的标题索引")
	}
	if ascending && prefix == "#" || !ascending && prefix == "Z" {
		return 0, nil
	}
	if err := c.ensureReady(ctx, &src); err != nil {
		return 0, err
	}
	filter := "NameLessThan=" + prefix
	if !ascending {
		next := "A"
		if prefix != "#" {
			next = string(prefix[0] + 1)
		}
		filter = "NameStartsWithOrGreater=" + next
	}
	path := fmt.Sprintf("/Users/%s/Items?IncludeItemTypes=Series,Movie&Recursive=true&ParentId=%s&EnableImages=false&EnableUserData=false&Limit=0&%s",
		url.PathEscape(src.UserID), url.QueryEscape(shelfID), filter)
	var count struct{ TotalRecordCount int }
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &count); err != nil {
		return 0, err
	}
	return count.TotalRecordCount, nil
}

// ListFolderEntries 按 Emby / Jellyfin 真实文件夹层级（Recursive=false）返回指定 ParentId 下的直接子文件夹与作品。
func (c *Client) ListFolderEntries(ctx context.Context, src model.MediaSource, parentID string, start int) (model.FolderBrowseResult, error) {
	out := model.FolderBrowseResult{
		FolderID: parentID,
		Entries:  []model.FolderEntry{},
	}
	if err := c.ensureReady(ctx, &src); err != nil {
		return out, err
	}
	httpClient := BuildHTTPClient(src)
	reqPath := fmt.Sprintf(
		"/Users/%s/Items?ParentId=%s&Recursive=false&Fields=Overview,Genres,ProductionYear,PremiereDate,RunTimeTicks,CommunityRating,CriticRating,OfficialRating,DateCreated,DateLastMediaAdded,OriginalTitle,RecursiveItemCount,ChildCount,UserData,ProviderIds&SortBy=IsFolder,SortName&SortOrder=Ascending&StartIndex=%d&Limit=50",
		url.PathEscape(src.UserID), url.QueryEscape(parentID), start,
	)
	var resp struct {
		Total int `json:"TotalRecordCount"`
		Items []struct {
			embyItem
			IsFolder   bool `json:"IsFolder"`
			ChildCount int  `json:"ChildCount"`
		} `json:"Items"`
	}
	if err := c.getJSON(ctx, httpClient, src, reqPath, &resp); err != nil {
		return out, err
	}

	if end := start + len(resp.Items); len(resp.Items) > 0 && (end < resp.Total || resp.Total == 0 && len(resp.Items) == 50) {
		out.NextStart = end
	}

	authQuery := mediaAuthQuery(src)
	folders := make([]model.FolderEntry, 0)
	items := make([]model.FolderEntry, 0)

	for _, raw := range resp.Items {
		t := strings.TrimSpace(raw.Type)
		// 电影与剧集直接展示为可点击进详情页的海报卡片，普通目录/合集/媒体库节点则作为子文件夹可继续下钻
		isPlayableItem := strings.EqualFold(t, "Movie") || strings.EqualFold(t, "Series") || strings.EqualFold(t, "Video") || strings.EqualFold(t, "Episode")
		if raw.IsFolder && !isPlayableItem {
			posterURL := ""
			if tag := raw.ImageTags["Primary"]; tag != "" {
				posterURL = c.wrapImage(src, fmt.Sprintf("%s/Items/%s/Images/Primary?maxWidth=420&quality=90&tag=%s&%s",
					src.URL, url.PathEscape(raw.ID), url.QueryEscape(tag), authQuery))
			}
			cnt := raw.ChildCount
			if cnt <= 0 {
				cnt = raw.RecursiveItemCount
			}
			folders = append(folders, model.FolderEntry{
				ID:        raw.ID,
				Name:      strings.TrimSpace(raw.Name),
				Kind:      "folder",
				ItemCount: cnt,
				PosterURL: posterURL,
			})
			continue
		}
		if !isPlayableItem {
			continue
		}
		mi := c.convertMediaItem(src, raw.embyItem)
		miCopy := mi
		items = append(items, model.FolderEntry{
			ID:        mi.ID,
			Name:      mi.Title,
			Kind:      "item",
			PosterURL: mi.PosterURL,
			Item:      &miCopy,
		})
	}

	out.Entries = append(out.Entries, folders...)
	out.Entries = append(out.Entries, items...)
	return out, nil
}

// ListCollections checks one small BoxSet page for actual members in the selected library.
func (c *Client) ListCollections(ctx context.Context, src model.MediaSource, shelfID, keyword string, start int) (model.FolderBrowseResult, error) {
	out := model.FolderBrowseResult{Entries: []model.FolderEntry{}}
	if shelfID == "" {
		return out, nil
	}
	if err := c.ensureReady(ctx, &src); err != nil {
		return out, err
	}
	const size = 8
	args := url.Values{
		"IncludeItemTypes": {"BoxSet"}, "Recursive": {"true"}, "SortBy": {"SortName"},
		"SortOrder": {"Ascending"}, "Limit": {strconv.Itoa(size)}, "StartIndex": {strconv.Itoa(start)},
	}
	if keyword != "" {
		args.Set("SearchTerm", keyword)
	}
	var boxes struct {
		Total int        `json:"TotalRecordCount"`
		Items []embyItem `json:"Items"`
	}
	path := fmt.Sprintf("/Users/%s/Items?%s", url.PathEscape(src.UserID), args.Encode())
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &boxes); err != nil {
		return out, err
	}
	boxes.Items = boxes.Items[:min(len(boxes.Items), size)]
	pages := make([]model.MediaShelfPage, len(boxes.Items))
	var work errgroup.Group
	work.SetLimit(4)
	for i, box := range boxes.Items {
		if box.ID == "" || !strings.EqualFold(box.Type, "BoxSet") {
			continue
		}
		work.Go(func() error {
			var err error
			pages[i], err = c.queryShelfItems(ctx, src, box.ID, "SortName", true, 0, 16, model.ShelfFilter{})
			return err
		})
	}
	if err := work.Wait(); err != nil {
		return out, err
	}
	var candidates []model.MediaItem
	for _, page := range pages {
		candidates = append(candidates, page.Items...)
	}
	members, err := c.shelfCollectionMembers(ctx, src, shelfID, candidates)
	if err != nil {
		return out, err
	}
	for i, box := range boxes.Items {
		page := pages[i]
		count := 0
		for _, item := range page.Items {
			if members[item.ID] {
				count++
			}
		}
		if count == 0 {
			continue
		}
		if page.NextStart > 0 {
			count = 0 // 只在完整读取了小合集时显示准确的本库数量。
		}
		out.Entries = append(out.Entries, model.FolderEntry{
			ID: box.ID, Name: box.Name, Kind: "collection", ItemCount: count, PosterURL: c.convertMediaItem(src, box).PosterURL,
		})
	}
	if end := start + len(boxes.Items); len(boxes.Items) > 0 && (end < boxes.Total || boxes.Total == 0 && len(boxes.Items) == size) {
		out.NextStart = end
	}
	return out, nil
}

// ListScopedCollectionPage intersects one raw collection page with the current library.
func (c *Client) ListScopedCollectionPage(ctx context.Context, src model.MediaSource, shelfID, collectionID, keyword string, start int) (model.MediaShelfPage, error) {
	out := model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}
	if shelfID == "" || collectionID == "" {
		return out, nil
	}
	if err := c.ensureReady(ctx, &src); err != nil {
		return out, err
	}
	page, err := c.queryShelfItems(ctx, src, collectionID, "DateCreated,SortName", false, start, 50, model.ShelfFilter{Keyword: keyword})
	if err != nil {
		return out, err
	}
	members, err := c.shelfCollectionMembers(ctx, src, shelfID, page.Items)
	if err != nil {
		return out, err
	}
	for _, item := range page.Items {
		if members[item.ID] {
			item.LibraryID = shelfID
			out.Items = append(out.Items, item)
		}
	}
	out.NextStart = page.NextStart
	return out, nil
}

// shelfCollectionMembers asks the server to resolve selected IDs inside one library, without walking its catalogue.
func (c *Client) shelfCollectionMembers(ctx context.Context, src model.MediaSource, shelfID string, candidates []model.MediaItem) (map[string]bool, error) {
	requested := make(map[string]bool, len(candidates))
	ids := make([]string, 0, len(candidates))
	for _, item := range candidates {
		if item.ID != "" && !requested[item.ID] {
			requested[item.ID] = true
			ids = append(ids, item.ID)
		}
	}
	confirmed := make(map[string]bool, len(ids))
	parents := make(map[string][]string)
	for batch := range slices.Chunk(ids, 50) {
		args := url.Values{"ParentId": {shelfID}, "Ids": {strings.Join(batch, ",")}, "Recursive": {"true"},
			"IncludeItemTypes": {"Movie,Series"}, "Fields": {"ParentId"}, "EnableImages": {"false"}, "Limit": {strconv.Itoa(len(batch))}}
		if src.Type == model.SourceEmby {
			args.Set("GroupItemsIntoCollections", "false")
		} else {
			args.Set("CollapseBoxSetItems", "false")
		}
		var response struct {
			Items []embyItem `json:"Items"`
		}
		path := fmt.Sprintf("/Users/%s/Items?%s", url.PathEscape(src.UserID), args.Encode())
		if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &response); err != nil {
			return nil, err
		}
		for _, item := range response.Items {
			if !slices.Contains(batch, item.ID) {
				continue
			}
			if item.ParentID == shelfID {
				confirmed[item.ID] = true
				continue
			}
			parent := item.ParentID
			if parent == "" {
				parent = item.ID
			}
			parents[parent] = append(parents[parent], item.ID)
		}
	}
	// Some versions prioritize Ids over ParentId. Confirm nested items through their real ancestors.
	var jobs errgroup.Group
	jobs.SetLimit(4)
	var mu sync.Mutex
	for parent, children := range parents {
		jobs.Go(func() error {
			var ancestors []embyItem
			path := fmt.Sprintf("/Items/%s/Ancestors?UserId=%s", url.PathEscape(parent), url.QueryEscape(src.UserID))
			if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &ancestors); err != nil {
				if netproxy.IsConnectionFailure(err) {
					return err
				}
				return nil
			}
			if slices.ContainsFunc(ancestors, func(item embyItem) bool { return item.ID == shelfID }) {
				mu.Lock()
				for _, id := range children {
					confirmed[id] = true
				}
				mu.Unlock()
			}
			return nil
		})
	}
	return confirmed, jobs.Wait()
}

// ListWorkCollection uses reverse membership where supported, otherwise validates a small set of matching BoxSets.
func (c *Client) ListWorkCollection(ctx context.Context, src model.MediaSource, item model.MediaItem, limit int) (string, []model.MediaItem, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return "", nil, err
	}
	var response struct {
		Items []embyItem `json:"Items"`
	}
	client := BuildHTTPClient(src)
	path := fmt.Sprintf("/Items/%s/Collections?UserId=%s&Limit=3", url.PathEscape(item.ID), url.QueryEscape(src.UserID))
	err := c.getJSON(ctx, client, src, path, &response)
	if err == nil {
		for _, box := range response.Items[:min(3, len(response.Items))] {
			if box.ID != "" && strings.EqualFold(box.Type, "BoxSet") {
				page, err := c.queryShelfItems(ctx, src, box.ID, "PremiereDate,SortName", true, 0, limit, model.ShelfFilter{})
				if err != nil || len(page.Items) > 1 {
					return box.Name, page.Items, err
				}
			}
		}
		return "", nil, nil
	}
	var status netproxy.HTTPStatusError
	if !errors.As(err, &status) || (status.Code != 400 && status.Code != 404 && status.Code != 405 && status.Code != 501) {
		return "", nil, err
	}

	// 兼容暂未提供反向查询的服务端。关键词只用于定位候选，必须确认实际成员 ID。
	keyword := strings.TrimSpace(item.Title)
	if keyword == "" {
		return "", nil, nil
	}
	args := url.Values{"IncludeItemTypes": {"BoxSet"}, "Recursive": {"true"}, "SearchTerm": {keyword}, "Limit": {"6"}}
	path = fmt.Sprintf("/Users/%s/Items?%s", url.PathEscape(src.UserID), args.Encode())
	response.Items = nil
	if err := c.getJSON(ctx, client, src, path, &response); err != nil {
		return "", nil, err
	}
	for _, box := range response.Items[:min(6, len(response.Items))] {
		if box.ID == "" || !strings.EqualFold(box.Type, "BoxSet") {
			continue
		}
		page, err := c.queryShelfItems(ctx, src, box.ID, "PremiereDate,SortName", true, 0, limit, model.ShelfFilter{})
		if err != nil {
			return "", nil, err
		}
		if len(page.Items) > 1 && slices.ContainsFunc(page.Items, func(member model.MediaItem) bool {
			return member.ID == item.ID
		}) {
			return box.Name, page.Items, nil
		}
	}
	return "", nil, nil
}

// GetItemLibraryID 查询指定作品所属的顶层媒体库（CollectionFolder）ID，用于按媒体库控制弹幕等策略。
func (c *Client) GetItemLibraryID(ctx context.Context, src model.MediaSource, itemID string) (string, error) {
	if itemID == "" {
		return "", nil
	}
	if err := c.ensureReady(ctx, &src); err != nil {
		return "", err
	}
	httpClient := BuildHTTPClient(src)
	var ancestors []struct {
		ID   string `json:"Id"`
		Type string `json:"Type"`
	}
	reqPath := fmt.Sprintf("/Items/%s/Ancestors?UserId=%s", url.PathEscape(itemID), url.QueryEscape(src.UserID))
	if err := c.getJSON(ctx, httpClient, src, reqPath, &ancestors); err != nil {
		return "", err
	}
	for _, a := range ancestors {
		if strings.EqualFold(a.Type, "CollectionFolder") && a.ID != "" {
			return a.ID, nil
		}
	}
	if len(ancestors) > 0 {
		return ancestors[len(ancestors)-1].ID, nil
	}
	return "", nil
}

// GetWorkSummary loads metadata without fetching the series' episodes.
func (c *Client) GetWorkSummary(ctx context.Context, src model.MediaSource, itemID string) (model.MediaItem, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return model.MediaItem{}, err
	}
	var raw embyItem
	path := fmt.Sprintf("/Users/%s/Items/%s?Fields=ProviderIds,OriginalTitle,ProductionYear,RecursiveItemCount,UserData,Taglines",
		url.PathEscape(src.UserID), url.PathEscape(itemID))
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &raw); err != nil {
		return model.MediaItem{}, err
	}
	return c.convertMediaItem(src, raw), nil
}

// GetPlayDetail 拉取单个 Emby / Jellyfin 作品的剧场详情与多版本单集列表。
func (c *Client) GetPlayDetail(ctx context.Context, src model.MediaSource, itemID string) (*model.PlayDetail, error) {
	return c.playDetail(ctx, src, itemID, false)
}

// GetPlayOverview 只在浏览和播放时延迟展开分卷，下载、历史管理等调用仍可获取完整列表。
func (c *Client) GetPlayOverview(ctx context.Context, src model.MediaSource, itemID string) (*model.PlayDetail, error) {
	return c.playDetail(ctx, src, itemID, true)
}

// playDetail 共享条目与选集请求，按调用场景选择分卷加载策略。
func (c *Client) playDetail(ctx context.Context, src model.MediaSource, itemID string, lazy bool) (*model.PlayDetail, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return nil, err
	}
	httpClient := BuildHTTPClient(src)

	var rawItem embyItem
	itemPath := fmt.Sprintf(
		"/Users/%s/Items/%s?Fields=Overview,Taglines,Genres,ProductionYear,PremiereDate,RunTimeTicks,CommunityRating,People,MediaSources,PartCount,Path,OriginalTitle,RecursiveItemCount,UserData,CanDownload,ProviderIds",
		url.PathEscape(src.UserID),
		url.PathEscape(itemID),
	)
	if err := c.getJSON(ctx, httpClient, src, itemPath, &rawItem); err != nil {
		return nil, err
	}

	item := c.convertMediaItem(src, rawItem)
	entries := []embyItem{rawItem}

	var nextUp string
	var outlined bool
	series := strings.EqualFold(rawItem.Type, "Series")
	// 老 Emby 详情与开播流程不插入网络探测，仅使用后台已协商结果或明确选择的原生入口。
	caps, known := c.cachedNative(src)
	if lazy && series && !known && (src.Extra["aniKinoNative"] == "true" || src.Extra["aniKinoServerId"] != "") {
		caps = c.Native(ctx, src)
	}
	if lazy && series && caps.Features["SeasonOutline"] {
		entries, nextUp, outlined = c.nativeOutline(ctx, src, itemID)
	}
	if series && !outlined {
		epPath := fmt.Sprintf(
			"/Shows/%s/Episodes?UserId=%s&Fields=Overview,PremiereDate,RunTimeTicks,MediaSources,PartCount,Path,UserData,CanDownload",
			url.PathEscape(itemID),
			url.QueryEscape(src.UserID),
		)
		var epResp struct {
			Items []embyItem `json:"Items"`
		}
		if err := c.getJSON(ctx, httpClient, src, epPath, &epResp); err != nil {
			return nil, err
		}
		entries = epResp.Items
	}

	// 先按服务端条目和版本展开，再补齐各自的连续分卷。分卷不计入集数。
	var eps []model.EpisodeItem
	var index model.EpisodePartIndex
	if lazy {
		eps, index = c.playbackOutline(ctx, httpClient, src, item.ID, entries)
	} else {
		eps = c.expandPlaybackItems(ctx, httpClient, src, item.ID, entries)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// 普通条目维持原有统计，存在分卷时以服务端的原始集数为准。
	item.EpisodeCount = len(eps)
	if slices.ContainsFunc(eps, func(ep model.EpisodeItem) bool { return ep.PartCount > 1 }) {
		item.EpisodeCount = len(entries)
	}
	item.TotalEpisodes = max(item.TotalEpisodes, item.EpisodeCount)

	lastEpID, lastPos := pickResumeEpisode(eps)
	if outlined {
		// 无多版本的队列与分集一一对应，标记切季时需要补全的最小条目。
		for i := range eps {
			eps[i].OutlineOnly = entries[i].OutlineOnly
			eps[i].MediaPending = true
		}
		for _, ep := range eps {
			if ep.ID == nextUp {
				lastEpID, lastPos = ep.ID, ep.PositionSec
				break
			}
		}
	}
	return &model.PlayDetail{
		PartIndex:     index,
		Item:          item,
		Episodes:      eps,
		LastEpisodeID: lastEpID,
		LastPosition:  lastPos,
	}, nil
}

// GetUserPolicy 一次查询当前 Emby / Jellyfin 账号的管理员权限与媒体下载权限（Policy.EnableContentDownloading）。
// 仅当服务端明确返回用户信息时 err 为 nil；网络异常或超时会返回 err，供调用方避免错误结果污染权限缓存。
func (c *Client) GetUserPolicy(ctx context.Context, src model.MediaSource) (isAdmin bool, canDownload bool, err error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return false, false, err
	}
	if src.UserID == "" {
		// 仅配置全局 API Key 且未绑定具体用户时默认视为管理员令牌
		hasKey := strings.TrimSpace(src.APIKey) != ""
		return hasKey, hasKey, nil
	}
	httpClient := BuildHTTPClient(src)
	var user struct {
		Policy struct {
			IsAdministrator          bool `json:"IsAdministrator"`
			EnableContentDownloading bool `json:"EnableContentDownloading"`
		} `json:"Policy"`
	}
	if err := c.getJSON(ctx, httpClient, src, "/Users/"+url.PathEscape(src.UserID), &user); err != nil {
		return false, false, err
	}
	return user.Policy.IsAdministrator, user.Policy.EnableContentDownloading, nil
}

// IsAdministrator 判断当前 Emby / Jellyfin 账号是否具备管理员权限。
func (c *Client) IsAdministrator(ctx context.Context, src model.MediaSource) bool {
	isAdmin, _, err := c.GetUserPolicy(ctx, src)
	return err == nil && isAdmin
}

// downloadAuthHeader uses an independent client identity for download traffic.
func downloadAuthHeader(token string) string {
	header := fmt.Sprintf(`%s Client="%s", Device="%s", DeviceId="anikino-dl-desktop", Version="%s"`,
		"MediaBrowser", model.DownloadClientName, model.PlatformLabel(), model.CurrentAppVersion())
	if token != "" {
		header += fmt.Sprintf(`, Token="%s"`, token)
	}
	return header
}

func (c *Client) ensureReady(ctx context.Context, src *model.MediaSource) error {
	if src.UserID == "" || effectiveToken(*src) == "" {
		return c.Authenticate(ctx, src)
	}
	src.URL = normalizeBaseURL(src.URL)
	return nil
}

func (c *Client) getJSON(ctx context.Context, httpClient *http.Client, src model.MediaSource, reqPath string, out any) error {
	req, err := newAPIRequest(ctx, http.MethodGet, src, reqPath, nil)
	if err != nil {
		return err
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("请求失败（HTTP %d）：%s", resp.StatusCode, strings.TrimSpace(string(msg)))}
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *Client) doRequest(ctx context.Context, httpClient *http.Client, src model.MediaSource, method, reqPath string) error {
	req, err := newAPIRequest(ctx, method, src, reqPath, nil)
	if err != nil {
		return err
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("操作失败（HTTP %d）：%s", resp.StatusCode, strings.TrimSpace(string(msg)))}
	}
	return nil
}

// firstTagline 按服务端顺序读取第一条非空的宣传语。
func firstTagline(taglines []string) string {
	for _, raw := range taglines {
		if tagline := strings.TrimSpace(raw); tagline != "" {
			return tagline
		}
	}
	return ""
}

func (c *Client) convertMediaItem(src model.MediaSource, it embyItem) model.MediaItem {
	mediaType := model.MediaSeries
	if strings.EqualFold(it.Type, "Movie") {
		mediaType = model.MediaMovie
	}
	premiered := ""
	if len(it.PremiereDate) >= 10 {
		premiered = it.PremiereDate[:10]
	}
	runtimeMin := int(it.RunTimeTicks / 600_000_000)

	actors := make([]model.Actor, 0, len(it.People))
	director := ""
	for _, p := range it.People {
		if p.Name == "" {
			continue
		}
		if director == "" && strings.EqualFold(p.Type, "Director") {
			director = strings.TrimSpace(p.Name)
		}
		// 演职员展示限 24 人，但导演可能排在展示范围之后。
		if len(actors) >= 24 {
			if director != "" {
				break
			}
			continue
		}
		thumb := ""
		if p.PrimaryImageTag != "" && p.ID != "" {
			thumb = c.wrapImage(src, fmt.Sprintf("%s/Items/%s/Images/Primary?maxWidth=180&tag=%s&%s",
				src.URL, url.PathEscape(p.ID), url.QueryEscape(p.PrimaryImageTag), mediaAuthQuery(src)))
		}
		actors = append(actors, model.Actor{
			Name:  p.Name,
			Role:  p.Role,
			Thumb: thumb,
			Type:  p.Type,
		})
	}

	authQuery := mediaAuthQuery(src)
	posterURL := ""
	if tag := it.ImageTags["Primary"]; tag != "" {
		posterURL = c.wrapImage(src, fmt.Sprintf("%s/Items/%s/Images/Primary?maxWidth=420&quality=90&tag=%s&%s",
			src.URL, url.PathEscape(it.ID), url.QueryEscape(tag), authQuery))
	}
	backdropURL := ""
	var backdropURLs []string
	if len(it.BackdropImageTags) > 0 {
		limit := len(it.BackdropImageTags)
		if limit > 12 {
			limit = 12
		}
		backdropURLs = make([]string, 0, limit)
		for i := 0; i < limit; i++ {
			tag := it.BackdropImageTags[i]
			u := c.wrapImage(src, fmt.Sprintf("%s/Items/%s/Images/Backdrop/%d?maxWidth=1440&quality=90&tag=%s&%s",
				src.URL, url.PathEscape(it.ID), i, url.QueryEscape(tag), authQuery))
			if u != "" {
				backdropURLs = append(backdropURLs, u)
			}
		}
		if len(backdropURLs) > 0 {
			backdropURL = backdropURLs[0]
		}
	}
	logoURL := ""
	if tag := it.ImageTags["Logo"]; tag != "" {
		logoURL = c.wrapImage(src, fmt.Sprintf("%s/Items/%s/Images/Logo?maxWidth=520&tag=%s&%s",
			src.URL, url.PathEscape(it.ID), url.QueryEscape(tag), authQuery))
	}
	// 单独保留横版缩略图，避免缩略图视图误用竖版封面。
	thumbURL := ""
	if tag := it.ImageTags["Thumb"]; tag != "" {
		thumbURL = c.wrapImage(src, fmt.Sprintf("%s/Items/%s/Images/Thumb?maxWidth=640&quality=90&tag=%s&%s",
			src.URL, url.PathEscape(it.ID), url.QueryEscape(tag), authQuery))
	}
	// 横幅是独立的图片类型，只为服务端标记存在的横幅构建地址。
	bannerURL := ""
	if tag := it.ImageTags["Banner"]; tag != "" {
		bannerURL = c.wrapImage(src, fmt.Sprintf("%s/Items/%s/Images/Banner?maxWidth=960&quality=90&tag=%s&%s",
			src.URL, url.PathEscape(it.ID), url.QueryEscape(tag), authQuery))
	}

	dateAdded := parseEmbyTimestamp(it.DateCreated)
	lastEpAdded := parseEmbyTimestamp(it.DateLastMediaAdded)
	if lastEpAdded == 0 {
		lastEpAdded = dateAdded
	}
	lastPlayed := parseEmbyTimestamp(it.UserData.LastPlayedDate)
	updatedAt := lastEpAdded
	if updatedAt == 0 {
		updatedAt = dateAdded
	}

	tmdbID, bangumiID := extractProviderIDs(it.ProviderIds)
	return model.MediaItem{
		ID:                 it.ID,
		LibraryID:          it.LibraryID,
		SourceID:           src.ID,
		SourceType:         src.Type,
		MediaType:          mediaType,
		Title:              it.Name,
		SortName:           it.SortName,
		OriginalTitle:      it.OriginalTitle,
		Plot:               it.Overview,
		Tagline:            firstTagline(it.Taglines),
		Rating:             it.CommunityRating,
		Year:               it.ProductionYear,
		Premiered:          premiered,
		Runtime:            runtimeMin,
		Genres:             nonNilStrings(it.Genres),
		Actors:             actors,
		PosterURL:          posterURL,
		BackdropURL:        backdropURL,
		BackdropURLs:       backdropURLs,
		LogoURL:            logoURL,
		ThumbURL:           thumbURL,
		BannerURL:          bannerURL,
		TotalEpisodes:      it.RecursiveItemCount,
		EpisodeCount:       it.RecursiveItemCount,
		Favorite:           it.UserData.IsFavorite,
		Played:             it.UserData.Played,
		UpdatedAt:          updatedAt,
		DateAdded:          dateAdded,
		LastEpisodeAddedAt: lastEpAdded,
		LastPlayedAt:       lastPlayed,
		CriticRating:       it.CriticRating,
		OfficialRating:     it.OfficialRating,
		Director:           director,
		TMDBID:             tmdbID,
		BangumiID:          bangumiID,
	}
}

// extractProviderIDs 从 Emby/Jellyfin 的 ProviderIds 映射中提取 TMDB ID 与 Bangumi ID。
func extractProviderIDs(pids map[string]string) (tmdbID int, bangumiID int) {
	for k, v := range pids {
		val := strings.TrimSpace(v)
		if val == "" {
			continue
		}
		lk := strings.ToLower(strings.TrimSpace(k))
		switch {
		case lk == "tmdb" && tmdbID == 0:
			if n, err := strconv.Atoi(val); err == nil && n > 0 {
				tmdbID = n
			}
		case (lk == "bangumi" || lk == "bgm" || lk == "bgmtv" || lk == "bangumitv") && bangumiID == 0:
			if n, err := strconv.Atoi(val); err == nil && n > 0 {
				bangumiID = n
			}
		}
	}
	return tmdbID, bangumiID
}

// FindMatchingWorksByID 查询真实元数据 ID，只接受结果中能核实的同类型作品。
func (c *Client) FindMatchingWorksByID(ctx context.Context, src model.MediaSource, work model.WorkIdentity, limit int) ([]model.MediaItem, error) {
	if src.Type == model.SourceJellyfin {
		// Jellyfin 的列表接口没有外部 ID 筛选，只用标题缩小候选范围。
		if work.Title == "" || (work.TMDBID <= 0 && work.BangumiID <= 0) {
			return nil, nil
		}
		candidates, err := c.SearchItemsLimited(ctx, src, work.Title, 20)
		if err != nil {
			return nil, err
		}
		items := make([]model.MediaItem, 0, limit)
		for _, item := range candidates {
			if matchesExternalID(work, item) {
				items = append(items, item)
				if len(items) == limit {
					break
				}
			}
		}
		return items, nil
	}
	providerIDs := make([]string, 0, 3)
	if work.TMDBID > 0 {
		providerIDs = append(providerIDs, fmt.Sprintf("tmdb.%d", work.TMDBID))
	}
	if work.BangumiID > 0 {
		providerIDs = append(providerIDs, fmt.Sprintf("bangumi.%d", work.BangumiID), fmt.Sprintf("bgm.%d", work.BangumiID))
	}
	if len(providerIDs) == 0 {
		return []model.MediaItem{}, nil
	}
	if err := c.ensureReady(ctx, &src); err != nil {
		return nil, err
	}
	itemType := "Series,Movie"
	switch work.MediaType {
	case model.MediaSeries:
		itemType = "Series"
	case model.MediaMovie:
		itemType = "Movie"
	}
	path := fmt.Sprintf("/Users/%s/Items?IncludeItemTypes=%s&Recursive=true&AnyProviderIdEquals=%s&Fields=ProviderIds,ProductionYear,OriginalTitle,RecursiveItemCount&Limit=%d",
		url.PathEscape(src.UserID), itemType, url.QueryEscape(strings.Join(providerIDs, ",")), limit)
	var response struct {
		Items []embyItem `json:"Items"`
	}
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &response); err != nil {
		return nil, err
	}
	items := make([]model.MediaItem, 0, limit)
	for _, entry := range response.Items {
		item := c.convertMediaItem(src, entry)
		if matchesExternalID(work, item) {
			items = append(items, item)
			if len(items) == limit {
				break
			}
		}
	}
	return items, nil
}

// matchesExternalID requires a provider ID actually returned by the server.
func matchesExternalID(work model.WorkIdentity, item model.MediaItem) bool {
	work.Title = ""
	if work.MediaType == "" {
		work.MediaType = item.MediaType
	}
	return work.MatchesWork(item.MediaType, item.Title, item.Year, item.TMDBID, item.BangumiID)
}

// FindByExternalID resolves an ID-only link. Jellyfin uses metadata titles as search hints.
func (c *Client) FindByExternalID(ctx context.Context, src model.MediaSource, work model.WorkIdentity, titles []string) (*model.MediaItem, error) {
	if src.Type == model.SourceJellyfin {
		for _, title := range titles {
			work.Title = title
			items, err := c.FindMatchingWorksByID(ctx, src, work, 1)
			if err != nil {
				return nil, err
			}
			if len(items) > 0 {
				return &items[0], nil
			}
		}
		return nil, nil
	}
	items, err := c.FindMatchingWorksByID(ctx, src, work, 5)
	if err != nil || len(items) == 0 {
		return nil, err
	}
	return &items[0], nil
}

func (c *Client) expandEpisodeVersions(src model.MediaSource, itemID string, ep embyItem) []model.EpisodeItem {
	// 严格保留 S00 特别篇（ParentIndexNumber == 0），避免与 S01E01 冲突被误合并为多版本
	season := 1
	if strings.EqualFold(ep.Type, "Movie") {
		season = 1
	} else if ep.ParentIndexNumber != nil {
		season = *ep.ParentIndexNumber
		if season < 0 {
			season = 0
		}
	} else if strings.Contains(strings.ToLower(ep.SeasonName), "special") || strings.Contains(ep.SeasonName, "特别") {
		season = 0
	}
	epNum := float64(ep.IndexNumber)
	if epNum <= 0 {
		epNum = 1
	}
	aired := ""
	if len(ep.PremiereDate) >= 10 {
		aired = ep.PremiereDate[:10]
	}
	runtimeStr := ""
	if mins := int(ep.RunTimeTicks / 600_000_000); mins > 0 {
		runtimeStr = fmt.Sprintf("%d 分钟", mins)
	}
	authQuery := mediaAuthQuery(src)
	thumbURL := ""
	if tag := ep.ImageTags["Primary"]; tag != "" {
		thumbURL = c.wrapImage(src, fmt.Sprintf("%s/Items/%s/Images/Primary?maxWidth=480&quality=90&tag=%s&%s",
			src.URL, url.PathEscape(ep.ID), url.QueryEscape(tag), authQuery))
	}
	seasonTitle := ep.SeasonName
	if seasonTitle == "" {
		if strings.EqualFold(ep.Type, "Movie") {
			seasonTitle = "正片"
		} else if season == 0 {
			seasonTitle = "特别篇"
		} else {
			seasonTitle = fmt.Sprintf("第 %d 季", season)
		}
	}

	posSec := float64(ep.UserData.PlaybackPositionTicks) / 10_000_000.0
	durSec := float64(ep.RunTimeTicks) / 10_000_000.0

	if len(ep.MediaSources) == 0 {
		streamURL := fmt.Sprintf("%s/Videos/%s/stream?static=true&%s", src.URL, url.PathEscape(ep.ID), authQuery)
		return []model.EpisodeItem{{
			CanDownload:       ep.CanDownload,
			ID:                ep.ID,
			ItemID:            itemID,
			Season:            season,
			SeasonTitle:       seasonTitle,
			Episode:           epNum,
			EpisodeTitle:      ep.Name,
			Overview:          ep.Overview,
			Aired:             aired,
			Runtime:           runtimeStr,
			FilePath:          ep.Path,
			FileName:          ep.Name,
			ThumbURL:          thumbURL,
			StreamURL:         streamURL,
			Subtitles:         []model.SubtitleTrack{},
			Played:            ep.UserData.Played,
			PositionSec:       posSec,
			DurationSec:       durSec,
			PlaybackUpdatedAt: parseEmbyTimestamp(ep.UserData.LastPlayedDate),
		}}
	}

	out := make([]model.EpisodeItem, 0, len(ep.MediaSources))
	for idx, ms := range ep.MediaSources {
		epID := ep.ID
		if idx > 0 {
			epID = ep.ID + "::" + ms.ID
		}
		streamURL := fmt.Sprintf("%s/Videos/%s/stream?static=true&MediaSourceId=%s&%s",
			src.URL, url.PathEscape(ep.ID), url.QueryEscape(ms.ID), authQuery)

		subs := make([]model.SubtitleTrack, 0)
		tracks := make([]model.MediaTrack, 0, len(ms.MediaStreams))
		for _, st := range ms.MediaStreams {
			if track, ok := st.detailTrack(); ok {
				tracks = append(tracks, track)
			}
			if !strings.EqualFold(st.Type, "Subtitle") {
				continue
			}
			title := st.DisplayTitle
			if title == "" {
				title = st.Language
			}
			subURL := ""
			if st.IsExternal {
				ext := normalizeSubtitleExt(st.Codec)
				subURL = fmt.Sprintf("%s/Videos/%s/%s/Subtitles/%d/Stream.%s?%s",
					src.URL, url.PathEscape(ep.ID), url.PathEscape(ms.ID), st.Index, url.PathEscape(ext), authQuery)
			}
			subs = append(subs, model.SubtitleTrack{
				Title:       title,
				Language:    st.Language,
				Format:      st.Codec,
				URL:         subURL,
				SourceIndex: &st.Index,
			})
		}

		videoRes, videoW, videoH, videoCodec, videoRange, bitrate := detectEmbyVideoSpecs(ms.Name, ms.Path, ms.Bitrate, ms.MediaStreams)

		out = append(out, model.EpisodeItem{
			ID:                epID,
			ItemID:            itemID,
			Season:            season,
			SeasonTitle:       seasonTitle,
			Episode:           epNum,
			EpisodeTitle:      ep.Name,
			Overview:          ep.Overview,
			Aired:             aired,
			Runtime:           runtimeStr,
			FilePath:          ms.Path,
			FileName:          ms.Name,
			ExtName:           strings.ToUpper(ms.Container),
			FileSize:          ms.Size,
			ThumbURL:          thumbURL,
			StreamURL:         streamURL,
			VersionLabel:      ms.Name,
			VideoResolution:   videoRes,
			VideoWidth:        videoW,
			VideoHeight:       videoH,
			VideoCodec:        videoCodec,
			VideoRange:        videoRange,
			Bitrate:           bitrate,
			CanDownload:       ep.CanDownload,
			Subtitles:         subs,
			MediaTracks:       tracks,
			Played:            ep.UserData.Played,
			PositionSec:       posSec,
			DurationSec:       durSec,
			PlaybackUpdatedAt: parseEmbyTimestamp(ep.UserData.LastPlayedDate),
		})
	}
	return out
}

// embyMediaStream 描述 Emby / Jellyfin 单个音视频或字幕流字段。
type embyMediaStream struct {
	Index                int     `json:"Index"`
	Type                 string  `json:"Type"`
	Codec                string  `json:"Codec"`
	Title                string  `json:"Title"`
	Language             string  `json:"Language"`
	DisplayTitle         string  `json:"DisplayTitle"`
	IsExternal           bool    `json:"IsExternal"`
	Width                int     `json:"Width"`
	Height               int     `json:"Height"`
	BitRate              int64   `json:"BitRate"`
	VideoRange           string  `json:"VideoRange"`
	VideoRangeType       string  `json:"VideoRangeType"`
	ExtendedVideoType    string  `json:"ExtendedVideoType"`
	ExtendedVideoSubType string  `json:"ExtendedVideoSubType"`
	ColorTransfer        string  `json:"ColorTransfer"`
	ColorPrimaries       string  `json:"ColorPrimaries"`
	Profile              string  `json:"Profile"`
	AverageFrameRate     float64 `json:"AverageFrameRate"`
	RealFrameRate        float64 `json:"RealFrameRate"`
	BitDepth             int     `json:"BitDepth"`
	Channels             int     `json:"Channels"`
	ChannelLayout        string  `json:"ChannelLayout"`
	SampleRate           int     `json:"SampleRate"`
	IsDefault            *bool   `json:"IsDefault"`
	IsForced             *bool   `json:"IsForced"`
}

// detailTrack 将服务端轨道字段转换为详情数据，排除附件等非播放轨道。
func (st embyMediaStream) detailTrack() (model.MediaTrack, bool) {
	kind := strings.ToLower(st.Type)
	if kind != "video" && kind != "audio" && kind != "subtitle" {
		return model.MediaTrack{}, false
	}
	title := st.Title
	if title == "" {
		title = st.DisplayTitle
	}
	frameRate := st.AverageFrameRate
	if frameRate <= 0 {
		frameRate = st.RealFrameRate
	}
	return model.MediaTrack{
		Type: kind, Title: title, Language: st.Language, Codec: st.Codec, Profile: st.Profile,
		Width: st.Width, Height: st.Height, FrameRate: frameRate, Bitrate: st.BitRate, BitDepth: st.BitDepth,
		Channels: st.Channels, Layout: st.ChannelLayout, SampleRate: st.SampleRate,
		IsDefault: st.IsDefault, IsForced: st.IsForced, External: st.IsExternal,
		SourceIndex: &st.Index,
	}, true
}

// detectEmbyVideoSpecs 从 Emby/Jellyfin MediaSource 与主视频流中精准解析分辨率、动态范围（含 DV/HDR10+/HDR Vivid/HDR10/HLG/HDR/SDR）、编码与码率。
func detectEmbyVideoSpecs(msName, msPath string, msBitrate int64, streams []embyMediaStream) (resolution string, width, height int, codec, videoRange string, bitrate int64) {
	bitrate = msBitrate
	var videoStream *embyMediaStream
	for i := range streams {
		if strings.EqualFold(streams[i].Type, "Video") {
			videoStream = &streams[i]
			break
		}
	}
	if videoStream == nil {
		return "", 0, 0, "", "", bitrate
	}

	width = videoStream.Width
	height = videoStream.Height
	switch {
	case width >= 7000 || height >= 4000:
		resolution = "8K"
	case width >= 3600 || height >= 2000:
		resolution = "4K"
	case width >= 2400 || height >= 1350:
		resolution = "2K"
	case width >= 1800 || height >= 1000:
		resolution = "1080P"
	case width >= 1200 || height >= 680:
		resolution = "720P"
	case width > 0 || height > 0:
		resolution = "SD"
	}

	rawCodec := strings.ToUpper(strings.TrimSpace(videoStream.Codec))
	switch rawCodec {
	case "HEVC", "H265", "H.265":
		codec = "HEVC"
	case "H264", "AVC", "H.264":
		codec = "H.264"
	default:
		codec = rawCodec
	}

	if bitrate <= 0 && videoStream.BitRate > 0 {
		bitrate = videoStream.BitRate
	}

	extType := strings.ToUpper(strings.TrimSpace(videoStream.ExtendedVideoType))
	vrType := strings.ToUpper(strings.TrimSpace(videoStream.VideoRangeType))
	vr := strings.ToUpper(strings.TrimSpace(videoStream.VideoRange))
	display := strings.ToUpper(videoStream.DisplayTitle)
	title := strings.ToUpper(videoStream.Title)
	ct := strings.ToLower(strings.TrimSpace(videoStream.ColorTransfer))
	combinedHints := strings.ToUpper(msName + " " + msPath + " " + videoStream.Title + " " + videoStream.DisplayTitle)

	switch {
	case strings.Contains(combinedHints, "HDR VIVID") ||
		strings.Contains(combinedHints, "HDR.VIVID") ||
		strings.Contains(combinedHints, "HDRVIVID") ||
		strings.Contains(combinedHints, "HDR_VIVID") ||
		strings.Contains(combinedHints, "CUVA") ||
		strings.Contains(msName, "菁彩") ||
		strings.Contains(msPath, "菁彩") ||
		strings.Contains(videoStream.Title, "菁彩"):
		videoRange = "HDR Vivid"
	case strings.Contains(extType, "DOLBYVISION") ||
		strings.Contains(vrType, "DOVI") ||
		strings.Contains(vr, "DOVI") ||
		strings.Contains(vr, "DOLBY") ||
		strings.Contains(display, "DOLBY VISION") ||
		strings.Contains(display, "DOVI") ||
		strings.Contains(title, "DOLBY VISION"):
		videoRange = "DV"
	case strings.Contains(extType, "HDR10PLUS") ||
		strings.Contains(vrType, "HDR10PLUS") ||
		strings.Contains(vr, "HDR10+") ||
		strings.Contains(display, "HDR10+") ||
		strings.Contains(title, "HDR10+"):
		videoRange = "HDR10+"
	case strings.Contains(extType, "HYPERLOGGAMMA") ||
		extType == "HLG" ||
		strings.Contains(vrType, "HLG") ||
		strings.Contains(vr, "HLG") ||
		ct == "arib-std-b67":
		videoRange = "HLG"
	case extType == "HDR10" ||
		vrType == "HDR10" ||
		vr == "HDR10" ||
		ct == "smpte2084" ||
		strings.Contains(display, "HDR10"):
		videoRange = "HDR10"
	case strings.Contains(vr, "HDR") || strings.Contains(vrType, "HDR") || strings.Contains(display, "HDR"):
		videoRange = "HDR"
	default:
		videoRange = "SDR"
	}

	return resolution, width, height, codec, videoRange, bitrate
}

func (c *Client) wrapImage(src model.MediaSource, rawURL string) string {
	if c.rewriteImg != nil && rawURL != "" {
		return c.rewriteImg(src.ID, rawURL)
	}
	return rawURL
}

func normalizeBaseURL(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

func effectiveToken(src model.MediaSource) string {
	if src.Token != "" {
		return src.Token
	}
	return src.APIKey
}

func authHeader(srcType, token string) string {
	scheme := "MediaBrowser"
	if srcType == model.SourceEmby {
		scheme = "Emby"
	}
	base := fmt.Sprintf(`%s Client="%s", Device="%s", DeviceId="anikino-desktop", Version="%s"`,
		scheme, model.AppName, model.PlatformLabel(), model.CurrentAppVersion())
	if token != "" {
		base += fmt.Sprintf(`, Token="%s"`, token)
	}
	return base
}

func normalizeSubtitleExt(codec string) string {
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "", "subrip", "srt":
		return "srt"
	case "webvtt", "vtt":
		return "vtt"
	case "ass":
		return "ass"
	case "ssa":
		return "ssa"
	case "pgs", "hdmv_pgs_subtitle":
		return "sup"
	case "dvdsub", "vobsub":
		return "sub"
	default:
		return strings.ToLower(strings.TrimSpace(codec))
	}
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

type embyItem struct {
	LibraryID               string            `json:"LibraryId"`
	OutlineOnly             bool              `json:"-"`
	PartCount               int               `json:"PartCount"`
	PartNumber              int               `json:"PartNumber"`
	SortName                string            `json:"SortName"`
	ParentID                string            `json:"ParentId"`
	ID                      string            `json:"Id"`
	Name                    string            `json:"Name"`
	OriginalTitle           string            `json:"OriginalTitle"`
	Type                    string            `json:"Type"`
	SeriesID                string            `json:"SeriesId"`
	SeriesName              string            `json:"SeriesName"`
	SeriesPrimaryImageTag   string            `json:"SeriesPrimaryImageTag"`
	ParentBackdropItemID    string            `json:"ParentBackdropItemId"`
	ParentBackdropImageTags []string          `json:"ParentBackdropImageTags"`
	Overview                string            `json:"Overview"`
	Taglines                []string          `json:"Taglines"`
	ProductionYear          int               `json:"ProductionYear"`
	PremiereDate            string            `json:"PremiereDate"`
	DateCreated             string            `json:"DateCreated"`
	DateLastMediaAdded      string            `json:"DateLastMediaAdded"`
	RunTimeTicks            int64             `json:"RunTimeTicks"`
	CommunityRating         float64           `json:"CommunityRating"`
	CriticRating            float64           `json:"CriticRating"`
	OfficialRating          string            `json:"OfficialRating"`
	Genres                  []string          `json:"Genres"`
	ParentIndexNumber       *int              `json:"ParentIndexNumber"`
	IndexNumber             float64           `json:"IndexNumber"`
	SeasonName              string            `json:"SeasonName"`
	Path                    string            `json:"Path"`
	RecursiveItemCount      int               `json:"RecursiveItemCount"`
	CanDownload             *bool             `json:"CanDownload"`
	ProviderIds             map[string]string `json:"ProviderIds"`
	ImageTags               map[string]string `json:"ImageTags"`
	BackdropImageTags       []string          `json:"BackdropImageTags"`
	UserData                struct {
		IsFavorite            bool   `json:"IsFavorite"`
		Played                bool   `json:"Played"`
		PlaybackPositionTicks int64  `json:"PlaybackPositionTicks"`
		LastPlayedDate        string `json:"LastPlayedDate"`
	} `json:"UserData"`
	People []struct {
		ID              string `json:"Id"`
		Name            string `json:"Name"`
		Role            string `json:"Role"`
		Type            string `json:"Type"`
		PrimaryImageTag string `json:"PrimaryImageTag"`
	} `json:"People"`
	MediaSources []struct {
		ItemID       string            `json:"ItemId"`
		PartCount    *int              `json:"PartCount"`
		RunTimeTicks int64             `json:"RunTimeTicks"`
		ID           string            `json:"Id"`
		Name         string            `json:"Name"`
		Path         string            `json:"Path"`
		Container    string            `json:"Container"`
		Size         int64             `json:"Size"`
		Bitrate      int64             `json:"Bitrate"`
		MediaStreams []embyMediaStream `json:"MediaStreams"`
	} `json:"MediaSources"`
}
