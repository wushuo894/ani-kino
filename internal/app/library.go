package app

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/wushuo894/ani-kino/internal/model"
)

// isRemoteHistorySource 判断是否从服务端获取历史。
func isRemoteHistorySource(t string) bool {
	return t == model.SourceEmby || t == model.SourceJellyfin || t == model.SourcePlex
}

// isRemoteFavoriteSource 判断是否支持服务端收藏。
func isRemoteFavoriteSource(t string) bool {
	return t == model.SourceEmby || t == model.SourceJellyfin
}

func (a *App) hasRemoteFavorite(t string) bool {
	if isRemoteFavoriteSource(t) {
		return true
	}
	if a.registry != nil {
		_, ok := a.registry.AsFavorite(t)
		return ok
	}
	return false
}

// pluginShelfFavorites checks that a plugin can both query and update the same remote favorites.
func (a *App) pluginShelfFavorites(sourceType string) bool {
	if a.registry == nil {
		return false
	}
	provider, err := a.registry.Get(sourceType)
	if err != nil {
		return false
	}
	checker, ok := provider.(interface{ HasCapability(string) bool })
	return ok && checker.HasCapability("shelfFilters") && checker.HasCapability("favorite")
}

// applyLocalFavorites 为使用本地收藏存储的播放源（Plex / ANI-RSS 等）回填收藏标记。
func (a *App) applyLocalFavorites(items []model.MediaItem) {
	groups := make(map[string][]int)
	for i, item := range items {
		groups[item.SourceID] = append(groups[item.SourceID], i)
	}
	for sourceID, indexes := range groups {
		ids := make([]string, 0, len(indexes))
		for _, i := range indexes {
			ids = append(ids, items[i].ID)
		}
		favorites, err := a.store.FindFavoriteIDs(sourceID, ids)
		if err != nil {
			continue
		}
		for _, i := range indexes {
			items[i].Favorite = favorites[items[i].ID]
		}
	}
}

// SearchIndexedPage 返回各索引源的搜索页，筛选作品后保留原始分页游标。
func (a *App) SearchIndexedPage(ctx context.Context, sourceID, keyword, actor string, start int, includeHiddenShelves bool) (model.MediaShelfPage, error) {
	out := model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}
	filter := model.ShelfFilter{Keyword: strings.TrimSpace(keyword), Actor: strings.TrimSpace(actor)}
	if start < 0 || filter == (model.ShelfFilter{}) {
		return out, nil
	}
	sources, err := a.store.ListSourcesContext(ctx)
	if err != nil {
		return out, err
	}
	for _, src := range a.filterVisibleSources(sources) {
		if sourceID != "" && src.ID != sourceID || !isLocalIndexedSource(src.Type) && !(filter.Actor != "" && isRemoteFavoriteSource(src.Type)) {
			continue
		}
		page, err := a.queryShelfPage(ctx, src.ID, "", "updated", false, start, filter, "")
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if err != nil {
			continue
		}
		if a.isSourceVisible(src) {
			out.Items = append(out.Items, page.Items...)
			out.Total += page.Total
			if page.NextStart > 0 {
				out.NextStart = start + 50
			}
		}
	}
	if !includeHiddenShelves {
		cfg, _ := a.store.GetSettings()
		out.Items = filterShelfEntriesContext(ctx, a, out.Items, excludedShelvesBySource(cfg.SearchHiddenShelves, sourceID), func(item model.MediaItem) model.MediaItem { return item }, true)
	}
	return out, ctx.Err()
}

// RefreshBrowseFavoritesPage 按来源发布收藏分页快照，并返回本页的最终游标。
func (a *App) RefreshBrowseFavoritesPage(sourceID string, start int, keyword string, revision int) (model.MediaShelfPage, error) {
	return a.listBrowseFavoritesPage(sourceID, start, keyword, func(page model.MediaShelfPage) {
		a.publishBrowseUpdate(model.BrowseUpdate{Revision: revision, Favorites: &page})
	})
}

// listBrowseFavoritesPage 合并同一页的各源结果，部分失败时保留成功来源的数据。
func (a *App) listBrowseFavoritesPage(sourceID string, start int, keyword string, publish func(model.MediaShelfPage)) (model.MediaShelfPage, error) {
	sources, err := a.store.ListSources()
	if err != nil {
		return model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}, err
	}
	sources = slices.DeleteFunc(sources, func(src model.MediaSource) bool {
		return !a.isSourceVisible(src) || (sourceID != "" && src.ID != sourceID)
	})
	filter := model.ShelfFilter{Favorite: true, Keyword: strings.TrimSpace(keyword)}
	type favoriteResult struct {
		page model.MediaShelfPage
		err  error
	}
	collect := func(results []favoriteResult) (model.MediaShelfPage, error) {
		out := model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}
		visible, err := a.visibleBrowseSources()
		if err != nil {
			return out, err
		}
		var firstErr error
		var succeeded bool
		for i, result := range results {
			if !visible[sources[i].ID] {
				continue
			}
			if result.err != nil {
				if firstErr == nil {
					firstErr = result.err
				}
				continue
			}
			page := result.page
			if page.Items == nil {
				continue
			}
			succeeded = true
			out.Items = append(out.Items, page.Items...)
			out.Total += page.Total
			if page.NextStart > 0 {
				out.NextStart = start + 50
			}
		}
		if !succeeded && firstErr != nil {
			return out, firstErr
		}
		return out, nil
	}
	var update func([]favoriteResult)
	if publish != nil {
		update = func(results []favoriteResult) {
			page, err := collect(results)
			if err == nil && len(page.Items) > 0 {
				publish(page)
			}
		}
	}
	results := collectBrowseSources(sources, func(src model.MediaSource) favoriteResult {
		if isRemoteFavoriteSource(src.Type) || isLocalIndexedSource(src.Type) {
			page, err := a.queryShelfPageDefault(src.ID, "", "updated", false, start, filter)
			return favoriteResult{page, err}
		}
		page, err := a.listRecordedFavoritePage(src, start, filter.Keyword)
		if a.pluginShelfFavorites(src.Type) {
			// 保留旧版本的本机收藏，同时分页读取插件的服务端收藏。
			remote, remoteErr := a.queryShelfPageDefault(src.ID, "", "updated", false, start, filter)
			if remoteErr == nil {
				page.Items = append(page.Items, remote.Items...)
				page.Total += remote.Total
				page.NextStart = max(page.NextStart, remote.NextStart)
				err = nil
			}
		}
		return favoriteResult{page, err}
	}, update)
	return collect(results)
}

// listRecordedFavoritePage 从本机收藏记录取一批 ID，只读取这些作品的元数据。
func (a *App) listRecordedFavoritePage(src model.MediaSource, start int, keyword string) (model.MediaShelfPage, error) {
	out := model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}
	ids, total, err := a.store.ListFavoriteIDsPage(src.ID, start, 50)
	if err != nil {
		return out, err
	}
	out.Total = total
	if start+len(ids) < total {
		out.NextStart = start + len(ids)
	}
	if len(ids) == 0 {
		return out, nil
	}
	resolved := make([]*model.MediaItem, len(ids))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	lowerKeyword := strings.ToLower(keyword)
	for i, id := range ids {
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			item, err := a.GetWorkSummary(src.ID, id)
			if err != nil || item.ID == "" {
				return
			}
			if lowerKeyword != "" && !strings.Contains(strings.ToLower(item.Title+" "+item.OriginalTitle), lowerKeyword) {
				return
			}
			item.Favorite = true
			resolved[i] = &item
		}()
	}
	wg.Wait()
	for _, item := range resolved {
		if item != nil {
			out.Items = append(out.Items, *item)
		}
	}
	return out, nil
}
