package scraper

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/netproxy"
)

// ApplyOptions 描述通用刮削结果落盘与图片下载运行参数（供所有刮削插件共享）。
type ApplyOptions struct {
	ProviderID     string
	Language       string
	CacheDir       string
	WriteNFO       bool
	DownloadImages bool
	MaxBackdrops   int
	RequestDelayMs int
}

// ScrapedActor 表示刮削插件返回的演职员/声优条目。
type ScrapedActor struct {
	Name  string `json:"name"`
	Role  string `json:"role,omitempty"`
	Thumb string `json:"thumb,omitempty"`
	Type  string `json:"type,omitempty"` // Actor | Director | Voice 等，留空默认 Actor
}

// ScrapedSeason 表示刮削插件返回的季级元数据。
type ScrapedSeason struct {
	Season    int    `json:"season"`
	Title     string `json:"title,omitempty"`
	Plot      string `json:"plot,omitempty"`
	Premiered string `json:"premiered,omitempty"`
	Year      int    `json:"year,omitempty"`
}

// ScrapedEpisode 表示刮削插件返回的单集元数据。
type ScrapedEpisode struct {
	Season      int     `json:"season"`
	Episode     float64 `json:"episode"`
	Title       string  `json:"title,omitempty"`
	Overview    string  `json:"overview,omitempty"`
	Aired       string  `json:"aired,omitempty"`
	Runtime     string  `json:"runtime,omitempty"`
	ThumbURL    string  `json:"thumbUrl,omitempty"`
	SeasonTitle string  `json:"seasonTitle,omitempty"`
}

// ScrapedDetail 是所有刮削插件 getDetail() 返回的标准化元数据协议结构。
type ScrapedDetail struct {
	ExternalID    string            `json:"externalId,omitempty"`
	TMDBID        int               `json:"tmdbId,omitempty"`
	MediaType     string            `json:"mediaType,omitempty"` // movie | series
	Title         string            `json:"title"`
	OriginalTitle string            `json:"originalTitle,omitempty"`
	Plot          string            `json:"plot,omitempty"`
	Tagline       string            `json:"tagline,omitempty"`
	Rating        float64           `json:"rating,omitempty"`
	Year          int               `json:"year,omitempty"`
	Premiered     string            `json:"premiered,omitempty"`
	Runtime       int               `json:"runtime,omitempty"`
	Genres        []string          `json:"genres,omitempty"`
	Collection    string            `json:"collection,omitempty"`
	Director      string            `json:"director,omitempty"`
	Actors        []ScrapedActor    `json:"actors,omitempty"`
	PosterURL     string            `json:"posterUrl,omitempty"`
	BackdropURLs  []string          `json:"backdropUrls,omitempty"`
	LogoURL       string            `json:"logoUrl,omitempty"`
	ImageHeaders  map[string]string `json:"imageHeaders,omitempty"` // 可选图片防盗链头（UA 始终由宿主强制锁定）
	Seasons       []ScrapedSeason   `json:"seasons,omitempty"`
	Episodes      []ScrapedEpisode  `json:"episodes,omitempty"`
}

var genericImageSem = make(chan struct{}, 8)

// ApplyScrapedMetadata 将通用刮削结果（来自刮削插件）合入 MediaItem / EpisodeItem，
// 统一执行图片下载（作品目录或本地缓存）以及 Kodi/Emby 兼容 NFO 写入。
func ApplyScrapedMetadata(ctx context.Context, opts ApplyOptions, task ScrapeTask, detail ScrapedDetail) ScrapeOutcome {
	item := task.Item
	eps := make([]model.EpisodeItem, len(task.Episodes))
	copy(eps, task.Episodes)

	if strings.TrimSpace(detail.Title) == "" && strings.TrimSpace(detail.PosterURL) == "" && len(detail.BackdropURLs) == 0 {
		return ScrapeOutcome{Item: item, Episodes: eps, Matched: false}
	}

	mediaType := strings.ToLower(strings.TrimSpace(detail.MediaType))
	if task.ForceType != "" {
		mediaType = strings.ToLower(strings.TrimSpace(task.ForceType))
	}
	if mediaType != "movie" && mediaType != "series" {
		if item.MediaType == "movie" || item.MediaType == "series" {
			mediaType = item.MediaType
		} else if len(eps) > 1 {
			mediaType = "series"
		} else {
			mediaType = "movie"
		}
	}

	// 1. 合入文字元数据（ImagesOnly 模式保留原有文字信息，仅更新图像）
	if !task.ImagesOnly {
		item.MediaType = mediaType
		if t := strings.TrimSpace(detail.Title); t != "" {
			item.Title = t
		}
		if ot := strings.TrimSpace(detail.OriginalTitle); ot != "" {
			item.OriginalTitle = ot
		}
		if p := strings.TrimSpace(detail.Plot); p != "" {
			item.Plot = p
		}
		if tagline := strings.TrimSpace(detail.Tagline); tagline != "" {
			item.Tagline = tagline
		}
		if detail.Rating > 0 {
			item.Rating = math.Round(detail.Rating*10) / 10
		}
		if detail.Year > 0 {
			item.Year = detail.Year
		} else if yr := parseYearPrefix(detail.Premiered); yr > 0 {
			item.Year = yr
		}
		if pr := strings.TrimSpace(detail.Premiered); pr != "" {
			item.Premiered = pr
		}
		if detail.Runtime > 0 {
			item.Runtime = detail.Runtime
		}
		if len(detail.Genres) > 0 {
			cleaned := make([]string, 0, len(detail.Genres))
			for _, g := range detail.Genres {
				if s := strings.TrimSpace(g); s != "" {
					cleaned = append(cleaned, s)
				}
			}
			if len(cleaned) > 0 {
				item.Genres = cleaned
			}
		}
		if col := strings.TrimSpace(detail.Collection); col != "" {
			item.Collection = col
		}
		if dir := strings.TrimSpace(detail.Director); dir != "" {
			item.Director = dir
		}
		if detail.TMDBID > 0 {
			item.TMDBID = detail.TMDBID
		}
		if opts.ProviderID == "ani-kino-plugin-bangumi" || strings.Contains(strings.ToLower(opts.ProviderID), "bangumi") {
			if bgmID := parsePositiveInt(detail.ExternalID); bgmID > 0 {
				item.BangumiID = bgmID
			}
		}
		if len(detail.Actors) > 0 {
			actors := make([]model.Actor, 0, len(detail.Actors))
			for _, a := range detail.Actors {
				name := strings.TrimSpace(a.Name)
				if name == "" {
					continue
				}
				actorType := strings.TrimSpace(a.Type)
				if actorType == "" {
					actorType = "Actor"
				}
				actors = append(actors, model.Actor{
					Name:  name,
					Role:  strings.TrimSpace(a.Role),
					Thumb: strings.TrimSpace(a.Thumb),
					Type:  actorType,
				})
				if len(actors) >= 20 {
					break
				}
			}
			if len(actors) > 0 {
				item.Actors = actors
			}
		}
	}

	// 2. 统一图片下载（作品目录落盘或本地缓存，走全局代理与防盗链头，严禁自定义 UA）
	saveLocalArtwork := !task.SkipArtwork && item.DirPath != "" &&
		((opts.WriteNFO && opts.DownloadImages) || task.ForceOverwriteImages)
	fileStem := ""
	if mediaType != "series" {
		fileStem = strings.TrimSpace(task.FileStemPrefix)
	}

	httpClient := &http.Client{
		Transport: netproxy.SharedTransport(false),
		Timeout:   20 * time.Second,
	}
	providerTag := sanitizeProviderDir(opts.ProviderID)

	if posterURL := strings.TrimSpace(detail.PosterURL); posterURL != "" {
		if p := resolveGenericArtwork(ctx, httpClient, opts.CacheDir, providerTag, posterURL, detail.ImageHeaders, saveLocalArtwork, task.ForceOverwriteImages, item.DirPath, prefixedArtworkStem(fileStem, "poster")); p != "" {
			item.PosterPath = p
		}
	}
	if logoURL := strings.TrimSpace(detail.LogoURL); logoURL != "" {
		if p := resolveGenericArtwork(ctx, httpClient, opts.CacheDir, providerTag, logoURL, detail.ImageHeaders, saveLocalArtwork, task.ForceOverwriteImages, item.DirPath, prefixedArtworkStem(fileStem, "clearlogo")); p != "" {
			item.LogoPath = p
		}
	}

	maxBD := ClampMaxBackdrops(opts.MaxBackdrops)
	if len(detail.BackdropURLs) > 0 {
		limit := len(detail.BackdropURLs)
		if limit > maxBD {
			limit = maxBD
		}
		bdPaths := make([]string, limit)
		var wg sync.WaitGroup
		for i := 0; i < limit; i++ {
			rawURL := strings.TrimSpace(detail.BackdropURLs[i])
			if rawURL == "" {
				continue
			}
			wg.Add(1)
			go func(idx int, u string) {
				defer wg.Done()
				stem := "fanart"
				if idx > 0 {
					stem = fmt.Sprintf("fanart%d", idx)
				}
				stem = prefixedArtworkStem(fileStem, stem)
				bdPaths[idx] = resolveGenericArtwork(ctx, httpClient, opts.CacheDir, providerTag, u, detail.ImageHeaders, saveLocalArtwork, task.ForceOverwriteImages, item.DirPath, stem)
			}(i, rawURL)
		}
		wg.Wait()
		resolved := make([]string, 0, limit)
		for _, p := range bdPaths {
			if p != "" {
				resolved = append(resolved, p)
			}
		}
		if len(resolved) > 0 {
			item.BackdropPath = resolved[0]
			item.BackdropPaths = resolved
		}
	}

	// 3. 合入分季与分集元数据
	seasonsMeta := make(map[int]SeasonNFOData, len(detail.Seasons))
	for _, s := range detail.Seasons {
		seasonsMeta[s.Season] = SeasonNFOData{
			SeasonNumber: s.Season,
			Title:        strings.TrimSpace(s.Title),
			Plot:         strings.TrimSpace(s.Plot),
			Premiered:    strings.TrimSpace(s.Premiered),
			Year:         s.Year,
		}
	}

	if mediaType == "series" && len(detail.Episodes) > 0 && len(eps) > 0 {
		bySeasonEp := make(map[string]ScrapedEpisode, len(detail.Episodes))
		byEpOnly := make(map[int]ScrapedEpisode, len(detail.Episodes))
		for _, de := range detail.Episodes {
			epKey := fmt.Sprintf("%d:%.2f", de.Season, de.Episode)
			bySeasonEp[epKey] = de
			if de.Season <= 1 {
				epInt := int(math.Round(de.Episode))
				if _, exists := byEpOnly[epInt]; !exists && math.Abs(de.Episode-float64(epInt)) < 1e-6 {
					byEpOnly[epInt] = de
				}
			}
		}

		var epWg sync.WaitGroup
		for i := range eps {
			key := fmt.Sprintf("%d:%.2f", eps[i].Season, eps[i].Episode)
			matched, ok := bySeasonEp[key]
			if !ok {
				epInt := int(math.Round(eps[i].Episode))
				if math.Abs(eps[i].Episode-float64(epInt)) < 1e-6 {
					matched, ok = byEpOnly[epInt]
				}
			}
			if !ok {
				continue
			}
			if !task.ImagesOnly {
				mergedTitle := strings.TrimSpace(matched.Title)
				mergedOverview := strings.TrimSpace(matched.Overview)
				epStart := int(math.Round(eps[i].Episode))
				if epEnd := int(math.Round(eps[i].EpisodeEnd)); epEnd > epStart {
					limit := epEnd
					if limit > epStart+12 {
						limit = epStart + 12
					}
					var titles, overviews []string
					if mergedTitle != "" {
						titles = append(titles, mergedTitle)
					}
					if mergedOverview != "" {
						overviews = append(overviews, mergedOverview)
					}
					for n := epStart + 1; n <= limit; n++ {
						nextKey := fmt.Sprintf("%d:%.2f", eps[i].Season, float64(n))
						nextEp, found := bySeasonEp[nextKey]
						if !found {
							nextEp, found = byEpOnly[n]
						}
						if !found {
							continue
						}
						if t := strings.TrimSpace(nextEp.Title); t != "" && (len(titles) == 0 || titles[len(titles)-1] != t) {
							titles = append(titles, t)
						}
						if ov := strings.TrimSpace(nextEp.Overview); ov != "" {
							overviews = append(overviews, ov)
						}
					}
					if len(titles) > 0 {
						mergedTitle = strings.Join(titles, " / ")
					}
					if len(overviews) > 0 {
						mergedOverview = strings.Join(overviews, "\n\n")
					}
				}
				if mergedTitle != "" {
					eps[i].EpisodeTitle = mergedTitle
				}
				if mergedOverview != "" {
					eps[i].Overview = mergedOverview
				}
				if aired := strings.TrimSpace(matched.Aired); aired != "" {
					eps[i].Aired = aired
				}
				if rt := strings.TrimSpace(matched.Runtime); rt != "" {
					eps[i].Runtime = rt
				}
				if st := strings.TrimSpace(matched.SeasonTitle); st != "" {
					eps[i].SeasonTitle = st
				} else if sm, hasSeason := seasonsMeta[eps[i].Season]; hasSeason && sm.Title != "" {
					eps[i].SeasonTitle = sm.Title
				}
			}
			if thumbURL := strings.TrimSpace(matched.ThumbURL); thumbURL != "" {
				epIdx := i
				epDir := filepath.Dir(eps[epIdx].FilePath)
				epBase := strings.TrimSuffix(filepath.Base(eps[epIdx].FilePath), filepath.Ext(eps[epIdx].FilePath))
				epWg.Add(1)
				go func(idx int, u, dir, base string) {
					defer epWg.Done()
					stem := ""
					if base != "" {
						stem = base + "-thumb"
					}
					if p := resolveGenericArtwork(ctx, httpClient, opts.CacheDir, providerTag, u, detail.ImageHeaders, saveLocalArtwork && dir != "" && stem != "", task.ForceOverwriteImages, dir, stem); p != "" {
						eps[idx].ThumbPath = p
					}
				}(epIdx, thumbURL, epDir, epBase)
			}
		}
		epWg.Wait()
	}

	if len(eps) > item.TotalEpisodes {
		item.TotalEpisodes = len(eps)
	}
	if task.LockResult {
		item.ScrapeStatus = "manual"
		item.MetadataLocked = true
	} else {
		item.ScrapeStatus = "scraped"
	}
	item.LastScrapedAt = time.Now().Unix()

	// 4. 统一写入标准 Kodi / Emby 兼容 NFO 文件
	shouldWriteNFO := !task.SkipNFO && !task.ImagesOnly && item.DirPath != "" && (opts.WriteNFO || task.ForceOverwriteNFO)
	if shouldWriteNFO {
		_ = WriteLocalNFOWithStem(item, fileStem)
		if mediaType == "series" {
			_ = WriteSeasonNFOs(item, eps, seasonsMeta)
			_ = WriteEpisodeNFOs(item, eps)
		}
	}

	return ScrapeOutcome{
		Item:     item,
		Episodes: eps,
		Matched:  true,
	}
}

func sanitizeProviderDir(id string) string {
	s := strings.TrimSpace(strings.ToLower(id))
	if s == "" {
		return "plugin"
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func inferImageExt(rawURL, contentType string) string {
	if u, err := url.Parse(rawURL); err == nil {
		ext := strings.ToLower(filepath.Ext(u.Path))
		switch ext {
		case ".jpg", ".jpeg", ".png", ".webp", ".avif":
			return ext
		}
	}
	ct := strings.ToLower(strings.TrimSpace(contentType))
	switch {
	case strings.Contains(ct, "png"):
		return ".png"
	case strings.Contains(ct, "webp"):
		return ".webp"
	case strings.Contains(ct, "avif"):
		return ".avif"
	default:
		return ".jpg"
	}
}

func resolveGenericArtwork(
	ctx context.Context,
	client *http.Client,
	cacheDir, providerTag, rawURL string,
	headers map[string]string,
	saveToMediaDir, forceOverwrite bool,
	mediaDir, stem string,
) string {
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return ""
	}
	ext := inferImageExt(rawURL, "")
	if saveToMediaDir && mediaDir != "" && stem != "" {
		dst := filepath.Join(mediaDir, stem+ext)
		if downloadGenericImage(ctx, client, rawURL, headers, dst, forceOverwrite) {
			return dst
		}
	}
	if cacheDir == "" {
		return ""
	}
	sum := sha1.Sum([]byte(rawURL))
	cacheSubDir := filepath.Join(cacheDir, "scraper", providerTag)
	dst := filepath.Join(cacheSubDir, hex.EncodeToString(sum[:])+ext)
	if downloadGenericImage(ctx, client, rawURL, headers, dst, forceOverwrite) {
		return dst
	}
	return ""
}

func downloadGenericImage(ctx context.Context, client *http.Client, rawURL string, headers map[string]string, dst string, forceOverwrite bool) bool {
	if !forceOverwrite {
		if info, err := os.Stat(dst); err == nil && info.Size() > 0 {
			return true
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false
	}
	select {
	case genericImageSem <- struct{}{}:
		defer func() { <-genericImageSem }()
	case <-ctx.Done():
		return false
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return false
	}
	for k, v := range headers {
		key := strings.TrimSpace(k)
		if key == "" || strings.EqualFold(key, "User-Agent") {
			continue
		}
		req.Header.Set(key, v)
	}
	// 严格锁定宿主 User-Agent
	req.Header.Set("User-Agent", model.UserAgent())

	resp, err := client.Do(req)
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
	// 单张海报/剧照上限 16 MiB 防御恶意超大响应
	if _, err := io.Copy(f, io.LimitReader(resp.Body, 16<<20)); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return false
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return false
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return false
	}
	return true
}

func parsePositiveInt(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}
