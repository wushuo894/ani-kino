package anirss

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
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
	"github.com/wushuo894/ani-kino/internal/source/emby"
)

// ImageURLBuilder 将远端图片地址包装为带本地磁盘缓存的代理 URL。
type ImageURLBuilder func(sourceID, rawURL string) string

type cachedArtwork struct {
	BackdropURL string
	LogoURL     string
	PosterURL   string
	Plot        string
	Genres      []string
	ExpiresAt   time.Time
}

type cachedSubscriptions struct {
	list     *listAniResp
	loadedAt time.Time
}

type subscriptionLoad struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	list    *listAniResp
	err     error
}

// Client 是 ANI-RSS 原生播放源客户端，直连 ANI-RSS 的订阅列表、本地刮削详情与 HTTP Range 视频流接口。
type Client struct {
	buildImageURL ImageURLBuilder

	browseMu    sync.Mutex
	browseCache map[string]cachedSubscriptions
	browseLoads map[string]*subscriptionLoad

	artMu    sync.RWMutex
	artCache map[string]cachedArtwork
}

// NewClient 创建 ANI-RSS 客户端。
func NewClient(imageURLBuilder ImageURLBuilder) *Client {
	return &Client{
		buildImageURL: imageURLBuilder,
		artCache:      make(map[string]cachedArtwork),
		browseCache:   make(map[string]cachedSubscriptions),
		browseLoads:   make(map[string]*subscriptionLoad),
	}
}

// Type 返回播放源类型标识。
func (c *Client) Type() string {
	return model.SourceAniRSS
}

// Authenticate 验证 ANI-RSS 服务器地址与 API Key 有效性。
func (c *Client) Authenticate(ctx context.Context, src *model.MediaSource) error {
	baseURL := normalizeBaseURL(src.URL)
	if baseURL == "" {
		return errors.New("请填写 ANI-RSS 服务器地址")
	}
	src.URL = baseURL
	src.APIKey = strings.TrimSpace(src.APIKey)
	if src.APIKey == "" {
		return errors.New("请填写 ANI-RSS API Key")
	}
	// 清空非 API Key 凭据字段
	src.Username = ""
	src.Password = ""
	src.Token = ""

	// 验证订阅列表接口是否可正常访问
	_, err := c.fetchListAni(ctx, *src)
	if err != nil {
		return err
	}
	return nil
}

// TestConnection 测试 ANI-RSS 连通性与鉴权状态。
func (c *Client) TestConnection(ctx context.Context, src model.MediaSource) error {
	copySrc := src
	return c.Authenticate(ctx, &copySrc)
}

// CountItems 返回当前 ANI-RSS 实例的订阅总数。
func (c *Client) CountItems(ctx context.Context, src model.MediaSource) (int, error) {
	list, err := c.fetchListAni(ctx, src)
	if err != nil {
		return 0, err
	}
	if list.Total > 0 {
		return list.Total, nil
	}
	return len(flattenAniList(list)), nil
}

// ListItems 拉取 ANI-RSS 全部订阅并转换为统一 MediaItem 列表。
func (c *Client) ListItems(ctx context.Context, src model.MediaSource) ([]model.MediaItem, error) {
	list, err := c.fetchListAni(ctx, src)
	if err != nil {
		return nil, err
	}
	anis := flattenAniList(list)
	items := make([]model.MediaItem, 0, len(anis))
	for _, ani := range anis {
		items = append(items, c.convertAniItem(src, ani))
	}
	// 默认按最近下载时间倒序，其次按启用状态与标题排序
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].UpdatedAt != items[j].UpdatedAt {
			return items[i].UpdatedAt > items[j].UpdatedAt
		}
		return items[i].Title < items[j].Title
	})
	// 为前 8 部首页 Hero 候选并发补齐本地刮削高清剧照（fanart）、透明 Logo 与剧情简介
	c.enrichTopHeroArtwork(ctx, src, items, 8)
	return items, nil
}

// ListHomeHero hydrates only the homepage banner candidates using the shared subscription snapshot.
func (c *Client) ListHomeHero(ctx context.Context, src model.MediaSource, limit int) ([]model.MediaItem, error) {
	list, err := c.subscriptionSnapshot(ctx, src)
	if err != nil {
		return nil, err
	}
	items := make([]model.MediaItem, 0)
	for _, ani := range flattenAniList(list) {
		items = append(items, c.convertAniItem(src, ani))
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].UpdatedAt != items[j].UpdatedAt {
			return items[i].UpdatedAt > items[j].UpdatedAt
		}
		return items[i].Title < items[j].Title
	})
	items = items[:min(len(items), limit)]
	c.enrichTopHeroArtwork(ctx, src, items, limit)
	return slices.DeleteFunc(items, func(item model.MediaItem) bool {
		return item.PosterURL == "" && item.BackdropURL == ""
	}), nil
}

// enrichTopHeroArtwork 并发拉取前 limit 部作品的 /api/playDetail，补齐高清横版剧照、Logo 与简介并带内存缓存。
func (c *Client) enrichTopHeroArtwork(ctx context.Context, src model.MediaSource, items []model.MediaItem, limit int) {
	if len(items) == 0 || limit <= 0 {
		return
	}
	if len(items) < limit {
		limit = len(items)
	}
	now := time.Now()
	need := make([]int, 0, limit)
	for i := 0; i < limit; i++ {
		if art, ok := c.getCachedArtwork(artworkScope(src), items[i].ID, now); ok {
			applyArtwork(&items[i], art)
			continue
		}
		need = append(need, i)
	}
	if len(need) == 0 {
		return
	}

	enrichCtx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()

	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, idx := range need {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-enrichCtx.Done():
				return
			}
			detail, err := c.GetPlayDetail(enrichCtx, src, items[i].ID)
			if err != nil || detail == nil {
				return
			}
			art := cachedArtwork{
				BackdropURL: detail.Item.BackdropURL,
				LogoURL:     detail.Item.LogoURL,
				PosterURL:   detail.Item.PosterURL,
				Plot:        detail.Item.Plot,
				Genres:      detail.Item.Genres,
				ExpiresAt:   time.Now().Add(10 * time.Minute),
			}
			c.putCachedArtwork(artworkScope(src), items[i].ID, art)
			applyArtwork(&items[i], art)
		}(idx)
	}
	wg.Wait()
}

// artworkScope keeps cached image URLs tied to the active server endpoint.
func artworkScope(src model.MediaSource) string {
	return src.ID + "\x00" + src.URL
}

func (c *Client) getCachedArtwork(sourceID, itemID string, now time.Time) (cachedArtwork, bool) {
	c.artMu.RLock()
	defer c.artMu.RUnlock()
	art, ok := c.artCache[sourceID+":"+itemID]
	if !ok || now.After(art.ExpiresAt) {
		return cachedArtwork{}, false
	}
	return art, true
}

func (c *Client) putCachedArtwork(sourceID, itemID string, art cachedArtwork) {
	c.artMu.Lock()
	defer c.artMu.Unlock()
	if c.artCache == nil {
		c.artCache = make(map[string]cachedArtwork)
	}
	c.artCache[sourceID+":"+itemID] = art
}

func applyArtwork(item *model.MediaItem, art cachedArtwork) {
	if art.BackdropURL != "" {
		item.BackdropURL = art.BackdropURL
	}
	if art.LogoURL != "" {
		item.LogoURL = art.LogoURL
	}
	if art.PosterURL != "" && item.PosterURL == "" {
		item.PosterURL = art.PosterURL
	}
	if art.Plot != "" && item.Plot == "" {
		item.Plot = art.Plot
	}
	if len(art.Genres) > 0 && len(item.Genres) == 0 {
		item.Genres = art.Genres
	}
}

// ListShelves 将 ANI-RSS 订阅按「最近下载 / 追番中 / 剧场版与OVA / 全部订阅」组织为首页货架。
func (c *Client) ListShelves(ctx context.Context, src model.MediaSource, limit int) ([]model.MediaShelf, error) {
	if limit <= 0 {
		limit = 24
	}
	list, err := c.subscriptionSnapshot(ctx, src)
	if err != nil {
		return nil, err
	}
	anis := flattenAniList(list)
	if len(anis) == 0 {
		return nil, nil
	}

	var recent, watching, ova, all []model.MediaItem
	for _, ani := range anis {
		item := c.convertAniItem(src, ani)
		all = append(all, item)
		if ani.LastDownloadTime > 0 {
			recent = append(recent, item)
		}
		if ani.Ova {
			ova = append(ova, item)
		} else if ani.Enable {
			watching = append(watching, item)
		}
	}

	sort.SliceStable(recent, func(i, j int) bool {
		return recent[i].UpdatedAt > recent[j].UpdatedAt
	})
	sort.SliceStable(watching, func(i, j int) bool {
		if watching[i].UpdatedAt != watching[j].UpdatedAt {
			return watching[i].UpdatedAt > watching[j].UpdatedAt
		}
		return watching[i].Title < watching[j].Title
	})
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].UpdatedAt != all[j].UpdatedAt {
			return all[i].UpdatedAt > all[j].UpdatedAt
		}
		return all[i].Title < all[j].Title
	})

	makeShelf := func(id, title, collection string, items []model.MediaItem) model.MediaShelf {
		sliced := items
		if len(sliced) > limit {
			sliced = sliced[:limit]
		}
		// ANI-RSS 分类货架留空 CoverURL，由前端渲染专属极简渐变图标卡
		return model.MediaShelf{
			ID:         id,
			SourceID:   src.ID,
			SourceType: src.Type,
			Title:      title,
			CoverURL:   "",
			Collection: collection,
			TotalCount: len(items),
			Items:      sliced,
		}
	}

	shelves := make([]model.MediaShelf, 0, 4)
	if len(recent) > 0 {
		shelves = append(shelves, makeShelf("recent", "最近下载", "tvshows", recent))
	}
	if len(watching) > 0 {
		shelves = append(shelves, makeShelf("watching", "追番中", "tvshows", watching))
	}
	if len(ova) > 0 {
		shelves = append(shelves, makeShelf("ova", "剧场版 / OVA", "movies", ova))
	}
	if len(all) > 0 {
		shelves = append(shelves, makeShelf("all", "全部订阅", "tvshows", all))
	}
	return shelves, nil
}

// ListShelfItems 返回指定货架下的全部订阅条目。
func (c *Client) ListShelfItems(ctx context.Context, src model.MediaSource, shelfID string) ([]model.MediaItem, error) {
	list, err := c.fetchListAni(ctx, src)
	if err != nil {
		return nil, err
	}
	anis := flattenAniList(list)
	out := make([]model.MediaItem, 0, len(anis))
	for _, ani := range anis {
		if !aniMatchesShelf(ani, shelfID) {
			continue
		}
		out = append(out, c.convertAniItem(src, ani))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].Title < out[j].Title
	})
	return out, nil
}

// aniMatchesShelf 复用订阅货架的分类条件来识别观看记录归属。
func aniMatchesShelf(ani aniItem, shelfID string) bool {
	switch shelfID {
	case "recent":
		return ani.LastDownloadTime > 0
	case "watching":
		return ani.Enable && !ani.Ova
	case "ova":
		return ani.Ova
	default:
		return true
	}
}

// ListShelfMemberIDs 通过共享订阅快照一次查询多组 ANI-RSS 虚拟媒体库。
func (c *Client) ListShelfMemberIDs(ctx context.Context, src model.MediaSource, shelves map[string]bool) (map[string]bool, error) {
	list, err := c.subscriptionSnapshot(ctx, src)
	if err != nil {
		return nil, err
	}
	members := make(map[string]bool)
	for _, ani := range flattenAniList(list) {
		for shelfID := range shelves {
			switch shelfID {
			case "recent", "watching", "ova":
				if aniMatchesShelf(ani, shelfID) {
					members[ani.ID] = true
				}
			}
		}
	}
	return members, nil
}

const subscriptionBrowseTTL = time.Minute
const subscriptionRecentTTL = 5 * time.Second

// subscriptionSnapshot 供浏览、跨源匹配和推荐复用一分钟内的订阅响应。
func (c *Client) subscriptionSnapshot(ctx context.Context, src model.MediaSource) (*listAniResp, error) {
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	return c.loadSubscriptionSnapshot(ctx, src, subscriptionBrowseTTL)
}

// loadSubscriptionSnapshot 合并同一连接的订阅读取，最后一个调用方取消时停止 HTTP 请求。
func (c *Client) loadSubscriptionSnapshot(ctx context.Context, src model.MediaSource, maxAge time.Duration) (*listAniResp, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := strings.Join([]string{src.ID, normalizeBaseURL(src.URL), strings.TrimSpace(src.APIKey), strconv.FormatBool(src.SkipTLSVerifyForActiveLine())}, "\x00")
	c.browseMu.Lock()
	cached := c.browseCache[key]
	if cached.list != nil && time.Since(cached.loadedAt) < maxAge {
		c.browseMu.Unlock()
		return cached.list, nil
	}
	load := c.browseLoads[key]
	if load == nil {
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		load = &subscriptionLoad{done: make(chan struct{}), cancel: cancel}
		c.browseLoads[key] = load
		go c.fetchSubscriptionSnapshot(fetchCtx, src, key, load)
	}
	load.waiters++
	c.browseMu.Unlock()

	select {
	case <-ctx.Done():
		c.browseMu.Lock()
		load.waiters--
		if load.waiters == 0 && c.browseLoads[key] == load {
			delete(c.browseLoads, key)
			load.cancel()
		}
		c.browseMu.Unlock()
		return nil, ctx.Err()
	case <-load.done:
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return load.list, load.err
	}
}

// fetchSubscriptionSnapshot 仅缓存仍有效的成功请求，已取消的旧查询不能覆盖后续快照。
func (c *Client) fetchSubscriptionSnapshot(ctx context.Context, src model.MediaSource, key string, load *subscriptionLoad) {
	defer load.cancel()
	load.list, load.err = c.fetchListAni(ctx, src)
	c.browseMu.Lock()
	defer c.browseMu.Unlock()
	if c.browseLoads[key] == load {
		delete(c.browseLoads, key)
		if load.err == nil && ctx.Err() == nil {
			now := time.Now()
			for cacheKey, entry := range c.browseCache {
				if now.Sub(entry.loadedAt) >= subscriptionBrowseTTL {
					delete(c.browseCache, cacheKey)
				}
			}
			c.browseCache[key] = cachedSubscriptions{list: load.list, loadedAt: now}
		}
	}
	close(load.done)
}

// RecommendationCandidates 只用订阅和已有元数据缓存，推荐查询不会补拉首页轮播所需的详情。
func (c *Client) RecommendationCandidates(ctx context.Context, src model.MediaSource) ([]model.MediaItem, error) {
	list, err := c.subscriptionSnapshot(ctx, src)
	if err != nil {
		return nil, err
	}
	items := make([]model.MediaItem, 0)
	now := time.Now()
	for _, ani := range flattenAniList(list) {
		item := c.convertAniItem(src, ani)
		item.Collection = ""
		if art, ok := c.getCachedArtwork(artworkScope(src), item.ID, now); ok {
			applyArtwork(&item, art)
		}
		items = append(items, item)
	}
	return items, nil
}

// QueryShelfPage pages the subscription snapshot locally. ANI-RSS listAni is unpaged.
func (c *Client) QueryShelfPage(ctx context.Context, src model.MediaSource, shelfID, keyword string, ascending bool, start, limit int, random bool) (model.MediaShelfPage, error) {
	out := model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}
	list, err := c.subscriptionSnapshot(ctx, src)
	if err != nil {
		return out, err
	}
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	matches := make([]aniItem, 0)
	for _, ani := range flattenAniList(list) {
		if shelfID == "recent" && ani.LastDownloadTime <= 0 ||
			shelfID == "watching" && (ani.Ova || !ani.Enable) || shelfID == "ova" && !ani.Ova {
			continue
		}
		if keyword != "" && !strings.Contains(strings.ToLower(strings.Join([]string{ani.Title, ani.JpTitle, ani.Pinyin, ani.PinyinInitials, ani.Subgroup}, " ")), keyword) {
			continue
		}
		matches = append(matches, ani)
	}
	out.Total = len(matches)
	if start >= out.Total {
		return out, nil
	}
	if random {
		rand.Shuffle(len(matches), func(i, j int) { matches[i], matches[j] = matches[j], matches[i] })
	} else {
		sort.SliceStable(matches, func(i, j int) bool {
			if matches[i].LastDownloadTime == matches[j].LastDownloadTime {
				return matches[i].Title < matches[j].Title
			}
			if ascending {
				return matches[i].LastDownloadTime < matches[j].LastDownloadTime
			}
			return matches[i].LastDownloadTime > matches[j].LastDownloadTime
		})
	}
	end := start + min(limit, out.Total-start)
	for _, ani := range matches[start:end] {
		out.Items = append(out.Items, c.convertAniItem(src, ani))
	}
	if end < out.Total {
		out.NextStart = end
	}
	return out, nil
}

// RefreshAni 触发 ANI-RSS 后端立即刷新指定订阅的 RSS。
func (c *Client) RefreshAni(ctx context.Context, src model.MediaSource, aniID string) error {
	if strings.TrimSpace(aniID) == "" {
		return errors.New("订阅 ID 不能为空")
	}
	var raw apiResult[any]
	if err := c.postJSON(ctx, src, "/api/refreshAni", map[string]string{"id": aniID}, &raw); err != nil {
		return err
	}
	if raw.Code != 200 {
		msg := strings.TrimSpace(raw.Message)
		if msg == "" {
			msg = "刷新 ANI-RSS 订阅失败"
		}
		return errors.New(msg)
	}
	return nil
}

// ListSchedule 拉取 ANI-RSS 在追番剧的每周更新时间表（周一至周日），并标注今日已更新状态。
func (c *Client) ListSchedule(ctx context.Context, src model.MediaSource, now time.Time) ([]model.ScheduleDay, error) {
	list, err := c.loadSubscriptionSnapshot(ctx, src, subscriptionRecentTTL)
	if err != nil {
		return nil, err
	}
	return c.buildScheduleFromResp(src, list, now), nil
}

func (c *Client) buildScheduleFromResp(src model.MediaSource, list *listAniResp, now time.Time) []model.ScheduleDay {
	if list == nil {
		return nil
	}
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).UnixMilli()
	todayWeekday := int(now.Weekday()) // 0=Sunday .. 6=Saturday

	buckets := make(map[int][]model.ScheduleItem, 7)
	seen := make(map[string]struct{})
	hasAny := false

	for _, w := range list.WeekList {
		wd := parseWeekday(w.WeekLabel)
		for _, ani := range w.Items {
			if ani.ID == "" || ani.Ova || !ani.Enable {
				continue
			}
			if _, ok := seen[ani.ID]; ok {
				continue
			}
			seen[ani.ID] = struct{}{}

			day := wd
			if day < 0 {
				day = parseWeekday(ani.WeekLabel)
			}
			if day < 0 {
				day = weekdayFromDate(ani.ReleaseDate)
			}
			if day < 0 {
				continue
			}

			updatedToday := ani.LastDownloadTime >= todayStart && todayStart > 0
			buckets[day] = append(buckets[day], model.ScheduleItem{
				Item:             c.convertAniItem(src, ani),
				Subgroup:         strings.TrimSpace(ani.Subgroup),
				CurrentEpisode:   ani.CurrentEpisodeNumber,
				TotalEpisode:     ani.TotalEpisodeNumber,
				Enable:           ani.Enable,
				UpdatedToday:     updatedToday,
				LastDownloadTime: ani.LastDownloadTime,
			})
			hasAny = true
		}
	}

	if !hasAny {
		return nil
	}

	// 按中文习惯从周一排到周日
	order := []int{1, 2, 3, 4, 5, 6, 0}
	labels := map[int]string{
		0: "周日",
		1: "周一",
		2: "周二",
		3: "周三",
		4: "周四",
		5: "周五",
		6: "周六",
	}

	days := make([]model.ScheduleDay, 0, 7)
	for _, wd := range order {
		items := buckets[wd]
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].UpdatedToday != items[j].UpdatedToday {
				return items[i].UpdatedToday
			}
			if items[i].LastDownloadTime != items[j].LastDownloadTime {
				return items[i].LastDownloadTime > items[j].LastDownloadTime
			}
			return items[i].Item.Rating > items[j].Item.Rating
		})
		if items == nil {
			items = []model.ScheduleItem{}
		}
		days = append(days, model.ScheduleDay{
			Weekday: wd,
			Label:   labels[wd],
			IsToday: wd == todayWeekday,
			Items:   items,
		})
	}
	return days
}

func parseWeekday(label string) int {
	s := strings.TrimSpace(label)
	switch {
	case strings.Contains(s, "日") || strings.Contains(s, "天"):
		return 0
	case strings.Contains(s, "一"):
		return 1
	case strings.Contains(s, "二"):
		return 2
	case strings.Contains(s, "三"):
		return 3
	case strings.Contains(s, "四"):
		return 4
	case strings.Contains(s, "五"):
		return 5
	case strings.Contains(s, "六"):
		return 6
	default:
		return -1
	}
}

func weekdayFromDate(dateStr string) int {
	s := strings.TrimSpace(dateStr)
	if len(s) >= 10 {
		s = s[:10]
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return int(t.Weekday())
	}
	return -1
}

// FindMatchingWorks 在一次订阅响应中查找匹配项，仅转换命中的作品。
func (c *Client) FindMatchingWorks(ctx context.Context, src model.MediaSource, work model.WorkIdentity, originalTitle string, limit int) ([]model.MediaItem, error) {
	result, err := c.subscriptionSnapshot(ctx, src)
	if err != nil {
		return nil, err
	}
	out := make([]model.MediaItem, 0, limit)
	candidates := make([]aniItem, 0, limit)
	title := strings.ToLower(strings.TrimSpace(work.Title))
	originalTitle = strings.ToLower(strings.TrimSpace(originalTitle))
	for _, ani := range flattenAniList(result) {
		mediaType := model.MediaSeries
		if ani.Ova {
			mediaType = model.MediaMovie
		}
		year := ani.Year
		if year == 0 {
			year = parseYear(ani.ReleaseDate)
		}
		if work.MatchesWork(mediaType, strings.TrimSpace(ani.Title), year, ani.tmdbID(), ani.bangumiID()) {
			out = append(out, c.convertAniItem(src, ani))
			if len(out) == limit {
				return out, nil
			}
		} else if mediaType == work.MediaType && len(candidates) < limit {
			// 部分旧版订阅列表没有 ID，保留少量标题候选供详情进一步确认。
			haystack := strings.ToLower(strings.Join([]string{ani.Title, ani.JpTitle, ani.ThemoviedbName}, " "))
			if title != "" && strings.Contains(haystack, title) || originalTitle != "" && strings.Contains(haystack, originalTitle) {
				candidates = append(candidates, ani)
			}
		}
	}
	for _, ani := range candidates[:min(len(candidates), limit-len(out))] {
		out = append(out, c.convertAniItem(src, ani))
	}
	return out, nil
}

// SearchItems 在 ANI-RSS 订阅中按标题、日语原名、拼音与字幕组关键词搜索。
func (c *Client) SearchItems(ctx context.Context, src model.MediaSource, keyword string) ([]model.MediaItem, error) {
	kw := strings.ToLower(strings.TrimSpace(keyword))
	if kw == "" {
		return nil, nil
	}
	list, err := c.loadSubscriptionSnapshot(ctx, src, subscriptionRecentTTL)
	if err != nil {
		return nil, err
	}
	anis := flattenAniList(list)
	out := make([]model.MediaItem, 0)
	for _, ani := range anis {
		haystack := strings.ToLower(strings.Join([]string{
			ani.Title,
			ani.JpTitle,
			ani.ThemoviedbName,
			ani.Pinyin,
			ani.PinyinInitials,
			ani.Subgroup,
		}, " "))
		if strings.Contains(haystack, kw) {
			out = append(out, c.convertAniItem(src, ani))
		}
	}
	return out, nil
}

// GetPlayDetail 调用 /api/playDetail 拉取番剧本地刮削元数据与已下载剧集列表。
func (c *Client) GetPlayDetail(ctx context.Context, src model.MediaSource, itemID string) (*model.PlayDetail, error) {
	var raw apiResult[aniPlayDetail]
	body := map[string]string{"id": itemID}
	if err := c.postJSON(ctx, src, "/api/playDetail", body, &raw); err != nil {
		return nil, err
	}
	if raw.Code != 200 {
		msg := strings.TrimSpace(raw.Message)
		if msg == "" {
			msg = "获取 ANI-RSS 播放详情失败"
		}
		return nil, errors.New(msg)
	}
	d := raw.Data
	ani := d.Ani
	if ani.ID == "" {
		ani.ID = itemID
	}

	mediaType := model.MediaSeries
	if ani.Ova {
		mediaType = model.MediaMovie
	}
	title := strings.TrimSpace(d.Title)
	if title == "" {
		title = strings.TrimSpace(ani.Title)
	}
	year := d.Year
	if year == 0 {
		year = parseYear(d.Premiered)
	}
	if year == 0 {
		year = ani.Year
	}
	if year == 0 {
		year = parseYear(ani.ReleaseDate)
	}
	rating := d.Rating
	if rating <= 0 {
		rating = ani.Score
	}

	posterURL := c.resolveMediaImage(src, d.Poster, ani.Image)
	backdropURL := c.resolveMediaImage(src, d.Backdrop, "")
	logoURL := c.resolveMediaImage(src, d.Logo, "")

	seasonNum := d.Season
	if seasonNum <= 0 {
		seasonNum = ani.Season
	}
	if seasonNum <= 0 {
		seasonNum = 1
	}
	seasonTitle := strings.TrimSpace(d.SeasonTitle)
	if seasonTitle == "" {
		if ani.Ova {
			seasonTitle = "剧场版 / OVA"
		} else {
			seasonTitle = fmt.Sprintf("第 %d 季", seasonNum)
		}
	}

	episodes := make([]model.EpisodeItem, 0, len(d.Items))
	for idx, ep := range d.Items {
		epNum := ep.Episode
		if epNum <= 0 {
			epNum = float64(idx + 1)
		}
		epTitle := strings.TrimSpace(ep.EpisodeTitle)
		if epTitle == "" {
			epTitle = strings.TrimSpace(ep.Title)
		}
		if epTitle == "" {
			epTitle = strings.TrimSpace(ep.Name)
		}
		ext := strings.TrimSpace(ep.ExtName)
		if ext == "" && ep.Name != "" {
			ext = strings.TrimPrefix(strings.ToLower(filepath.Ext(ep.Name)), ".")
		}
		streamURL := c.buildFileStreamURL(src, ep.Filename)
		thumbURL := c.resolveMediaImage(src, ep.Thumb, "")
		epID := fmt.Sprintf("anirss:%s:%s:%d", src.ID, itemID, idx+1)
		if ep.Filename != "" {
			epID = fmt.Sprintf("anirss:%s:%s:%s", src.ID, itemID, base64.RawURLEncoding.EncodeToString([]byte(ep.Name)))
		}
		fileSize := ep.Size
		if fileSize <= 0 {
			fileSize = parseFormattedSize(ep.FormatSize)
		}
		episodes = append(episodes, model.EpisodeItem{
			ID:           epID,
			ItemID:       itemID,
			Season:       seasonNum,
			SeasonTitle:  seasonTitle,
			Episode:      epNum,
			EpisodeTitle: epTitle,
			Overview:     strings.TrimSpace(ep.Overview),
			Aired:        strings.TrimSpace(ep.Aired),
			Runtime:      strings.TrimSpace(ep.Runtime),
			FileName:     ep.Name,
			ExtName:      ext,
			FileSize:     fileSize,
			ThumbURL:     thumbURL,
			StreamURL:    streamURL,
			VersionLabel: strings.TrimSpace(ep.FormatSize),
			LastModify:   ep.LastModify,
		})
	}

	item := model.MediaItem{
		ID:            itemID,
		SourceID:      src.ID,
		SourceType:    model.SourceAniRSS,
		MediaType:     mediaType,
		Title:         title,
		OriginalTitle: strings.TrimSpace(ani.JpTitle),
		Plot:          strings.TrimSpace(d.Plot),
		Rating:        rating,
		Year:          year,
		Premiered:     strings.TrimSpace(d.Premiered),
		Runtime:       d.Runtime,
		Genres:        d.Genres,
		Collection:    strings.TrimSpace(ani.Subgroup),
		PosterURL:     posterURL,
		BackdropURL:   backdropURL,
		LogoURL:       logoURL,
		TotalEpisodes: ani.TotalEpisodeNumber,
		EpisodeCount:  len(episodes),
		UpdatedAt:     ani.LastDownloadTime,
		TMDBID:        ani.tmdbID(),
		BangumiID:     ani.bangumiID(),
	}

	return &model.PlayDetail{
		Item:     item,
		Episodes: episodes,
	}, nil
}

// ---- 内部数据结构与 HTTP 工具 ----

type apiResult[T any] struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}

type listAniResp struct {
	WeekList []struct {
		WeekLabel string    `json:"weekLabel"`
		Items     []aniItem `json:"items"`
	} `json:"weekList"`
	Total int `json:"total"`
}

type aniItem struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	JpTitle        string `json:"jpTitle"`
	ThemoviedbName string `json:"themoviedbName"`
	ReleaseDate    string `json:"releaseDate"`
	Year           int    `json:"year"`
	BgmURL         string `json:"bgmUrl"`
	TMDB           struct {
		ID json.RawMessage `json:"id"`
	} `json:"tmdb"`
	WeekLabel            string  `json:"weekLabel"`
	Season               int     `json:"season"`
	Cover                string  `json:"cover"`
	Image                string  `json:"image"`
	Subgroup             string  `json:"subgroup"`
	Ova                  bool    `json:"ova"`
	Pinyin               string  `json:"pinyin"`
	PinyinInitials       string  `json:"pinyinInitials"`
	Enable               bool    `json:"enable"`
	CurrentEpisodeNumber int     `json:"currentEpisodeNumber"`
	TotalEpisodeNumber   int     `json:"totalEpisodeNumber"`
	Score                float64 `json:"score"`
	LastDownloadTime     int64   `json:"lastDownloadTime"`
}

// tmdbID 兼容 ANI-RSS 返回的字符串和数字 ID。
func (ani aniItem) tmdbID() int {
	id, _ := strconv.Atoi(strings.Trim(string(ani.TMDB.ID), "\""))
	return max(0, id)
}

// bangumiID 从番组计划条目链接读取 ID，避免把订阅链接中的蜜柑 ID 当成 Bangumi ID。
func (ani aniItem) bangumiID() int {
	u, err := url.Parse(strings.TrimSpace(ani.BgmURL))
	if err != nil {
		return 0
	}
	switch strings.ToLower(u.Hostname()) {
	case "bgm.tv", "bangumi.tv", "chii.in":
		value, ok := strings.CutPrefix(strings.TrimSuffix(u.Path, "/"), "/subject/")
		if ok {
			id, _ := strconv.Atoi(value)
			return max(0, id)
		}
	}
	return 0
}

type aniPlayDetail struct {
	Ani         aniItem       `json:"ani"`
	Title       string        `json:"title"`
	Plot        string        `json:"plot"`
	Rating      float64       `json:"rating"`
	Year        int           `json:"year"`
	Premiered   string        `json:"premiered"`
	Runtime     int           `json:"runtime"`
	Season      int           `json:"season"`
	SeasonTitle string        `json:"seasonTitle"`
	Genres      []string      `json:"genres"`
	Poster      string        `json:"poster"`
	Backdrop    string        `json:"backdrop"`
	Logo        string        `json:"logo"`
	Items       []aniPlayItem `json:"items"`
}

type aniPlayItem struct {
	Title        string  `json:"title"`
	Filename     string  `json:"filename"`
	Name         string  `json:"name"`
	LastModify   int64   `json:"lastModify"`
	Episode      float64 `json:"episode"`
	Size         int64   `json:"size"`
	FormatSize   string  `json:"formatSize"`
	ExtName      string  `json:"extName"`
	EpisodeTitle string  `json:"episodeTitle"`
	Overview     string  `json:"overview"`
	Aired        string  `json:"aired"`
	Runtime      string  `json:"runtime"`
	Thumb        string  `json:"thumb"`
}

// parseFormattedSize 解析 ANI-RSS 返回的格式化文件大小（如 "352.4 MB" / "1.45 GiB"）为字节数。
func parseFormattedSize(raw string) int64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	// 提取开头的数字部分与后面的单位部分
	end := 0
	for end < len(s) {
		c := s[end]
		if (c >= '0' && c <= '9') || c == '.' {
			end++
		} else {
			break
		}
	}
	if end == 0 {
		return 0
	}
	val, err := strconv.ParseFloat(s[:end], 64)
	if err != nil || val <= 0 {
		return 0
	}
	unit := strings.ToUpper(strings.TrimSpace(s[end:]))
	var mult float64
	switch unit {
	case "", "B", "BYTE", "BYTES":
		mult = 1
	case "K", "KB", "KIB":
		mult = 1024
	case "M", "MB", "MIB":
		mult = 1024 * 1024
	case "G", "GB", "GIB":
		mult = 1024 * 1024 * 1024
	case "T", "TB", "TIB":
		mult = 1024 * 1024 * 1024 * 1024
	default:
		return 0
	}
	return int64(val * mult)
}

func (c *Client) fetchListAni(ctx context.Context, src model.MediaSource) (*listAniResp, error) {
	var raw apiResult[listAniResp]
	err := c.postJSON(ctx, src, "/api/listAni", map[string]any{}, &raw)
	var syntaxErr *json.SyntaxError
	// listAni 是只读接口。响应 JSON 损坏时重试一次，业务错误和写操作沿用原有处理。
	if errors.As(err, &syntaxErr) && ctx.Err() == nil {
		raw = apiResult[listAniResp]{}
		err = c.postJSON(ctx, src, "/api/listAni", map[string]any{}, &raw)
	}
	if err != nil {
		return nil, err
	}
	if raw.Code != 200 {
		msg := strings.TrimSpace(raw.Message)
		if msg == "" {
			msg = fmt.Sprintf("ANI-RSS 返回错误码 %d", raw.Code)
		}
		return nil, errors.New(msg)
	}
	return &raw.Data, nil
}

func (c *Client) postJSON(ctx context.Context, src model.MediaSource, apiPath string, payload any, out any) error {
	baseURL := normalizeBaseURL(src.URL)
	if baseURL == "" {
		return errors.New("ANI-RSS 服务器地址为空")
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	endpoint := baseURL + apiPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", model.UserAgent())
	applyAuthHeader(req, src)

	httpClient := emby.BuildHTTPClient(src)
	httpClient.Timeout = 20 * time.Second
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("连接 ANI-RSS 失败：%w", err)
	}
	defer resp.Body.Close()

	return decodeResponse(resp, out)
}

func decodeResponse(resp *http.Response, out any) error {
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return errors.New("ANI-RSS 鉴权失败，请检查 API Key 是否正确")
	}
	if resp.StatusCode >= 400 {
		return netproxy.HTTPStatusError{Code: resp.StatusCode, Message: fmt.Sprintf("ANI-RSS 请求失败（HTTP %d）", resp.StatusCode)}
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(bodyBytes, out); err != nil {
		return fmt.Errorf("解析 ANI-RSS 响应失败：%w", err)
	}
	return nil
}

func applyAuthHeader(req *http.Request, src model.MediaSource) {
	if key := strings.TrimSpace(src.APIKey); key != "" {
		req.Header.Set("x-api-key", key)
	}
}

func authQueryValue(src model.MediaSource) string {
	return strings.TrimSpace(src.APIKey)
}

func (c *Client) convertAniItem(src model.MediaSource, ani aniItem) model.MediaItem {
	mediaType := model.MediaSeries
	if ani.Ova {
		mediaType = model.MediaMovie
	}
	posterURL := c.resolveMediaImage(src, ani.Cover, ani.Image)
	collection := strings.TrimSpace(ani.WeekLabel)
	if ani.Ova {
		collection = "剧场版 / OVA"
	} else if collection == "" {
		collection = strings.TrimSpace(ani.Subgroup)
	}
	year := ani.Year
	if year == 0 {
		year = parseYear(ani.ReleaseDate)
	}
	return model.MediaItem{
		ID:            ani.ID,
		SourceID:      src.ID,
		SourceType:    model.SourceAniRSS,
		MediaType:     mediaType,
		Title:         strings.TrimSpace(ani.Title),
		OriginalTitle: strings.TrimSpace(ani.JpTitle),
		Rating:        ani.Score,
		Year:          year,
		Premiered:     strings.TrimSpace(ani.ReleaseDate),
		Collection:    collection,
		PosterURL:     posterURL,
		TotalEpisodes: ani.TotalEpisodeNumber,
		EpisodeCount:  ani.CurrentEpisodeNumber,
		UpdatedAt:     ani.LastDownloadTime,
		TMDBID:        ani.tmdbID(),
		BangumiID:     ani.bangumiID(),
	}
}

// resolveMediaImage 将 ANI-RSS 返回的图片路径（本地文件名/绝对路径或外链）转换为可代理缓存的 URL。
func (c *Client) resolveMediaImage(src model.MediaSource, primary, fallback string) string {
	raw := strings.TrimSpace(primary)
	if raw == "" {
		raw = strings.TrimSpace(fallback)
	}
	if raw == "" {
		return ""
	}
	target := raw
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		target = c.buildFileURL(src, raw, false)
	}
	if c.buildImageURL != nil {
		return c.buildImageURL(src.ID, target)
	}
	return target
}

// buildFileStreamURL 构造带鉴权参数 ?s= 的视频流 URL（供 libmpv 直接 HTTP Range 流式播放）。
func (c *Client) buildFileStreamURL(src model.MediaSource, filePath string) string {
	return c.buildFileURL(src, filePath, true)
}

func (c *Client) buildFileURL(src model.MediaSource, filePath string, includeAuthQuery bool) string {
	if strings.TrimSpace(filePath) == "" {
		return ""
	}
	baseURL := normalizeBaseURL(src.URL)
	encoded := base64.StdEncoding.EncodeToString([]byte(filePath))
	q := url.Values{}
	q.Set("filename", encoded)
	if includeAuthQuery {
		if s := authQueryValue(src); s != "" {
			q.Set("s", s)
		}
	}
	return baseURL + "/api/file?" + q.Encode()
}

func flattenAniList(list *listAniResp) []aniItem {
	if list == nil {
		return nil
	}
	seen := make(map[string]struct{})
	out := make([]aniItem, 0, list.Total)
	for _, w := range list.WeekList {
		for _, it := range w.Items {
			if it.ID == "" {
				continue
			}
			if _, ok := seen[it.ID]; ok {
				continue
			}
			seen[it.ID] = struct{}{}
			if it.WeekLabel == "" {
				it.WeekLabel = w.WeekLabel
			}
			out = append(out, it)
		}
	}
	return out
}

func normalizeBaseURL(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimRight(s, "/")
	if s != "" && !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		s = "http://" + s
	}
	return s
}

func parseYear(dateStr string) int {
	s := strings.TrimSpace(dateStr)
	if len(s) < 4 {
		return 0
	}
	y, err := strconv.Atoi(s[:4])
	if err != nil || y < 1900 || y > 2100 {
		return 0
	}
	return y
}
