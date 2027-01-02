package plex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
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

// ImageURLRewriter 将远端 Plex 图片 URL 改写为本地磁盘缓存代理地址。
type ImageURLRewriter func(sourceID, rawURL string) string

// Client 封装 Plex Media Server JSON API 客户端（支持 X-Plex-Token、多版本、外挂字幕、演职员与已看状态）。
type Client struct {
	rewriteImage ImageURLRewriter
}

// NewClient 创建 Plex 客户端。
func NewClient(rewriter ImageURLRewriter) *Client {
	return &Client{rewriteImage: rewriter}
}

// BuildHTTPClient 构造复用共享连接池、支持自签名证书放行与全局代理的 HTTP 客户端。
func BuildHTTPClient(src model.MediaSource) *http.Client {
	skipTLS := src.SkipTLSVerifyForActiveLine()
	return netproxy.SharedHTTPClient(skipTLS, 20*time.Second)
}

func effectiveToken(src model.MediaSource) string {
	if strings.TrimSpace(src.Token) != "" {
		return strings.TrimSpace(src.Token)
	}
	return strings.TrimSpace(src.APIKey)
}

// Authenticate 校验 Plex 服务器地址与 X-Plex-Token 是否有效。
func (c *Client) Authenticate(ctx context.Context, src *model.MediaSource) error {
	src.URL = strings.TrimRight(strings.TrimSpace(src.URL), "/")
	if src.URL == "" {
		return errors.New("请填写 Plex 服务器地址")
	}
	token := effectiveToken(*src)
	if token == "" {
		return errors.New("请填写 Plex Token（X-Plex-Token）")
	}
	src.Token = token

	httpClient := BuildHTTPClient(*src)
	var resp struct {
		MediaContainer struct {
			FriendlyName      string `json:"friendlyName"`
			MachineIdentifier string `json:"machineIdentifier"`
			Version           string `json:"version"`
		} `json:"MediaContainer"`
	}
	if err := c.getJSON(ctx, httpClient, *src, "/", &resp); err != nil {
		return fmt.Errorf("连接 Plex 失败：%w", err)
	}
	if resp.MediaContainer.MachineIdentifier == "" && resp.MediaContainer.FriendlyName == "" {
		return errors.New("服务器响应不符合 Plex API 规范")
	}
	if src.Name == "" && resp.MediaContainer.FriendlyName != "" {
		src.Name = resp.MediaContainer.FriendlyName
	}
	src.UserID = resp.MediaContainer.MachineIdentifier
	src.Online = true
	return nil
}

// CountItems 统计该 Plex 服务器下所有电影与剧集库的总作品数。
func (c *Client) CountItems(ctx context.Context, src model.MediaSource) (int, error) {
	sections, err := c.listSections(ctx, src)
	if err != nil {
		return 0, err
	}
	httpClient := BuildHTTPClient(src)
	total := 0
	for _, sec := range sections {
		var resp struct {
			MediaContainer struct {
				TotalSize int `json:"totalSize"`
				Size      int `json:"size"`
			} `json:"MediaContainer"`
		}
		path := fmt.Sprintf("/library/sections/%s/all?X-Plex-Container-Start=0&X-Plex-Container-Size=0", url.PathEscape(sec.Key))
		if err := c.getJSON(ctx, httpClient, src, path, &resp); err == nil {
			if resp.MediaContainer.TotalSize > 0 {
				total += resp.MediaContainer.TotalSize
			} else {
				total += resp.MediaContainer.Size
			}
		}
	}
	return total, nil
}

// ListShelves 返回 Plex 各视频媒体库（电影 / 剧集）横向货架。
func (c *Client) ListShelves(ctx context.Context, src model.MediaSource, perShelfLimit int) ([]model.MediaShelf, error) {
	if perShelfLimit <= 0 {
		perShelfLimit = 24
	}
	sections, err := c.listSections(ctx, src)
	if err != nil {
		return nil, err
	}
	httpClient := BuildHTTPClient(src)
	var (
		canScan     bool
		slotShelves = make([]*model.MediaShelf, len(sections))
		sem         = make(chan struct{}, 4)
		wg          sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		canScan = c.IsAdministrator(ctx, src)
	}()

	for idx, sec := range sections {
		wg.Add(1)
		go func(i int, secKey, secTitle, secType string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			var resp struct {
				MediaContainer struct {
					TotalSize int            `json:"totalSize"`
					Metadata  []plexMetadata `json:"Metadata"`
				} `json:"MediaContainer"`
			}
			path := fmt.Sprintf(
				"/library/sections/%s/all?includeGuids=1&sort=addedAt:desc&X-Plex-Container-Start=0&X-Plex-Container-Size=%d",
				url.PathEscape(secKey), perShelfLimit,
			)
			if err := c.getJSON(ctx, httpClient, src, path, &resp); err != nil {
				return
			}
			items := make([]model.MediaItem, 0, len(resp.MediaContainer.Metadata))
			for _, m := range resp.MediaContainer.Metadata {
				items = append(items, c.convertMediaItem(src, m))
			}
			if len(items) == 0 {
				return
			}
			totalCount := resp.MediaContainer.TotalSize
			if totalCount < len(items) {
				totalCount = len(items)
			}
			collection := "tvshows"
			if secType == "movie" {
				collection = "movies"
			}
			cover := items[0].BackdropURL
			if cover == "" {
				cover = items[0].PosterURL
			}
			slotShelves[i] = &model.MediaShelf{
				ID:         secKey,
				SourceID:   src.ID,
				SourceType: src.Type,
				Title:      secTitle,
				CoverURL:   cover,
				Collection: collection,
				TotalCount: totalCount,
				Items:      items,
			}
		}(idx, sec.Key, sec.Title, sec.Type)
	}
	wg.Wait()

	shelves := make([]model.MediaShelf, 0, len(sections))
	for _, sh := range slotShelves {
		if sh != nil {
			sh.CanScan = canScan
			shelves = append(shelves, *sh)
		}
	}
	return shelves, nil
}

// QueryShelfPage applies a Plex library title filter before fetching the requested page.
func (c *Client) QueryShelfPage(ctx context.Context, src model.MediaSource, sectionKey string, ascending bool, start int, keyword string) (model.MediaShelfPage, error) {
	const limit = 50
	direction := "desc"
	if ascending {
		direction = "asc"
	}
	path := fmt.Sprintf("/library/sections/%s/all?includeGuids=1&sort=addedAt:%s&X-Plex-Container-Start=%d&X-Plex-Container-Size=%d",
		url.PathEscape(sectionKey), direction, start, limit)
	if keyword != "" {
		path += "&title=" + url.QueryEscape(keyword)
	}
	return c.readShelfPage(ctx, src, path, start)
}

// ListSimilar 读取 Plex 针对当前作品返回的相似推荐。
func (c *Client) ListSimilar(ctx context.Context, src model.MediaSource, itemID string, limit int) ([]model.MediaItem, error) {
	path := fmt.Sprintf("/library/metadata/%s/similar?includeGuids=1&count=%d", url.PathEscape(itemID), limit)
	page, err := c.readShelfPage(ctx, src, path, 0)
	return page.Items[:min(len(page.Items), limit)], err
}

// ListWorkCollection uses the work's collection tag to read a bounded Plex collection page.
func (c *Client) ListWorkCollection(ctx context.Context, src model.MediaSource, item model.MediaItem, limit int) (string, []model.MediaItem, error) {
	if item.LibraryID == "" || item.Collection == "" {
		return "", nil, nil
	}
	var resp struct {
		MediaContainer struct {
			Metadata []struct {
				ID    string `json:"ratingKey"`
				Title string `json:"title"`
			} `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	args := url.Values{"title": {"=" + item.Collection}, "X-Plex-Container-Start": {"0"}, "X-Plex-Container-Size": {"8"}}
	endpoint := "/library/sections/" + url.PathEscape(item.LibraryID) + "/collections?" + args.Encode()
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, endpoint, &resp); err != nil {
		return "", nil, err
	}
	for _, collection := range resp.MediaContainer.Metadata[:min(8, len(resp.MediaContainer.Metadata))] {
		if collection.ID == "" || !strings.EqualFold(collection.Title, item.Collection) {
			continue
		}
		endpoint := fmt.Sprintf("/library/collections/%s/children?includeGuids=1&X-Plex-Container-Start=0&X-Plex-Container-Size=%d",
			url.PathEscape(collection.ID), limit)
		page, err := c.readShelfPage(ctx, src, endpoint, 0)
		return collection.Title, page.Items[:min(len(page.Items), limit)], err
	}
	return "", nil, nil
}

// ListRandomShelfItems 使用 Plex 的随机排序，限制返回一小批作品。
func (c *Client) ListRandomShelfItems(ctx context.Context, src model.MediaSource, sectionKey string, limit int) ([]model.MediaItem, error) {
	path := fmt.Sprintf("/library/sections/%s/all?includeGuids=1&sort=random:desc&X-Plex-Container-Start=0&X-Plex-Container-Size=%d",
		url.PathEscape(sectionKey), limit)
	page, err := c.readShelfPage(ctx, src, path, 0)
	if err != nil {
		return nil, err
	}
	return page.Items[:min(len(page.Items), limit)], nil
}

// ListCollectionPage 只读取 Plex 合集的一个容器分页。
func (c *Client) ListCollectionPage(ctx context.Context, src model.MediaSource, collectionKey string, start int) (model.MediaShelfPage, error) {
	path := fmt.Sprintf("/library/collections/%s/children?X-Plex-Container-Start=%d&X-Plex-Container-Size=50", url.PathEscape(collectionKey), start)
	return c.readShelfPage(ctx, src, path, start)
}

// ListScopedCollectionPage keeps only children that belong to the selected Plex section.
func (c *Client) ListScopedCollectionPage(ctx context.Context, src model.MediaSource, sectionKey, collectionKey, keyword string, start int) (model.MediaShelfPage, error) {
	out := model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}
	if sectionKey == "" || collectionKey == "" {
		return out, nil
	}
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	limit := 1
	if keyword != "" {
		limit = 3
	}
	offset := start
	for scanned := 0; scanned < limit; scanned++ {
		page, err := c.readScopedCollectionPage(ctx, src, sectionKey, collectionKey, keyword, offset)
		if err != nil {
			return out, err
		}
		out.Items, out.NextStart = page.Items, page.NextStart
		if len(out.Items) > 0 || out.NextStart <= offset {
			break
		}
		offset = out.NextStart
	}
	return out, nil
}

func (c *Client) readScopedCollectionPage(ctx context.Context, src model.MediaSource, sectionKey, collectionKey, keyword string, start int) (model.MediaShelfPage, error) {
	out := model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}
	page, err := c.ListCollectionPage(ctx, src, collectionKey, start)
	if err != nil {
		return out, err
	}
	out.NextStart = page.NextStart
	var jobs errgroup.Group
	jobs.SetLimit(4)
	items := make([]model.MediaItem, len(page.Items))
	for i, item := range page.Items {
		if keyword != "" && !strings.Contains(strings.ToLower(item.Title), keyword) &&
			!strings.Contains(strings.ToLower(item.OriginalTitle), keyword) {
			continue
		}
		if item.LibraryID == sectionKey {
			items[i] = item
		} else if item.LibraryID == "" && item.ID != "" {
			jobs.Go(func() error {
				raw, err := c.getWorkMetadata(ctx, src, item.ID)
				if err != nil {
					if netproxy.IsConnectionFailure(err) {
						return err
					}
					return nil
				}
				if raw.LibrarySectionID.String() == sectionKey {
					item.LibraryID = sectionKey
					items[i] = item
				}
				return nil
			})
		}
	}
	if err := jobs.Wait(); err != nil {
		return out, err
	}
	for _, item := range items {
		if item.ID != "" {
			out.Items = append(out.Items, item)
		}
	}
	return out, nil
}

// readShelfPage 转换 Plex 的容器总数和当前页元数据。
func (c *Client) readShelfPage(ctx context.Context, src model.MediaSource, path string, start int) (model.MediaShelfPage, error) {
	const limit = 50
	page := model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}
	var resp struct {
		MediaContainer struct {
			TotalSize int            `json:"totalSize"`
			Metadata  []plexMetadata `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &resp); err != nil {
		return page, err
	}
	page.Total = resp.MediaContainer.TotalSize
	for _, entry := range resp.MediaContainer.Metadata {
		page.Items = append(page.Items, c.convertMediaItem(src, entry))
	}
	if end := start + len(page.Items); len(page.Items) > 0 && (end < page.Total || page.Total == 0 && len(page.Items) == limit) {
		page.NextStart = end
	}
	return page, nil
}

// ListFolderEntries 按 Plex 原生 /library/sections/{sectionKey}/folder 接口逐层返回子目录与影片。
func (c *Client) ListFolderEntries(ctx context.Context, src model.MediaSource, sectionKey, folderKey string, start int) (model.FolderBrowseResult, error) {
	out := model.FolderBrowseResult{
		FolderID: folderKey,
		Entries:  []model.FolderEntry{},
	}
	httpClient := BuildHTTPClient(src)
	reqPath := strings.TrimSpace(folderKey)
	if reqPath == "" {
		reqPath = fmt.Sprintf("/library/sections/%s/folder", url.PathEscape(sectionKey))
	} else if !strings.HasPrefix(reqPath, "/") {
		reqPath = fmt.Sprintf("/library/sections/%s/folder?parent=%s", url.PathEscape(sectionKey), url.QueryEscape(reqPath))
	}

	separator := "?"
	if strings.Contains(reqPath, "?") {
		separator = "&"
	}
	reqPath += fmt.Sprintf("%sX-Plex-Container-Start=%d&X-Plex-Container-Size=50", separator, start)

	var resp struct {
		MediaContainer struct {
			Total    int            `json:"totalSize"`
			Title1   string         `json:"title1"`
			Title2   string         `json:"title2"`
			Metadata []plexMetadata `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	if err := c.getJSON(ctx, httpClient, src, reqPath, &resp); err != nil {
		return out, err
	}
	if size := len(resp.MediaContainer.Metadata); size > 0 && (start+size < resp.MediaContainer.Total || resp.MediaContainer.Total == 0 && size == 50) {
		out.NextStart = start + size
	}

	if resp.MediaContainer.Title2 != "" {
		out.Title = resp.MediaContainer.Title2
	} else {
		out.Title = resp.MediaContainer.Title1
	}

	folders := make([]model.FolderEntry, 0)
	items := make([]model.FolderEntry, 0)
	for _, m := range resp.MediaContainer.Metadata {
		tLow := strings.ToLower(strings.TrimSpace(m.Type))
		if m.RatingKey == "" || (tLow != "movie" && tLow != "show") {
			if strings.TrimSpace(m.Key) == "" {
				continue
			}
			folders = append(folders, model.FolderEntry{
				ID:        m.Key,
				Name:      strings.TrimSpace(m.Title),
				Kind:      "folder",
				PosterURL: c.buildImageURL(src, m.Thumb, 420),
			})
			continue
		}
		mi := c.convertMediaItem(src, m)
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

// ListCollections 返回 Plex 指定媒体库（sectionKey）下的真实合集列表。
func (c *Client) ListCollections(ctx context.Context, src model.MediaSource, sectionKey string, start int) (model.FolderBrowseResult, error) {
	out := model.FolderBrowseResult{Entries: []model.FolderEntry{}}
	httpClient := BuildHTTPClient(src)
	var resp struct {
		MediaContainer struct {
			Total    int `json:"totalSize"`
			Metadata []struct {
				RatingKey  string      `json:"ratingKey"`
				Title      string      `json:"title"`
				Thumb      string      `json:"thumb"`
				ChildCount int         `json:"childCount"`
				SectionID  json.Number `json:"librarySectionID"`
			} `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	path := fmt.Sprintf("/library/sections/%s/collections?X-Plex-Container-Start=%d&X-Plex-Container-Size=50", url.PathEscape(sectionKey), start)
	if err := c.getJSON(ctx, httpClient, src, path, &resp); err != nil {
		return out, err
	}
	for _, m := range resp.MediaContainer.Metadata {
		if strings.TrimSpace(m.RatingKey) == "" || m.SectionID != "" && m.SectionID.String() != sectionKey {
			continue
		}
		out.Entries = append(out.Entries, model.FolderEntry{
			ID:        m.RatingKey,
			Name:      strings.TrimSpace(m.Title),
			Kind:      "collection",
			ItemCount: m.ChildCount,
			PosterURL: c.buildImageURL(src, m.Thumb, 420),
		})
	}
	if size := len(resp.MediaContainer.Metadata); size > 0 && (start+size < resp.MediaContainer.Total || resp.MediaContainer.Total == 0 && size == 50) {
		out.NextStart = start + size
	}
	return out, nil
}

// ListResume 拉取 Plex 的继续观看列表（/library/onDeck）。
func (c *Client) ListResume(ctx context.Context, src model.MediaSource, limit int) ([]model.ContinueWatchingItem, error) {
	if limit <= 0 {
		limit = 20
	}
	httpClient := BuildHTTPClient(src)
	var resp struct {
		MediaContainer struct {
			Metadata []plexMetadata `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	path := fmt.Sprintf("/library/onDeck?includeGuids=1&X-Plex-Container-Start=0&X-Plex-Container-Size=%d", limit)
	if err := c.getJSON(ctx, httpClient, src, path, &resp); err != nil {
		return nil, err
	}

	out := make([]model.ContinueWatchingItem, 0, len(resp.MediaContainer.Metadata))
	seen := map[string]bool{}
	for _, m := range resp.MediaContainer.Metadata {
		cw, ok := c.convertContinueItem(src, m, seen, false)
		if !ok {
			continue
		}
		out = append(out, cw)
	}
	return out, nil
}

// ListShelfResumePage reads the section's On Deck container without browsing its catalogue.
func (c *Client) ListShelfResumePage(ctx context.Context, src model.MediaSource, shelfID string, start int) (model.MediaShelfPage, error) {
	const limit = 50
	out := model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}
	path := fmt.Sprintf("/library/sections/%s/onDeck?includeGuids=1&X-Plex-Container-Start=%d&X-Plex-Container-Size=%d",
		url.PathEscape(shelfID), start, limit)
	var response struct {
		MediaContainer struct {
			Total    int            `json:"totalSize"`
			Metadata []plexMetadata `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, path, &response); err != nil {
		return out, err
	}
	seen := map[string]bool{}
	for _, metadata := range response.MediaContainer.Metadata {
		if entry, ok := c.convertContinueItem(src, metadata, seen, false); ok {
			entry.Item.LibraryID = shelfID
			out.Items = append(out.Items, entry.Item)
		}
	}
	out.Total = response.MediaContainer.Total
	count := len(response.MediaContainer.Metadata)
	if count > 0 && (start+count < out.Total || out.Total == 0 && count == limit) {
		out.NextStart = start + count
	}
	return out, nil
}

// ListHistory 拉取 Plex 服务端观看历史（合并 On Deck 续播与最近观看历史）。
func (c *Client) ListHistory(ctx context.Context, src model.MediaSource, limit int) ([]model.ContinueWatchingItem, error) {
	if limit <= 0 {
		limit = 60
	}
	httpClient := BuildHTTPClient(src)
	var onDeckResp struct {
		MediaContainer struct {
			Metadata []plexMetadata `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	var histResp struct {
		MediaContainer struct {
			Metadata []plexMetadata `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	// On Deck 与已看历史互相独立，分开记录错误以保留部分结果。
	var requests sync.WaitGroup
	var firstErr error
	requests.Go(func() {
		firstErr = c.getJSON(ctx, httpClient, src, fmt.Sprintf("/library/onDeck?includeGuids=1&X-Plex-Container-Start=0&X-Plex-Container-Size=%d", limit), &onDeckResp)
	})
	secondErr := c.getJSON(ctx, httpClient, src, fmt.Sprintf("/status/sessions/history/all?sort=viewedAt:desc&X-Plex-Container-Start=0&X-Plex-Container-Size=%d", limit), &histResp)
	requests.Wait()

	combined := append(onDeckResp.MediaContainer.Metadata, histResp.MediaContainer.Metadata...)
	out := make([]model.ContinueWatchingItem, 0, len(combined))
	seen := map[string]bool{}
	for _, m := range combined {
		cw, ok := c.convertContinueItem(src, m, seen, true)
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

func (c *Client) convertContinueItem(src model.MediaSource, m plexMetadata, seen map[string]bool, history bool) (model.ContinueWatchingItem, bool) {
	targetID := m.RatingKey
	title := m.Title
	mediaType := model.MediaMovie
	if strings.EqualFold(m.Type, "episode") && m.GrandparentRatingKey != "" {
		targetID = m.GrandparentRatingKey
		if m.GrandparentTitle != "" {
			title = m.GrandparentTitle
		}
		mediaType = model.MediaSeries
	}
	// 续播每部作品只取一条，观看记录保留每个不同分集。
	recordKey := targetID
	if history {
		recordKey = m.RatingKey
	}
	if targetID == "" || recordKey == "" || seen[recordKey] {
		return model.ContinueWatchingItem{}, false
	}
	seen[recordKey] = true

	thumb := c.buildImageURL(src, m.Art, 640)
	if thumb == "" {
		thumb = c.buildImageURL(src, m.GrandparentArt, 640)
	}
	if thumb == "" {
		thumb = c.buildImageURL(src, m.Thumb, 640)
	}
	durSec := float64(m.Duration) / 1000.0
	posSec := float64(m.ViewOffset) / 1000.0
	pct := 0
	if durSec > 0 && posSec > 0 {
		pct = int(posSec * 100 / durSec)
		if pct > 100 {
			pct = 100
		}
	} else if m.ViewCount > 0 || m.ViewedAt > 0 {
		pct = 100
	}

	ts := m.LastViewedAt
	if m.ViewedAt > ts {
		ts = m.ViewedAt
	}

	// 单集的 GUID 属于单集，剧集作品 ID 由媒体库条目补全。
	var tmdbID, bangumiID int
	if strings.EqualFold(m.Type, "movie") {
		tmdbID, bangumiID = plexProviderIDs(m)
	}

	return model.ContinueWatchingItem{
		HistoryID: "remote:" + src.ID + ":" + m.RatingKey,
		Item: model.MediaItem{
			ID:          targetID,
			SourceID:    src.ID,
			SourceType:  model.SourcePlex,
			LibraryID:   strings.TrimSpace(m.LibrarySectionID.String()),
			MediaType:   mediaType,
			TMDBID:      tmdbID,
			BangumiID:   bangumiID,
			Title:       title,
			BackdropURL: thumb,
			PosterURL:   thumb,
		},
		EpisodeID:    m.RatingKey,
		Season:       m.ParentIndex,
		Episode:      float64(m.Index),
		EpisodeTitle: m.Title,
		PositionSec:  posSec,
		DurationSec:  durSec,
		ProgressPct:  pct,
		Completed:    (m.ViewCount > 0 || m.ViewedAt > 0) && m.ViewOffset == 0,
		UpdatedAt:    ts * 1000,
	}, true
}

// GetPlayDetail 拉取 Plex 作品详情、单集、多版本、外挂字幕与演职员。
// GetWorkSummary reads a single Plex metadata record without loading leaves.
func (c *Client) GetWorkSummary(ctx context.Context, src model.MediaSource, itemID string) (model.MediaItem, error) {
	raw, err := c.getWorkMetadata(ctx, src, itemID)
	if err != nil {
		return model.MediaItem{}, err
	}
	return c.convertMediaItem(src, raw), nil
}

// getWorkMetadata normalizes the enclosing library ID for shelf-scoped actions.
func (c *Client) getWorkMetadata(ctx context.Context, src model.MediaSource, ratingKey string) (plexMetadata, error) {
	httpClient := BuildHTTPClient(src)
	var metaResp struct {
		MediaContainer struct {
			LibraryID json.Number    `json:"librarySectionID"`
			Metadata  []plexMetadata `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	if err := c.getJSON(ctx, httpClient, src, fmt.Sprintf("/library/metadata/%s?includeGuids=1", url.PathEscape(ratingKey)), &metaResp); err != nil {
		return plexMetadata{}, err
	}
	if len(metaResp.MediaContainer.Metadata) == 0 {
		return plexMetadata{}, errors.New("未找到指定的 Plex 媒体项")
	}
	raw := metaResp.MediaContainer.Metadata[0]
	if raw.LibrarySectionID == "" {
		raw.LibrarySectionID = metaResp.MediaContainer.LibraryID
	}
	return raw, nil

}

func (c *Client) GetPlayDetail(ctx context.Context, src model.MediaSource, ratingKey string) (*model.PlayDetail, error) {
	httpClient := BuildHTTPClient(src)
	raw, err := c.getWorkMetadata(ctx, src, ratingKey)
	if err != nil {
		return nil, err
	}
	item := c.convertMediaItem(src, raw)

	episodes := make([]model.EpisodeItem, 0)
	if item.MediaType == model.MediaMovie {
		episodes = append(episodes, c.expandMediaVersions(src, item.ID, raw)...)
	} else {
		var epResp struct {
			MediaContainer struct {
				Metadata []plexMetadata `json:"Metadata"`
			} `json:"MediaContainer"`
		}
		epPath := fmt.Sprintf("/library/metadata/%s/allLeaves?includeMarkers=1", url.PathEscape(ratingKey))
		if err := c.getJSON(ctx, httpClient, src, epPath, &epResp); err == nil {
			for _, ep := range epResp.MediaContainer.Metadata {
				episodes = append(episodes, c.expandMediaVersions(src, item.ID, ep)...)
			}
		}
	}

	sort.Slice(episodes, func(i, j int) bool {
		if episodes[i].Season != episodes[j].Season {
			return episodes[i].Season < episodes[j].Season
		}
		if episodes[i].Episode != episodes[j].Episode {
			return episodes[i].Episode < episodes[j].Episode
		}
		return episodes[i].VersionLabel < episodes[j].VersionLabel
	})

	// 自动推导上次进度集（优先未看完有进度的集，否则已看最后一集的下一集）
	var lastEpID string
	var lastPos float64
	lastPlayedIdx := -1
	for i, ep := range episodes {
		if !ep.Played && ep.PositionSec > 5 {
			lastEpID = ep.ID
			lastPos = ep.PositionSec
			break
		}
		if ep.Played {
			lastPlayedIdx = i
		}
	}
	if lastEpID == "" && lastPlayedIdx >= 0 {
		if lastPlayedIdx+1 < len(episodes) {
			lastEpID = episodes[lastPlayedIdx+1].ID
		} else {
			lastEpID = episodes[lastPlayedIdx].ID
		}
	}

	return &model.PlayDetail{
		Item:          item,
		Episodes:      episodes,
		LastEpisodeID: lastEpID,
		LastPosition:  lastPos,
	}, nil
}

// GetUserPolicy 一次查询当前 Plex 账号的管理员权限与下载权限。
// 仅当服务端明确响应时 err 为 nil（网络超时或 5xx 返回 err 避免污染缓存）；
// 服务器拥有者（管理员）始终允许下载，普通共享用户严格遵循 allowSync 策略。
func (c *Client) GetUserPolicy(ctx context.Context, src model.MediaSource) (isAdmin bool, canDownload bool, err error) {
	httpClient := BuildHTTPClient(src)

	// 1. 探测 /activities 判断是否为服务器拥有者（401/403/404 视为普通用户，网络异常或 5xx 返回错误）
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.URL+"/activities", nil)
	if err != nil {
		return false, false, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("X-Plex-Token", effectiveToken(src))
	req.Header.Set("X-Plex-Product", model.AppName)
	req.Header.Set("X-Plex-Version", model.CurrentAppVersion())
	req.Header.Set("X-Plex-Client-Identifier", plexClientIdentifier)

	resp, err := httpClient.Do(req)
	if err != nil {
		return false, false, err
	}
	resp.Body.Close()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		isAdmin = true
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound:
		isAdmin = false
	default:
		return false, false, netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}

	// 拥有者（管理员）在未订阅 Plex Pass 时 allowSync 可能为 0，仍应允许下载
	if isAdmin {
		return true, true, nil
	}

	// 2. 普通共享用户读取根接口 allowSync 标志
	var root struct {
		MediaContainer struct {
			AllowSync any `json:"allowSync"`
		} `json:"MediaContainer"`
	}
	if err := c.getJSON(ctx, httpClient, src, "/", &root); err != nil {
		return false, false, err
	}
	switch v := root.MediaContainer.AllowSync.(type) {
	case bool:
		canDownload = v
	case float64:
		canDownload = v != 0
	case string:
		s := strings.TrimSpace(strings.ToLower(v))
		canDownload = s == "1" || s == "true"
	default:
		canDownload = false
	}
	return false, canDownload, nil
}

// IsAdministrator 判断当前 Plex Token 是否具有服务器管理员权限（仅服务器拥有者可访问 /activities）。
func (c *Client) IsAdministrator(ctx context.Context, src model.MediaSource) bool {
	httpClient := BuildHTTPClient(src)
	return c.doRequest(ctx, httpClient, src, http.MethodGet, "/activities") == nil
}

// CanDownload 查询当前 Plex 账号在服务端是否开启了允许下载权限。
func (c *Client) CanDownload(ctx context.Context, src model.MediaSource) bool {
	_, canDownload, err := c.GetUserPolicy(ctx, src)
	return err == nil && canDownload
}

// RefreshLibrary 触发 Plex 服务端扫描指定媒体库分区（需管理员权限；sectionKey 为空时扫描全部分区）。
func (c *Client) RefreshLibrary(ctx context.Context, src model.MediaSource, sectionKey string) error {
	return c.RefreshLibraryWithMode(ctx, src, sectionKey, false)
}

// RefreshLibraryWithMode 触发 Plex 服务端扫描或强制刷新指定媒体库分区（force=true 时附加 ?force=1 强制重刮）。
func (c *Client) RefreshLibraryWithMode(ctx context.Context, src model.MediaSource, sectionKey string, force bool) error {
	if !c.IsAdministrator(ctx, src) {
		return errors.New("当前账号没有 Plex 服务端管理员权限，无法扫描媒体库")
	}
	httpClient := BuildHTTPClient(src)
	key := strings.TrimSpace(sectionKey)
	reqPath := "/library/sections/all/refresh"
	if key != "" {
		reqPath = fmt.Sprintf("/library/sections/%s/refresh", url.PathEscape(key))
	}
	if force {
		reqPath += "?force=1"
	}
	return c.doRequest(ctx, httpClient, src, http.MethodGet, reqPath)
}

// RefreshItem 触发 Plex 服务端刷新单个作品（电影或剧集）元数据与文件（需管理员权限）。
func (c *Client) RefreshItem(ctx context.Context, src model.MediaSource, ratingKey string) error {
	return c.RefreshItemWithMode(ctx, src, ratingKey, false)
}

// RefreshItemWithMode 触发 Plex 服务端刷新或强制重刮单个作品/单集元数据（force=true 时附加 ?force=1）。
func (c *Client) RefreshItemWithMode(ctx context.Context, src model.MediaSource, ratingKey string, force bool) error {
	if !c.IsAdministrator(ctx, src) {
		return errors.New("当前账号没有 Plex 服务端管理员权限，无法扫描该作品")
	}
	realKey := strings.TrimSpace(strings.SplitN(ratingKey, "::", 2)[0])
	if realKey == "" {
		return errors.New("无效的作品 ID")
	}
	httpClient := BuildHTTPClient(src)
	reqPath := fmt.Sprintf("/library/metadata/%s/refresh", url.PathEscape(realKey))
	if force {
		reqPath += "?force=1"
	}
	return c.doRequest(ctx, httpClient, src, http.MethodPut, reqPath)
}

// RematchItem 更改 Plex 作品的 TMDB 匹配（先查 /matches 获取官方 GUID，再调 PUT /match 应用）。
func (c *Client) RematchItem(ctx context.Context, src model.MediaSource, ratingKey string, tmdbID int, title string, year int) error {
	if !c.IsAdministrator(ctx, src) {
		return errors.New("当前账号没有 Plex 服务端管理员权限，无法更改匹配")
	}
	realKey := strings.TrimSpace(strings.SplitN(ratingKey, "::", 2)[0])
	if realKey == "" || tmdbID <= 0 {
		return errors.New("作品 ID 或 TMDB ID 无效")
	}
	httpClient := BuildHTTPClient(src)

	queryMatches := func(qTitle string, qYear int) (string, string, int) {
		params := url.Values{"manual": {"1"}, "title": {qTitle}}
		if qYear > 1800 {
			params.Set("year", strconv.Itoa(qYear))
		}
		var resp struct {
			MediaContainer struct {
				SearchResult []struct {
					GUID string `json:"guid"`
					Name string `json:"name"`
					Year int    `json:"year"`
				} `json:"SearchResult"`
			} `json:"MediaContainer"`
		}
		path := fmt.Sprintf("/library/metadata/%s/matches?%s", url.PathEscape(realKey), params.Encode())
		if err := c.getJSON(ctx, httpClient, src, path, &resp); err != nil || len(resp.MediaContainer.SearchResult) == 0 {
			return "", "", 0
		}
		hit := resp.MediaContainer.SearchResult[0]
		return strings.TrimSpace(hit.GUID), strings.TrimSpace(hit.Name), hit.Year
	}

	// 1. 优先用 Plex 新版 Agent 原生支持的 tmdb-{id} 精准查询
	guid, matchedName, matchedYear := queryMatches(fmt.Sprintf("tmdb-%d", tmdbID), 0)
	if guid == "" && strings.TrimSpace(title) != "" {
		// 2. 兜底按标题 + 年份匹配
		guid, matchedName, matchedYear = queryMatches(strings.TrimSpace(title), year)
	}
	if guid == "" {
		return fmt.Errorf("未在 Plex 匹配代理中检索到 TMDB #%d，请确认该库已启用 Plex Movie / Plex TV Series 代理", tmdbID)
	}
	if matchedName == "" {
		matchedName = strings.TrimSpace(title)
	}
	params := url.Values{"guid": {guid}}
	if matchedName != "" {
		params.Set("name", matchedName)
	}
	if matchedYear > 0 {
		params.Set("year", strconv.Itoa(matchedYear))
	} else if year > 1800 {
		params.Set("year", strconv.Itoa(year))
	}
	matchPath := fmt.Sprintf("/library/metadata/%s/match?%s", url.PathEscape(realKey), params.Encode())
	return c.doRequest(ctx, httpClient, src, http.MethodPut, matchPath)
}

// GetLibraryScanProgress 查询 Plex 服务端媒体库扫描进度（优先读取 /activities 百分比，兜底读取分区 refreshing 状态）。
func (c *Client) GetLibraryScanProgress(ctx context.Context, src model.MediaSource, sectionKey string) (model.LibraryScanProgress, error) {
	out := model.LibraryScanProgress{
		SourceID:  src.ID,
		LibraryID: sectionKey,
		Progress:  -1,
	}
	httpClient := BuildHTTPClient(src)
	key := strings.TrimSpace(sectionKey)

	var actResp struct {
		MediaContainer struct {
			Activity []struct {
				Type     string  `json:"type"`
				Title    string  `json:"title"`
				Subtitle string  `json:"subtitle"`
				Progress float64 `json:"progress"`
				Context  struct {
					LibrarySectionID string `json:"librarySectionID"`
				} `json:"Context"`
			} `json:"Activity"`
		} `json:"MediaContainer"`
	}
	if err := c.getJSON(ctx, httpClient, src, "/activities", &actResp); err == nil {
		for _, act := range actResp.MediaContainer.Activity {
			if !strings.HasPrefix(act.Type, "library.refresh") {
				continue
			}
			if key != "" && act.Context.LibrarySectionID != "" && act.Context.LibrarySectionID != key {
				continue
			}
			out.Running = true
			pct := act.Progress
			if pct < 0 {
				pct = 0
			} else if pct > 100 {
				pct = 100
			}
			out.Progress = pct
			if act.Subtitle != "" {
				out.Message = fmt.Sprintf("正在扫描 %.0f%% · %s", pct, act.Subtitle)
			} else {
				out.Message = fmt.Sprintf("正在扫描 %.0f%%", pct)
			}
			return out, nil
		}
	}

	// 兜底：检查 /library/sections 中对应分区的 refreshing 标记
	var secResp struct {
		MediaContainer struct {
			Directory []struct {
				Key        string `json:"key"`
				Refreshing bool   `json:"refreshing"`
			} `json:"Directory"`
		} `json:"MediaContainer"`
	}
	if err := c.getJSON(ctx, httpClient, src, "/library/sections", &secResp); err != nil {
		return out, err
	}
	for _, d := range secResp.MediaContainer.Directory {
		if key == "" || d.Key == key {
			if d.Refreshing {
				out.Running = true
				out.Progress = -1
				out.Message = "正在扫描媒体库..."
				return out, nil
			}
		}
	}
	return out, nil
}

// SetPlayed 标记 Plex 作品或单集为已看 / 未看。
func (c *Client) SetPlayed(ctx context.Context, src model.MediaSource, ratingKey string, played bool) error {
	httpClient := BuildHTTPClient(src)
	realKey := strings.SplitN(ratingKey, "::", 2)[0]
	action := "/:/unscrobble"
	if played {
		action = "/:/scrobble"
	}
	reqPath := fmt.Sprintf("%s?identifier=com.plexapp.plugins.library&key=%s", action, url.QueryEscape(realKey))
	return c.doRequest(ctx, httpClient, src, http.MethodGet, reqPath)
}

// HistoryTargets 分页收集原始单集标识，先读取再删除，避免列表收缩导致跳页。
func (c *Client) HistoryTargets(ctx context.Context, src model.MediaSource) ([]string, error) {
	paths := []string{"/library/onDeck?", "/status/sessions/history/all?sort=viewedAt:desc&"}
	client := BuildHTTPClient(src)
	const limit = 100
	seen := map[string]bool{}
	var ids []string
	for _, prefix := range paths {
		previous := ""
		for start := 0; ; {
			var page struct {
				MediaContainer struct {
					Metadata  []plexMetadata
					TotalSize int
				}
			}
			path := fmt.Sprintf("%sX-Plex-Container-Start=%d&X-Plex-Container-Size=%d", prefix, start, limit)
			if err := c.getJSON(ctx, client, src, path, &page); err != nil {
				return nil, err
			}
			items, total := page.MediaContainer.Metadata, page.MediaContainer.TotalSize
			if len(items) == 0 {
				if start < total {
					return nil, errors.New("服务端未返回完整观看记录")
				}
				break
			}
			var keys []string
			for _, it := range items {
				id := it.RatingKey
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

// ClearWatchRecord 清除 Plex 服务端单条条目的续播进度与已看状态。
func (c *Client) ClearWatchRecord(ctx context.Context, src model.MediaSource, ratingKey string) error {
	httpClient := BuildHTTPClient(src)
	realKey := strings.SplitN(ratingKey, "::", 2)[0]
	if realKey == "" {
		return errors.New("无效的 Plex ratingKey")
	}
	progressPath := fmt.Sprintf("/:/progress?identifier=com.plexapp.plugins.library&key=%s&time=0&state=stopped", url.QueryEscape(realKey))
	progressErr := c.doRequest(ctx, httpClient, src, http.MethodGet, progressPath)
	return errors.Join(progressErr, c.SetPlayed(ctx, src, realKey, false))
}

// RemoveFromContinueWatching 调用 Plex 原生接口将作品移出「继续观看」，同时保留已看状态。
func (c *Client) RemoveFromContinueWatching(ctx context.Context, src model.MediaSource, ratingKey string) error {
	httpClient := BuildHTTPClient(src)
	realKey := strings.SplitN(strings.TrimSpace(ratingKey), "::", 2)[0]
	if realKey == "" {
		return errors.New("无效的 Plex ratingKey")
	}
	reqPath := fmt.Sprintf("/actions/removeFromContinueWatching?ratingKey=%s", url.QueryEscape(realKey))
	return c.doRequest(ctx, httpClient, src, http.MethodPut, reqPath)
}

// GetPlaybackBookmark 读单个 Plex 条目的用户进度，用于判断延迟重传是否仍然安全。
func (c *Client) GetPlaybackBookmark(ctx context.Context, src model.MediaSource, episodeID string) (model.PlaybackBookmark, error) {
	key, _, _ := strings.Cut(episodeID, "::")
	var resp struct {
		MediaContainer struct {
			Metadata []plexMetadata `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	if err := c.getJSON(ctx, BuildHTTPClient(src), src, "/library/metadata/"+url.PathEscape(key), &resp); err != nil {
		return model.PlaybackBookmark{}, err
	}
	if len(resp.MediaContainer.Metadata) == 0 {
		return model.PlaybackBookmark{}, errors.New("Plex 未返回单集用户数据")
	}
	item := resp.MediaContainer.Metadata[0]
	return model.PlaybackBookmark{
		PositionSec: float64(item.ViewOffset) / 1000,
		Played:      item.ViewCount > 0, UpdatedAt: max(item.LastViewedAt, item.ViewedAt) * 1000,
	}, nil
}

// ReportTimeline 向 Plex 服务端上报实时播放时间线（/:/timeline），用于在仪表盘显示/更新/结束「正在播放」会话并同步续播进度。
func (c *Client) ReportTimeline(ctx context.Context, src model.MediaSource, ratingKey, playSessionID string, posSec, durSec float64, state string) error {
	realKey := strings.SplitN(strings.TrimSpace(ratingKey), "::", 2)[0]
	if realKey == "" {
		return nil
	}
	posMs := int64(posSec * 1000)
	if posMs < 0 {
		posMs = 0
	}
	durMs := int64(durSec * 1000)
	if durMs < 0 {
		durMs = 0
	}
	q := url.Values{}
	q.Set("ratingKey", realKey)
	q.Set("key", "/library/metadata/"+realKey)
	q.Set("identifier", "com.plexapp.plugins.library")
	q.Set("state", state)
	q.Set("time", strconv.FormatInt(posMs, 10))
	q.Set("playbackTime", strconv.FormatInt(posMs, 10))
	if durMs > 0 {
		q.Set("duration", strconv.FormatInt(durMs, 10))
	}
	baseURL := strings.TrimRight(strings.TrimSpace(src.URL), "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/:/timeline?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("X-Plex-Token", effectiveToken(src))
	req.Header.Set("X-Plex-Product", model.AppName)
	req.Header.Set("X-Plex-Version", model.CurrentAppVersion())
	req.Header.Set("X-Plex-Platform", model.PlatformLabel())
	req.Header.Set("X-Plex-Device", model.PlatformLabel())
	req.Header.Set("X-Plex-Client-Identifier", plexClientIdentifier)
	if strings.TrimSpace(playSessionID) != "" {
		req.Header.Set("X-Plex-Session-Identifier", strings.TrimSpace(playSessionID))
	}
	resp, err := BuildHTTPClient(src).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}
	return nil
}

func (c *Client) ReportPlaying(ctx context.Context, src model.MediaSource, key string, pos float64) error {
	return c.reportPosition(ctx, src, key, pos, "playing")
}

// ReportPositionState 在时间线接口不可用时向进度接口发送同一播放状态。
func (c *Client) ReportPositionState(ctx context.Context, src model.MediaSource, key string, pos float64, state string) error {
	return c.reportPosition(ctx, src, key, pos, state)
}

// ReportProgress 结束播放时同时尝试保存进度和已看状态，并返回各自的错误。
func (c *Client) ReportProgress(ctx context.Context, src model.MediaSource, ratingKey string, posSec, durSec float64, completed bool) error {
	err := c.reportPosition(ctx, src, ratingKey, posSec, "stopped")
	if completed && ratingKey != "" {
		return errors.Join(err, c.SetPlayed(ctx, src, strings.SplitN(ratingKey, "::", 2)[0], true))
	}
	return err
}

// reportPosition 保留 Plex 的毫秒时间单位，向调用方传递网络及 HTTP 错误。
func (c *Client) reportPosition(ctx context.Context, src model.MediaSource, ratingKey string, posSec float64, state string) error {
	httpClient := BuildHTTPClient(src)
	realKey := strings.SplitN(ratingKey, "::", 2)[0]
	if realKey == "" {
		return nil
	}
	ms := int64(posSec * 1000)
	if ms < 0 {
		ms = 0
	}
	progressPath := fmt.Sprintf("/:/progress?identifier=com.plexapp.plugins.library&key=%s&time=%d&state=%s", url.QueryEscape(realKey), ms, state)
	return c.doRequest(ctx, httpClient, src, http.MethodGet, progressPath)
}

type plexSection struct {
	Key   string `json:"key"`
	Type  string `json:"type"`
	Title string `json:"title"`
}

func (c *Client) listSections(ctx context.Context, src model.MediaSource) ([]plexSection, error) {
	httpClient := BuildHTTPClient(src)
	var resp struct {
		MediaContainer struct {
			Directory []plexSection `json:"Directory"`
		} `json:"MediaContainer"`
	}
	if err := c.getJSON(ctx, httpClient, src, "/library/sections", &resp); err != nil {
		return nil, err
	}
	out := make([]plexSection, 0, len(resp.MediaContainer.Directory))
	for _, d := range resp.MediaContainer.Directory {
		if d.Type == "movie" || d.Type == "show" {
			out = append(out, d)
		}
	}
	return out, nil
}

type plexMetadata struct {
	GUID  string `json:"guid"`
	GUIDs []struct {
		ID string `json:"id"`
	} `json:"Guid"`
	RatingKey            string       `json:"ratingKey"`
	Key                  string       `json:"key"`
	LibrarySectionID     json.Number  `json:"librarySectionID"`
	Type                 string       `json:"type"`
	Title                string       `json:"title"`
	OriginalTitle        string       `json:"originalTitle"`
	Summary              string       `json:"summary"`
	Tagline              string       `json:"tagline"`
	Year                 int          `json:"year"`
	OriginallyAvailable  string       `json:"originallyAvailableAt"`
	Rating               float64      `json:"rating"`
	AudienceRating       float64      `json:"audienceRating"`
	ContentRating        string       `json:"contentRating"`
	Duration             int64        `json:"duration"`
	ViewOffset           int64        `json:"viewOffset"`
	ViewCount            int          `json:"viewCount"`
	AddedAt              int64        `json:"addedAt"`
	UpdatedAt            int64        `json:"updatedAt"`
	LastViewedAt         int64        `json:"lastViewedAt"`
	ViewedAt             int64        `json:"viewedAt"`
	Index                int          `json:"index"`
	ParentIndex          int          `json:"parentIndex"`
	ParentTitle          string       `json:"parentTitle"`
	GrandparentRatingKey string       `json:"grandparentRatingKey"`
	GrandparentTitle     string       `json:"grandparentTitle"`
	GrandparentArt       string       `json:"grandparentArt"`
	Thumb                string       `json:"thumb"`
	Art                  string       `json:"art"`
	LeafCount            int          `json:"leafCount"`
	ViewedLeafCount      int          `json:"viewedLeafCount"`
	Genre                []plexTag    `json:"Genre"`
	Collection           []plexTag    `json:"Collection"`
	Director             []plexTag    `json:"Director"`
	Role                 []plexRole   `json:"Role"`
	Media                []plexMedia  `json:"Media"`
	Marker               []plexMarker `json:"Marker"`
}

type plexMarker struct {
	Type            string `json:"type"`            // intro | credits
	StartTimeOffset int64  `json:"startTimeOffset"` // 毫秒
	EndTimeOffset   int64  `json:"endTimeOffset"`   // 毫秒
}

type plexTag struct {
	Tag string `json:"tag"`
}

type plexRole struct {
	Tag   string `json:"tag"`
	Role  string `json:"role"`
	Thumb string `json:"thumb"`
}

type plexMedia struct {
	ID              int64      `json:"id"`
	Width           int        `json:"width"`
	Height          int        `json:"height"`
	VideoResolution string     `json:"videoResolution"`
	VideoCodec      string     `json:"videoCodec"`
	AudioCodec      string     `json:"audioCodec"`
	Container       string     `json:"container"`
	Bitrate         int64      `json:"bitrate"` // Plex 单位为 kbps
	Part            []plexPart `json:"Part"`
}

type plexPart struct {
	ID        int64        `json:"id"`
	Key       string       `json:"key"`
	File      string       `json:"file"`
	Size      int64        `json:"size"`
	Container string       `json:"container"`
	Stream    []plexStream `json:"Stream"`
}

type plexStream struct {
	ID                   int64           `json:"id"`
	Index                *int            `json:"index"`
	StreamType           int             `json:"streamType"` // 1=video, 2=audio, 3=subtitle
	Language             string          `json:"language"`
	LanguageCode         string          `json:"languageCode"`
	Title                string          `json:"title"`
	DisplayTitle         string          `json:"displayTitle"`
	ExtendedDisplayTitle string          `json:"extendedDisplayTitle"`
	Codec                string          `json:"codec"`
	Width                int             `json:"width"`
	Height               int             `json:"height"`
	Bitrate              int64           `json:"bitrate"` // Plex 单位为 kbps
	ColorTrc             string          `json:"colorTrc"`
	DOVIPresent          bool            `json:"DOVIPresent"`
	DOVIProfile          int             `json:"DOVIProfile"`
	Key                  string          `json:"key"`
	Selected             bool            `json:"selected"`
	Profile              string          `json:"profile"`
	FrameRate            json.RawMessage `json:"frameRate"`
	BitDepth             int             `json:"bitDepth"`
	Channels             int             `json:"channels"`
	AudioChannelLayout   string          `json:"audioChannelLayout"`
	SamplingRate         int             `json:"samplingRate"`
	Default              json.RawMessage `json:"default"`
	Forced               json.RawMessage `json:"forced"`
}

// detailTrack 转换 Plex 的轨道类型和码率单位，供详情页按原始轨道顺序展示。
func (st plexStream) detailTrack() (model.MediaTrack, bool) {
	var kind string
	switch st.StreamType {
	case 1:
		kind = "video"
	case 2:
		kind = "audio"
	case 3:
		kind = "subtitle"
	default:
		return model.MediaTrack{}, false
	}
	// Plex 可能以字符串或数字返回帧率与布尔标识。
	frameRate, _ := strconv.ParseFloat(strings.Trim(string(st.FrameRate), `"`), 64)
	return model.MediaTrack{
		Type: kind, Title: firstNonEmpty(st.Title, st.DisplayTitle),
		Language: firstNonEmpty(st.LanguageCode, st.Language), Codec: st.Codec, Profile: st.Profile,
		Width: st.Width, Height: st.Height, FrameRate: frameRate, Bitrate: st.Bitrate * 1000, BitDepth: st.BitDepth,
		Channels: st.Channels, Layout: st.AudioChannelLayout, SampleRate: st.SamplingRate,
		IsDefault: plexTrackFlag(st.Default), IsForced: plexTrackFlag(st.Forced), External: st.Key != "",
		SourceIndex: st.Index,
	}, true
}

// plexTrackFlag 保留未提供状态，兼容 Plex 的布尔值与 0/1 标识。
func plexTrackFlag(raw json.RawMessage) *bool {
	flag, err := strconv.ParseBool(strings.Trim(string(raw), `"`))
	if err != nil {
		return nil
	}
	return &flag
}

// plexProviderIDs 读取新旧 Plex 代理的外部 GUID，忽略 Plex 自己的条目标识。
func plexProviderIDs(m plexMetadata) (tmdbID, bangumiID int) {
	guids := make([]string, 0, len(m.GUIDs)+1)
	for _, guid := range m.GUIDs {
		guids = append(guids, guid.ID)
	}
	guids = append(guids, m.GUID)
	for _, raw := range guids {
		u, err := url.Parse(raw)
		if err != nil || strings.Trim(u.Path, "/") != "" {
			continue
		}
		id, err := strconv.Atoi(u.Host)
		if err != nil || id <= 0 {
			continue
		}
		switch strings.ToLower(u.Scheme) {
		case "tmdb", "com.plexapp.agents.themoviedb":
			if tmdbID == 0 {
				tmdbID = id
			}
		case "bangumi", "bgm", "bgmtv":
			if bangumiID == 0 {
				bangumiID = id
			}
		}
	}
	return
}

func (c *Client) convertMediaItem(src model.MediaSource, m plexMetadata) model.MediaItem {
	mediaType := model.MediaSeries
	if strings.EqualFold(m.Type, "movie") {
		mediaType = model.MediaMovie
	}
	genres := make([]string, 0, len(m.Genre))
	for _, g := range m.Genre {
		if g.Tag != "" {
			genres = append(genres, g.Tag)
		}
	}
	actors := make([]model.Actor, 0, len(m.Role))
	for _, r := range m.Role {
		thumb := r.Thumb
		if thumb != "" && !strings.HasPrefix(thumb, "http") {
			thumb = c.buildImageURL(src, thumb, 240)
		} else if thumb != "" {
			thumb = c.wrapImage(src, thumb)
		}
		actors = append(actors, model.Actor{
			Name:  r.Tag,
			Role:  r.Role,
			Thumb: thumb,
		})
	}
	score := m.AudienceRating
	if score <= 0 {
		score = m.Rating
	}
	played := m.ViewCount > 0 || (m.LeafCount > 0 && m.ViewedLeafCount >= m.LeafCount)

	director := ""
	if len(m.Director) > 0 {
		director = m.Director[0].Tag
	}
	dateAdded := m.AddedAt * 1000
	lastEpAdded := m.UpdatedAt * 1000
	if lastEpAdded == 0 {
		lastEpAdded = dateAdded
	}

	collection := ""
	if len(m.Collection) > 0 {
		collection = strings.TrimSpace(m.Collection[0].Tag)
	}
	tmdbID, bangumiID := plexProviderIDs(m)
	return model.MediaItem{
		ID:                 m.RatingKey,
		SourceID:           src.ID,
		SourceType:         model.SourcePlex,
		MediaType:          mediaType,
		Title:              m.Title,
		OriginalTitle:      m.OriginalTitle,
		Plot:               m.Summary,
		Tagline:            strings.TrimSpace(m.Tagline),
		TMDBID:             tmdbID,
		BangumiID:          bangumiID,
		Year:               m.Year,
		Premiered:          m.OriginallyAvailable,
		Rating:             score,
		Collection:         collection,
		Genres:             genres,
		Actors:             actors,
		PosterURL:          c.buildImageURL(src, m.Thumb, 480),
		BackdropURL:        c.buildImageURL(src, m.Art, 1280),
		TotalEpisodes:      m.LeafCount,
		EpisodeCount:       m.LeafCount,
		Played:             played,
		Runtime:            int(m.Duration / 60000),
		UpdatedAt:          dateAdded,
		DateAdded:          dateAdded,
		LastEpisodeAddedAt: lastEpAdded,
		LastPlayedAt:       m.LastViewedAt * 1000,
		CriticRating:       m.Rating,
		OfficialRating:     m.ContentRating,
		Director:           director,
		LibraryID:          strings.TrimSpace(m.LibrarySectionID.String()),
	}
}

func (c *Client) expandMediaVersions(src model.MediaSource, itemID string, m plexMetadata) []model.EpisodeItem {
	token := url.QueryEscape(effectiveToken(src))
	thumbURL := c.buildImageURL(src, m.Thumb, 640)
	durSec := float64(m.Duration) / 1000.0
	posSec := float64(m.ViewOffset) / 1000.0
	played := m.ViewCount > 0

	season := m.ParentIndex
	epNum := float64(m.Index)
	seasonTitle := m.ParentTitle
	if strings.EqualFold(m.Type, "movie") {
		season = 1
		epNum = 1
		seasonTitle = "正片"
	} else if seasonTitle == "" && season > 0 {
		seasonTitle = fmt.Sprintf("第 %d 季", season)
	}

	out := make([]model.EpisodeItem, 0, len(m.Media))
	multiVersion := len(m.Media) > 1
	for idx, media := range m.Media {
		if len(media.Part) == 0 {
			continue
		}
		part := media.Part[0]
		streamURL := ""
		if part.Key != "" {
			sep := "?"
			if strings.Contains(part.Key, "?") {
				sep = "&"
			}
			streamURL = fmt.Sprintf("%s%s%sX-Plex-Token=%s", src.URL, part.Key, sep, token)
		}

		subs := make([]model.SubtitleTrack, 0)
		tracks := make([]model.MediaTrack, 0, len(part.Stream))
		for _, st := range part.Stream {
			if track, ok := st.detailTrack(); ok {
				tracks = append(tracks, track)
			}
			if st.StreamType != 3 || st.Key == "" {
				continue
			}
			sep := "?"
			if strings.Contains(st.Key, "?") {
				sep = "&"
			}
			subs = append(subs, model.SubtitleTrack{
				Title:       firstNonEmpty(st.DisplayTitle, st.Language, st.LanguageCode, "外挂字幕"),
				Language:    st.LanguageCode,
				Format:      st.Codec,
				URL:         fmt.Sprintf("%s%s%sX-Plex-Token=%s", src.URL, st.Key, sep, token),
				SourceIndex: st.Index,
			})
		}

		if !slices.ContainsFunc(tracks, func(track model.MediaTrack) bool { return track.Type == "audio" }) && media.AudioCodec != "" {
			tracks = append(tracks, model.MediaTrack{Type: "audio", Codec: media.AudioCodec})
		}

		epID := m.RatingKey
		if multiVersion && idx > 0 {
			epID = fmt.Sprintf("%s::%d", m.RatingKey, media.ID)
		}
		verLabel := strings.ToUpper(media.VideoResolution)
		if verLabel != "" && !strings.HasSuffix(verLabel, "P") && verLabel != "4K" {
			verLabel += "P"
		}
		if media.VideoCodec != "" {
			if verLabel != "" {
				verLabel += " · " + strings.ToUpper(media.VideoCodec)
			} else {
				verLabel = strings.ToUpper(media.VideoCodec)
			}
		}

		markers := make([]model.EpisodeMarker, 0, len(m.Marker))
		for _, mk := range m.Marker {
			t := strings.ToLower(strings.TrimSpace(mk.Type))
			if t != "intro" && t != "credits" {
				continue
			}
			if mk.EndTimeOffset > mk.StartTimeOffset {
				markers = append(markers, model.EpisodeMarker{
					Origin:   "plex",
					Type:     t,
					StartSec: float64(mk.StartTimeOffset) / 1000.0,
					EndSec:   float64(mk.EndTimeOffset) / 1000.0,
				})
			}
		}

		videoRes, videoW, videoH, videoCodec, videoRange, bitrate := detectPlexVideoSpecs(media, part)

		out = append(out, model.EpisodeItem{
			ID:                epID,
			ItemID:            itemID,
			Season:            season,
			SeasonTitle:       seasonTitle,
			Episode:           epNum,
			EpisodeTitle:      m.Title,
			Overview:          m.Summary,
			FileName:          filepath.Base(part.File),
			ExtName:           strings.TrimPrefix(strings.ToUpper(part.Container), "."),
			FileSize:          part.Size,
			ThumbURL:          thumbURL,
			StreamURL:         streamURL,
			VersionLabel:      verLabel,
			VideoResolution:   videoRes,
			VideoWidth:        videoW,
			VideoHeight:       videoH,
			VideoCodec:        videoCodec,
			VideoRange:        videoRange,
			Bitrate:           bitrate,
			Subtitles:         subs,
			MediaTracks:       tracks,
			Markers:           markers,
			Played:            played,
			PositionSec:       posSec,
			DurationSec:       durSec,
			PlaybackUpdatedAt: max(m.LastViewedAt, m.ViewedAt) * 1000,
		})
	}
	return out
}

// detectPlexVideoSpecs 从 Plex Media 与主视频流中解析分辨率、动态范围（DV/HDR10+/HDR Vivid/HDR10/HLG/HDR/SDR）、编码与码率（转为 bps）。
func detectPlexVideoSpecs(media plexMedia, part plexPart) (resolution string, width, height int, codec, videoRange string, bitrate int64) {
	var videoStream *plexStream
	for i := range part.Stream {
		if part.Stream[i].StreamType == 1 {
			videoStream = &part.Stream[i]
			break
		}
	}

	width = media.Width
	height = media.Height
	if videoStream != nil {
		if width <= 0 {
			width = videoStream.Width
		}
		if height <= 0 {
			height = videoStream.Height
		}
	}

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
	default:
		rawRes := strings.ToUpper(strings.TrimSpace(media.VideoResolution))
		switch rawRes {
		case "8K":
			resolution = "8K"
		case "4K":
			resolution = "4K"
		case "1080", "1080P":
			resolution = "1080P"
		case "720", "720P":
			resolution = "720P"
		case "SD", "480", "576":
			resolution = "SD"
		}
	}

	rawCodec := strings.ToUpper(strings.TrimSpace(media.VideoCodec))
	if rawCodec == "" && videoStream != nil {
		rawCodec = strings.ToUpper(strings.TrimSpace(videoStream.Codec))
	}
	switch rawCodec {
	case "HEVC", "H265", "H.265":
		codec = "HEVC"
	case "H264", "AVC", "H.264":
		codec = "H.264"
	default:
		codec = rawCodec
	}

	// Plex Media.bitrate / Stream.bitrate 单位为 kbps，转换为 bps 与 Emby 保持统一
	if media.Bitrate > 0 {
		bitrate = media.Bitrate * 1000
	} else if videoStream != nil && videoStream.Bitrate > 0 {
		bitrate = videoStream.Bitrate * 1000
	}

	if videoStream == nil {
		return resolution, width, height, codec, "", bitrate
	}

	display := strings.ToUpper(videoStream.DisplayTitle + " " + videoStream.ExtendedDisplayTitle + " " + videoStream.Title)
	combinedHints := strings.ToUpper(part.File + " " + display)
	trc := strings.ToLower(strings.TrimSpace(videoStream.ColorTrc))

	switch {
	case strings.Contains(combinedHints, "HDR VIVID") ||
		strings.Contains(combinedHints, "HDR.VIVID") ||
		strings.Contains(combinedHints, "HDRVIVID") ||
		strings.Contains(combinedHints, "HDR_VIVID") ||
		strings.Contains(combinedHints, "CUVA") ||
		strings.Contains(part.File, "菁彩") ||
		strings.Contains(videoStream.Title, "菁彩"):
		videoRange = "HDR Vivid"
	case videoStream.DOVIPresent ||
		videoStream.DOVIProfile > 0 ||
		strings.Contains(display, "DOVI") ||
		strings.Contains(display, "DOLBY VISION"):
		videoRange = "DV"
	case strings.Contains(display, "HDR10+"):
		videoRange = "HDR10+"
	case trc == "arib-std-b67" || strings.Contains(display, "HLG"):
		videoRange = "HLG"
	case trc == "smpte2084" || strings.Contains(display, "HDR10"):
		videoRange = "HDR10"
	case strings.Contains(display, "HDR"):
		videoRange = "HDR"
	default:
		videoRange = "SDR"
	}

	return resolution, width, height, codec, videoRange, bitrate
}

func (c *Client) buildImageURL(src model.MediaSource, relPath string, width int) string {
	relPath = strings.TrimSpace(relPath)
	if relPath == "" {
		return ""
	}
	token := url.QueryEscape(effectiveToken(src))
	if strings.HasPrefix(relPath, "http://") || strings.HasPrefix(relPath, "https://") {
		return c.wrapImage(src, relPath)
	}
	raw := fmt.Sprintf("%s/photo/:/transcode?width=%d&height=%d&minSize=1&upscale=1&url=%s&X-Plex-Token=%s",
		src.URL, width, width*3/2, url.QueryEscape(relPath), token)
	return c.wrapImage(src, raw)
}

func (c *Client) wrapImage(src model.MediaSource, rawURL string) string {
	if c.rewriteImage != nil {
		return c.rewriteImage(src.ID, rawURL)
	}
	return rawURL
}

func (c *Client) getJSON(ctx context.Context, httpClient *http.Client, src model.MediaSource, reqPath string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.URL+reqPath, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("X-Plex-Token", effectiveToken(src))
	req.Header.Set("X-Plex-Product", model.AppName)
	req.Header.Set("X-Plex-Version", model.CurrentAppVersion())
	req.Header.Set("X-Plex-Platform", model.PlatformLabel())
	req.Header.Set("X-Plex-Device", model.PlatformLabel())
	req.Header.Set("X-Plex-Client-Identifier", plexClientIdentifier)

	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))}
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *Client) doRequest(ctx context.Context, httpClient *http.Client, src model.MediaSource, method, reqPath string) error {
	req, err := http.NewRequestWithContext(ctx, method, src.URL+reqPath, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("X-Plex-Token", effectiveToken(src))
	req.Header.Set("X-Plex-Product", model.AppName)
	req.Header.Set("X-Plex-Version", model.CurrentAppVersion())
	req.Header.Set("X-Plex-Platform", model.PlatformLabel())
	req.Header.Set("X-Plex-Device", model.PlatformLabel())
	req.Header.Set("X-Plex-Client-Identifier", plexClientIdentifier)

	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}
	return nil
}

// FindMatchingWorksByID attempts a server GUID filter and verifies the returned external IDs.
func (c *Client) FindMatchingWorksByID(ctx context.Context, src model.MediaSource, work model.WorkIdentity, limit int) ([]model.MediaItem, error) {
	out := make([]model.MediaItem, 0)
	if work.TMDBID <= 0 {
		return out, nil
	}
	sections, err := c.listSections(ctx, src)
	if err != nil {
		return nil, err
	}
	sectionType := ""
	switch work.MediaType {
	case model.MediaMovie:
		sectionType = "movie"
	case model.MediaSeries:
		sectionType = "show"
	}
	work.Title = ""
	guid := url.QueryEscape(fmt.Sprintf("tmdb://%d", work.TMDBID))
	for _, section := range sections {
		if sectionType != "" && section.Type != sectionType {
			continue
		}
		path := fmt.Sprintf("/library/sections/%s/all?guid=%s&includeGuids=1&X-Plex-Container-Start=0&X-Plex-Container-Size=%d",
			url.PathEscape(section.Key), guid, limit)
		page, err := c.readShelfPage(ctx, src, path, 0)
		if err != nil {
			continue
		}
		for _, item := range page.Items {
			if matchesExternalID(work, item) {
				out = append(out, item)
				if len(out) == limit {
					return out, nil
				}
			}
		}
	}
	return out, ctx.Err()
}

// matchesExternalID only trusts provider IDs present on the returned movie or series.
func matchesExternalID(work model.WorkIdentity, item model.MediaItem) bool {
	if item.ID == "" || (item.MediaType != model.MediaMovie && item.MediaType != model.MediaSeries) {
		return false
	}
	work.Title = ""
	if work.MediaType == "" {
		work.MediaType = item.MediaType
	}
	return work.MatchesWork(item.MediaType, item.Title, item.Year, item.TMDBID, item.BangumiID)
}

// FindByExternalID tries GUID filtering first and uses bounded title searches if Plex cannot filter it.
func (c *Client) FindByExternalID(ctx context.Context, src model.MediaSource, work model.WorkIdentity, titles func() []string) (*model.MediaItem, error) {
	if work.TMDBID <= 0 && work.BangumiID <= 0 {
		return nil, nil
	}
	items, err := c.FindMatchingWorksByID(ctx, src, work, 1)
	if len(items) > 0 {
		return &items[0], nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	for _, title := range titles() {
		candidates, searchErr := c.SearchItemsLimited(ctx, src, title, 20)
		if searchErr != nil {
			err = searchErr
			continue
		}
		for _, item := range candidates {
			if matchesExternalID(work, item) {
				return &item, nil
			}
		}
	}
	return nil, err
}

// SearchItems 调用 Plex 全库搜索接口（/hubs/search）。
func (c *Client) SearchItems(ctx context.Context, src model.MediaSource, query string) ([]model.MediaItem, error) {
	return c.SearchItemsLimited(ctx, src, query, 25)
}

// SearchItemsLimited 将跨源查询的候选上限交给 Plex。
func (c *Client) SearchItemsLimited(ctx context.Context, src model.MediaSource, query string, limit int) ([]model.MediaItem, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	httpClient := BuildHTTPClient(src)
	var resp struct {
		MediaContainer struct {
			Hub []struct {
				Type     string         `json:"type"`
				Metadata []plexMetadata `json:"Metadata"`
			} `json:"Hub"`
		} `json:"MediaContainer"`
	}
	reqPath := fmt.Sprintf("/hubs/search?query=%s&limit=%d&includeGuids=1", url.QueryEscape(query), limit)
	if err := c.getJSON(ctx, httpClient, src, reqPath, &resp); err != nil {
		return nil, err
	}
	out := make([]model.MediaItem, 0)
	seen := map[string]bool{}
	for _, hub := range resp.MediaContainer.Hub {
		if hub.Type != "movie" && hub.Type != "show" {
			continue
		}
		for _, m := range hub.Metadata {
			if m.RatingKey == "" || seen[m.RatingKey] {
				continue
			}
			seen[m.RatingKey] = true
			out = append(out, c.convertMediaItem(src, m))
		}
	}
	return out, nil
}

// RequestPIN 向 plex.tv 申请 4 位网页授权 PIN 码与登录链接。
func RequestPIN(ctx context.Context) (model.PlexPINInfo, error) {
	var out model.PlexPINInfo
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://plex.tv/api/v2/pins?strong=true", nil)
	if err != nil {
		return out, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("X-Plex-Product", "AniKino")
	req.Header.Set("X-Plex-Client-Identifier", plexClientIdentifier)

	cli := &http.Client{Timeout: 12 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		return out, fmt.Errorf("申请 Plex PIN 失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return out, fmt.Errorf("申请 Plex PIN 失败（HTTP %d）", resp.StatusCode)
	}
	var payload struct {
		ID   int64  `json:"id"`
		Code string `json:"code"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return out, err
	}
	out.ID = payload.ID
	out.Code = payload.Code
	out.AuthURL = fmt.Sprintf(
		"https://app.plex.tv/auth#?clientID=%s&code=%s&context%%5Bdevice%%5D%%5Bproduct%%5D=AniKino",
		plexClientIdentifier, url.QueryEscape(payload.Code),
	)
	return out, nil
}

// PollPIN 轮询 plex.tv 查询用户是否已完成网页 PIN 授权，成功时返回 authToken。
func PollPIN(ctx context.Context, pinID int64, code string) (string, error) {
	endpoint := fmt.Sprintf("https://plex.tv/api/v2/pins/%d?code=%s", pinID, url.QueryEscape(code))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("X-Plex-Product", "AniKino")
	req.Header.Set("X-Plex-Client-Identifier", plexClientIdentifier)

	cli := &http.Client{Timeout: 10 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var payload struct {
		AuthToken string `json:"authToken"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", err
	}
	return strings.TrimSpace(payload.AuthToken), nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
