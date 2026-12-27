package scraper

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

// MetadataProvider 是所有在线元数据刮削源（TMDB / Bangumi / TVDB 等）的统一抽象接口。
type MetadataProvider interface {
	Name() string
	SearchMedia(ctx context.Context, query, mediaType string, year int) ([]model.TMDBSearchResult, error)
	ScrapeOne(ctx context.Context, task ScrapeTask) ScrapeOutcome
}

// Engine 封装多刮削源链式回退与可配置多线程批量调度。
type Engine struct {
	providers []MetadataProvider
	missMu    sync.Mutex
	misses    map[enrichmentKey]time.Time
}

// NewEngine 按优先级顺序创建刮削引擎（排在前面的刮削源优先匹配，未命中时自动回退后续源）。
func NewEngine(providers ...MetadataProvider) *Engine {
	list := make([]MetadataProvider, 0, len(providers))
	for _, p := range providers {
		if p != nil {
			list = append(list, p)
		}
	}
	return &Engine{providers: list}
}

// Providers 返回当前引擎按优先级排序的刮削源列表。
func (e *Engine) Providers() []MetadataProvider {
	return e.providers
}

// SearchMedia 按注册顺序在刮削源中搜索候选条目。
func (e *Engine) SearchMedia(ctx context.Context, query, mediaType string, year int) ([]model.TMDBSearchResult, error) {
	if len(e.providers) == 0 {
		return nil, errors.New("未注册任何元数据刮削源")
	}
	var lastErr error
	for _, p := range e.providers {
		res, err := p.SearchMedia(ctx, query, mediaType, year)
		if err != nil {
			lastErr = err
			continue
		}
		if len(res) > 0 {
			return res, nil
		}
	}
	return nil, lastErr
}

// SearchWithProvider 在指定 ID 的刮削源中搜索候选条目；providerID 为空时按默认优先级搜索。
func (e *Engine) SearchWithProvider(ctx context.Context, providerID, query, mediaType string, year int) ([]model.TMDBSearchResult, error) {
	if providerID == "" {
		return e.SearchMedia(ctx, query, mediaType, year)
	}
	for _, p := range e.providers {
		if p.Name() == providerID {
			return p.SearchMedia(ctx, query, mediaType, year)
		}
	}
	return nil, errors.New("指定的刮削源不可用或未启用")
}

// selectedEpisodeGroup 优先使用本次选择，普通刷新沿用作品已绑定的剧集组。
func (task ScrapeTask) selectedEpisodeGroup() string {
	if id := strings.TrimSpace(task.EpisodeGroupID); id != "" {
		return id
	}
	if !task.ClearEpisodeGroup {
		return strings.TrimSpace(task.Item.EpisodeGroupID)
	}
	return ""
}

// ScrapeOne 按优先级链式尝试各刮削源：首个命中确立主元数据，若存在缺失的高价值字段（如 ClearLogo、高清宽屏剧照、缺失分集图或简介），
// 自动向后续已启用的刮削源发起无损混合补全（只填空，不覆盖主源已有文字）。
func (e *Engine) ScrapeOne(ctx context.Context, task ScrapeTask) ScrapeOutcome {
	if len(e.providers) == 0 {
		return ScrapeOutcome{Item: task.Item, Episodes: task.Episodes, Err: errors.New("未注册任何元数据刮削源")}
	}
	// TMDB 剧集组决定分集编号，交给 TMDB 独立完成，避免其他源回退或补全时混入默认分季。
	if task.selectedEpisodeGroup() != "" {
		if task.HintProviderID != "" && task.HintProviderID != "tmdb" {
			return ScrapeOutcome{Item: task.Item, Episodes: task.Episodes, Err: errors.New("TMDB 剧集组需要使用 TMDB 刮削源")}
		}
		for _, p := range e.providers {
			if p.Name() == "tmdb" {
				return p.ScrapeOne(ctx, task)
			}
		}
		return ScrapeOutcome{Item: task.Item, Episodes: task.Episodes, Err: errors.New("当前媒体库未启用 TMDB，无法加载已选剧集组")}
	}
	if task.HintProviderID != "" {
		for _, p := range e.providers {
			if p.Name() == task.HintProviderID {
				return p.ScrapeOne(ctx, task)
			}
		}
		return ScrapeOutcome{Item: task.Item, Episodes: task.Episodes, Err: errors.New("指定的刮削源不可用或未启用")}
	}

	var (
		primary    ScrapeOutcome
		primaryIdx = -1
		lastOut    ScrapeOutcome
	)
	for i, p := range e.providers {
		out := p.ScrapeOne(ctx, task)
		if out.Matched && out.Err == nil {
			primary = out
			primaryIdx = i
			break
		}
		if i == 0 || out.Err == nil {
			lastOut = out
		}
	}
	if primaryIdx < 0 {
		return lastOut
	}

	// 若主源已完备或没有后续补全源，直接返回
	if primaryIdx >= len(e.providers)-1 {
		return primary
	}

	// 向后续刮削源无损补全缺失字段（如 ClearLogo / 宽屏剧照 / 缺失单集图与简介）
	enriched := primary
	mergedAny := false
	// 正常匹配仍遍历全部来源。自动补全只为核心缺口发起至多两次请求。
	const maxExtras = 2
	attempts := 0
	missing := missingMetadata(enriched, task.ImagesOnly)
	for i := primaryIdx + 1; i < len(e.providers); i++ {
		if ctx.Err() != nil || missing == 0 || attempts >= maxExtras {
			break
		}
		provider := e.providers[i]
		fields := missing & providerFields(provider.Name())
		if fields == 0 {
			continue
		}
		key := enrichmentKey{task.Item.ID, provider.Name(), fields, enriched.Item.TMDBID}
		cacheable := key.item != "" && !task.ForceOverwriteImages && !task.ForceOverwriteNFO && !task.LockResult
		if cacheable && e.recentMiss(key) {
			continue
		}
		attempts++
		subTask := task
		subTask.Item = enriched.Item
		subTask.Episodes = enriched.Episodes
		subTask.SkipNFO = true // 由主流程在补全后统一落盘，避免重复写盘
		if enriched.Item.Title != "" {
			subTask.CleanTitle = enriched.Item.Title
		}
		if enriched.Item.Year > 0 {
			subTask.HintYear = enriched.Item.Year
		}
		if enriched.Item.TMDBID > 0 {
			subTask.HintTMDBID = enriched.Item.TMDBID
		}
		extra := provider.ScrapeOne(ctx, subTask)
		if extra.Err != nil || ctx.Err() != nil {
			continue
		}
		if extra.Matched && mergeEnrichedOutcome(&enriched, extra) {
			mergedAny = true
			missing = missingMetadata(enriched, task.ImagesOnly)
			continue
		}
		// 仅缓存没有填补任何目标字段的正常响应，网络错误允许重试。
		if cacheable {
			e.rememberMiss(key)
		}
	}

	// 若补全产生了新字段且原本允许写 NFO，刷新一次本地 NFO
	if mergedAny && !task.SkipNFO && !task.ImagesOnly && enriched.Item.DirPath != "" && task.ForceOverwriteNFO {
		fileStem := ""
		if enriched.Item.MediaType != "series" {
			fileStem = task.FileStemPrefix
		}
		_ = WriteLocalNFOWithStem(enriched.Item, fileStem)
		if enriched.Item.MediaType == "series" {
			_ = WriteEpisodeNFOs(enriched.Item, enriched.Episodes)
		}
	}
	return enriched
}

// hasOnlyPosterFallbackBackdrop 判断当前背景图是否只是用竖版海报充数（如 Bangumi 无独立横版剧照）。
func hasOnlyPosterFallbackBackdrop(it model.MediaItem) bool {
	if it.BackdropPath == "" {
		return true
	}
	if it.PosterPath != "" && it.BackdropPath == it.PosterPath && len(it.BackdropPaths) <= 1 {
		return true
	}
	return false
}

type enrichmentFields uint8

const (
	needPoster enrichmentFields = 1 << iota
	needBackdrop
	needPlot
	needEpisodeTitle
	needEpisodeThumb
)

// missingMetadata 不因缺少导演、评分、Logo 或少量单集图而遍历来源。
// 图片刷新只考虑图片，普通扫描仅在整季都没有单集图时额外补图。
func missingMetadata(out ScrapeOutcome, imagesOnly bool) enrichmentFields {
	var fields enrichmentFields
	it := out.Item
	if it.PosterPath == "" {
		fields |= needPoster
	}
	if hasOnlyPosterFallbackBackdrop(it) {
		fields |= needBackdrop
	}
	if !imagesOnly && it.Plot == "" {
		fields |= needPlot
	}
	missingThumbs := 0
	for _, ep := range out.Episodes {
		if !imagesOnly && ep.EpisodeTitle == "" {
			fields |= needEpisodeTitle
		}
		if ep.ThumbPath == "" {
			missingThumbs++
		}
	}
	if missingThumbs > 0 && (imagesOnly || missingThumbs == len(out.Episodes)) {
		fields |= needEpisodeThumb
	}
	return fields
}

// providerFields 仅排除已知不提供目标字段的来源，未知插件保留补全机会。
func providerFields(name string) enrichmentFields {
	switch name {
	case "ani-kino-plugin-fanart":
		return needPoster | needBackdrop
	case "ani-kino-plugin-bangumi":
		return needPoster | needPlot | needEpisodeTitle
	case "ani-kino-plugin-mal":
		return needPoster | needBackdrop | needPlot | needEpisodeTitle
	default:
		return needPoster | needBackdrop | needPlot | needEpisodeTitle | needEpisodeThumb
	}
}

type enrichmentKey struct {
	item, provider string
	fields         enrichmentFields
	tmdbID         int
}

// recentMiss 同一引擎内短时跳过已尝试过的无效补全。
func (e *Engine) recentMiss(k enrichmentKey) bool {
	e.missMu.Lock()
	defer e.missMu.Unlock()
	return time.Now().Before(e.misses[k])
}

// rememberMiss 按批次限制内存，避免大媒体库积累无效记录。
func (e *Engine) rememberMiss(k enrichmentKey) {
	e.missMu.Lock()
	defer e.missMu.Unlock()
	if e.misses == nil || len(e.misses) >= 512 {
		e.misses = make(map[enrichmentKey]time.Time)
	}
	e.misses[k] = time.Now().Add(5 * time.Minute)
}

// mergeEnrichedOutcome 将次级刮削源的结果无损合并进主结果：严格只补空缺字段与更优独立剧照/Logo，不覆盖主源已有文字。
func mergeEnrichedOutcome(dst *ScrapeOutcome, extra ScrapeOutcome) bool {
	changed := false
	d := &dst.Item
	e := extra.Item

	if d.OriginalTitle == "" && e.OriginalTitle != "" {
		d.OriginalTitle = e.OriginalTitle
		changed = true
	}
	if d.Plot == "" && e.Plot != "" {
		d.Plot = e.Plot
		changed = true
	}
	if d.Rating <= 0 && e.Rating > 0 {
		d.Rating = e.Rating
		changed = true
	}
	if d.Year <= 0 && e.Year > 0 {
		d.Year = e.Year
		changed = true
	}
	if d.Premiered == "" && e.Premiered != "" {
		d.Premiered = e.Premiered
		changed = true
	}
	if d.Runtime <= 0 && e.Runtime > 0 {
		d.Runtime = e.Runtime
		changed = true
	}
	if len(d.Genres) == 0 && len(e.Genres) > 0 {
		d.Genres = e.Genres
		changed = true
	}
	if d.Collection == "" && e.Collection != "" {
		d.Collection = e.Collection
		changed = true
	}
	if d.Director == "" && e.Director != "" {
		d.Director = e.Director
		changed = true
	}
	if len(d.Actors) == 0 && len(e.Actors) > 0 {
		d.Actors = e.Actors
		changed = true
	}
	if d.TMDBID <= 0 && e.TMDBID > 0 {
		d.TMDBID = e.TMDBID
		changed = true
	}

	// 图片补全：海报、ClearLogo、以及独立横版剧照（替换仅海报兜底的背景图）
	if d.PosterPath == "" && e.PosterPath != "" {
		d.PosterPath = e.PosterPath
		changed = true
	}
	if d.LogoPath == "" && e.LogoPath != "" {
		d.LogoPath = e.LogoPath
		changed = true
	}
	extraHasRealBackdrop := e.BackdropPath != "" && (e.PosterPath == "" || e.BackdropPath != e.PosterPath)
	if hasOnlyPosterFallbackBackdrop(*d) && extraHasRealBackdrop {
		d.BackdropPath = e.BackdropPath
		if len(e.BackdropPaths) > 0 {
			d.BackdropPaths = e.BackdropPaths
		} else {
			d.BackdropPaths = []string{e.BackdropPath}
		}
		changed = true
	} else if len(e.BackdropPaths) > 0 && len(d.BackdropPaths) < len(e.BackdropPaths) {
		seen := make(map[string]struct{}, len(d.BackdropPaths))
		for _, p := range d.BackdropPaths {
			seen[p] = struct{}{}
		}
		for _, p := range e.BackdropPaths {
			if p == "" || (d.PosterPath != "" && p == d.PosterPath) {
				continue
			}
			if _, ok := seen[p]; !ok {
				d.BackdropPaths = append(d.BackdropPaths, p)
				seen[p] = struct{}{}
				changed = true
			}
		}
	}

	// 单集补全：按 ID 或 (Season, Episode) 对齐补全缺失的标题、简介、播出日期与单集封面
	if len(dst.Episodes) > 0 && len(extra.Episodes) > 0 {
		byID := make(map[string]model.EpisodeItem, len(extra.Episodes))
		for _, ep := range extra.Episodes {
			if ep.ID != "" {
				byID[ep.ID] = ep
			}
		}
		for i := range dst.Episodes {
			ee, ok := byID[dst.Episodes[i].ID]
			if !ok {
				continue
			}
			if dst.Episodes[i].EpisodeTitle == "" && ee.EpisodeTitle != "" {
				dst.Episodes[i].EpisodeTitle = ee.EpisodeTitle
				changed = true
			}
			if dst.Episodes[i].Overview == "" && ee.Overview != "" {
				dst.Episodes[i].Overview = ee.Overview
				changed = true
			}
			if dst.Episodes[i].Aired == "" && ee.Aired != "" {
				dst.Episodes[i].Aired = ee.Aired
				changed = true
			}
			if dst.Episodes[i].ThumbPath == "" && ee.ThumbPath != "" {
				dst.Episodes[i].ThumbPath = ee.ThumbPath
				changed = true
			}
		}
	}

	return changed
}

// ScrapeBatch 使用可配置并发线程数（1..16）并行刮削多个本地条目。
func (e *Engine) ScrapeBatch(ctx context.Context, tasks []ScrapeTask, threads int, onProgress func(done, total int, title string)) []ScrapeOutcome {
	return e.ScrapeBatchWithCallback(ctx, tasks, threads, nil, onProgress)
}

// ScrapeBatchWithCallback 在每部作品刮削完成时立即触发 onItemDone（用于实时渐进落库，便于刮削途中提前浏览与播放），随后回调 onProgress。
func (e *Engine) ScrapeBatchWithCallback(
	ctx context.Context,
	tasks []ScrapeTask,
	threads int,
	onItemDone func(taskIdx int, out ScrapeOutcome),
	onProgress func(done, total int, title string),
) []ScrapeOutcome {
	n := len(tasks)
	outcomes := make([]ScrapeOutcome, n)
	if n == 0 {
		return outcomes
	}
	workers := ClampThreads(threads)
	if workers > n {
		workers = n
	}

	jobs := make(chan int, n)
	for i := 0; i < n; i++ {
		jobs <- i
	}
	close(jobs)

	batchCtx, batchCancel := context.WithCancel(ctx)
	defer batchCancel()

	var doneCount atomic.Int32
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if batchCtx.Err() != nil {
					outcomes[idx] = ScrapeOutcome{Item: tasks[idx].Item, Episodes: tasks[idx].Episodes, Err: batchCtx.Err()}
					continue
				}
				out := e.ScrapeOne(batchCtx, tasks[idx])
				outcomes[idx] = out
				if errors.Is(out.Err, ErrInvalidAPIKey) {
					batchCancel()
				}
				if onItemDone != nil {
					onItemDone(idx, out)
				}
				cur := int(doneCount.Add(1))
				if onProgress != nil {
					onProgress(cur, n, out.Item.Title)
				}
			}
		}()
	}
	wg.Wait()
	return outcomes
}
