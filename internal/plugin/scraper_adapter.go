package plugin

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/scraper"
)

const scraperVMPoolSize = 3

// ScraperAdapter 将 type=="scraper" 的 JS 插件适配为可并发复用的刮削器底座。
// 内置上限 3 个懒加载 goja VM 池：启动零开销，批量多线程刮削时避免单 VM 串行锁瓶颈，同时天然控制远端并发防 429。
type ScraperAdapter struct {
	manifest  model.PluginManifest
	pluginDir string
	getConfig func() map[string]string

	poolMu  sync.Mutex
	pool    chan *Runtime
	created int
}

// NewScraperAdapter 创建懒加载刮削插件适配器。
func NewScraperAdapter(manifest model.PluginManifest, pluginDir string, getConfig func() map[string]string) *ScraperAdapter {
	return &ScraperAdapter{
		manifest:  manifest,
		pluginDir: pluginDir,
		getConfig: getConfig,
		pool:      make(chan *Runtime, scraperVMPoolSize),
	}
}

// ID 返回插件唯一标识。
func (a *ScraperAdapter) ID() string {
	return a.manifest.ID
}

// Bind 绑定当前播放源与全局刮削运行参数，返回标准的 scraper.MetadataProvider。
func (a *ScraperAdapter) Bind(opts scraper.ApplyOptions) scraper.MetadataProvider {
	opts.ProviderID = a.manifest.ID
	return &boundScraperProvider{
		adapter: a,
		opts:    opts,
	}
}

func (a *ScraperAdapter) acquireRuntime(ctx context.Context) (*Runtime, error) {
	// 优先复用池中空闲实例
	select {
	case rt := <-a.pool:
		return rt, nil
	default:
	}

	// 若尚未达到池上限，按需懒创建新实例
	a.poolMu.Lock()
	if a.created < scraperVMPoolSize {
		a.created++
		a.poolMu.Unlock()
		rt, err := NewRuntime(a.manifest, a.pluginDir, nil)
		if err != nil {
			a.poolMu.Lock()
			a.created--
			a.poolMu.Unlock()
			return nil, err
		}
		return rt, nil
	}
	a.poolMu.Unlock()

	// 池满时阻塞等待空闲实例或上下文取消
	select {
	case rt := <-a.pool:
		return rt, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (a *ScraperAdapter) releaseRuntime(rt *Runtime) {
	if rt == nil {
		return
	}
	select {
	case a.pool <- rt:
	default:
	}
}

func (a *ScraperAdapter) currentConfig() map[string]string {
	if a.getConfig != nil {
		return a.getConfig()
	}
	return map[string]string{}
}

type boundScraperProvider struct {
	adapter *ScraperAdapter
	opts    scraper.ApplyOptions
}

func (p *boundScraperProvider) Name() string {
	return p.adapter.manifest.ID
}

type pluginSearchItem struct {
	ExternalID    string  `json:"externalId"`
	TMDBID        int     `json:"tmdbId,omitempty"`
	MediaType     string  `json:"mediaType"`
	Title         string  `json:"title"`
	OriginalTitle string  `json:"originalTitle"`
	Year          int     `json:"year"`
	Premiered     string  `json:"premiered"`
	Overview      string  `json:"overview"`
	Rating        float64 `json:"rating"`
	PosterURL     string  `json:"posterUrl"`
}

func (p *boundScraperProvider) SearchMedia(ctx context.Context, query, mediaType string, year int) ([]model.TMDBSearchResult, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return []model.TMDBSearchResult{}, nil
	}
	rt, err := p.adapter.acquireRuntime(ctx)
	if err != nil {
		return nil, err
	}
	defer p.adapter.releaseRuntime(rt)

	if !rt.HasFunction("search") {
		return nil, errors.New("刮削插件未实现 search 方法")
	}

	req := map[string]any{
		"query":     q,
		"mediaType": strings.ToLower(strings.TrimSpace(mediaType)),
		"year":      year,
		"language":  p.opts.Language,
		"proxyUrl":  "", // 兼容旧插件请求字段。网络请求遵循宿主代理规则。
		"config":    p.adapter.currentConfig(),
	}
	var raw []pluginSearchItem
	if err := rt.Call(ctx, "search", &raw, req); err != nil {
		return nil, err
	}
	out := make([]model.TMDBSearchResult, 0, len(raw))
	for _, r := range raw {
		extID := strings.TrimSpace(r.ExternalID)
		if extID == "" && r.TMDBID > 0 {
			extID = strconv.Itoa(r.TMDBID)
		}
		if extID == "" || strings.TrimSpace(r.Title) == "" {
			continue
		}
		mt := strings.ToLower(strings.TrimSpace(r.MediaType))
		if mt != "movie" && mt != "series" {
			if strings.EqualFold(mediaType, "movie") {
				mt = "movie"
			} else {
				mt = "series"
			}
		}
		out = append(out, model.TMDBSearchResult{
			ProviderID:    p.adapter.manifest.ID,
			ExternalID:    extID,
			TMDBID:        r.TMDBID,
			MediaType:     mt,
			Title:         strings.TrimSpace(r.Title),
			OriginalTitle: strings.TrimSpace(r.OriginalTitle),
			Year:          r.Year,
			Premiered:     strings.TrimSpace(r.Premiered),
			Overview:      strings.TrimSpace(r.Overview),
			Rating:        math.Round(r.Rating*10) / 10,
			PosterURL:     strings.TrimSpace(r.PosterURL),
		})
		if len(out) >= 12 {
			break
		}
	}
	return out, nil
}

func (p *boundScraperProvider) ScrapeOne(ctx context.Context, task scraper.ScrapeTask) scraper.ScrapeOutcome {
	extID := strings.TrimSpace(task.HintExternalID)
	mediaType := strings.ToLower(strings.TrimSpace(task.ForceType))
	if mediaType == "" {
		mediaType = strings.ToLower(strings.TrimSpace(task.Item.MediaType))
	}

	// 自动刮削未指定 externalId 时，先调用 search 取最佳匹配
	if extID == "" {
		query := strings.TrimSpace(task.CleanTitle)
		if query == "" {
			query = strings.TrimSpace(task.Item.Title)
		}
		if query == "" {
			return scraper.ScrapeOutcome{Item: task.Item, Episodes: task.Episodes}
		}
		cands, err := p.SearchMedia(ctx, query, mediaType, task.HintYear)
		if err != nil {
			return scraper.ScrapeOutcome{Item: task.Item, Episodes: task.Episodes, Err: err}
		}
		if len(cands) == 0 {
			return scraper.ScrapeOutcome{Item: task.Item, Episodes: task.Episodes, Matched: false}
		}
		extID = cands[0].ExternalID
		if mediaType == "" {
			mediaType = cands[0].MediaType
		}
	}

	rt, err := p.adapter.acquireRuntime(ctx)
	if err != nil {
		return scraper.ScrapeOutcome{Item: task.Item, Episodes: task.Episodes, Err: err}
	}
	defer p.adapter.releaseRuntime(rt)

	if !rt.HasFunction("getDetail") {
		return scraper.ScrapeOutcome{Item: task.Item, Episodes: task.Episodes, Err: errors.New("刮削插件未实现 getDetail 方法")}
	}

	epHints := make([]map[string]any, 0, len(task.Episodes))
	for _, ep := range task.Episodes {
		epHints = append(epHints, map[string]any{
			"season":   ep.Season,
			"episode":  ep.Episode,
			"fileName": ep.FileName,
		})
	}
	req := map[string]any{
		"externalId": extID,
		"mediaType":  mediaType,
		"language":   p.opts.Language,
		"proxyUrl":   "", // 兼容旧插件请求字段。
		"cleanTitle": task.CleanTitle,
		"hintYear":   task.HintYear,
		"episodes":   epHints,
		"config":     p.adapter.currentConfig(),
	}

	var detail scraper.ScrapedDetail
	if err := rt.Call(ctx, "getDetail", &detail, req); err != nil {
		return scraper.ScrapeOutcome{Item: task.Item, Episodes: task.Episodes, Err: err}
	}
	return scraper.ApplyScrapedMetadata(ctx, p.opts, task, detail)
}
