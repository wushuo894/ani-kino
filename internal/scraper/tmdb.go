package scraper

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

const (
	defaultTMDBAPIBase   = "https://api.themoviedb.org/3"
	defaultTMDBImageBase = "https://image.tmdb.org/t/p"
)

// ErrInvalidAPIKey 表示 TMDB 返回 401，API Key 无效或已过期，批量刮削应立即熔断并提示用户。
var ErrInvalidAPIKey = errors.New("TMDB API Key 无效或已过期")

// Config 描述 TMDB 刮削客户端运行参数。
type Config struct {
	APIKey         string
	Language       string
	CacheDir       string
	WriteNFO       bool
	DownloadImages bool // 仅在 WriteNFO 为 true 时生效：刮削时预先下载海报/剧照/分集封面到作品目录
	MaxBackdrops   int  // 每部作品最多刮削的背景图数量（1..10，默认 3）
	Threads        int
	RequestDelayMs int    // 可选请求间隔流控（毫秒，0=使用默认轻量 80ms 节流）
	APIBase        string // 留空使用官方地址（供单元测试注入 mock server）
	ImageBase      string
}

// Client 封装 TMDB v3/v4 API 搜索、详情拉取、图片缓存与多线程批量刮削。
type Client struct {
	apiKey           string
	language         string
	cacheDir         string
	writeNFO         bool
	downloadImages   bool
	maxBackdrops     int
	reqInterval      time.Duration
	apiBase          string
	imageBase        string
	http             *http.Client
	episodeGroupHTTP *http.Client

	rateMu      sync.Mutex
	lastReqTime time.Time
	imgSem      chan struct{} // 全局在途图片下载并发信号量（上限 8，防止高线程刮削打满代理或弱网连接）
}

// NewClient 创建 TMDB 刮削客户端。
func NewClient(cfg Config) *Client {
	lang := strings.TrimSpace(cfg.Language)
	if lang == "" {
		lang = "zh-CN"
	}
	apiBase := strings.TrimRight(strings.TrimSpace(cfg.APIBase), "/")
	if apiBase == "" {
		apiBase = defaultTMDBAPIBase
	}
	imgBase := strings.TrimRight(strings.TrimSpace(cfg.ImageBase), "/")
	if imgBase == "" {
		imgBase = defaultTMDBImageBase
	}
	tr := &http.Transport{
		Proxy:               netproxy.Proxy,
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     60 * time.Second,
	}
	reqInterval := 80 * time.Millisecond
	if cfg.RequestDelayMs > 0 {
		delayMs := cfg.RequestDelayMs
		if delayMs > 30000 {
			delayMs = 30000
		}
		reqInterval = time.Duration(delayMs) * time.Millisecond
	}
	return &Client{
		apiKey:         strings.TrimSpace(cfg.APIKey),
		language:       lang,
		cacheDir:       cfg.CacheDir,
		writeNFO:       cfg.WriteNFO,
		downloadImages: cfg.WriteNFO && cfg.DownloadImages,
		maxBackdrops:   ClampMaxBackdrops(cfg.MaxBackdrops),
		reqInterval:    reqInterval,
		apiBase:        apiBase,
		imageBase:      imgBase,
		http: &http.Client{
			Transport: tr,
			Timeout:   20 * time.Second,
		},
		episodeGroupHTTP: &episodeGroupHTTP,
		imgSem:           make(chan struct{}, 8),
	}
}

// Name 返回刮削源标识，实现 MetadataProvider 接口。
func (c *Client) Name() string {
	return "tmdb"
}

// ClampMaxBackdrops 将每部作品最多刮削背景图数量限制在 1..10（默认 3）。
func ClampMaxBackdrops(n int) int {
	if n <= 0 {
		return 3
	}
	if n > 10 {
		return 10
	}
	return n
}

// ClampThreads 将用户配置的并发线程数安全限制在 1..16（默认 4）。
func ClampThreads(n int) int {
	if n <= 0 {
		return 4
	}
	if n > 16 {
		return 16
	}
	return n
}

func (c *Client) throttle(ctx context.Context) error {
	interval := c.reqInterval
	if interval <= 0 {
		interval = 80 * time.Millisecond
	}
	c.rateMu.Lock()
	now := time.Now()
	var wait time.Duration
	if !c.lastReqTime.IsZero() {
		next := c.lastReqTime.Add(interval)
		if next.After(now) {
			wait = next.Sub(now)
			c.lastReqTime = next
		} else {
			c.lastReqTime = now
		}
	} else {
		c.lastReqTime = now
	}
	c.rateMu.Unlock()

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

func parseRetryAfter(val string, attempt int) time.Duration {
	if s := strings.TrimSpace(val); s != "" {
		if sec, err := strconv.Atoi(s); err == nil && sec > 0 {
			d := time.Duration(sec) * time.Second
			if d > 10*time.Second {
				return 10 * time.Second
			}
			return d
		}
	}
	// 默认指数退避：第 1 次 1.5s，第 2 次 3s
	return time.Duration(attempt+1) * 1500 * time.Millisecond
}

// tmdbResponseStatus retains the HTTP result without exposing authentication parameters.
type tmdbResponseStatus int

// Error 仅显示状态码，不把带鉴权参数的请求地址返回给界面。
func (status tmdbResponseStatus) Error() string {
	return fmt.Sprintf("TMDB 接口返回状态码 %d", int(status))
}

// getJSON 只允许携带 TMDB 凭据的接口请求在原站点内跳转，错误消息不包含请求地址。
func (c *Client) getJSON(ctx context.Context, reqPath string, query url.Values, out any) error {
	if c.apiKey == "" {
		return errors.New("未配置 TMDB API Key")
	}

	if query == nil {
		query = url.Values{}
	}
	if query.Get("language") == "" {
		query.Set("language", c.language)
	}
	isBearer := strings.HasPrefix(c.apiKey, "eyJ") || len(c.apiKey) > 64
	if !isBearer {
		query.Set("api_key", c.apiKey)
	}

	fullURL := c.apiBase + reqPath
	if encoded := query.Encode(); encoded != "" {
		fullURL += "?" + encoded
	}

	// 保留图片客户端的原有跳转策略，接口只接受同协议、同主机及端口的重定向。
	apiClient := *c.http
	apiClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		origin := via[0].URL
		if len(via) >= 10 || req.URL.User != nil || req.URL.Scheme != origin.Scheme || !strings.EqualFold(req.URL.Host, origin.Host) {
			return http.ErrUseLastResponse
		}
		return nil
	}
	const max429Retries = 2
	for attempt := 0; attempt <= max429Retries; attempt++ {
		if err := c.throttle(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
		if err != nil {
			return errors.New("无法创建 TMDB 请求")
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", model.UserAgent())
		if isBearer {
			req.Header.Set("Authorization", "Bearer "+c.apiKey)
		}

		resp, err := apiClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("TMDB 请求失败（%s）", netproxy.DiagnosticError(err))
		}
		if resp.StatusCode == http.StatusUnauthorized {
			_ = resp.Body.Close()
			return ErrInvalidAPIKey
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			retryAfter := resp.Header.Get("Retry-After")
			_ = resp.Body.Close()
			if attempt < max429Retries {
				wait := parseRetryAfter(retryAfter, attempt)
				timer := time.NewTimer(wait)
				select {
				case <-timer.C:
					continue
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				}
			}
			return errors.New("TMDB 请求过于频繁，请适当调低刮削并发线程数")
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			return tmdbResponseStatus(resp.StatusCode)
		}
		// 限制接口响应的解码量，避免把未知响应内容直接带入错误信息。
		err = json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
		_ = resp.Body.Close()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("TMDB 响应无效或超过 16 MiB")
		}
		return nil
	}
	return errors.New("TMDB 请求过于频繁，请适当调低刮削并发线程数")
}

// MediaTitles 按已知 TMDB ID 读取本地化与原始片名，不下载图片。
func (c *Client) MediaTitles(ctx context.Context, id int, mediaType string) ([]string, error) {
	path := "tv"
	if mediaType == model.MediaMovie {
		path = "movie"
	}
	var details struct {
		Name          string `json:"name"`
		OriginalName  string `json:"original_name"`
		Title         string `json:"title"`
		OriginalTitle string `json:"original_title"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf("/%s/%d", path, id), nil, &details); err != nil {
		return nil, err
	}
	return []string{firstNonEmpty(details.Title, details.Name), firstNonEmpty(details.OriginalTitle, details.OriginalName)}, nil
}

// SearchMedia 在 TMDB 搜索电影或剧集并返回按匹配度排序的候选列表。
func (c *Client) SearchMedia(ctx context.Context, query, mediaType string, year int) ([]model.TMDBSearchResult, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	isTV := mediaType == "series" || mediaType == "tv"
	endpoint := "/search/movie"
	params := url.Values{"query": {q}, "include_adult": {"false"}}
	if isTV {
		endpoint = "/search/tv"
		if year > 0 {
			params.Set("first_air_date_year", strconv.Itoa(year))
		}
	} else if year > 0 {
		params.Set("year", strconv.Itoa(year))
	}

	var payload struct {
		Results []struct {
			ID            int     `json:"id"`
			Title         string  `json:"title"`
			OriginalTitle string  `json:"original_title"`
			Name          string  `json:"name"`
			OriginalName  string  `json:"original_name"`
			Overview      string  `json:"overview"`
			ReleaseDate   string  `json:"release_date"`
			FirstAirDate  string  `json:"first_air_date"`
			VoteAverage   float64 `json:"vote_average"`
			Popularity    float64 `json:"popularity"`
			PosterPath    string  `json:"poster_path"`
		} `json:"results"`
	}
	if err := c.getJSON(ctx, endpoint, params, &payload); err != nil {
		return nil, err
	}
	// 若带年份没搜到，去掉年份放宽重试一次（兼容「归档年 != 上映年」或跨年首播）
	if len(payload.Results) == 0 && year > 0 {
		params.Del("year")
		params.Del("first_air_date_year")
		if err := c.getJSON(ctx, endpoint, params, &payload); err != nil {
			return nil, err
		}
	}

	type scored struct {
		res   model.TMDBSearchResult
		score float64
	}
	lowQ := strings.ToLower(q)
	list := make([]scored, 0, len(payload.Results))
	for _, r := range payload.Results {
		title := firstNonEmpty(r.Title, r.Name)
		orig := firstNonEmpty(r.OriginalTitle, r.OriginalName)
		date := firstNonEmpty(r.ReleaseDate, r.FirstAirDate)
		yr := parseYearPrefix(date)
		posterURL := ""
		if r.PosterPath != "" {
			posterURL = c.imageBase + "/w342" + r.PosterPath
		}
		mType := "movie"
		if isTV {
			mType = "series"
		}
		sc := math.Min(r.Popularity, 200) * 0.1
		if strings.EqualFold(title, lowQ) || strings.EqualFold(orig, lowQ) {
			sc += 100
		} else if strings.Contains(strings.ToLower(title), lowQ) || strings.Contains(strings.ToLower(orig), lowQ) {
			sc += 45
		}
		if year > 0 && yr > 0 {
			diff := yr - year
			if diff < 0 {
				diff = -diff
			}
			if diff == 0 {
				sc += 40
			} else if diff == 1 {
				sc += 15
			}
		}
		list = append(list, scored{
			res: model.TMDBSearchResult{
				ProviderID:    "tmdb",
				ExternalID:    strconv.Itoa(r.ID),
				TMDBID:        r.ID,
				MediaType:     mType,
				Title:         title,
				OriginalTitle: orig,
				Year:          yr,
				Premiered:     date,
				Overview:      strings.TrimSpace(r.Overview),
				Rating:        math.Round(r.VoteAverage*10) / 10,
				PosterURL:     posterURL,
			},
			score: sc,
		})
	}
	sort.SliceStable(list, func(i, j int) bool {
		return list[i].score > list[j].score
	})
	out := make([]model.TMDBSearchResult, 0, len(list))
	for _, item := range list {
		out = append(out, item.res)
		if len(out) >= 12 {
			break
		}
	}
	return out, nil
}

// FindByIMDb 通过 IMDb ID 精准反查 TMDB ID 与媒体类型。
func (c *Client) FindByIMDb(ctx context.Context, imdbID string) (tmdbID int, mediaType string, err error) {
	id := strings.TrimSpace(imdbID)
	if id == "" {
		return 0, "", nil
	}
	var payload struct {
		MovieResults []struct {
			ID int `json:"id"`
		} `json:"movie_results"`
		TVResults []struct {
			ID int `json:"id"`
		} `json:"tv_results"`
	}
	params := url.Values{"external_source": {"imdb_id"}}
	if err := c.getJSON(ctx, "/find/"+url.PathEscape(id), params, &payload); err != nil {
		return 0, "", err
	}
	if len(payload.MovieResults) > 0 {
		return payload.MovieResults[0].ID, "movie", nil
	}
	if len(payload.TVResults) > 0 {
		return payload.TVResults[0].ID, "series", nil
	}
	return 0, "", nil
}

// ScrapeTask 描述单个待刮削条目（支持自动识别、手动指定刮削源/外部 ID 与剧集组）。
type ScrapeTask struct {
	Item                 model.MediaItem
	Episodes             []model.EpisodeItem
	CleanTitle           string
	HintYear             int
	HintProviderID       string // 可选：手动识别时指定刮削源（"tmdb" 或刮削插件 ID）
	HintExternalID       string // 可选：手动识别时指定通用外部条目 ID
	HintTMDBID           int
	HintIMDbID           string
	EpisodeGroupID       string // 官方 ID、GitHub JSON 链接或目录文件标记
	LocalEpisodeGroup    []byte // 由扫描器按来源读取，不从用户输入解析任意文件路径
	ClearEpisodeGroup    bool   // 手动识别明确切回默认分季时清空已有剧集组 ID
	ForceType            string // 可选：movie | series（手动识别时强制指定）
	SkipNFO              bool   // 多作品共享目录或已有 NFO 时跳过写入 .nfo，避免覆盖
	SkipArtwork          bool   // 多作品共享目录时跳过向目录写入 poster / fanart
	FileStemPrefix       string // 平铺共享目录电影的视频文件名前缀（非空时写入 <stem>.nfo / <stem>-poster / <stem>-fanart / <stem>-clearlogo）
	ForceOverwriteNFO    bool   // 强制写入/覆盖作品目录 .nfo（即使全局未开启写入 NFO）
	ForceOverwriteImages bool   // 强制重新下载并覆盖本地图片或清空旧缓存
	ImagesOnly           bool   // 仅更新图片，保留原有文字元数据（标题、简介、评分、集标题等）
	LockResult           bool   // 手动识别时置为 true，避免后续自动扫描覆盖
}

// ScrapeOutcome 保存单个条目的刮削结果。
type ScrapeOutcome struct {
	Item     model.MediaItem
	Episodes []model.EpisodeItem
	Matched  bool
	Err      error
}

// ScrapeOne 对单个本地条目执行 TMDB 刮削并填充元数据、单集详情与本地图片缓存。
func (c *Client) ScrapeOne(ctx context.Context, task ScrapeTask) ScrapeOutcome {
	item := task.Item
	eps := append([]model.EpisodeItem(nil), task.Episodes...)
	now := time.Now().Unix()

	// 已绑定剧集组时按剧集刮削，避免搜索回退到电影后丢失绑定。
	effectiveGroupID := task.selectedEpisodeGroup()
	// 校验并规范化链接再交给刮削器，确保索引与 NFO 始终使用同一个地址。
	if effectiveGroupID == model.LocalEpisodeGroupID {
		if task.LocalEpisodeGroup == nil {
			return ScrapeOutcome{Item: item, Episodes: eps, Err: fmt.Errorf("%w：剧集目录中没有 episodegroup.json", ErrEpisodeGroupUnavailable)}
		}
	} else if effectiveGroupID != "" {
		id, _, err := NormalizeEpisodeGroupReference(effectiveGroupID)
		if err != nil {
			return ScrapeOutcome{Item: item, Episodes: eps, Err: err}
		}
		effectiveGroupID = id
	}
	if effectiveGroupID != "" && task.ForceType != "" && task.ForceType != "series" {
		return ScrapeOutcome{Item: item, Episodes: eps, Err: errors.New("TMDB 剧集组仅支持剧集")}
	}
	targetType := task.ForceType
	if effectiveGroupID != "" {
		targetType = "series"
	} else if targetType == "" {
		targetType = item.MediaType
	}
	if targetType != "movie" && targetType != "series" {
		targetType = "movie"
	}

	tmdbID := task.HintTMDBID
	if tmdbID <= 0 && item.TMDBID > 0 {
		tmdbID = item.TMDBID
	}
	if tmdbID <= 0 && task.HintIMDbID != "" {
		// 同号电影和剧集属于不同的 TMDB 条目，指定类型时不能沿用另一种类型的 ID。
		if id, mt, err := c.FindByIMDb(ctx, task.HintIMDbID); err == nil && id > 0 && (mt == targetType || task.ForceType == "" && effectiveGroupID == "") {
			tmdbID = id
			if task.ForceType == "" && effectiveGroupID == "" && mt != "" {
				targetType = mt
			}
		}
	}

	if tmdbID <= 0 {
		query := strings.TrimSpace(task.CleanTitle)
		if query == "" {
			query = strings.TrimSpace(item.Title)
		}
		results, err := c.SearchMedia(ctx, query, targetType, task.HintYear)
		if err != nil {
			return ScrapeOutcome{Item: item, Episodes: eps, Err: err}
		}
		// 若按默认类型未搜到，交叉尝试另一种类型（例如单文件剧场版或单集特别篇）
		if len(results) == 0 && task.ForceType == "" && effectiveGroupID == "" {
			alt := "series"
			if targetType == "series" {
				alt = "movie"
			}
			if altRes, altErr := c.SearchMedia(ctx, query, alt, task.HintYear); altErr == nil && len(altRes) > 0 {
				results = altRes
				targetType = alt
			}
		}
		if len(results) == 0 {
			item.ScrapeStatus = "not_found"
			item.LastScrapedAt = now
			return ScrapeOutcome{Item: item, Episodes: eps, Matched: false}
		}
		tmdbID = results[0].TMDBID
	}

	var err error
	origItem := item
	origEps := make([]model.EpisodeItem, len(eps))
	copy(origEps, eps)

	saveLocalArtwork := !task.SkipArtwork && item.DirPath != "" && ((c.writeNFO && c.downloadImages) || task.ForceOverwriteImages)
	fileStem := strings.TrimSpace(task.FileStemPrefix)
	var seasonsMeta map[int]SeasonNFOData
	if targetType == "series" {
		item, eps, seasonsMeta, err = c.applyTVDetail(ctx, item, eps, tmdbID, effectiveGroupID, task.LocalEpisodeGroup, saveLocalArtwork, task.ForceOverwriteImages)
	} else {
		effectiveGroupID = ""
		item, err = c.applyMovieDetail(ctx, item, tmdbID, saveLocalArtwork, task.ForceOverwriteImages, fileStem)
	}
	if err != nil {
		return ScrapeOutcome{Item: item, Episodes: eps, Err: err}
	}

	if task.ImagesOnly {
		// 仅刷新图片时，还原原有文字元数据，仅保留新图片路径、TMDBID 与剧集组 ID
		newPoster := item.PosterPath
		newBackdrop := item.BackdropPath
		newBackdrops := item.BackdropPaths
		newLogo := item.LogoPath
		item = origItem
		if item.TMDBID <= 0 {
			item.TMDBID = tmdbID
		}
		if effectiveGroupID != "" && item.EpisodeGroupID == "" {
			item.EpisodeGroupID = effectiveGroupID
		}
		if newPoster != "" {
			item.PosterPath = newPoster
		}
		if newBackdrop != "" {
			item.BackdropPath = newBackdrop
		}
		if len(newBackdrops) > 0 {
			item.BackdropPaths = newBackdrops
		}
		if newLogo != "" {
			item.LogoPath = newLogo
		}
		for i := range eps {
			if i < len(origEps) {
				newThumb := eps[i].ThumbPath
				eps[i] = origEps[i]
				if newThumb != "" {
					eps[i].ThumbPath = newThumb
				}
			}
		}
	} else {
		item.MediaType = targetType
		item.TMDBID = tmdbID
		item.EpisodeGroupID = effectiveGroupID
		item.LastScrapedAt = now
		item.UpdatedAt = time.Now().UnixMilli()
		if task.LockResult {
			item.ScrapeStatus = "manual"
			item.MetadataLocked = true
		} else {
			item.ScrapeStatus = "scraped"
		}
	}

	shouldWriteNFO := (c.writeNFO || task.ForceOverwriteNFO) && !task.SkipNFO && item.DirPath != ""
	if shouldWriteNFO {
		if err := WriteLocalNFOWithStem(item, fileStem); err != nil {
			return ScrapeOutcome{Item: item, Episodes: eps, Err: fmt.Errorf("写入 NFO 失败：%w", err)}
		}
		if item.MediaType == "series" {
			if err := WriteSeasonNFOs(item, eps, seasonsMeta); err != nil {
				return ScrapeOutcome{Item: item, Episodes: eps, Err: fmt.Errorf("写入季 NFO 失败：%w", err)}
			}
			if err := WriteEpisodeNFOs(item, eps); err != nil {
				return ScrapeOutcome{Item: item, Episodes: eps, Err: fmt.Errorf("写入单集 NFO 失败：%w", err)}
			}
		}
	}
	return ScrapeOutcome{Item: item, Episodes: eps, Matched: true}
}

func prefixedArtworkStem(prefix, kind string) string {
	if prefix == "" {
		return kind
	}
	return prefix + "-" + kind
}

type tmdbCrewCredit struct {
	Name string `json:"name"`
	Job  string `json:"job"`
}

// applyDirectorCredit 只使用明确署名为导演的作品级演职员。
func applyDirectorCredit(item *model.MediaItem, crew []tmdbCrewCredit) {
	for _, credit := range crew {
		if name := strings.TrimSpace(credit.Name); strings.EqualFold(credit.Job, "Director") && name != "" {
			item.Director = name
			return
		}
	}
}

func (c *Client) applyMovieDetail(ctx context.Context, item model.MediaItem, tmdbID int, saveLocalArtwork, forceOverwriteImages bool, fileStem string) (model.MediaItem, error) {
	var detail struct {
		ID            int     `json:"id"`
		Title         string  `json:"title"`
		OriginalTitle string  `json:"original_title"`
		Overview      string  `json:"overview"`
		Tagline       string  `json:"tagline"`
		VoteAverage   float64 `json:"vote_average"`
		ReleaseDate   string  `json:"release_date"`
		Runtime       int     `json:"runtime"`
		PosterPath    string  `json:"poster_path"`
		BackdropPath  string  `json:"backdrop_path"`
		Genres        []struct {
			Name string `json:"name"`
		} `json:"genres"`
		BelongsToCollection *struct {
			Name string `json:"name"`
		} `json:"belongs_to_collection"`
		Credits struct {
			Cast []struct {
				Name        string `json:"name"`
				Character   string `json:"character"`
				ProfilePath string `json:"profile_path"`
			} `json:"cast"`
			Crew []tmdbCrewCredit `json:"crew"`
		} `json:"credits"`
		Images struct {
			Logos     []tmdbLogoImage `json:"logos"`
			Backdrops []tmdbLogoImage `json:"backdrops"`
		} `json:"images"`
	}
	params := url.Values{
		"append_to_response":     {"credits,images"},
		"include_image_language": {c.logoImageLanguages()},
	}
	if err := c.getJSON(ctx, fmt.Sprintf("/movie/%d", tmdbID), params, &detail); err != nil {
		return item, err
	}

	if detail.Title != "" {
		item.Title = detail.Title
	}
	item.OriginalTitle = detail.OriginalTitle
	item.Plot = strings.TrimSpace(detail.Overview)
	// 当前语言缺少宣传语时，保留已有的作品宣传语。
	if tagline := strings.TrimSpace(detail.Tagline); tagline != "" {
		item.Tagline = tagline
	}
	item.Rating = math.Round(detail.VoteAverage*10) / 10
	item.Premiered = detail.ReleaseDate
	if yr := parseYearPrefix(detail.ReleaseDate); yr > 0 {
		item.Year = yr
	}
	if detail.Runtime > 0 {
		item.Runtime = detail.Runtime
	}
	item.Genres = make([]string, 0, len(detail.Genres))
	for _, g := range detail.Genres {
		if g.Name != "" {
			item.Genres = append(item.Genres, g.Name)
		}
	}
	if detail.BelongsToCollection != nil {
		item.Collection = detail.BelongsToCollection.Name
	}
	applyDirectorCredit(&item, detail.Credits.Crew)
	item.Actors = buildActors(detail.Credits.Cast, c.imageBase)
	// 并行处理海报、多张剧照与 ClearLogo（开启本地下载时避免逐张串行等待 RTT）
	var artWG sync.WaitGroup
	var posterLocal, logoLocal string
	var backdropsLocal []string
	if detail.PosterPath != "" {
		artWG.Add(1)
		go func() {
			defer artWG.Done()
			posterLocal = c.resolveArtwork(ctx, "w500", detail.PosterPath, saveLocalArtwork, forceOverwriteImages, item.DirPath, prefixedArtworkStem(fileStem, "poster"))
		}()
	}
	artWG.Add(1)
	go func() {
		defer artWG.Done()
		backdropsLocal = c.resolveBackdrops(ctx, detail.BackdropPath, detail.Images.Backdrops, saveLocalArtwork, forceOverwriteImages, item.DirPath, fileStem)
	}()
	if logoRemote := pickBestTMDBLogo(detail.Images.Logos, c.language); logoRemote != "" {
		artWG.Add(1)
		go func() {
			defer artWG.Done()
			logoLocal = c.resolveArtwork(ctx, "w500", logoRemote, saveLocalArtwork, forceOverwriteImages, item.DirPath, prefixedArtworkStem(fileStem, "clearlogo"))
		}()
	}
	artWG.Wait()
	if posterLocal != "" {
		item.PosterPath = posterLocal
	}
	if len(backdropsLocal) > 0 {
		item.BackdropPath = backdropsLocal[0]
		item.BackdropPaths = backdropsLocal
	}
	if logoLocal != "" {
		item.LogoPath = logoLocal
	}
	return item, nil
}

// ListTVEpisodeGroups 查询指定 TMDB 剧集的所有可用剧集组（TV 顺序 / DVD 顺序 / 绝对顺序 / 篇章分季等）。
func (c *Client) ListTVEpisodeGroups(ctx context.Context, tmdbID int) ([]model.TMDBEpisodeGroup, error) {
	if tmdbID <= 0 {
		return nil, nil
	}
	var payload struct {
		Results []struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			Description  string `json:"description"`
			Type         int    `json:"type"`
			EpisodeCount int    `json:"episode_count"`
			GroupCount   int    `json:"group_count"`
		} `json:"results"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf("/tv/%d/episode_groups", tmdbID), nil, &payload); err != nil {
		return nil, err
	}
	out := make([]model.TMDBEpisodeGroup, 0, len(payload.Results))
	for _, g := range payload.Results {
		out = append(out, model.TMDBEpisodeGroup{
			ID:           g.ID,
			Name:         strings.TrimSpace(g.Name),
			Description:  strings.TrimSpace(g.Description),
			Type:         g.Type,
			TypeLabel:    tmdbEpisodeGroupTypeLabel(g.Type),
			EpisodeCount: g.EpisodeCount,
			GroupCount:   g.GroupCount,
		})
	}
	return out, nil
}

func tmdbEpisodeGroupTypeLabel(t int) string {
	switch t {
	case 1:
		return "原始播出日期"
	case 2:
		return "绝对集数"
	case 3:
		return "DVD 顺序"
	case 4:
		return "数字发行"
	case 5:
		return "故事篇章"
	case 6:
		return "制作顺序"
	case 7:
		return "TV 播出季"
	default:
		return "自定义剧集组"
	}
}

func (c *Client) applyTVDetail(ctx context.Context, item model.MediaItem, eps []model.EpisodeItem, tmdbID int, episodeGroupID string, localGroup []byte, saveLocalArtwork, forceOverwriteImages bool) (model.MediaItem, []model.EpisodeItem, map[int]SeasonNFOData, error) {
	var detail struct {
		ID               int     `json:"id"`
		Name             string  `json:"name"`
		OriginalName     string  `json:"original_name"`
		Overview         string  `json:"overview"`
		Tagline          string  `json:"tagline"`
		VoteAverage      float64 `json:"vote_average"`
		FirstAirDate     string  `json:"first_air_date"`
		EpisodeRunTime   []int   `json:"episode_run_time"`
		NumberOfEpisodes int     `json:"number_of_episodes"`
		PosterPath       string  `json:"poster_path"`
		BackdropPath     string  `json:"backdrop_path"`
		Genres           []struct {
			Name string `json:"name"`
		} `json:"genres"`
		Seasons []struct {
			SeasonNumber int    `json:"season_number"`
			Name         string `json:"name"`
			Overview     string `json:"overview"`
			AirDate      string `json:"air_date"`
		} `json:"seasons"`
		Credits struct {
			Cast []struct {
				Name        string `json:"name"`
				Character   string `json:"character"`
				ProfilePath string `json:"profile_path"`
			} `json:"cast"`
			Crew []tmdbCrewCredit `json:"crew"`
		} `json:"credits"`
		Images struct {
			Logos     []tmdbLogoImage `json:"logos"`
			Backdrops []tmdbLogoImage `json:"backdrops"`
		} `json:"images"`
	}
	params := url.Values{
		"append_to_response":     {"credits,images"},
		"include_image_language": {c.logoImageLanguages()},
	}
	if err := c.getJSON(ctx, fmt.Sprintf("/tv/%d", tmdbID), params, &detail); err != nil {
		return item, eps, nil, err
	}

	if detail.Name != "" {
		item.Title = detail.Name
	}
	item.OriginalTitle = detail.OriginalName
	item.Plot = strings.TrimSpace(detail.Overview)
	// 当前语言缺少宣传语时，保留已有的作品宣传语。
	if tagline := strings.TrimSpace(detail.Tagline); tagline != "" {
		item.Tagline = tagline
	}
	item.Rating = math.Round(detail.VoteAverage*10) / 10
	item.Premiered = detail.FirstAirDate
	if yr := parseYearPrefix(detail.FirstAirDate); yr > 0 {
		item.Year = yr
	}
	if len(detail.EpisodeRunTime) > 0 && detail.EpisodeRunTime[0] > 0 {
		item.Runtime = detail.EpisodeRunTime[0]
	}
	if detail.NumberOfEpisodes > 0 {
		item.TotalEpisodes = detail.NumberOfEpisodes
	}
	item.Genres = make([]string, 0, len(detail.Genres))
	for _, g := range detail.Genres {
		if g.Name != "" {
			item.Genres = append(item.Genres, g.Name)
		}
	}
	applyDirectorCredit(&item, detail.Credits.Crew)
	item.Actors = buildActors(detail.Credits.Cast, c.imageBase)
	// 按本地实际存在的季号去重后，逐季批量拉取单集元数据（避免 24 集发 24 次请求）
	seasonTitles := map[int]string{}
	seasonsMeta := map[int]SeasonNFOData{}
	for _, s := range detail.Seasons {
		if s.Name != "" {
			seasonTitles[s.SeasonNumber] = s.Name
		}
		seasonsMeta[s.SeasonNumber] = SeasonNFOData{
			SeasonNumber: s.SeasonNumber,
			Title:        strings.TrimSpace(s.Name),
			Plot:         strings.TrimSpace(s.Overview),
			Premiered:    strings.TrimSpace(s.AirDate),
			Year:         parseYearPrefix(s.AirDate),
		}
	}
	seasonsNeeded := map[int]bool{}
	for _, ep := range eps {
		seasonsNeeded[ep.Season] = true
	}

	type tmdbEpMeta struct {
		Name      string
		Overview  string
		AirDate   string
		Runtime   int
		StillPath string
	}
	type tmdbGroupEpMeta struct {
		tmdbEpMeta
		GroupSeason      int
		GroupSeasonTitle string
		GroupEpisode     int
	}
	epMap := map[string]tmdbEpMeta{}
	absMap := map[int]tmdbGroupEpMeta{}

	// 若指定了 TMDB 剧集组，优先按剧集组的分季（Order）与组内序号（Order+1）映射单集元数据，
	// 同时建立跨组绝对集数索引，兼容本地连续编号（如 S01E25）与绝对顺序/篇章分季之间的映射。
	usedGroup := episodeGroupID != "" || localGroup != nil
	useAbsolute := false
	if usedGroup {
		var groupDetails tmdbGroupDetails
		var err error
		custom := localGroup != nil
		if custom {
			groupDetails, err = c.decodeCustomEpisodeGroup(ctx, localGroup, tmdbID)
			if err != nil {
				err = fmt.Errorf("episodegroup.json：%w", err)
			}
		} else {
			groupDetails, custom, err = c.readEpisodeGroup(ctx, episodeGroupID, tmdbID)
		}
		if err != nil {
			return item, eps, nil, err
		}
		groups := groupDetails.Groups
		sort.SliceStable(groups, func(i, j int) bool { return groups[i].Order < groups[j].Order })
		// TMDB 的 order 是零起始序号。自定义 JSON 的 order 是明确季号，0 表示特别篇。
		zeroBased := !custom && len(groups) > 0 && groups[0].Order == 0
		absCounter := 0
		seenSeasons := map[int]bool{}
		for _, grp := range groups {
			sNum := grp.Order
			if zeroBased {
				sNum++
			}
			if sNum < 0 || seenSeasons[sNum] {
				return item, eps, nil, fmt.Errorf("%w：季号重复或无效（%d）", ErrEpisodeGroupUnavailable, sNum)
			}
			seenSeasons[sNum] = true
			grpTitle := strings.TrimSpace(grp.Name)
			if custom || grpTitle != "" {
				seasonTitles[sNum] = grpTitle
				premiered := strings.TrimSpace(grp.AirDate)
				// 没有自定义首播日时，采用组内已知的最早单集首播日。
				if custom && premiered == "" {
					for _, episode := range grp.Episodes {
						if aired := strings.TrimSpace(episode.AirDate); aired != "" && (premiered == "" || aired < premiered) {
							premiered = aired
						}
					}
				}
				seasonsMeta[sNum] = SeasonNFOData{SeasonNumber: sNum, Title: grpTitle,
					Plot: strings.TrimSpace(grp.Overview), Premiered: premiered, Year: parseYearPrefix(premiered)}
			}
			sort.SliceStable(grp.Episodes, func(i, j int) bool {
				a, b := grp.Episodes[i].Order, grp.Episodes[j].Order
				return a != nil && (b == nil || *a < *b)
			})
			for eIdx, e := range grp.Episodes {
				epNo := eIdx + 1
				if e.Order != nil && *e.Order >= 0 {
					epNo = *e.Order + 1
				}
				meta := tmdbEpMeta{e.Name, strings.TrimSpace(e.Overview), e.AirDate, e.Runtime, e.StillPath}
				key := fmt.Sprintf("%d:%d", sNum, epNo)
				if _, exists := epMap[key]; exists {
					return item, eps, nil, fmt.Errorf("%w：第 %d 季的组内集号 %d 重复", ErrEpisodeGroupUnavailable, sNum, epNo)
				}
				epMap[key] = meta
				if sNum > 0 {
					absCounter++
					absMap[absCounter] = tmdbGroupEpMeta{meta, sNum, grpTitle, epNo}
				}
			}
		}
		if len(epMap) == 0 {
			return item, eps, nil, fmt.Errorf("%w：没有可用分集", ErrEpisodeGroupUnavailable)
		}
		// 只有单季编号明显超出该组时才采用跨季绝对集号，避免多季里偶尔缺失的组内集被串到别季。
		// 自定义 JSON 的季号已明确声明，始终按配置匹配。
		regularSeasons := len(seasonsNeeded)
		if seasonsNeeded[0] {
			regularSeasons--
		}
		if !custom && regularSeasons == 1 && seasonsNeeded[1] && len(seenSeasons) > 1 {
			for _, ep := range eps {
				number := int(math.Round(ep.Episode))
				if ep.Season > 0 && absMap[number].GroupSeason > 0 {
					if _, direct := epMap[fmt.Sprintf("%d:%d", ep.Season, number)]; !direct {
						useAbsolute = true
						break
					}
				}
			}
		}
	}
	// 并行处理作品主视觉（海报、多张剧照与 ClearLogo）
	var tvArtWG sync.WaitGroup
	var tvPoster, tvLogo string
	var tvBackdrops []string
	if detail.PosterPath != "" {
		tvArtWG.Add(1)
		go func() {
			defer tvArtWG.Done()
			tvPoster = c.resolveArtwork(ctx, "w500", detail.PosterPath, saveLocalArtwork, forceOverwriteImages, item.DirPath, "poster")
		}()
	}
	tvArtWG.Add(1)
	go func() {
		defer tvArtWG.Done()
		tvBackdrops = c.resolveBackdrops(ctx, detail.BackdropPath, detail.Images.Backdrops, saveLocalArtwork, forceOverwriteImages, item.DirPath, "")
	}()
	if logoRemote := pickBestTMDBLogo(detail.Images.Logos, c.language); logoRemote != "" {
		tvArtWG.Add(1)
		go func() {
			defer tvArtWG.Done()
			tvLogo = c.resolveArtwork(ctx, "w500", logoRemote, saveLocalArtwork, forceOverwriteImages, item.DirPath, "clearlogo")
		}()
	}
	tvArtWG.Wait()
	if tvPoster != "" {
		item.PosterPath = tvPoster
	}
	if len(tvBackdrops) > 0 {
		item.BackdropPath = tvBackdrops[0]
		item.BackdropPaths = tvBackdrops
	}
	if tvLogo != "" {
		item.LogoPath = tvLogo
	}

	if !usedGroup && len(seasonsNeeded) > 0 {
		type seasonFetchResult struct {
			sNum     int
			name     string
			overview string
			airDate  string
			episodes []struct {
				EpisodeNumber int    `json:"episode_number"`
				Name          string `json:"name"`
				Overview      string `json:"overview"`
				AirDate       string `json:"air_date"`
				Runtime       int    `json:"runtime"`
				StillPath     string `json:"still_path"`
			}
			ok bool
		}
		seasonNums := make([]int, 0, len(seasonsNeeded))
		for sNum := range seasonsNeeded {
			seasonNums = append(seasonNums, sNum)
		}
		results := make([]seasonFetchResult, len(seasonNums))
		sem := make(chan struct{}, 4)
		var seasonWG sync.WaitGroup
		for idx, sNum := range seasonNums {
			seasonWG.Add(1)
			go func(i, sn int) {
				defer seasonWG.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				var seasonDetail struct {
					Name     string `json:"name"`
					Overview string `json:"overview"`
					AirDate  string `json:"air_date"`
					Episodes []struct {
						EpisodeNumber int    `json:"episode_number"`
						Name          string `json:"name"`
						Overview      string `json:"overview"`
						AirDate       string `json:"air_date"`
						Runtime       int    `json:"runtime"`
						StillPath     string `json:"still_path"`
					} `json:"episodes"`
				}
				if err := c.getJSON(ctx, fmt.Sprintf("/tv/%d/season/%d", tmdbID, sn), nil, &seasonDetail); err != nil {
					return
				}
				results[i] = seasonFetchResult{
					sNum:     sn,
					name:     seasonDetail.Name,
					overview: seasonDetail.Overview,
					airDate:  seasonDetail.AirDate,
					episodes: seasonDetail.Episodes,
					ok:       true,
				}
			}(idx, sNum)
		}
		seasonWG.Wait()

		for _, r := range results {
			if !r.ok {
				continue
			}
			sm := seasonsMeta[r.sNum]
			sm.SeasonNumber = r.sNum
			if r.name != "" {
				seasonTitles[r.sNum] = r.name
				sm.Title = strings.TrimSpace(r.name)
			}
			if strings.TrimSpace(r.overview) != "" {
				sm.Plot = strings.TrimSpace(r.overview)
			}
			if strings.TrimSpace(r.airDate) != "" {
				sm.Premiered = strings.TrimSpace(r.airDate)
				if yr := parseYearPrefix(r.airDate); yr > 0 {
					sm.Year = yr
				}
			}
			seasonsMeta[r.sNum] = sm
			for _, e := range r.episodes {
				key := fmt.Sprintf("%d:%d", r.sNum, e.EpisodeNumber)
				epMap[key] = tmdbEpMeta{
					Name:      e.Name,
					Overview:  strings.TrimSpace(e.Overview),
					AirDate:   e.AirDate,
					Runtime:   e.Runtime,
					StillPath: e.StillPath,
				}
			}
		}
	}

	type thumbJob struct {
		epIdx          int
		stillPath      string
		saveToMediaDir bool
		epDir          string
		epStem         string
	}
	var pendingThumbs []thumbJob

	for i := range eps {
		season := eps[i].Season
		if st, ok := seasonTitles[season]; ok {
			eps[i].SeasonTitle = st
		}
		epInt := int(math.Round(eps[i].Episode))
		endInt := int(math.Round(eps[i].EpisodeEnd))
		key := fmt.Sprintf("%d:%d", eps[i].Season, epInt)
		meta, ok := epMap[key]
		if useAbsolute && eps[i].Season > 0 {
			group, found := absMap[epInt]
			meta, ok = group.tmdbEpMeta, found
			if found {
				eps[i].Season = group.GroupSeason
				if group.GroupSeasonTitle != "" {
					eps[i].SeasonTitle = group.GroupSeasonTitle
				}
				eps[i].Episode = float64(group.GroupEpisode)
				if endInt > epInt {
					end, matched := absMap[endInt]
					if matched && end.GroupSeason == group.GroupSeason {
						eps[i].EpisodeEnd = float64(end.GroupEpisode)
					} else {
						eps[i].EpisodeEnd = 0
					}
				}
			}
		}
		if ok {
			// 多集单文件（如 S01E01-E02）：合并同季连续分集的标题、简介与总时长。
			if endInt > epInt {
				limit := endInt
				if limit > epInt+12 {
					limit = epInt + 12
				}
				var titles, overviews []string
				if t := strings.TrimSpace(meta.Name); t != "" {
					titles = append(titles, t)
				}
				if ov := strings.TrimSpace(meta.Overview); ov != "" {
					overviews = append(overviews, ov)
				}
				totalRuntime := meta.Runtime
				for n := epInt + 1; n <= limit; n++ {
					nextMeta, found := epMap[fmt.Sprintf("%d:%d", eps[i].Season, n)]
					if useAbsolute {
						next, matched := absMap[n]
						nextMeta, found = next.tmdbEpMeta, matched && next.GroupSeason == eps[i].Season
					}
					if !found {
						continue
					}
					if t := strings.TrimSpace(nextMeta.Name); t != "" && (len(titles) == 0 || titles[len(titles)-1] != t) {
						titles = append(titles, t)
					}
					if ov := strings.TrimSpace(nextMeta.Overview); ov != "" {
						overviews = append(overviews, ov)
					}
					if nextMeta.Runtime > 0 {
						totalRuntime += nextMeta.Runtime
					}
				}
				if len(titles) > 0 {
					meta.Name = strings.Join(titles, " / ")
				}
				if len(overviews) > 0 {
					meta.Overview = strings.Join(overviews, "\n\n")
				}
				meta.Runtime = totalRuntime
			}
			if meta.Name != "" {
				eps[i].EpisodeTitle = meta.Name
			}
			if meta.Overview != "" {
				eps[i].Overview = meta.Overview
			}
			if meta.AirDate != "" {
				eps[i].Aired = meta.AirDate
			}
			if meta.Runtime > 0 {
				eps[i].Runtime = fmt.Sprintf("%d 分钟", meta.Runtime)
			}
			// 剧集组变化后重用视频 ID，但上一组的 TMDB 剧照已经不对应本集。保留用户自己的本地剧照。
			if (usedGroup || item.EpisodeGroupID != "") && c.cacheDir != "" && filepath.Dir(eps[i].ThumbPath) == filepath.Join(c.cacheDir, "tmdb") {
				eps[i].ThumbPath = ""
			}
			if meta.StillPath != "" && (eps[i].ThumbPath == "" || forceOverwriteImages) {
				epDir := ""
				epStem := ""
				if saveLocalArtwork && eps[i].FilePath != "" {
					epDir = filepath.Dir(eps[i].FilePath)
					epStem = strings.TrimSuffix(filepath.Base(eps[i].FilePath), filepath.Ext(eps[i].FilePath)) + "-thumb"
				}
				pendingThumbs = append(pendingThumbs, thumbJob{
					epIdx:          i,
					stillPath:      meta.StillPath,
					saveToMediaDir: saveLocalArtwork && epDir != "" && epStem != "",
					epDir:          epDir,
					epStem:         epStem,
				})
			}
		}
	}
	// 并发解析/下载单集缩略图（开启预先下载图片时最多 6 并发，24 集番剧下载耗时降低约 4~5 倍）
	if len(pendingThumbs) > 0 {
		sem := make(chan struct{}, 6)
		var thumbWG sync.WaitGroup
		for _, job := range pendingThumbs {
			thumbWG.Add(1)
			go func(j thumbJob) {
				defer thumbWG.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				if localPath := c.resolveArtwork(ctx, "w500", j.stillPath, j.saveToMediaDir, forceOverwriteImages, j.epDir, j.epStem); localPath != "" {
					eps[j.epIdx].ThumbPath = localPath
				}
			}(job)
		}
		thumbWG.Wait()
	}
	return item, eps, seasonsMeta, nil
}

// tmdbCacheFileName 生成可逆的 TMDB 缓存文件名（<size>_<remoteFile>），便于首次访问或缓存清理后自动回源下载。
func tmdbCacheFileName(size, remotePath string) (string, bool) {
	cleanSize := strings.TrimSpace(size)
	cleanRemote := strings.TrimPrefix(strings.TrimSpace(remotePath), "/")
	if cleanSize != "" && cleanRemote != "" && !strings.ContainsAny(cleanRemote, `/\`) && !strings.Contains(cleanRemote, "..") {
		valid := true
		for _, r := range cleanSize {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
				valid = false
				break
			}
		}
		if valid {
			for _, r := range cleanRemote {
				if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_') {
					valid = false
					break
				}
			}
		}
		if valid {
			switch strings.ToLower(filepath.Ext(cleanRemote)) {
			case ".jpg", ".jpeg", ".png", ".webp", ".avif":
				return cleanSize + "_" + cleanRemote, true
			}
		}
	}
	ext := filepath.Ext(remotePath)
	if ext == "" {
		ext = ".jpg"
	}
	sum := sha1.Sum([]byte(size + ":" + remotePath))
	return hex.EncodeToString(sum[:12]) + ext, false
}

// resolveArtwork 决定刮削图像的存储方式：
// 开启本地元数据且启用「预先下载图像」（或强制覆盖图像）时，直接下载保存到作品目录（poster / fanart / <ep>-thumb）；
// 否则返回可逆的缓存路径（若强制覆盖则先清旧缓存），由本地流服务在首次浏览时按需懒加载。
func (c *Client) resolveArtwork(ctx context.Context, size, remotePath string, saveToMediaDir, forceOverwrite bool, mediaDir, stem string) string {
	if remotePath == "" {
		return ""
	}
	if saveToMediaDir && mediaDir != "" && stem != "" {
		ext := strings.ToLower(filepath.Ext(remotePath))
		switch ext {
		case ".jpg", ".jpeg", ".png", ".webp", ".avif":
		default:
			ext = ".jpg"
		}
		dst := filepath.Join(mediaDir, stem+ext)
		if c.downloadImageToFile(ctx, size, remotePath, dst, forceOverwrite) {
			return dst
		}
	}
	dst := c.downloadImage(ctx, size, remotePath)
	if forceOverwrite && dst != "" {
		_ = os.Remove(dst)
	}
	return dst
}

func (c *Client) downloadImageToFile(ctx context.Context, size, remotePath, dst string, forceOverwrite bool) bool {
	if !forceOverwrite {
		if info, err := os.Stat(dst); err == nil && info.Size() > 0 {
			return true
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false
	}
	if c.imgSem != nil {
		select {
		case c.imgSem <- struct{}{}:
			defer func() { <-c.imgSem }()
		case <-ctx.Done():
			return false
		}
	}
	if err := c.throttle(ctx); err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.imageBase+"/"+size+remotePath, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", model.UserAgent())
	resp, err := c.http.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	tmp := dst + ".anikino.tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return false
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return false
	}
	_ = f.Close()
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return false
	}
	return true
}

// downloadImage 解析 TMDB 图片的本地缓存路径：
// 对标准可逆路径采用懒加载策略，仅返回规范缓存路径而不阻塞刮削；首次访问或清理后由本地流服务自动回源下载并缓存。
func (c *Client) downloadImage(ctx context.Context, size, remotePath string) string {
	if c.cacheDir == "" || remotePath == "" {
		return ""
	}
	imgDir := filepath.Join(c.cacheDir, "tmdb")
	name, reversible := tmdbCacheFileName(size, remotePath)
	dst := filepath.Join(imgDir, name)
	if reversible {
		return dst
	}
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		return ""
	}
	if info, err := os.Stat(dst); err == nil && info.Size() > 0 {
		return dst
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.imageBase+"/"+size+remotePath, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", model.UserAgent())
	resp, err := c.http.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	tmp := dst + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return ""
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return ""
	}
	_ = f.Close()
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return ""
	}
	return dst
}

type tmdbLogoImage struct {
	FilePath    string  `json:"file_path"`
	ISO6391     string  `json:"iso_639_1"`
	VoteAverage float64 `json:"vote_average"`
	Width       int     `json:"width"`
}

func (c *Client) logoImageLanguages() string {
	base := strings.ToLower(strings.SplitN(strings.TrimSpace(c.language), "-", 2)[0])
	if base == "" || base == "zh" {
		return "zh,ja,en,null"
	}
	return base + ",zh,ja,en,null"
}

// resolveBackdrops 按最多背景图数量（默认 3）择优解析主背景图与额外背景图：
// 开启本地落盘时以 fanart.<ext>、fanart1.<ext>、fanart2.<ext> 统一写入作品目录；
// 懒加载模式下全部返回可逆的 tmdb 缓存路径供详情页 15 秒轮播。
func (c *Client) resolveBackdrops(
	ctx context.Context,
	primaryRemote string,
	candidates []tmdbLogoImage,
	saveToMediaDir, forceOverwrite bool,
	mediaDir, fileStem string,
) []string {
	remotes := pickBestTMDBBackdrops(primaryRemote, candidates, c.language, c.maxBackdrops)
	if len(remotes) == 0 {
		return nil
	}
	resolved := make([]string, len(remotes))
	if len(remotes) == 1 || (!saveToMediaDir && !forceOverwrite) {
		for idx, remote := range remotes {
			stem := "fanart"
			if idx > 0 {
				stem = fmt.Sprintf("fanart%d", idx)
			}
			stem = prefixedArtworkStem(fileStem, stem)
			resolved[idx] = c.resolveArtwork(ctx, "w1280", remote, saveToMediaDir, forceOverwrite, mediaDir, stem)
		}
	} else {
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		for idx, remote := range remotes {
			wg.Add(1)
			go func(i int, rem string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				stem := "fanart"
				if i > 0 {
					stem = fmt.Sprintf("fanart%d", i)
				}
				stem = prefixedArtworkStem(fileStem, stem)
				resolved[i] = c.resolveArtwork(ctx, "w1280", rem, saveToMediaDir, forceOverwrite, mediaDir, stem)
			}(idx, remote)
		}
		wg.Wait()
	}
	out := make([]string, 0, len(remotes))
	for _, p := range resolved {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// pickBestTMDBBackdrops 优先保留主背景图，其余按「无文字纯净剧照 > 首选语言 > 中文 > 日文 > 英文」与评分/分辨率择优并去重截断。
func pickBestTMDBBackdrops(primaryRemote string, backdrops []tmdbLogoImage, preferredLang string, limit int) []string {
	maxN := ClampMaxBackdrops(limit)
	seen := make(map[string]struct{}, maxN+1)
	out := make([]string, 0, maxN)
	push := func(fp string) {
		fp = strings.TrimSpace(fp)
		if fp == "" || len(out) >= maxN {
			return
		}
		if strings.EqualFold(filepath.Ext(fp), ".svg") {
			return
		}
		if _, ok := seen[fp]; ok {
			return
		}
		seen[fp] = struct{}{}
		out = append(out, fp)
	}

	if primaryRemote != "" {
		push(primaryRemote)
	}
	if len(out) >= maxN || len(backdrops) == 0 {
		return out
	}

	prefBase := strings.ToLower(strings.SplitN(strings.TrimSpace(preferredLang), "-", 2)[0])
	langRank := func(iso string) int {
		l := strings.ToLower(strings.TrimSpace(iso))
		if l == "" {
			return 0
		}
		if prefBase != "" && l == prefBase {
			return 1
		}
		switch l {
		case "zh":
			return 2
		case "ja":
			return 3
		case "en":
			return 4
		default:
			return 5
		}
	}

	sorted := make([]tmdbLogoImage, len(backdrops))
	copy(sorted, backdrops)
	sort.SliceStable(sorted, func(i, j int) bool {
		ri, rj := langRank(sorted[i].ISO6391), langRank(sorted[j].ISO6391)
		if ri != rj {
			return ri < rj
		}
		si := sorted[i].VoteAverage*100 + float64(sorted[i].Width)/1000.0
		sj := sorted[j].VoteAverage*100 + float64(sorted[j].Width)/1000.0
		return si > sj
	})

	for _, bd := range sorted {
		push(bd.FilePath)
		if len(out) >= maxN {
			break
		}
	}
	return out
}

// pickBestTMDBLogo 按「首选语言 > 中文 > 日文 > 英文 > 无语言」、PNG 透明图优先、评分与分辨率择优选取 ClearLogo。
func pickBestTMDBLogo(logos []tmdbLogoImage, preferredLang string) string {
	if len(logos) == 0 {
		return ""
	}
	prefBase := strings.ToLower(strings.SplitN(strings.TrimSpace(preferredLang), "-", 2)[0])
	langRank := func(iso string) int {
		l := strings.ToLower(strings.TrimSpace(iso))
		if prefBase != "" && l == prefBase {
			return 0
		}
		switch l {
		case "zh":
			return 1
		case "ja":
			return 2
		case "en":
			return 3
		case "":
			return 4
		default:
			return 5
		}
	}

	bestPath := ""
	bestRank := 99
	bestPNG := false
	bestScore := -1.0
	for _, lg := range logos {
		fp := strings.TrimSpace(lg.FilePath)
		if fp == "" {
			continue
		}
		ext := strings.ToLower(filepath.Ext(fp))
		if ext == ".svg" {
			// TMDB 部分矢量 logo 扩展名为 .svg，stream 仅缓存位图扩展名，跳过以免无法展示
			continue
		}
		rank := langRank(lg.ISO6391)
		isPNG := ext == ".png"
		score := lg.VoteAverage*100 + float64(lg.Width)/1000.0
		better := false
		if bestPath == "" || rank < bestRank {
			better = true
		} else if rank == bestRank {
			if isPNG && !bestPNG {
				better = true
			} else if isPNG == bestPNG && score > bestScore {
				better = true
			}
		}
		if better {
			bestPath = fp
			bestRank = rank
			bestPNG = isPNG
			bestScore = score
		}
	}
	return bestPath
}

func buildActors(cast []struct {
	Name        string `json:"name"`
	Character   string `json:"character"`
	ProfilePath string `json:"profile_path"`
}, imageBase string) []model.Actor {
	actors := make([]model.Actor, 0, 12)
	for _, c := range cast {
		if strings.TrimSpace(c.Name) == "" {
			continue
		}
		thumb := ""
		if c.ProfilePath != "" {
			thumb = imageBase + "/w185" + c.ProfilePath
		}
		actors = append(actors, model.Actor{
			Name:  c.Name,
			Role:  c.Character,
			Thumb: thumb,
			Type:  "Actor",
		})
		if len(actors) >= 16 {
			break
		}
	}
	return actors
}

type nfoExport struct {
	XMLName       xml.Name `xml:""`
	Title         string   `xml:"title"`
	OriginalTitle string   `xml:"originaltitle,omitempty"`
	Plot          string   `xml:"plot,omitempty"`
	Tagline       string   `xml:"tagline,omitempty"`
	Directors     []string `xml:"director,omitempty"`
	Rating        float64  `xml:"rating,omitempty"`
	Year          int      `xml:"year,omitempty"`
	Premiered     string   `xml:"premiered,omitempty"`
	Runtime       int      `xml:"runtime,omitempty"`
	TMDBID        int      `xml:"tmdbid,omitempty"`
	TMDBEGID      string   `xml:"tmdbegid,omitempty"`
	Genres        []string `xml:"genre,omitempty"`
}

// WriteLocalNFOWithStem 原子写入标准 Kodi / Emby / Jellyfin 作品元数据。
// 默认使用 movie.nfo 或 tvshow.nfo，平铺电影指定 fileStem 后使用 <fileStem>.nfo。
func WriteLocalNFOWithStem(item model.MediaItem, fileStem string) error {
	info, err := os.Stat(item.DirPath)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s 不是目录", item.DirPath)
	}
	fileName, rootTag := "movie.nfo", "movie"
	if item.MediaType == "series" {
		fileName, rootTag = "tvshow.nfo", "tvshow"
	}
	if stem := strings.TrimSpace(fileStem); stem != "" && item.MediaType != "series" {
		fileName = stem + ".nfo"
	}
	egID := ""
	if item.MediaType == "series" {
		// 目录文件由扫描器自动发现，避免把内部标记当作公开 TMDB ID 写给其他媒体软件。
		if item.EpisodeGroupID != model.LocalEpisodeGroupID {
			egID = strings.TrimSpace(item.EpisodeGroupID)
		}
	}
	doc := nfoExport{
		XMLName:       xml.Name{Local: rootTag},
		Title:         item.Title,
		OriginalTitle: item.OriginalTitle,
		Plot:          item.Plot,
		Tagline:       item.Tagline,
		// 共同执导的作品按标准 NFO 结构分别写入每位导演。
		Directors: strings.FieldsFunc(item.Director, func(r rune) bool { return r == '、' }),
		Rating:    item.Rating,
		Year:      item.Year,
		Premiered: item.Premiered,
		Runtime:   item.Runtime,
		TMDBID:    item.TMDBID,
		TMDBEGID:  egID,
		Genres:    item.Genres,
	}
	raw, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	content := append([]byte(xml.Header), raw...)
	tmp, err := os.CreateTemp(item.DirPath, ".anikino-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(content)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), filepath.Join(item.DirPath, fileName))
}

// SeasonNFOData 保存写入季目录 season.nfo 所需的季级元数据。
type SeasonNFOData struct {
	SeasonNumber int
	Title        string
	Plot         string
	Premiered    string
	Year         int
}

type seasonNFOExport struct {
	XMLName      xml.Name `xml:"season"`
	Title        string   `xml:"title,omitempty"`
	SeasonNumber int      `xml:"seasonnumber"`
	Plot         string   `xml:"plot,omitempty"`
	Year         int      `xml:"year,omitempty"`
	Premiered    string   `xml:"premiered,omitempty"`
}

// WriteSeasonNFOs 为剧集的每个独立季子目录写入标准 Kodi / Emby / Jellyfin 格式的 season.nfo。
// 视频直接平铺在剧集根目录或同一子目录混放多个季号时，跳过该目录避免冲突。
func WriteSeasonNFOs(item model.MediaItem, eps []model.EpisodeItem, seasonsMeta map[int]SeasonNFOData) error {
	if item.MediaType != "series" || strings.TrimSpace(item.DirPath) == "" || len(eps) == 0 {
		return nil
	}
	rootClean := filepath.Clean(item.DirPath)
	dirSeasons := make(map[string]map[int]string)
	for _, ep := range eps {
		if strings.TrimSpace(ep.FilePath) == "" {
			continue
		}
		epDir := filepath.Clean(filepath.Dir(ep.FilePath))
		if epDir == "" || epDir == "." || epDir == rootClean {
			continue
		}
		if dirSeasons[epDir] == nil {
			dirSeasons[epDir] = make(map[int]string)
		}
		if prev := dirSeasons[epDir][ep.Season]; prev == "" {
			dirSeasons[epDir][ep.Season] = strings.TrimSpace(ep.SeasonTitle)
		}
	}

	var firstErr error
	for dir, sMap := range dirSeasons {
		// 仅当该子目录唯一对应一个季号时写入 season.nfo
		if len(sMap) != 1 {
			continue
		}
		var sNum int
		var epSeasonTitle string
		for k, v := range sMap {
			sNum = k
			epSeasonTitle = v
		}
		var data SeasonNFOData
		if seasonsMeta != nil {
			data = seasonsMeta[sNum]
		}
		data.SeasonNumber = sNum
		if strings.TrimSpace(data.Title) == "" {
			if epSeasonTitle != "" {
				data.Title = epSeasonTitle
			} else if sNum == 0 {
				data.Title = "特别篇"
			} else {
				data.Title = fmt.Sprintf("第 %d 季", sNum)
			}
		}
		if err := writeSeasonNFOFile(dir, data); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func writeSeasonNFOFile(seasonDir string, data SeasonNFOData) error {
	info, err := os.Stat(seasonDir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s 不是目录", seasonDir)
	}
	doc := seasonNFOExport{
		Title:        strings.TrimSpace(data.Title),
		SeasonNumber: data.SeasonNumber,
		Plot:         strings.TrimSpace(data.Plot),
		Year:         data.Year,
		Premiered:    strings.TrimSpace(data.Premiered),
	}
	raw, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	content := append([]byte(xml.Header), raw...)
	tmp, err := os.CreateTemp(seasonDir, ".anikino-season-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(content)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), filepath.Join(seasonDir, "season.nfo"))
}

type episodeNFOExport struct {
	XMLName xml.Name `xml:"episodedetails"`
	Title   string   `xml:"title,omitempty"`
	Plot    string   `xml:"plot,omitempty"`
	Season  int      `xml:"season"`
	Episode string   `xml:"episode"`
	Aired   string   `xml:"aired,omitempty"`
	Runtime int      `xml:"runtime,omitempty"`
}

// WriteEpisodeNFOs 为剧集每个单集在同目录写入标准 Kodi / Emby / Jellyfin 格式的 <视频名>.nfo。
func WriteEpisodeNFOs(item model.MediaItem, eps []model.EpisodeItem) error {
	if item.MediaType != "series" || len(eps) == 0 {
		return nil
	}
	var firstErr error
	for _, ep := range eps {
		if strings.TrimSpace(ep.FilePath) == "" {
			continue
		}
		dir := filepath.Dir(ep.FilePath)
		base := strings.TrimSuffix(filepath.Base(ep.FilePath), filepath.Ext(ep.FilePath))
		if dir == "" || base == "" {
			continue
		}
		if err := writeEpisodeNFOFile(dir, base, ep); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func writeEpisodeNFOFile(dir, videoBase string, ep model.EpisodeItem) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s 不是目录", dir)
	}
	epStr := strconv.FormatFloat(ep.Episode, 'f', -1, 64)
	if math.Abs(ep.Episode-math.Round(ep.Episode)) < 1e-6 {
		epStr = strconv.Itoa(int(math.Round(ep.Episode)))
	}
	doc := episodeNFOExport{
		Title:   strings.TrimSpace(ep.EpisodeTitle),
		Plot:    strings.TrimSpace(ep.Overview),
		Season:  ep.Season,
		Episode: epStr,
		Aired:   strings.TrimSpace(ep.Aired),
		Runtime: parseLeadingInt(ep.Runtime),
	}
	raw, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	content := append([]byte(xml.Header), raw...)
	tmp, err := os.CreateTemp(dir, ".anikino-ep-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(content)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, videoBase+".nfo"))
}

func parseLeadingInt(raw string) int {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	num := ""
	for _, r := range s {
		if r >= '0' && r <= '9' {
			num += string(r)
		} else if num != "" {
			break
		}
	}
	if num == "" {
		return 0
	}
	v, _ := strconv.Atoi(num)
	return v
}

func parseYearPrefix(date string) int {
	if len(date) >= 4 {
		if y, err := strconv.Atoi(date[:4]); err == nil && y >= 1880 && y <= 2100 {
			return y
		}
	}
	return 0
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
