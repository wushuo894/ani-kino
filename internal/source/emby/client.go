package emby

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
	"golang.org/x/sync/errgroup"
)

// ImageURLRewriter 将远端图片 URL 包装为本地磁盘缓存代理 URL。
type ImageURLRewriter func(sourceID, rawURL string) string

// Client 同时适配 Emby 与 Jellyfin REST API。
type Client struct {
	rewriteImg ImageURLRewriter
}

// NewClient 创建 Emby / Jellyfin 适配器客户端。
func NewClient(rewriteImg ImageURLRewriter) *Client {
	return &Client{rewriteImg: rewriteImg}
}

// BuildHTTPClient 构造复用共享连接池、支持自签名 HTTPS 放行与全局代理的客户端。
func BuildHTTPClient(src model.MediaSource) *http.Client {
	skipTLS := src.SkipTLSVerifyForActiveLine()
	return netproxy.SharedHTTPClient(skipTLS, 20*time.Second)
}

// Authenticate 执行登录或校验 API Key，补齐 Token 与 UserID。
func (c *Client) Authenticate(ctx context.Context, src *model.MediaSource) error {
	base := normalizeBaseURL(src.URL)
	if base == "" {
		return errors.New("服务器地址不能为空")
	}
	src.URL = base
	httpClient := BuildHTTPClient(*src)

	// 1. 若提供了用户名与密码且尚无 Token，走 AuthenticateByName 登录
	if src.Token == "" && src.APIKey == "" && src.Username != "" {
		payload := map[string]string{
			"Username": src.Username,
			"Pw":       src.Password,
		}
		body, _ := json.Marshal(payload)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/Users/AuthenticateByName", bytes.NewReader(body))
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

	token := effectiveToken(*src)
	if token == "" {
		return errors.New("请提供用户名/密码或 API Key")
	}

	// 2. 校验服务器可达并补齐 UserID 与用户头像 Tag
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
	if err := c.getJSON(ctx, httpClient, *src, "/Users/"+url.PathEscape(src.UserID), &userInfo); err == nil {
		src.AvatarTag = userInfo.PrimaryImageTag
		return nil
	}
	var sysInfo map[string]any
	return c.getJSON(ctx, httpClient, *src, "/System/Info/Public", &sysInfo)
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

// BuildAvatarURL 构造经本地磁盘缓存代理的 Emby / Jellyfin 用户头像 URL。
func (c *Client) BuildAvatarURL(src model.MediaSource) string {
	base := normalizeBaseURL(src.URL)
	token := effectiveToken(src)
	if base == "" || src.UserID == "" || token == "" {
		return ""
	}
	raw := fmt.Sprintf("%s/Users/%s/Images/Primary?maxWidth=96&quality=90&%s",
		base, url.PathEscape(src.UserID), mediaAuthQuery(src))
	if src.AvatarTag != "" {
		raw += "&tag=" + url.QueryEscape(src.AvatarTag)
	}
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
	_ = c.getJSON(ctx, httpClient, src, resumePath, &resumeResp)

	var nextUpResp struct {
		Items []embyItem `json:"Items"`
	}
	nextUpPath := fmt.Sprintf(
		"/Shows/NextUp?UserId=%s&Fields=Overview,ProductionYear,RunTimeTicks,UserData,ImageTags,BackdropImageTags,ProviderIds&Limit=%d",
		url.PathEscape(src.UserID), limit,
	)
	_ = c.getJSON(ctx, httpClient, src, nextUpPath, &nextUpResp)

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
	httpClient := BuildHTTPClient(src)
	authQuery := mediaAuthQuery(src)

	var resumeResp struct {
		Items []embyItem `json:"Items"`
	}
	resumePath := fmt.Sprintf(
		"/Users/%s/Items/Resume?Recursive=true&Fields=Overview,ProductionYear,RunTimeTicks,UserData,ImageTags,BackdropImageTags,ProviderIds&MediaTypes=Video&Limit=%d",
		url.PathEscape(src.UserID), limit,
	)
	firstErr := c.getJSON(ctx, httpClient, src, resumePath, &resumeResp)

	var playedResp struct {
		Items []embyItem `json:"Items"`
	}
	playedPath := fmt.Sprintf(
		"/Users/%s/Items?Recursive=true&Filters=IsPlayed&IncludeItemTypes=Episode,Movie&SortBy=DatePlayed&SortOrder=Descending&Fields=Overview,ProductionYear,RunTimeTicks,UserData,ImageTags,BackdropImageTags,ProviderIds&Limit=%d",
		url.PathEscape(src.UserID), limit,
	)
	secondErr := c.getJSON(ctx, httpClient, src, playedPath, &playedResp)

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
	if err := c.ensureReady(ctx, &src); err != nil {
		return nil, err
	}
	if perShelfLimit <= 0 {
		perShelfLimit = 24
	}
	httpClient := BuildHTTPClient(src)
	authQuery := mediaAuthQuery(src)

	// 并发拉取管理员状态与媒体库视图列表，减少首屏串行 RTT
	var (
		canScan   bool
		viewsResp struct {
			Items []struct {
				ID             string            `json:"Id"`
				Name           string            `json:"Name"`
				CollectionType string            `json:"CollectionType"`
				ImageTags      map[string]string `json:"ImageTags"`
			} `json:"Items"`
		}
		viewsErr error
		metaWG   sync.WaitGroup
	)
	metaWG.Add(2)
	go func() {
		defer metaWG.Done()
		canScan = c.IsAdministrator(ctx, src)
	}()
	go func() {
		defer metaWG.Done()
		viewsPath := fmt.Sprintf("/Users/%s/Views", url.PathEscape(src.UserID))
		viewsErr = c.getJSON(ctx, httpClient, src, viewsPath, &viewsResp)
	}()
	metaWG.Wait()
	if viewsErr != nil {
		return nil, viewsErr
	}

	// 有限并发（最多 4 路）拉取各媒体库最新入库列表及真实作品总数，按原始顺序组装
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
				coverURL = c.wrapImage(src, fmt.Sprintf("%s/Items/%s/Images/Primary?maxWidth=560&quality=90&tag=%s&%s",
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

			// 若命中单页上限，补充一次极速 Limit=0 计数以拿到该媒体库真实总作品数
			totalCount := len(converted)
			if len(converted) >= perShelfLimit {
				if cnt, err := c.CountLibraryItems(ctx, src, viewID); err == nil && cnt > totalCount {
					totalCount = cnt
				}
			}

			slotShelves[i] = &model.MediaShelf{
				ID:         viewID,
				SourceID:   src.ID,
				SourceType: src.Type,
				Title:      viewName,
				CoverURL:   coverURL,
				Collection: collType,
				CanScan:    canScan,
				TotalCount: totalCount,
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

// GetPlayDetail 拉取单个 Emby / Jellyfin 作品的剧场详情与多版本单集列表。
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

func (c *Client) GetPlayDetail(ctx context.Context, src model.MediaSource, itemID string) (*model.PlayDetail, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return nil, err
	}
	httpClient := BuildHTTPClient(src)

	var rawItem embyItem
	itemPath := fmt.Sprintf(
		"/Users/%s/Items/%s?Fields=Overview,Taglines,Genres,ProductionYear,PremiereDate,RunTimeTicks,CommunityRating,People,MediaSources,OriginalTitle,RecursiveItemCount,UserData,CanDownload,ProviderIds",
		url.PathEscape(src.UserID),
		url.PathEscape(itemID),
	)
	if err := c.getJSON(ctx, httpClient, src, itemPath, &rawItem); err != nil {
		return nil, err
	}

	item := c.convertMediaItem(src, rawItem)
	eps := make([]model.EpisodeItem, 0)

	if strings.EqualFold(rawItem.Type, "Series") {
		epPath := fmt.Sprintf(
			"/Shows/%s/Episodes?UserId=%s&Fields=Overview,PremiereDate,RunTimeTicks,MediaSources,Path,UserData,CanDownload",
			url.PathEscape(itemID),
			url.QueryEscape(src.UserID),
		)
		var epResp struct {
			Items []embyItem `json:"Items"`
		}
		if err := c.getJSON(ctx, httpClient, src, epPath, &epResp); err != nil {
			return nil, err
		}
		for _, ep := range epResp.Items {
			eps = append(eps, c.expandEpisodeVersions(src, item.ID, ep)...)
		}
	} else {
		eps = append(eps, c.expandEpisodeVersions(src, item.ID, rawItem)...)
	}

	item.EpisodeCount = len(eps)
	if item.TotalEpisodes < len(eps) {
		item.TotalEpisodes = len(eps)
	}

	lastEpID, lastPos := pickResumeEpisode(eps)
	return &model.PlayDetail{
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

// RefreshLibrary 触发 Emby / Jellyfin 服务端扫描指定媒体库（需管理员权限；libraryID 为空时扫描全部媒体库）。
func (c *Client) RefreshLibrary(ctx context.Context, src model.MediaSource, libraryID string) error {
	return c.RefreshItem(ctx, src, libraryID, true, false)
}

// RefreshItem 触发 Emby / Jellyfin 服务端刷新指定媒体库、剧集、电影或单集元数据（需管理员权限）。
// targetID 为空时刷新全部媒体库；force=true 时使用 FullRefresh 并替换全部元数据与图像。
func (c *Client) RefreshItem(ctx context.Context, src model.MediaSource, targetID string, recursive, force bool) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	if !c.IsAdministrator(ctx, src) {
		return errors.New("当前账号没有服务端管理员权限，无法执行刮削")
	}
	httpClient := BuildHTTPClient(src)
	id := strings.TrimSpace(targetID)
	if id == "" {
		return c.doRequest(ctx, httpClient, src, http.MethodPost, "/Library/Refresh")
	}
	mode := "Default"
	replace := "false"
	if force {
		mode = "FullRefresh"
		replace = "true"
	}
	rec := "false"
	if recursive {
		rec = "true"
	}
	reqPath := fmt.Sprintf(
		"/Items/%s/Refresh?Recursive=%s&ImageRefreshMode=%s&MetadataRefreshMode=%s&ReplaceAllImages=%s&ReplaceAllMetadata=%s",
		url.PathEscape(id), rec, mode, mode, replace, replace,
	)
	return c.doRequest(ctx, httpClient, src, http.MethodPost, reqPath)
}

// RemoteSearch 调用 Emby / Jellyfin 服务端自带的 RemoteSearch 接口搜索候选匹配（无需本地配置 TMDB Key）。
func (c *Client) RemoteSearch(ctx context.Context, src model.MediaSource, query, mediaType string, year int) ([]model.TMDBSearchResult, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return nil, err
	}
	if !c.IsAdministrator(ctx, src) {
		return nil, errors.New("当前账号没有服务端管理员权限")
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return []model.TMDBSearchResult{}, nil
	}
	endpoint := "/Items/RemoteSearch/Movie"
	outType := model.MediaMovie
	if strings.EqualFold(mediaType, model.MediaSeries) || strings.EqualFold(mediaType, "tv") || strings.EqualFold(mediaType, "series") {
		endpoint = "/Items/RemoteSearch/Series"
		outType = model.MediaSeries
	}
	searchInfo := map[string]any{
		"Name": q,
	}
	if year > 1800 {
		searchInfo["Year"] = year
	}
	payload := map[string]any{
		"SearchInfo":         searchInfo,
		"SearchProviderName": "TheMovieDb",
	}
	var rawResults []struct {
		Name           string            `json:"Name"`
		ProductionYear int               `json:"ProductionYear"`
		Overview       string            `json:"Overview"`
		ImageURL       string            `json:"ImageUrl"`
		ProviderIds    map[string]string `json:"ProviderIds"`
	}
	httpClient := BuildHTTPClient(src)
	if err := c.postJSONDecode(ctx, httpClient, src, endpoint, payload, &rawResults); err != nil {
		return nil, err
	}
	out := make([]model.TMDBSearchResult, 0, len(rawResults))
	for _, r := range rawResults {
		tmdbStr := ""
		for k, v := range r.ProviderIds {
			if strings.EqualFold(k, "Tmdb") {
				tmdbStr = strings.TrimSpace(v)
				break
			}
		}
		tmdbID, err := strconv.Atoi(tmdbStr)
		if err != nil || tmdbID <= 0 {
			continue
		}
		out = append(out, model.TMDBSearchResult{
			TMDBID:    tmdbID,
			MediaType: outType,
			Title:     strings.TrimSpace(r.Name),
			Year:      r.ProductionYear,
			Overview:  strings.TrimSpace(r.Overview),
			PosterURL: c.wrapImage(src, strings.TrimSpace(r.ImageURL)),
		})
	}
	return out, nil
}

// RematchItem 更改 Emby / Jellyfin 作品的 TMDB 匹配并强制刷新元数据（需管理员权限）。
func (c *Client) RematchItem(ctx context.Context, src model.MediaSource, itemID, mediaType string, tmdbID int, title string, year int) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	if !c.IsAdministrator(ctx, src) {
		return errors.New("当前账号没有服务端管理员权限，无法更改匹配")
	}
	id := strings.TrimSpace(itemID)
	if id == "" || tmdbID <= 0 {
		return errors.New("作品 ID 或 TMDB ID 无效")
	}
	httpClient := BuildHTTPClient(src)
	tmdbStr := strconv.Itoa(tmdbID)

	// 1. 优先走 Emby / Jellyfin 标准识别接口 POST /Items/RemoteSearch/Apply/{id}?ReplaceAllImages=true
	applyPayload := map[string]any{
		"Name":               strings.TrimSpace(title),
		"ProviderIds":        map[string]string{"Tmdb": tmdbStr},
		"SearchProviderName": "TheMovieDb",
	}
	if year > 1800 {
		applyPayload["ProductionYear"] = year
	}
	applyPath := fmt.Sprintf("/Items/RemoteSearch/Apply/%s?ReplaceAllImages=true", url.PathEscape(id))
	if err := c.postJSONDecode(ctx, httpClient, src, applyPath, applyPayload, nil); err == nil {
		return nil
	}

	// 2. 兜底：读取完整 Item JSON → 更新 ProviderIds.Tmdb → POST /Items/{id} → 触发强制刷新
	var rawItem map[string]any
	if err := c.getJSON(ctx, httpClient, src, fmt.Sprintf("/Users/%s/Items/%s", url.PathEscape(src.UserID), url.PathEscape(id)), &rawItem); err != nil {
		return fmt.Errorf("读取服务端作品元数据失败：%w", err)
	}
	pids, _ := rawItem["ProviderIds"].(map[string]any)
	if pids == nil {
		pids = make(map[string]any)
	}
	pids["Tmdb"] = tmdbStr
	rawItem["ProviderIds"] = pids
	if err := c.postJSONDecode(ctx, httpClient, src, "/Items/"+url.PathEscape(id), rawItem, nil); err != nil {
		return fmt.Errorf("更新服务端 TMDB ID 失败：%w", err)
	}
	recursive := strings.EqualFold(mediaType, model.MediaSeries) || strings.EqualFold(mediaType, "series")
	return c.RefreshItem(ctx, src, id, recursive, true)
}

// detectEpisodeGroupProviderKey 通过 Emby /Items/{id}/ExternalIdInfos 自动探测神医助手（StrmAssistant）注册的剧集组外部 ID Key。
func (c *Client) detectEpisodeGroupProviderKey(ctx context.Context, httpClient *http.Client, src model.MediaSource, itemID string) string {
	var infos []struct {
		Name            string `json:"Name"`
		Key             string `json:"Key"`
		UrlFormatString string `json:"UrlFormatString"`
	}
	if err := c.getJSON(ctx, httpClient, src, fmt.Sprintf("/Items/%s/ExternalIdInfos", url.PathEscape(itemID)), &infos); err != nil {
		return ""
	}
	for _, info := range infos {
		key := strings.TrimSpace(info.Key)
		if key == "" {
			continue
		}
		keyLow := strings.ToLower(key)
		nameLow := strings.ToLower(info.Name)
		urlLow := strings.ToLower(info.UrlFormatString)
		if strings.Contains(urlLow, "episode_group") ||
			strings.Contains(keyLow, "episodegroup") ||
			strings.Contains(keyLow, "episode_group") ||
			strings.Contains(keyLow, "tmdbeg") ||
			strings.Contains(nameLow, "剧集组") ||
			strings.Contains(nameLow, "episode group") {
			return key
		}
	}
	return ""
}

// GetEpisodeGroupInfo 检测 Emby 服务器是否支持神医助手剧集组外部 ID，并返回当前剧集组 ID 与 TMDB ID。
func (c *Client) GetEpisodeGroupInfo(ctx context.Context, src model.MediaSource, itemID string) (model.EmbyEpisodeGroupInfo, error) {
	var out model.EmbyEpisodeGroupInfo
	if err := c.ensureReady(ctx, &src); err != nil {
		return out, err
	}
	if !c.IsAdministrator(ctx, src) {
		return out, errors.New("当前账号没有服务端管理员权限")
	}
	id := strings.TrimSpace(itemID)
	if id == "" {
		return out, errors.New("作品 ID 不能为空")
	}
	httpClient := BuildHTTPClient(src)
	providerKey := c.detectEpisodeGroupProviderKey(ctx, httpClient, src, id)

	var item struct {
		ProviderIds map[string]string `json:"ProviderIds"`
	}
	if err := c.getJSON(ctx, httpClient, src, fmt.Sprintf("/Users/%s/Items/%s", url.PathEscape(src.UserID), url.PathEscape(id)), &item); err != nil {
		return out, err
	}
	for k, v := range item.ProviderIds {
		if strings.EqualFold(k, "Tmdb") {
			if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && parsed > 0 {
				out.TMDBID = parsed
			}
		}
		if providerKey == "" {
			kLow := strings.ToLower(k)
			if strings.Contains(kLow, "episodegroup") || strings.Contains(kLow, "episode_group") || strings.Contains(kLow, "tmdbeg") {
				providerKey = k
			}
		}
	}
	if providerKey != "" {
		out.Supported = true
		out.ProviderKey = providerKey
		for k, v := range item.ProviderIds {
			if strings.EqualFold(k, providerKey) {
				out.CurrentGroupID = strings.TrimSpace(v)
				break
			}
		}
	}
	return out, nil
}

// SetEpisodeGroup 通过神医助手（StrmAssistant）注册的外部 ID 字段写入 TMDB 剧集组 ID 并触发 Emby 强制刷新。
func (c *Client) SetEpisodeGroup(ctx context.Context, src model.MediaSource, itemID, episodeGroupID string) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	if !c.IsAdministrator(ctx, src) {
		return errors.New("当前账号没有服务端管理员权限，无法修改剧集组")
	}
	id := strings.TrimSpace(itemID)
	if id == "" {
		return errors.New("作品 ID 不能为空")
	}
	httpClient := BuildHTTPClient(src)
	providerKey := c.detectEpisodeGroupProviderKey(ctx, httpClient, src, id)
	if providerKey == "" {
		return errors.New("未在 Emby 服务端检测到神医助手（StrmAssistant）的 TMDB 剧集组字段，请先在插件中开启「支持剧集组刮削 TMDB」")
	}

	var rawItem map[string]any
	if err := c.getJSON(ctx, httpClient, src, fmt.Sprintf("/Users/%s/Items/%s", url.PathEscape(src.UserID), url.PathEscape(id)), &rawItem); err != nil {
		return fmt.Errorf("读取服务端剧集元数据失败：%w", err)
	}
	pids, _ := rawItem["ProviderIds"].(map[string]any)
	if pids == nil {
		pids = make(map[string]any)
	}
	cleanGroupID := strings.TrimSpace(episodeGroupID)
	// 先清理大小写不同但同名的旧键，避免重复
	for k := range pids {
		if strings.EqualFold(k, providerKey) && k != providerKey {
			delete(pids, k)
		}
	}
	if cleanGroupID == "" {
		delete(pids, providerKey)
	} else {
		pids[providerKey] = cleanGroupID
		// 按神医助手插件说明，使用 TMDB 剧集组时确保原生 DisplayOrder 为空（默认），避免排序冲突
		rawItem["DisplayOrder"] = ""
	}
	rawItem["ProviderIds"] = pids

	if err := c.postJSONDecode(ctx, httpClient, src, "/Items/"+url.PathEscape(id), rawItem, nil); err != nil {
		return fmt.Errorf("保存剧集组 ID 失败：%w", err)
	}
	return c.RefreshItem(ctx, src, id, true, true)
}

func (c *Client) postJSONDecode(ctx context.Context, httpClient *http.Client, src model.MediaSource, reqPath string, payload any, out any) error {
	var bodyReader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := newAPIRequest(ctx, http.MethodPost, src, reqPath, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))}
	}
	if out != nil && resp.StatusCode != http.StatusNoContent {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// UploadLibraryPrimaryImage 上传并替换 Emby / Jellyfin 指定媒体库的 Primary 封面图（需管理员权限）。
// Emby / Jellyfin 规范要求请求体为图片二进制数据的标准 Base64 编码字符串，Content-Type 为对应图片 MIME。
func (c *Client) UploadLibraryPrimaryImage(ctx context.Context, src model.MediaSource, libraryID string, imageBytes []byte, contentType string) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	if !c.IsAdministrator(ctx, src) {
		return errors.New("当前账号没有服务端管理员权限，无法更换媒体库封面")
	}
	libID := strings.TrimSpace(libraryID)
	if libID == "" {
		return errors.New("媒体库 ID 不能为空")
	}
	if len(imageBytes) == 0 {
		return errors.New("封面图片数据不能为空")
	}
	const maxImageBytes = 15 * 1024 * 1024
	if len(imageBytes) > maxImageBytes {
		return errors.New("封面图片过大，请控制在 15MB 以内")
	}
	ct := strings.ToLower(strings.TrimSpace(contentType))
	switch ct {
	case "image/png", "image/jpeg", "image/webp":
	case "image/jpg":
		ct = "image/jpeg"
	default:
		ct = "image/jpeg"
	}

	encoded := base64.StdEncoding.EncodeToString(imageBytes)
	path := fmt.Sprintf("/Items/%s/Images/Primary", url.PathEscape(libID))
	req, err := newAPIRequest(ctx, http.MethodPost, src, path, strings.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", ct)

	httpClient := BuildHTTPClient(src)
	httpClient.Timeout = 30 * time.Second
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("上传封面图片失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("服务端拒绝更换封面（HTTP %d）：%s", resp.StatusCode, strings.TrimSpace(string(raw)))}
	}
	return nil
}

// GetLibraryScanProgress 查询 Emby / Jellyfin 服务端媒体库扫描进度。
// 优先读取 /Library/VirtualFolders 中对应库的 RefreshStatus 与 RefreshProgress，兜底查询 /ScheduledTasks。
func (c *Client) GetLibraryScanProgress(ctx context.Context, src model.MediaSource, libraryID string) (model.LibraryScanProgress, error) {
	out := model.LibraryScanProgress{
		SourceID:  src.ID,
		LibraryID: libraryID,
		Progress:  -1,
	}
	if err := c.ensureReady(ctx, &src); err != nil {
		return out, err
	}
	httpClient := BuildHTTPClient(src)
	libID := strings.TrimSpace(libraryID)

	// 1. 优先查 /Library/VirtualFolders 获取单个媒体库的精确扫描状态与进度（Emby/Jellyfin 均原生支持）
	var folders []struct {
		ItemID          string   `json:"ItemId"`
		Name            string   `json:"Name"`
		RefreshStatus   string   `json:"RefreshStatus"`
		RefreshProgress *float64 `json:"RefreshProgress"`
	}
	if err := c.getJSON(ctx, httpClient, src, "/Library/VirtualFolders", &folders); err == nil {
		for _, f := range folders {
			if libID != "" && !strings.EqualFold(f.ItemID, libID) {
				continue
			}
			statusLow := strings.ToLower(strings.TrimSpace(f.RefreshStatus))
			active := statusLow == "active" || statusLow == "running" || statusLow == "queued"
			if !active && f.RefreshProgress != nil && *f.RefreshProgress > 0 && *f.RefreshProgress < 100 {
				active = true
			}
			if active {
				out.Running = true
				if f.RefreshProgress != nil {
					pct := *f.RefreshProgress
					if pct < 0 {
						pct = 0
					} else if pct > 100 {
						pct = 100
					}
					out.Progress = pct
					out.Message = fmt.Sprintf("正在扫描 %.0f%%", pct)
				} else {
					out.Progress = -1
					out.Message = "正在扫描媒体库..."
				}
				return out, nil
			}
		}
	}

	// 2. 兜底查 /ScheduledTasks 的全局 RefreshLibrary 计划任务进度
	var tasks []struct {
		Key                       string   `json:"Key"`
		Name                      string   `json:"Name"`
		State                     string   `json:"State"`
		CurrentProgressPercentage *float64 `json:"CurrentProgressPercentage"`
	}
	if err := c.getJSON(ctx, httpClient, src, "/ScheduledTasks", &tasks); err != nil {
		return out, err
	}
	for _, tk := range tasks {
		keyMatch := strings.EqualFold(tk.Key, "RefreshLibrary")
		nameLow := strings.ToLower(tk.Name)
		nameMatch := strings.Contains(nameLow, "scan media library") || strings.Contains(tk.Name, "扫描媒体库")
		if !keyMatch && !nameMatch {
			continue
		}
		if strings.EqualFold(tk.State, "Running") {
			out.Running = true
			if tk.CurrentProgressPercentage != nil {
				pct := *tk.CurrentProgressPercentage
				if pct < 0 {
					pct = 0
				} else if pct > 100 {
					pct = 100
				}
				out.Progress = pct
				out.Message = fmt.Sprintf("正在扫描 %.0f%%", pct)
			} else {
				out.Progress = -1
				out.Message = "正在扫描媒体库..."
			}
			return out, nil
		}
	}
	return out, nil
}

// SetPlayed 在 Emby / Jellyfin 服务端标记作品或单集为已看 / 未看。
func (c *Client) SetPlayed(ctx context.Context, src model.MediaSource, targetItemID string, played bool) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	// 多版本单集 ID 格式为 "<embyItemID>::<mediaSourceID>"，还原真实 Emby ItemId
	realID := strings.SplitN(targetItemID, "::", 2)[0]
	if realID == "" {
		return errors.New("无效的条目 ID")
	}
	method := http.MethodPost
	if !played {
		method = http.MethodDelete
	}
	reqPath := fmt.Sprintf("/Users/%s/PlayedItems/%s", url.PathEscape(src.UserID), url.PathEscape(realID))
	return c.doRequest(ctx, BuildHTTPClient(src), src, method, reqPath)
}

// GetItemFavorite 查询 Emby / Jellyfin 服务端指定作品的真实收藏状态。
func (c *Client) GetItemFavorite(ctx context.Context, src model.MediaSource, targetItemID string) (bool, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return false, err
	}
	var it embyItem
	reqPath := fmt.Sprintf("/Users/%s/Items/%s?Fields=UserData", url.PathEscape(src.UserID), url.PathEscape(targetItemID))
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, reqPath, &it); err != nil {
		return false, err
	}
	return it.UserData.IsFavorite, nil
}

// SetFavorite 在 Emby / Jellyfin 服务端标记作品收藏 / 取消收藏。
func (c *Client) SetFavorite(ctx context.Context, src model.MediaSource, targetItemID string, favorite bool) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	method := http.MethodPost
	if !favorite {
		method = http.MethodDelete
	}
	reqPath := fmt.Sprintf("/Users/%s/FavoriteItems/%s", url.PathEscape(src.UserID), url.PathEscape(targetItemID))
	return c.doRequest(ctx, BuildHTTPClient(src), src, method, reqPath)
}

// HistoryTargets 分页收集原始单集标识，先读取再删除，避免列表收缩导致跳页。
func (c *Client) HistoryTargets(ctx context.Context, src model.MediaSource) ([]string, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return nil, err
	}
	base := "/Users/" + url.PathEscape(src.UserID) + "/Items"
	paths := []string{base + "/Resume?Recursive=true&MediaTypes=Video&", base + "?Recursive=true&Filters=IsPlayed&IncludeItemTypes=Episode,Movie&SortBy=DatePlayed&SortOrder=Descending&"}
	client := BuildHTTPClient(src)
	const limit = 100
	seen := map[string]bool{}
	var ids []string
	for _, prefix := range paths {
		previous := ""
		for start := 0; ; {
			var page struct {
				Items            []embyItem
				TotalRecordCount int
			}
			path := fmt.Sprintf("%sStartIndex=%d&Limit=%d", prefix, start, limit)
			if err := c.getJSON(ctx, client, src, path, &page); err != nil {
				return nil, err
			}
			items, total := page.Items, page.TotalRecordCount
			if len(items) == 0 {
				if start < total {
					return nil, errors.New("服务端未返回完整观看记录")
				}
				break
			}
			var keys []string
			for _, it := range items {
				id := it.ID
				if id == "" {
					return nil, errors.New("观看记录缺少媒体标识")
				}
				keys = append(keys, id)
				if !seen[id] {
					seen[id] = true
					ids = append(ids, id)
				}
			}
			start += len(items)
			if total > 0 && start >= total || total == 0 && len(items) < limit {
				break
			}
			// 服务端忽略分页参数时停止，不能把不完整列表报告为成功。
			signature := strings.Join(keys, "\x00")
			if signature == previous {
				return nil, errors.New("服务端返回重复的观看记录分页")
			}
			previous = signature
		}
	}
	return ids, nil
}

// ClearWatchRecord 清除 Emby / Jellyfin 服务端单条条目的已看状态与播放进度。
func (c *Client) ClearWatchRecord(ctx context.Context, src model.MediaSource, targetItemID string) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	realID := strings.SplitN(targetItemID, "::", 2)[0]
	if realID == "" {
		return errors.New("无效的条目 ID")
	}
	httpClient := BuildHTTPClient(src)
	// 先通过 UserData 重置进度与已看，再用 DELETE /PlayedItems 双重确保移出续播与历史
	userDataPath := fmt.Sprintf("/Users/%s/Items/%s/UserData", url.PathEscape(src.UserID), url.PathEscape(realID))
	progressErr := c.postJSON(ctx, httpClient, src, userDataPath, map[string]any{
		"PlaybackPositionTicks": 0,
		"Played":                false,
		"PlayCount":             0,
	})
	playedPath := fmt.Sprintf("/Users/%s/PlayedItems/%s", url.PathEscape(src.UserID), url.PathEscape(realID))
	return errors.Join(progressErr, c.doRequest(ctx, httpClient, src, http.MethodDelete, playedPath))
}

// HideFromResume 调用 Emby 原生 HideFromResume 接口将作品移出「继续观看 / 接下来观看」，同时保留已看记录。
func (c *Client) HideFromResume(ctx context.Context, src model.MediaSource, targetItemID string, hide bool) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	realID := strings.SplitN(strings.TrimSpace(targetItemID), "::", 2)[0]
	if realID == "" {
		return errors.New("无效的条目 ID")
	}
	httpClient := BuildHTTPClient(src)
	hideFlag := "false"
	if hide {
		hideFlag = "true"
	}
	reqPath := fmt.Sprintf("/Users/%s/Items/%s/HideFromResume?Hide=%s", url.PathEscape(src.UserID), url.PathEscape(realID), hideFlag)
	return c.doRequest(ctx, httpClient, src, http.MethodPost, reqPath)
}

func parseEmbyItemAndSourceID(targetItemID string) (itemID, mediaSourceID string) {
	parts := strings.SplitN(strings.TrimSpace(targetItemID), "::", 2)
	itemID = strings.TrimSpace(parts[0])
	if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
		mediaSourceID = strings.TrimSpace(parts[1])
	} else {
		mediaSourceID = itemID
	}
	return itemID, mediaSourceID
}

// GetPlaybackBookmark 单独读取正在上报的单集用户数据，避免重新加载整部剧的详情。
func (c *Client) GetPlaybackBookmark(ctx context.Context, src model.MediaSource, episodeID string) (model.PlaybackBookmark, error) {
	if err := c.ensureReady(ctx, &src); err != nil {
		return model.PlaybackBookmark{}, err
	}
	itemID, _ := parseEmbyItemAndSourceID(episodeID)
	var item embyItem
	path := fmt.Sprintf("/Users/%s/Items/%s?Fields=UserData", url.PathEscape(src.UserID), url.PathEscape(itemID))
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &item); err != nil {
		return model.PlaybackBookmark{}, err
	}
	if item.ID == "" {
		return model.PlaybackBookmark{}, errors.New("Emby/Jellyfin 未返回单集用户数据")
	}
	return model.PlaybackBookmark{
		PositionSec: float64(item.UserData.PlaybackPositionTicks) / 10_000_000,
		Played:      item.UserData.Played, UpdatedAt: parseEmbyTimestamp(item.UserData.LastPlayedDate),
	}, nil
}

// ReportPlaybackStart 开播时向 Emby / Jellyfin 注册活动播放会话，使服务端实时显示正在播放并关联后续进度与历史。
func (c *Client) ReportPlaybackStart(ctx context.Context, src model.MediaSource, targetItemID, playSessionID string, posSec float64) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	realID, mediaSourceID := parseEmbyItemAndSourceID(targetItemID)
	if realID == "" {
		return nil
	}
	httpClient := BuildHTTPClient(src)
	ticks := int64(posSec * 10_000_000)
	if ticks < 0 {
		ticks = 0
	}
	return c.postJSON(ctx, httpClient, src, "/Sessions/Playing", map[string]any{
		"ItemId":        realID,
		"MediaSourceId": mediaSourceID,
		"PlaySessionId": playSessionID,
		"PlayMethod":    "DirectPlay",
		"CanSeek":       true,
		"IsPaused":      false,
		"IsMuted":       false,
		"PositionTicks": ticks,
	})
}

// ReportPlaybackProgress 播放过程中定期向 Emby / Jellyfin 上报当前播放进度，避免闪退丢失进度。
func (c *Client) ReportPlaybackProgress(ctx context.Context, src model.MediaSource, targetItemID, playSessionID string, posSec float64, paused bool) error {
	event := "timeupdate"
	if paused {
		event = "pause"
	}
	return c.ReportPlaybackState(ctx, src, targetItemID, playSessionID, posSec, paused, event)
}

// ReportPlaybackState 上报暂停、恢复或播放位置变化。
func (c *Client) ReportPlaybackState(ctx context.Context, src model.MediaSource, targetItemID, playSessionID string, posSec float64, paused bool, eventName string) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	realID, mediaSourceID := parseEmbyItemAndSourceID(targetItemID)
	if realID == "" {
		return nil
	}
	httpClient := BuildHTTPClient(src)
	ticks := int64(posSec * 10_000_000)
	if ticks < 0 {
		ticks = 0
	}
	return c.postJSON(ctx, httpClient, src, "/Sessions/Playing/Progress", map[string]any{
		"ItemId":        realID,
		"MediaSourceId": mediaSourceID,
		"PlaySessionId": playSessionID,
		"PlayMethod":    "DirectPlay",
		"CanSeek":       true,
		"IsPaused":      paused,
		"IsMuted":       false,
		"PositionTicks": ticks,
		"EventName":     eventName,
	})
}

// ReportPlaybackStopped 播放结束时向 Emby / Jellyfin 上报最终进度与会话停止，并在播完时标记已看。
func (c *Client) ReportPlaybackStopped(ctx context.Context, src model.MediaSource, targetItemID, playSessionID string, posSec, durSec float64, completed bool) error {
	return c.ReportPlaybackEnd(ctx, src, targetItemID, playSessionID, posSec, completed, false)
}

// ReportPlaybackEnd 结束远端会话并保留停止原因，允许分别诊断停止与标记已看失败。
func (c *Client) ReportPlaybackEnd(ctx context.Context, src model.MediaSource, targetItemID, playSessionID string, posSec float64, completed, failed bool) error {
	if err := c.ensureReady(ctx, &src); err != nil {
		return err
	}
	realID, mediaSourceID := parseEmbyItemAndSourceID(targetItemID)
	if realID == "" {
		return nil
	}
	httpClient := BuildHTTPClient(src)
	ticks := int64(posSec * 10_000_000)
	if ticks < 0 {
		ticks = 0
	}
	stopErr := c.postJSON(ctx, httpClient, src, "/Sessions/Playing/Stopped", map[string]any{
		"ItemId":        realID,
		"MediaSourceId": mediaSourceID,
		"PlaySessionId": playSessionID,
		"PlayMethod":    "DirectPlay",
		"PositionTicks": ticks,
		"Failed":        failed,
	})
	if completed {
		return errors.Join(stopErr, c.SetPlayed(ctx, src, realID, true))
	}
	return stopErr
}

func (c *Client) postJSON(ctx context.Context, httpClient *http.Client, src model.MediaSource, reqPath string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := newAPIRequest(ctx, http.MethodPost, src, reqPath, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	// 保留 Emby 播放上报原有的标准头与旧头。
	if src.Type == model.SourceEmby {
		req.Header.Set("Authorization", req.Header.Get("X-Emby-Authorization"))
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))}
	}
	return nil
}

// pickResumeEpisode 从单集列表中推导最合理的续播目标：
// 1. 优先选看到一半且未看完的集；2. 其次选最后一个已看集之后的下一集未看集；3. 否则留空回落第一集。
func pickResumeEpisode(eps []model.EpisodeItem) (string, float64) {
	// 1. 存在未看完的播放进度（> 5 秒）
	for i := len(eps) - 1; i >= 0; i-- {
		if !eps[i].Played && eps[i].PositionSec > 5 {
			return eps[i].ID, eps[i].PositionSec
		}
	}
	// 2. 找到最后一个已看集（排除 Season 0 特别篇干扰），定位其后的第一集未看集
	lastPlayedIdx := -1
	for i, ep := range eps {
		if ep.Season > 0 && ep.Played {
			lastPlayedIdx = i
		}
	}
	if lastPlayedIdx >= 0 {
		for j := lastPlayedIdx + 1; j < len(eps); j++ {
			if !eps[j].Played && (eps[j].Season != eps[lastPlayedIdx].Season || eps[j].Episode != eps[lastPlayedIdx].Episode) {
				return eps[j].ID, eps[j].PositionSec
			}
		}
		// 若已全部看完，定位到最后一集
		return eps[lastPlayedIdx].ID, 0
	}
	return "", 0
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
	IndexNumber             int               `json:"IndexNumber"`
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
		ID           string            `json:"Id"`
		Name         string            `json:"Name"`
		Path         string            `json:"Path"`
		Container    string            `json:"Container"`
		Size         int64             `json:"Size"`
		Bitrate      int64             `json:"Bitrate"`
		MediaStreams []embyMediaStream `json:"MediaStreams"`
	} `json:"MediaSources"`
}
