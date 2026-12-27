package scraper

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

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

// ScrapeOne 按优先级链式尝试各刮削源：首个命中确立主元数据，若存在缺失的高价值字段（如 ClearLogo、高清宽屏剧照、缺失分集图或简介），
// 自动向后续已启用的刮削源发起无损混合补全（只填空，不覆盖主源已有文字）。
func (e *Engine) ScrapeOne(ctx context.Context, task ScrapeTask) ScrapeOutcome {
	if len(e.providers) == 0 {
		return ScrapeOutcome{Item: task.Item, Episodes: task.Episodes, Err: errors.New("未注册任何元数据刮削源")}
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
	if primaryIdx >= len(e.providers)-1 || !needsMetadataEnrichment(primary) {
		return primary
	}

	// 向后续刮削源无损补全缺失字段（如 ClearLogo / 宽屏剧照 / 缺失单集图与简介）
	enriched := primary
	mergedAny := false
	for i := primaryIdx + 1; i < len(e.providers); i++ {
		if ctx.Err() != nil || !needsMetadataEnrichment(enriched) {
			break
		}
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
		extra := e.providers[i].ScrapeOne(ctx, subTask)
		if !extra.Matched || extra.Err != nil {
			continue
		}
		if mergeEnrichedOutcome(&enriched, extra) {
			mergedAny = true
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

func needsMetadataEnrichment(out ScrapeOutcome) bool {
	it := out.Item
	if it.LogoPath == "" || it.PosterPath == "" || hasOnlyPosterFallbackBackdrop(it) {
		return true
	}
	if it.Plot == "" || it.Director == "" || len(it.Actors) == 0 || len(it.Genres) == 0 || it.Rating <= 0 {
		return true
	}
	for _, ep := range out.Episodes {
		if ep.EpisodeTitle == "" || ep.ThumbPath == "" {
			return true
		}
	}
	return false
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
