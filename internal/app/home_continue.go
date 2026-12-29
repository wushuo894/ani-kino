package app

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/egoist/mygo"
	"github.com/wushuo894/ani-kino/internal/model"
)

// homeContinueUpdatedEvent 发布已经就绪的首页续播列表，前端按刷新编号丢弃迟到结果。
var homeContinueUpdatedEvent = mygo.NewEvent[model.HomeContinueUpdate]("home-continue-updated")

// RefreshHomeContinueWatching 逐源推送首页续播，并返回用于下一次刷新的每源候选记录。
func (a *App) RefreshHomeContinueWatching(revision int, cached []model.ContinueWatchingItem, cachedExcluded []string) ([]model.ContinueWatchingItem, error) {
	const limit = 24
	return a.aggregateHomeContinueWatching(limit, cached, cachedExcluded, func(items []model.ContinueWatchingItem) {
		a.winMu.RLock()
		window := a.mainWin
		a.winMu.RUnlock()
		if window != nil {
			_ = homeContinueUpdatedEvent.Emit(window, model.HomeContinueUpdate{
				Revision: revision, Items: items,
			})
		}
	})
}

// aggregateHomeContinueWatching 保留各源候选，成功响应替换旧记录，失败时保留同一显隐配置下的缓存。
func (a *App) aggregateHomeContinueWatching(limit int, cached []model.ContinueWatchingItem, cachedExcluded []string, publish func([]model.ContinueWatchingItem)) ([]model.ContinueWatchingItem, error) {
	cfg, err := a.store.GetSettings()
	if err != nil {
		return nil, err
	}
	rawSources, err := a.store.ListSources()
	if err != nil {
		return nil, err
	}
	sources := a.filterVisibleSources(rawSources)
	excluded := excludedShelvesBySource(cfg.ContinueHiddenShelves, "")
	queryLimit := limit
	if len(excluded) != 0 {
		queryLimit = max(limit, min(limit, 50)*4)
	}
	bySource := make(map[string][]model.ContinueWatchingItem, len(sources))
	if slices.Equal(slices.Compact(slices.Sorted(slices.Values(cfg.ContinueHiddenShelves))),
		slices.Compact(slices.Sorted(slices.Values(cachedExcluded)))) {
		for _, record := range cached {
			id := record.Item.SourceID
			if len(bySource[id]) < limit {
				bySource[id] = append(bySource[id], record)
			}
		}
	}

	type sourceResult struct {
		id    string
		items []model.ContinueWatchingItem
	}
	results := make(chan sourceResult, len(sources))
	for _, src := range sources {
		seed := bySource[src.ID]
		go func() {
			items := a.homeContinueSourceItems(src, queryLimit, seed)
			if shelves := excluded[src.ID]; len(shelves) > 0 {
				items = a.filterPlaybackShelves(items, map[string]map[string]bool{src.ID: shelves})
			}
			results <- sourceResult{src.ID, items[:min(len(items), limit)]}
		}()
	}

	// 每次都按来源和时间重建排序，避免并发返回顺序改变同时间记录的相对位置。
	collect := func() []model.ContinueWatchingItem {
		latest, _ := a.store.ListSources()
		visible := make(map[string]bool, len(latest))
		for _, src := range latest {
			visible[src.ID] = a.isSourceVisible(src)
		}
		items := make([]model.ContinueWatchingItem, 0)
		for _, src := range sources {
			if visible[src.ID] {
				items = append(items, bySource[src.ID]...)
			}
		}
		sort.SliceStable(items, func(i, j int) bool { return items[i].UpdatedAt > items[j].UpdatedAt })
		return items
	}
	for range sources {
		result := <-results
		bySource[result.id] = result.items
		if publish != nil {
			publish(collect())
		}
	}
	return collect(), nil
}

// homeContinueSourceItems 读取单源续播，远端失败时优先保留该源的快照及本机待补传进度。
func (a *App) homeContinueSourceItems(src model.MediaSource, limit int, cached []model.ContinueWatchingItem) []model.ContinueWatchingItem {
	items, err := a.store.ListContinueWatchingForSource(src.ID, limit)
	if err != nil {
		items = slices.Clone(cached)
	}
	for i := range items {
		a.hydrateHistoryItemMedia(&items[i].Item)
	}
	if a.registry != nil {
		if provider, ok := a.registry.AsHistory(src.Type); ok {
			remote, _, err := readHistoryWithSourceLine(a, src, 10*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.ContinueWatchingItem, error) {
				return provider.ListContinueWatching(ctx, candidate, limit)
			})
			if err == nil {
				items = slices.Clone(remote)
				for i := range items {
					items[i].Item.SourceID = src.ID
				}
			} else if len(cached) > 0 {
				items = slices.Clone(cached)
			}
		}
	}
	items = a.withPendingPlayback(items, src.ID, limit, true)
	// 保持首页每个来源的同一作品只占一张续播卡片。
	seen := make(map[string]bool, len(items))
	return slices.DeleteFunc(items, func(record model.ContinueWatchingItem) bool {
		id := record.Item.ID
		if seen[id] {
			return true
		}
		seen[id] = true
		return false
	})
}
