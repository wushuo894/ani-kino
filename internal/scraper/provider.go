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

// ScrapeOne 按优先级链式尝试各刮削源，首个命中即返回。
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
	var lastOut ScrapeOutcome
	for i, p := range e.providers {
		out := p.ScrapeOne(ctx, task)
		if out.Matched && out.Err == nil {
			return out
		}
		if i == 0 || out.Err == nil {
			lastOut = out
		}
	}
	return lastOut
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
