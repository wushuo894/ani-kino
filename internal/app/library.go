package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/scraper"
	"github.com/wushuo894/ani-kino/internal/source"
	"log"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
)

func isRemoteHistorySource(t string) bool {
	return t == model.SourceEmby || t == model.SourceJellyfin || t == model.SourcePlex
}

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
	sources, err := a.store.ListSources()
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

// ListBrowseFavoritesPage 只读取可按收藏筛选的播放源的当前页。
func (a *App) ListBrowseFavoritesPage(sourceID string, start int, keyword string) (model.MediaShelfPage, error) {
	return a.listBrowseFavoritesPage(sourceID, start, keyword, nil)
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

// ListAnimeSchedule 返回首页「今日更新 / 追番时间表」（聚合 ANI-RSS 在追番剧按周一至周日分组）。
func (a *App) ListAnimeSchedule(sourceID string) ([]model.ScheduleDay, error) {
	var targets []model.MediaSource
	if sourceID != "" {
		src, err := a.store.GetSource(sourceID)
		if err != nil || src == nil || src.Type != model.SourceAniRSS || !a.isSourceVisible(*src) {
			return []model.ScheduleDay{}, nil
		}
		targets = append(targets, *src)
	} else {
		rawSources, err := a.store.ListSources()
		if err != nil {
			return []model.ScheduleDay{}, nil
		}
		for _, s := range a.filterVisibleSources(rawSources) {
			if s.Type == model.SourceAniRSS {
				targets = append(targets, s)
			}
		}
	}
	if len(targets) == 0 {
		return []model.ScheduleDay{}, nil
	}

	now := time.Now()
	if len(targets) == 1 {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		days, err := a.anirss.ListSchedule(ctx, targets[0], now)
		if err != nil || len(days) == 0 {
			return []model.ScheduleDay{}, nil
		}
		return days, nil
	}

	// 多个 ANI-RSS 实例限并发查询，按原来源顺序合并各星期结果。
	results := make([][]model.ScheduleDay, len(targets))
	var requests errgroup.Group
	requests.SetLimit(4)
	for i, src := range targets {
		requests.Go(func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			if days, err := a.anirss.ListSchedule(ctx, src, now); err == nil {
				results[i] = days
			}
			return nil
		})
	}
	_ = requests.Wait()
	visible, _ := a.visibleBrowseSources()
	var merged []model.ScheduleDay
	for i, days := range results {
		if len(days) == 0 || !visible[targets[i].ID] {
			continue
		}
		if len(merged) == 0 {
			merged = days
			continue
		}
		for i := range merged {
			if i < len(days) {
				merged[i].Items = append(merged[i].Items, days[i].Items...)
			}
		}
	}
	if merged == nil {
		return []model.ScheduleDay{}, nil
	}
	return merged, nil
}

// ListAniRSSHomeHero 独立补齐公开 ANI-RSS 播放源的首页轮播剧照。
func (a *App) ListAniRSSHomeHero(sourceID string) ([]model.MediaItem, error) {
	const limit = 8
	all, err := a.store.ListSources()
	if err != nil {
		return nil, err
	}
	targets := make([]model.MediaSource, 0)
	for _, src := range all {
		if !src.Hidden && src.Type == model.SourceAniRSS && (sourceID == "" || src.ID == sourceID) {
			targets = append(targets, src)
		}
	}
	// The aggregate banner uses at most eight ANI-RSS artwork candidates in total.
	targets = targets[:min(len(targets), limit)]
	batches := make([][]model.MediaItem, len(targets))
	var jobs sync.WaitGroup
	for i, src := range targets {
		quota := limit / len(targets)
		if i < limit%len(targets) {
			quota++
		}
		jobs.Go(func() {
			batches[i], _, _ = readWithinSourceLineBudget(context.Background(), a, src, 8*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.MediaItem, error) {
				return a.anirss.ListHomeHero(ctx, candidate, quota)
			})
		})
	}
	jobs.Wait()
	items := make([]model.MediaItem, 0, limit)
	for i, batch := range batches {
		if current, err := a.store.GetSource(targets[i].ID); err == nil && current != nil && !current.Hidden {
			items = append(items, batch...)
		}
	}
	return items, nil
}

// ListHomeShelvesBySource 按播放源返回结果，区分刷新失败和成功返回空列表。
func (a *App) ListHomeShelvesBySource(sourceID string) ([]model.HomeShelfSourceResult, error) {
	if sourceID != "" {
		src, err := a.store.GetSource(sourceID)
		if errors.Is(err, sql.ErrNoRows) {
			return []model.HomeShelfSourceResult{}, nil
		}
		if err != nil {
			return nil, err
		}
		if src == nil || !a.isSourceVisible(*src) {
			return []model.HomeShelfSourceResult{}, nil
		}
		shelves, err := a.loadSourceHomeShelves(*src, 20*time.Second)
		return []model.HomeShelfSourceResult{{SourceID: src.ID, Shelves: shelves, Unavailable: err != nil}}, err
	}

	rawSources, err := a.store.ListSources()
	if err != nil {
		return nil, err
	}
	sources := a.filterVisibleSources(rawSources)
	results := make([]model.HomeShelfSourceResult, len(sources))
	var wg sync.WaitGroup
	for i, src := range sources {
		load := func() {
			shelves, err := a.loadSourceHomeShelves(src, 15*time.Second)
			results[i] = model.HomeShelfSourceResult{
				SourceID: src.ID, Shelves: shelves, Unavailable: err != nil,
			}
		}
		if _, remote := a.registry.AsShelf(src.Type); remote {
			wg.Go(load)
		} else {
			load()
		}
	}
	wg.Wait()
	return results, nil
}

// RefreshSourceHomeShelves 在 Emby/Jellyfin 的权限和计数查询完成前先发布海报。
func (a *App) RefreshSourceHomeShelves(sourceID string, revision int) (model.HomeShelfSourceResult, error) {
	result := model.HomeShelfSourceResult{SourceID: sourceID}
	src, err := a.store.GetSource(sourceID)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	if src == nil || !a.isSourceVisible(*src) {
		return result, nil
	}
	provider, _ := a.registry.AsShelf(src.Type)
	progressive, ok := provider.(interface {
		ListHomeShelvesWithPreview(context.Context, model.MediaSource, func([]model.MediaShelf)) ([]model.MediaShelf, error)
	})
	if !ok {
		result.Shelves, err = a.loadSourceHomeShelves(*src, 20*time.Second)
		return result, err
	}
	result.Shelves, _, err = requestWithSourceLine(a, *src, 20*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.MediaShelf, error) {
		return progressive.ListHomeShelvesWithPreview(ctx, candidate, func(shelves []model.MediaShelf) {
			current, err := a.store.GetSource(sourceID)
			if err == nil && current != nil && a.isSourceVisible(*current) {
				preview := model.HomeShelfSourceResult{SourceID: sourceID, Shelves: shelves}
				a.publishBrowseUpdate(model.BrowseUpdate{Revision: revision, HomeShelves: &preview})
			}
		})
	})
	current, sourceErr := a.store.GetSource(sourceID)
	if sourceErr != nil || current == nil || !a.isSourceVisible(*current) {
		result.Shelves = nil
	}
	return result, err
}

// loadSourceHomeShelves 复用远程货架和本地索引的查询逻辑，查询失败时由首页保留旧结果。
func (a *App) loadSourceHomeShelves(src model.MediaSource, timeout time.Duration) ([]model.MediaShelf, error) {
	if provider, ok := a.registry.AsShelf(src.Type); ok {
		shelves, _, err := requestWithSourceLine(a, src, timeout, provider.ListHomeShelves)
		if err != nil {
			log.Printf("[AniKino][Library] ListHomeShelves(%s/%s) 失败：%v", src.Type, src.Name, err)
		}
		return shelves, err
	}
	shelves := make([]model.MediaShelf, 0, len(src.LocalPaths)+1)
	if !isLocalIndexedSource(src.Type) {
		return shelves, nil
	}

	loadShelf := func(key, title string) error {
		id := fmt.Sprintf("local-dir:%s:%s", src.ID, key)
		page, err := a.store.QueryLocalShelf(src, id, "updated", false, 0, 24, model.ShelfFilter{})
		if err != nil {
			return err
		}
		if len(page.Items) > 0 {
			shelf := a.buildLocalDirShelf(id, src.ID, title, page.Items)
			shelf.TotalCount = page.Total
			shelf.SourceType = src.Type
			shelves = append(shelves, shelf)
		}
		return nil
	}
	if len(src.LocalPaths) == 0 {
		err := loadShelf("all", src.Name)
		return shelves, err
	}
	for index, root := range src.LocalPaths {
		title := filepath.Base(filepath.Clean(root))
		if title == "" || title == "." || title == string(filepath.Separator) {
			title = src.Name
		}
		if err := loadShelf(strconv.Itoa(index), title); err != nil {
			return nil, err
		}
	}
	if err := loadShelf("other", src.Name); err != nil {
		return nil, err
	}
	return shelves, nil
}

// buildLocalDirShelf 构造本地目录货架：仅对实际展示的前 24 部作品执行 hydrateItemURLs（避免对整库几千部做多余的 os.Stat）。
func (a *App) buildLocalDirShelf(id, sourceID, title string, items []model.MediaItem) model.MediaShelf {
	allMovies := true
	for _, it := range items {
		if it.MediaType != model.MediaMovie {
			allMovies = false
			break
		}
	}
	preview := items
	if len(preview) > 24 {
		preview = preview[:24]
	}
	hydrated := make([]model.MediaItem, len(preview))
	copy(hydrated, preview)
	cover := ""
	for i := range hydrated {
		a.hydrateItemURLs(&hydrated[i])
		if cover == "" {
			if hydrated[i].BackdropURL != "" {
				cover = hydrated[i].BackdropURL
			} else if hydrated[i].PosterURL != "" {
				cover = hydrated[i].PosterURL
			}
		}
	}
	collection := "tvshows"
	if allMovies {
		collection = "movies"
	}
	return model.MediaShelf{
		ID:         id,
		SourceID:   sourceID,
		Title:      title,
		CoverURL:   cover,
		Collection: collection,
		CanScan:    true,
		TotalCount: len(items),
		Items:      hydrated,
	}
}

// matchLocalRootIndex 返回 itemDir 归属的最佳（最长前缀）根目录索引，未命中返回 -1。
func matchLocalRootIndex(itemDir string, roots []string) int {
	if _, _, relItem, ok := mediafs.ParseRemotePath(itemDir); ok {
		bestIdx := -1
		bestLen := -1
		for i, r := range roots {
			cleanRoot := mediafs.CleanRemoteRelPath(r)
			matched := cleanRoot == "/" || relItem == cleanRoot || strings.HasPrefix(relItem, cleanRoot+"/")
			if matched && len(cleanRoot) > bestLen {
				bestLen = len(cleanRoot)
				bestIdx = i
			}
		}
		return bestIdx
	}
	cleanItem := filepath.Clean(strings.TrimSpace(itemDir))
	if cleanItem == "" || cleanItem == "." {
		return -1
	}
	sep := string(filepath.Separator)
	bestIdx := -1
	bestLen := -1
	for i, r := range roots {
		cleanRoot := filepath.Clean(strings.TrimSpace(r))
		if cleanRoot == "" || cleanRoot == "." {
			continue
		}
		if cleanItem == cleanRoot || strings.HasPrefix(cleanItem, cleanRoot+sep) {
			if len(cleanRoot) > bestLen {
				bestLen = len(cleanRoot)
				bestIdx = i
			}
		}
	}
	return bestIdx
}

// queryShelfPageDefault 只接受播放源可以在分页前执行的筛选和排序。
func (a *App) queryShelfPageDefault(sourceID, shelfID, sortKey string, ascending bool, start int, filter model.ShelfFilter) (model.MediaShelfPage, error) {
	return a.queryShelfPage(context.Background(), sourceID, shelfID, sortKey, ascending, start, filter, "")
}

// QueryShelfBrowsePage 将插件游标绑定到当前页面的浏览会话。
func (a *App) QueryShelfBrowsePage(ctx context.Context, sourceID, shelfID, sortKey string, ascending bool, start int, filter model.ShelfFilter, session string) (model.MediaShelfPage, error) {
	return a.queryShelfPage(ctx, sourceID, shelfID, sortKey, ascending, start, filter, session)
}

func (a *App) queryShelfPage(ctx context.Context, sourceID, shelfID, sortKey string, ascending bool, start int, filter model.ShelfFilter, session string) (model.MediaShelfPage, error) {
	if err := ctx.Err(); err != nil {
		return model.MediaShelfPage{}, err
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return model.MediaShelfPage{}, err
	}
	if src == nil || !a.isSourceVisible(*src) || start < 0 {
		return model.MediaShelfPage{}, errors.New("当前媒体库无法分页加载")
	}
	if isRemoteFavoriteSource(src.Type) {
		page, _, err := requestWithSourceLineContext(ctx, a, *src, 20*time.Second, func(ctx context.Context, candidate model.MediaSource) (model.MediaShelfPage, error) {
			return a.emby.QueryShelfPage(ctx, candidate, shelfID, sortKey, ascending, start, filter)
		})
		return page, err
	}
	if isLocalIndexedSource(src.Type) {
		page, err := a.store.QueryLocalShelfContext(ctx, *src, shelfID, sortKey, ascending, start, 50, filter)
		for i := range page.Items {
			a.hydrateItemURLs(&page.Items[i])
		}
		return page, err
	}
	if sortKey == "updated" && filter == (model.ShelfFilter{Keyword: filter.Keyword}) {
		switch src.Type {
		case model.SourceAniRSS:
			page, _, err := requestWithSourceLineContext(ctx, a, *src, 20*time.Second, func(ctx context.Context, candidate model.MediaSource) (model.MediaShelfPage, error) {
				return a.anirss.QueryShelfPage(ctx, candidate, shelfID, filter.Keyword, ascending, start, 50, false)
			})
			a.applyLocalFavorites(page.Items)
			return page, err
		case model.SourcePlex:
			page, _, err := requestWithSourceLineContext(ctx, a, *src, 20*time.Second, func(ctx context.Context, candidate model.MediaSource) (model.MediaShelfPage, error) {
				return a.plex.QueryShelfPage(ctx, candidate, shelfID, ascending, start, filter.Keyword)
			})
			a.applyLocalFavorites(page.Items)
			return page, err
		}
	}
	// 夸克的普通列表和飞牛的关键词列表均使用远端文件页游标。
	if session != "" && sortKey == "updated" && filter == (model.ShelfFilter{Keyword: filter.Keyword}) &&
		(src.Type == "quark" || src.Type == "fnos" && filter.Keyword != "") {
		if provider, err := a.registry.Get(src.Type); err == nil {
			if adapter, ok := provider.(interface {
				HasCapability(string) bool
				QueryShelfBrowsePage(context.Context, model.MediaSource, string, bool, int, model.ShelfFilter, string) (model.MediaShelfPage, error)
			}); ok && adapter.HasCapability("shelfKeyword") {
				page, _, err := requestWithSourceLineContext(ctx, a, *src, 20*time.Second, func(ctx context.Context, candidate model.MediaSource) (model.MediaShelfPage, error) {
					return adapter.QueryShelfBrowsePage(ctx, candidate, shelfID, ascending, start, filter, session)
				})
				return page, err
			}
		}
	}
	if sortKey == "updated" && filter != (model.ShelfFilter{}) {
		if provider, err := a.registry.Get(src.Type); err == nil {
			if adapter, ok := provider.(interface {
				HasCapability(string) bool
				QueryShelfPage(context.Context, model.MediaSource, string, bool, int, model.ShelfFilter) (model.MediaShelfPage, error)
			}); ok && (adapter.HasCapability("shelfFilters") ||
				adapter.HasCapability("shelfKeyword") && filter == (model.ShelfFilter{Keyword: filter.Keyword})) {
				page, _, err := requestWithSourceLineContext(ctx, a, *src, 20*time.Second, func(ctx context.Context, candidate model.MediaSource) (model.MediaShelfPage, error) {
					return adapter.QueryShelfPage(ctx, candidate, shelfID, ascending, start, filter)
				})
				return page, err
			}
		}
	}
	if sortKey != "updated" || filter != (model.ShelfFilter{}) {
		return model.MediaShelfPage{}, errors.New("当前媒体库不支持此筛选或排序")
	}
	if provider, err := a.registry.Get(src.Type); err == nil {
		if adapter, ok := provider.(interface {
			HasCapability(string) bool
			ListShelfItemsPage(context.Context, model.MediaSource, string, bool, int) (model.MediaShelfPage, error)
		}); ok && adapter.HasCapability("shelfPaging") {
			page, _, err := requestWithSourceLineContext(ctx, a, *src, 20*time.Second, func(ctx context.Context, candidate model.MediaSource) (model.MediaShelfPage, error) {
				return adapter.ListShelfItemsPage(ctx, candidate, shelfID, ascending, start)
			})
			return page, err
		}
	}
	return model.MediaShelfPage{}, errors.New("当前媒体库无法分页加载")
}

// ListShelfPlaybackPage pages local favorite records and bounded resume results without reading the catalog.
func (a *App) ListShelfPlaybackPage(sourceID, shelfID, mode, keyword string, start int) (model.MediaShelfPage, error) {
	out := model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) || start < 0 {
		return out, err
	}
	if mode == "continue" {
		cfg, _ := a.store.GetSettings()
		if slices.Contains(cfg.ContinueHiddenShelves, sourceID+":"+shelfID) {
			return out, nil
		}
	}
	belongs := func(item model.MediaItem) bool { return item.LibraryID == shelfID }
	var members map[string]bool
	if src.Type == model.SourceAniRSS {
		items, _, err := requestWithSourceLine(a, *src, 15*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.MediaItem, error) {
			return a.anirss.ListShelfItems(ctx, candidate, shelfID)
		})
		if err != nil {
			return out, err
		}
		members = make(map[string]bool, len(items))
		for _, item := range items {
			members[item.ID] = true
		}
		belongs = func(item model.MediaItem) bool { return members[item.ID] }
	}
	if mode == "favorites" {
		out, err = a.listRecordedFavoritePage(*src, start, keyword)
		if err != nil {
			return out, err
		}
		out.Items = slices.DeleteFunc(out.Items, func(item model.MediaItem) bool {
			return !belongs(item)
		})
		return out, nil
	}
	if mode != "continue" {
		return out, errors.New("不支持此媒体库记录类型")
	}
	if src.Type == model.SourcePlex {
		page, _, err := requestWithSourceLine(a, *src, 15*time.Second, func(ctx context.Context, candidate model.MediaSource) (model.MediaShelfPage, error) {
			return a.plex.ListShelfResumePage(ctx, candidate, shelfID, start)
		})
		if err == nil && keyword != "" {
			page.Items = slices.DeleteFunc(page.Items, func(item model.MediaItem) bool {
				return !strings.Contains(strings.ToLower(item.Title+" "+item.OriginalTitle), strings.ToLower(keyword))
			})
		}
		return page, err
	}
	if isLocalIndexedSource(src.Type) {
		return a.queryShelfPage(context.Background(), sourceID, shelfID, "resume", false, start, model.ShelfFilter{Keyword: keyword, Resumable: true}, "")
	}
	if provider, err := a.registry.Get(src.Type); err == nil {
		if adapter, ok := provider.(interface {
			HasCapability(string) bool
			ListShelfResumePage(context.Context, model.MediaSource, string, string, int) (model.MediaShelfPage, error)
		}); ok && adapter.HasCapability("shelfResume") {
			page, _, err := requestWithSourceLine(a, *src, 15*time.Second, func(ctx context.Context, candidate model.MediaSource) (model.MediaShelfPage, error) {
				return adapter.ListShelfResumePage(ctx, candidate, shelfID, keyword, start)
			})
			return page, err
		}
	}
	// ANI-RSS 在 SQL 限量前筛订阅成员，其余没有远程续播接口的源按本机记录逐页补查媒体库。
	records, next, err := a.store.ListShelfResumeHistory(sourceID, members, keyword, start)
	out.NextStart = next
	if err != nil {
		return out, err
	}
	for _, entry := range records {
		item := entry.Item
		if members == nil && item.LibraryID == "" {
			if summary, err := a.GetWorkSummary(sourceID, item.ID); err == nil && summary.LibraryID != "" {
				item.LibraryID = summary.LibraryID
			}
		}
		if belongs(item) {
			a.hydrateHistoryItemMedia(&item)
			out.Items = append(out.Items, item)
		}
	}
	return out, nil
}

// ListRandomShelfItems 批量选片，优先使用原生随机排序或本地扫描索引。
func (a *App) ListRandomShelfItems(sourceID, shelfID, sortKey string, ascending bool, filter model.ShelfFilter, total int) ([]model.MediaItem, error) {
	const limit = 20
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return nil, err
	}
	if src == nil || !a.isSourceVisible(*src) {
		return nil, errors.New("播放源不可用")
	}
	if isLocalIndexedSource(src.Type) {
		page, err := a.store.QueryLocalShelf(*src, shelfID, "random", false, 0, limit, filter)
		for i := range page.Items {
			a.hydrateItemURLs(&page.Items[i])
		}
		return page.Items, err
	}

	var nativeRandom func(context.Context, model.MediaSource) ([]model.MediaItem, error)
	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		nativeRandom = func(ctx context.Context, candidate model.MediaSource) ([]model.MediaItem, error) {
			return a.emby.ListRandomShelfItems(ctx, candidate, shelfID, filter, limit)
		}
	case model.SourceAniRSS:
		nativeRandom = func(ctx context.Context, candidate model.MediaSource) ([]model.MediaItem, error) {
			page, err := a.anirss.QueryShelfPage(ctx, candidate, shelfID, filter.Keyword, ascending, 0, limit, true)
			return page.Items, err
		}
	case model.SourcePlex:
		if filter == (model.ShelfFilter{}) {
			nativeRandom = func(ctx context.Context, candidate model.MediaSource) ([]model.MediaItem, error) {
				return a.plex.ListRandomShelfItems(ctx, candidate, shelfID, limit)
			}
		}
	default:
		if provider, err := a.registry.Get(src.Type); err == nil && filter == (model.ShelfFilter{}) {
			if adapter, ok := provider.(interface {
				HasCapability(string) bool
				ListRandomShelfItems(context.Context, model.MediaSource, string, int) ([]model.MediaItem, error)
			}); ok && adapter.HasCapability("shelfRandom") {
				nativeRandom = func(ctx context.Context, candidate model.MediaSource) ([]model.MediaItem, error) {
					return adapter.ListRandomShelfItems(ctx, candidate, shelfID, limit)
				}
			}
		}
	}
	var nativeErr error
	if nativeRandom != nil {
		items, _, err := requestWithSourceLine(a, *src, 20*time.Second, nativeRandom)
		if !a.isSourceVisible(*src) {
			return []model.MediaItem{}, nil
		}
		if err == nil {
			return items, nil
		}
		nativeErr = err
		if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
			return nil, nativeErr
		}
	}

	// 只有分页的来源先随机选一页，再打乱该页，单批最多取 20 部。
	if total <= 0 {
		return nil, nativeErr
	}
	const pageSize = 50
	start := rand.IntN((total-1)/pageSize+1) * pageSize
	page, err := a.queryShelfPageDefault(sourceID, shelfID, sortKey, ascending, start, filter)
	if err != nil {
		return nil, err
	}
	if !a.isSourceVisible(*src) {
		return []model.MediaItem{}, nil
	}
	if len(page.Items) == 0 {
		return nil, errors.New("媒体库内容已更新，请刷新后重试")
	}
	rand.Shuffle(len(page.Items), func(i, j int) {
		page.Items[i], page.Items[j] = page.Items[j], page.Items[i]
	})
	return page.Items[:min(len(page.Items), limit)], nil
}

// ListShelfTitlePrefixes 返回 Emby 标题排序可用的索引字母。
func (a *App) ListShelfTitlePrefixes(sourceID, shelfID string, ascending bool) ([]string, error) {
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return nil, err
	}
	if src == nil || !a.isSourceVisible(*src) || src.Type != model.SourceEmby {
		return nil, errors.New("当前媒体库无法读取标题索引")
	}
	prefixes, _, err := requestWithSourceLine(a, *src, 15*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]string, error) {
		return a.emby.ListShelfTitlePrefixes(ctx, candidate, shelfID, ascending)
	})
	return prefixes, err
}

// GetShelfTitleOffset 返回标题索引的绝对作品位置，页面滚动后再按正常分页加载。
func (a *App) GetShelfTitleOffset(sourceID, shelfID, prefix string, ascending bool) (int, error) {
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return 0, err
	}
	if src == nil || !a.isSourceVisible(*src) || src.Type != model.SourceEmby {
		return 0, errors.New("当前媒体库无法跳转标题索引")
	}
	offset, _, err := requestWithSourceLine(a, *src, 20*time.Second, func(ctx context.Context, candidate model.MediaSource) (int, error) {
		return a.emby.GetShelfTitleOffset(ctx, candidate, shelfID, prefix, ascending)
	})
	return offset, err
}

// BrowseShelfFolder 仅浏览一页直接子目录或作品。
func (a *App) BrowseShelfFolder(sourceID, shelfID, folderID string, start int) (model.FolderBrowseResult, error) {
	out := model.FolderBrowseResult{FolderID: folderID, Entries: []model.FolderEntry{}}
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return out, err
	}
	if src == nil || !a.isSourceVisible(*src) || start < 0 {
		return out, errors.New("当前媒体库无法浏览文件夹")
	}

	if isLocalIndexedSource(src.Type) {
		out, err = a.store.QueryLocalFolder(*src, shelfID, folderID, start)
		for i := range out.Entries {
			item := out.Entries[i].Item
			if item != nil {
				a.hydrateItemURLs(item)
				out.Entries[i].PosterURL = item.PosterURL
				if out.Entries[i].Kind == "folder" {
					out.Entries[i].Item = nil
				}
			}
		}
		return out, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		if folderID == "" {
			folderID = shelfID
		}
		return a.emby.ListFolderEntries(ctx, *src, folderID, start)
	case model.SourcePlex:
		return a.plex.ListFolderEntries(ctx, *src, shelfID, folderID, start)
	default:
		if provider, err := a.registry.Get(src.Type); err == nil {
			if adapter, ok := provider.(interface {
				HasCapability(string) bool
				BrowseShelfFolder(context.Context, model.MediaSource, string, string, int) (model.FolderBrowseResult, error)
			}); ok && adapter.HasCapability("shelfFolders") {
				return adapter.BrowseShelfFolder(ctx, *src, shelfID, folderID, start)
			}
		}
		return out, errors.New("当前播放源不支持文件夹分页浏览")
	}
}

// ListShelfCollections 返回合集目录的一页，而合集内作品使用独立分页。
func (a *App) ListShelfCollections(sourceID, shelfID string, start int, keyword string) (model.FolderBrowseResult, error) {
	out := model.FolderBrowseResult{Entries: []model.FolderEntry{}}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) || shelfID == "" || start < 0 {
		return out, err
	}
	if isLocalIndexedSource(src.Type) {
		return a.store.ListLocalShelfCollections(*src, shelfID, keyword, start)
	}
	page, _, err := requestWithSourceLine(a, *src, 20*time.Second, func(ctx context.Context, candidate model.MediaSource) (model.FolderBrowseResult, error) {
		switch src.Type {
		case model.SourceEmby, model.SourceJellyfin:
			return a.emby.ListCollections(ctx, candidate, shelfID, keyword, start)
		case model.SourcePlex:
			return a.plex.ListCollections(ctx, candidate, shelfID, start)
		default:
			if adapter := a.scopedCollectionAdapter(src.Type); adapter != nil {
				return adapter.ListShelfCollections(ctx, candidate, shelfID, keyword, start)
			}
			return out, nil
		}
	})
	return page, err
}

type scopedCollectionSource interface {
	HasCapability(string) bool
	ListShelfCollections(context.Context, model.MediaSource, string, string, int) (model.FolderBrowseResult, error)
	ListScopedCollectionPage(context.Context, model.MediaSource, string, string, string, int) (model.MediaShelfPage, error)
}

// scopedCollectionAdapter requires both directory and member queries with library scoping.
func (a *App) scopedCollectionAdapter(sourceType string) scopedCollectionSource {
	provider, err := a.registry.Get(sourceType)
	if err != nil {
		return nil
	}
	adapter, ok := provider.(scopedCollectionSource)
	if !ok || !adapter.HasCapability("shelfCollections") {
		return nil
	}
	return adapter
}

// ListCollectionPage loads members of one collection inside the original media library.
func (a *App) ListCollectionPage(sourceID, shelfID, collectionID string, start int, keyword string) (model.MediaShelfPage, error) {
	out := model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return out, err
	}
	if src == nil || !a.isSourceVisible(*src) || shelfID == "" || collectionID == "" || start < 0 {
		return out, errors.New("当前合集无法分页加载")
	}
	if isLocalIndexedSource(src.Type) {
		if !strings.HasPrefix(collectionID, "local-col:") || strings.TrimSpace(strings.TrimPrefix(collectionID, "local-col:")) == "" {
			return out, nil
		}
		filter := model.ShelfFilter{Collection: strings.TrimPrefix(collectionID, "local-col:"), Keyword: keyword}
		return a.queryShelfPageDefault(sourceID, shelfID, "updated", false, start, filter)
	}
	page, _, err := requestWithSourceLine(a, *src, 20*time.Second, func(ctx context.Context, candidate model.MediaSource) (model.MediaShelfPage, error) {
		switch src.Type {
		case model.SourceEmby, model.SourceJellyfin:
			return a.emby.ListScopedCollectionPage(ctx, candidate, shelfID, collectionID, keyword, start)
		case model.SourcePlex:
			return a.plex.ListScopedCollectionPage(ctx, candidate, shelfID, collectionID, keyword, start)
		default:
			if adapter := a.scopedCollectionAdapter(src.Type); adapter != nil {
				return adapter.ListScopedCollectionPage(ctx, candidate, shelfID, collectionID, keyword, start)
			}
			return out, nil
		}
	})
	return page, err
}

const (
	playDetailCacheTTL = 25 * time.Second
	playDetailCacheMax = 32
)

func playDetailCacheKey(sourceID, itemID string) string {
	return sourceID + "\x00" + itemID
}

func clonePlayDetail(src model.PlayDetail) model.PlayDetail {
	out := src
	if len(src.Episodes) > 0 {
		out.Episodes = make([]model.EpisodeItem, len(src.Episodes))
		copy(out.Episodes, src.Episodes)
		for i := range out.Episodes {
			// 复制详情轨道列表，保持缓存与调用方的切片独立。
			out.Episodes[i].MediaTracks = append([]model.MediaTrack(nil), src.Episodes[i].MediaTracks...)
			if len(src.Episodes[i].Subtitles) > 0 {
				out.Episodes[i].Subtitles = make([]model.SubtitleTrack, len(src.Episodes[i].Subtitles))
				copy(out.Episodes[i].Subtitles, src.Episodes[i].Subtitles)
			}
			if len(src.Episodes[i].Markers) > 0 {
				out.Episodes[i].Markers = make([]model.EpisodeMarker, len(src.Episodes[i].Markers))
				copy(out.Episodes[i].Markers, src.Episodes[i].Markers)
			}
		}
	}
	return out
}

// invalidatePlayDetailCache 清理指定作品（或整源当 itemID 为空）的短时播放详情缓存。
func (a *App) invalidatePlayDetailCache(sourceID, itemID string) {
	if itemID == "" {
		a.recommendations.invalidate()
	}
	a.detailCacheMu.Lock()
	defer a.detailCacheMu.Unlock()
	// 清除旧请求的注册项，已等待的调用仍可收尾，但旧结果不能写回。
	if itemID != "" {
		key := playDetailCacheKey(sourceID, itemID)
		delete(a.detailCache, key)
		delete(a.detailFlights, key)
		return
	}
	prefix := sourceID + "\x00"
	for key := range a.detailCache {
		if sourceID == "" || strings.HasPrefix(key, prefix) {
			delete(a.detailCache, key)
		}
	}
	for key := range a.detailFlights {
		if sourceID == "" || strings.HasPrefix(key, prefix) {
			delete(a.detailFlights, key)
		}
	}
}

// GetWorkSummary fetches one work for favorites and cross-source checks without prefetching streams.
func (a *App) GetWorkSummary(sourceID, itemID string) (model.MediaItem, error) {
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return model.MediaItem{}, err
	}
	if src == nil || !a.isSourceVisible(*src) {
		return model.MediaItem{}, errors.New("播放源不可用")
	}
	if isLocalIndexedSource(src.Type) {
		item, err := a.store.GetLocalItem(itemID)
		if err != nil {
			return model.MediaItem{}, err
		}
		if item.SourceID != sourceID {
			return model.MediaItem{}, errors.New("作品不属于当前播放源")
		}
		item.SourceType = src.Type
		a.hydrateItemURLs(item)
		return *item, nil
	}
	var summary func(context.Context, model.MediaSource, string) (model.MediaItem, error)
	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		summary = a.emby.GetWorkSummary
	case model.SourcePlex:
		summary = a.plex.GetWorkSummary
	default:
		if provider, err := a.registry.Get(src.Type); err == nil {
			if adapter, ok := provider.(interface {
				HasCapability(string) bool
				GetWorkSummary(context.Context, model.MediaSource, string) (model.MediaItem, error)
			}); ok && adapter.HasCapability("workSummary") {
				summary = adapter.GetWorkSummary
			}
		}
	}
	if summary == nil {
		detail, err := a.getPlayDetailCached(sourceID, itemID, true)
		return detail.Item, err
	}
	item, _, err := requestWithSourceLine(a, *src, 15*time.Second, func(ctx context.Context, candidate model.MediaSource) (model.MediaItem, error) {
		return summary(ctx, candidate, itemID)
	})
	if !a.isSourceVisible(*src) {
		return model.MediaItem{}, errors.New("播放源不可用")
	}
	return item, err
}

// GetPlayDetail 聚合指定作品的剧场详情页数据与单集列表（兼容本地与 Emby/Jellyfin/Plex/ANI-RSS）。
// 详情页主动加载始终拉取最新数据并刷新短时缓存，同时通过 singleflight 合并同作品并发请求。
func (a *App) GetPlayDetail(sourceID, itemID string) (model.PlayDetail, error) {
	detail, err := a.getPlayDetailCached(sourceID, itemID, false)
	if err != nil {
		if offline, ok := a.downloadedPlayDetail(sourceID, itemID, ""); ok {
			return a.resumeDetail(offline, sourceID, true), nil
		}
		return detail, err
	}
	detail = a.resumeDetail(detail, sourceID, false)
	if err == nil && sourceID != "" && detail.LastEpisodeID != "" {
		a.prefetchResolveStreamAsync(sourceID, itemID, detail.LastEpisodeID)
	}
	return detail, err
}

// getPlayDetailCached 在 allowCache=true 时优先复用 25 秒内的新鲜详情缓存（供点击播放与切集秒开），
// 并在并发请求同一作品时通过 singleflight 合并为单次远端网络往返。
func (a *App) getPlayDetailCached(sourceID, itemID string, allowCache bool) (model.PlayDetail, error) {
	key := playDetailCacheKey(sourceID, itemID)
	now := time.Now()

	a.detailCacheMu.Lock()
	if allowCache && a.detailCache != nil {
		if entry, ok := a.detailCache[key]; ok && now.Before(entry.expiresAt) {
			cached := clonePlayDetail(entry.detail)
			a.detailCacheMu.Unlock()
			return cached, nil
		}
	}
	if a.detailFlights == nil {
		a.detailFlights = make(map[string]*playDetailFlight)
	}
	if flight, ok := a.detailFlights[key]; ok {
		a.detailCacheMu.Unlock()
		<-flight.done
		if flight.err != nil {
			return model.PlayDetail{}, flight.err
		}
		return clonePlayDetail(flight.detail), nil
	}
	flight := &playDetailFlight{done: make(chan struct{})}
	a.detailFlights[key] = flight
	a.detailCacheMu.Unlock()

	detail, err := a.fetchPlayDetail(sourceID, itemID)

	a.detailCacheMu.Lock()
	flight.detail = detail
	flight.err = err
	stillCurrent := a.detailFlights[key] == flight
	if stillCurrent {
		delete(a.detailFlights, key)
	}
	if stillCurrent && err == nil {
		if a.detailCache == nil {
			a.detailCache = make(map[string]playDetailCacheEntry)
		}
		if len(a.detailCache) >= playDetailCacheMax {
			expNow := time.Now()
			for k, v := range a.detailCache {
				if expNow.After(v.expiresAt) {
					delete(a.detailCache, k)
				}
			}
			if len(a.detailCache) >= playDetailCacheMax {
				for k := range a.detailCache {
					delete(a.detailCache, k)
					break
				}
			}
		}
		a.detailCache[key] = playDetailCacheEntry{
			detail:    clonePlayDetail(detail),
			expiresAt: time.Now().Add(playDetailCacheTTL),
		}
	}
	close(flight.done)
	a.detailCacheMu.Unlock()

	if err != nil {
		return model.PlayDetail{}, err
	}
	return clonePlayDetail(detail), nil
}

func (a *App) fetchPlayDetail(sourceID, itemID string) (model.PlayDetail, error) {
	var detail model.PlayDetail
	var localSrcType string
	if sourceID != "" {
		if src, err := a.store.GetSource(sourceID); err == nil && src != nil {
			localSrcType = src.Type
			if !isLocalIndexedSource(src.Type) {
				provider, pErr := a.registry.Get(src.Type)
				if pErr != nil {
					return detail, pErr
				}
				res, selected, err := requestWithSourceLine(a, *src, 20*time.Second, func(ctx context.Context, candidate model.MediaSource) (*model.PlayDetail, error) {
					return provider.GetPlayDetail(ctx, candidate, itemID)
				})
				src = &selected
				if err != nil {
					return detail, err
				}
				// 非服务端收藏源回填本地收藏状态
				if !a.hasRemoteFavorite(src.Type) {
					tmp := []model.MediaItem{res.Item}
					a.applyLocalFavorites(tmp)
					res.Item.Favorite = tmp[0].Favorite
				}
				// 无远端进度写入的源用本机进度续播，包括只有历史读取能力的插件。
				if a.playbackReporter(*src) == nil {
					if hist, err := a.store.GetWatchHistory(src.ID, itemID); err == nil && hist != nil && hist.EpisodeID != "" {
						if !hist.Completed && hist.PositionSec > 5 && res.EpisodeNextStart > 0 &&
							!slices.ContainsFunc(res.Episodes, func(ep model.EpisodeItem) bool { return ep.ID == hist.EpisodeID }) {
							// 把不在首屏的续播集带给详情页，后续分页按 ID 去重。
							if episode, err := a.lookupPagedEpisode(*src, itemID, hist.EpisodeID, hist.EpisodeTitle); err == nil && episode.ID != "" {
								episode.Season, episode.Episode = hist.Season, hist.Episode
								res.Episodes = append(res.Episodes, episode)
							}
						}
						for i := range res.Episodes {
							if res.Episodes[i].ID == hist.EpisodeID {
								if hist.Completed {
									res.Episodes[i].Played = true
								} else if hist.PositionSec > res.Episodes[i].PositionSec {
									res.Episodes[i].PositionSec = hist.PositionSec
									if hist.DurationSec > 0 {
										res.Episodes[i].DurationSec = hist.DurationSec
									}
								}
							}
						}
						if !hist.Completed && hist.PositionSec > 5 {
							res.LastEpisodeID = hist.EpisodeID
							res.LastPosition = hist.PositionSec
						} else if res.LastEpisodeID == "" {
							res.LastEpisodeID = hist.EpisodeID
							res.LastPosition = hist.PositionSec
						}
					}
				}
				return *res, nil
			}
		}
	}

	item, err := a.store.GetLocalItem(itemID)
	if err != nil {
		return detail, err
	}
	if localSrcType != "" {
		item.SourceType = localSrcType
	} else if src, sErr := a.store.GetSource(item.SourceID); sErr == nil && src != nil {
		item.SourceType = src.Type
	}
	a.hydrateItemURLs(item)
	item.BackdropURLs = a.collectLocalBackdropURLs(item)

	eps, err := a.store.ListLocalEpisodes(itemID)
	if err != nil {
		return detail, err
	}
	for i := range eps {
		eps[i].ThumbURL = a.stream.FileURL(eps[i].ThumbPath)
		eps[i].StreamURL = a.stream.VideoURL(eps[i].ID)
		// 保留蓝光入口，使播放器可以读取本地和远程镜像的正片时间轴。
		if strings.EqualFold(filepath.Ext(eps[i].FilePath), ".iso") {
			eps[i].StreamURL = a.stream.BlurayISOURL(eps[i].FilePath)
		}
		for j := range eps[i].Subtitles {
			eps[i].Subtitles[j].URL = a.stream.FileURL(eps[i].Subtitles[j].FilePath)
		}
	}

	detail.Item = *item
	detail.Episodes = eps

	if hist, err := a.store.GetWatchHistory(item.SourceID, item.ID); err == nil && hist != nil {
		if hist.Completed {
			// 本地记录上一集已看完时，自动定位到下一集
			if nextEp := findNextEpisodeInSlice(eps, hist.EpisodeID); nextEp != nil {
				detail.LastEpisodeID = nextEp.ID
				detail.LastPosition = 0
			} else {
				detail.LastEpisodeID = hist.EpisodeID
				detail.LastPosition = 0
			}
		} else {
			detail.LastEpisodeID = hist.EpisodeID
			detail.LastPosition = hist.PositionSec
		}
	} else {
		// 若无 watch_history，根据单集已看标记推导下一集
		lastPlayedIdx := -1
		for i, ep := range eps {
			if ep.Season > 0 && ep.Played {
				lastPlayedIdx = i
			}
		}
		if lastPlayedIdx >= 0 {
			if nextEp := findNextEpisodeInSlice(eps, eps[lastPlayedIdx].ID); nextEp != nil {
				detail.LastEpisodeID = nextEp.ID
			} else {
				detail.LastEpisodeID = eps[lastPlayedIdx].ID
			}
		}
	}
	return detail, nil
}

// ToggleFavorite 切换作品收藏状态：支持远端收藏分页的来源通过服务端更新。
func (a *App) ToggleFavorite(sourceID, itemID string) (bool, error) {
	if sourceID != "" {
		if src, sErr := a.store.GetSource(sourceID); sErr == nil && src != nil && isRemoteFavoriteSource(src.Type) {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			curFav, err := a.emby.GetItemFavorite(ctx, *src, itemID)
			if err != nil {
				return false, err
			}
			nextFav := !curFav
			if err := a.emby.SetFavorite(ctx, *src, itemID, nextFav); err != nil {
				return curFav, err
			}
			a.invalidatePlayDetailCache(sourceID, itemID)
			return nextFav, nil
		}
	}
	if src, err := a.store.GetSource(sourceID); err == nil && src != nil && a.isSourceVisible(*src) && a.pluginShelfFavorites(src.Type) {
		provider, _ := a.registry.AsFavorite(src.Type)
		item, err := a.GetWorkSummary(sourceID, itemID)
		if err != nil {
			return false, err
		}
		local, err := a.store.FindFavoriteIDs(sourceID, []string{itemID})
		if err != nil {
			return false, err
		}
		next := !item.Favorite && !local[itemID]
		_, _, err = requestWithSourceLine(a, *src, 12*time.Second, func(ctx context.Context, candidate model.MediaSource) (struct{}, error) {
			return struct{}{}, provider.SetFavorite(ctx, candidate, itemID, next)
		})
		if err != nil {
			return !next, err
		}
		a.invalidatePlayDetailCache(sourceID, itemID)
		if !next && local[itemID] {
			if err := a.store.RemoveFavorite(sourceID, itemID); err != nil {
				return false, err
			}
			a.scheduleAutoWebDAVPushForSource(sourceID, "remove-favorite")
		}
		return next, nil
	}
	fav, err := a.store.ToggleFavorite(sourceID, itemID)
	if err == nil {
		a.invalidatePlayDetailCache(sourceID, itemID)
		a.scheduleAutoWebDAVPushForSource(sourceID, "toggle-favorite")
	}
	return fav, err
}

// RemoveFavorite 取消指定来源的收藏，避免过期的页面状态把已取消的作品重新收藏。
func (a *App) RemoveFavorite(sourceID, itemID string) error {
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return err
	}
	if src == nil || !a.isSourceVisible(*src) {
		return errors.New("播放源不可用")
	}
	if isRemoteFavoriteSource(src.Type) {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if err := a.emby.SetFavorite(ctx, *src, itemID, false); err != nil {
			return err
		}
	} else if a.pluginShelfFavorites(src.Type) {
		provider, _ := a.registry.AsFavorite(src.Type)
		_, _, err := requestWithSourceLine(a, *src, 12*time.Second, func(ctx context.Context, candidate model.MediaSource) (struct{}, error) {
			return struct{}{}, provider.SetFavorite(ctx, candidate, itemID, false)
		})
		if err != nil {
			return err
		}
		if err := a.store.RemoveFavorite(sourceID, itemID); err != nil {
			return err
		}
		a.scheduleAutoWebDAVPushForSource(sourceID, "remove-favorite")
	} else {
		if err := a.store.RemoveFavorite(sourceID, itemID); err != nil {
			return err
		}
		a.scheduleAutoWebDAVPushForSource(sourceID, "remove-favorite")
	}
	a.invalidatePlayDetailCache(sourceID, itemID)
	return nil
}

// SetPlayed 设置剧集/电影或单集为已看 / 未看（episodeID 为空表示操作整部作品，非空表示操作单集）。
// 标记为未看时同时将远端与本地的观看进度归零。
func (a *App) SetPlayed(sourceID, itemID, episodeID string, played bool) error {
	if !played {
		return a.markUnplayedAndResetProgress(sourceID, itemID, episodeID)
	}
	if sourceID != "" {
		if src, err := a.store.GetSource(sourceID); err == nil && src != nil {
			if rp, ok := a.registry.AsReporter(src.Type); ok {
				targetEp := episodeID
				if src.Type == model.SourcePlex && targetEp != "" {
					// 剥离多版本后缀 ::mediaID 还原 ratingKey
					targetEp = strings.Split(targetEp, "::")[0]
				}
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				if err := rp.SetPlayed(ctx, *src, itemID, targetEp, true); err != nil {
					return err
				}
				a.invalidatePlayDetailCache(sourceID, itemID)
				if err := a.store.SetPlayed(sourceID, itemID, episodeID, true); err != nil {
					return err
				}
				a.scheduleAutoWebDAVPushForSource(sourceID, "set-played")
				return nil
			}
		}
	}
	if err := a.store.SetPlayed(sourceID, itemID, episodeID, true); err != nil {
		return err
	}
	a.invalidatePlayDetailCache(sourceID, itemID)
	a.scheduleAutoWebDAVPushForSource(sourceID, "set-played")
	return nil
}

// markUnplayedAndResetProgress 在标记为未观看时同步重置远端与本地的已看状态、观看进度及离线断点。
func (a *App) markUnplayedAndResetProgress(sourceID, itemID, episodeID string) error {
	if sourceID != "" {
		if src, err := a.store.GetSource(sourceID); err == nil && src != nil {
			if hp, ok := a.registry.AsWatchHistoryClearer(src.Type); ok {
				if err := a.clearRemoteWatchTargets(src, hp, itemID, episodeID); err != nil {
					return err
				}
			} else if rp, ok := a.registry.AsReporter(src.Type); ok {
				targetEp := episodeID
				if src.Type == model.SourcePlex && targetEp != "" {
					targetEp = strings.Split(targetEp, "::")[0]
				}
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				if err := rp.SetPlayed(ctx, *src, itemID, targetEp, false); err != nil {
					return err
				}
				// 对支持进度上报的插件源补发 0 进度停止事件，确保远端续播进度同步归零。
				stopID := targetEp
				if stopID == "" {
					stopID = itemID
				}
				_ = rp.ReportStopped(ctx, *src, stopID, 0, 0, false)
			}
			if episodeID != "" {
				_ = a.store.DeletePlaybackCheckpoint(context.Background(), src.ID, playbackEpisodeKey(src.Type, episodeID))
			} else {
				_ = a.store.DeletePlaybackCheckpointsByItem(context.Background(), src.ID, itemID)
			}
		}
	}
	if err := a.store.SetPlayed(sourceID, itemID, episodeID, false); err != nil {
		return err
	}
	a.invalidatePlayDetailCache(sourceID, itemID)
	a.scheduleAutoWebDAVPushForSource(sourceID, "set-played")
	return nil
}

// clearRemoteWatchTargets 清除远端源指定作品或单集的已看标记与续播进度。
func (a *App) clearRemoteWatchTargets(src *model.MediaSource, hp source.HistoryProvider, itemID, episodeID string) error {
	a.playbackSendMu.Lock()
	defer a.playbackSendMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	targets := []string{episodeID}
	if episodeID == "" {
		provider, err := a.registry.Get(src.Type)
		if err != nil {
			return err
		}
		detail, err := provider.GetPlayDetail(ctx, *src, itemID)
		if err != nil {
			return err
		}
		if detail == nil {
			return errors.New("未找到对应的作品")
		}
		targets = targets[:0]
		bulkSeriesReset := src.Type == model.SourceEmby || src.Type == model.SourceJellyfin || src.Type == model.SourcePlex
		if bulkSeriesReset {
			targets = append(targets, itemID)
			if detail.Item.MediaType == "series" {
				for _, ep := range detail.Episodes {
					if ep.PositionSec > 0 {
						targets = append(targets, ep.ID)
					}
				}
			}
		} else {
			if detail.Item.MediaType == "series" {
				for _, ep := range detail.Episodes {
					if ep.Played || ep.PositionSec > 0 {
						targets = append(targets, ep.ID)
					}
				}
			}
			targets = append(targets, itemID)
		}
	}

	seen := map[string]bool{}
	for _, id := range targets {
		switch src.Type {
		case model.SourceEmby, model.SourceJellyfin, model.SourcePlex:
			id, _, _ = strings.Cut(id, "::")
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if err := hp.ClearWatchHistory(ctx, *src, id); err != nil {
			return fmt.Errorf("未能重置全部选定记录：%w", err)
		}
		_ = a.store.DeletePlaybackCheckpoint(context.Background(), src.ID, playbackEpisodeKey(src.Type, id))
	}
	if episodeID == "" {
		_ = a.store.DeletePlaybackCheckpointsByItem(context.Background(), src.ID, itemID)
	}
	return nil
}

// ListContinueWatching 返回首页继续观看列表（Emby/Jellyfin/Plex 纯走服务端，本地/ANI-RSS 走本地存储）。
func (a *App) ListContinueWatching(sourceID string, limit int) ([]model.ContinueWatchingItem, error) {
	if limit <= 0 {
		limit = 24
	}
	if sourceID == "" {
		items, err := a.aggregateHomeContinueWatching(limit, nil, nil, nil)
		return items[:min(len(items), limit)], err
	}
	cfg, _ := a.store.GetSettings()
	excluded := excludedShelvesBySource(cfg.ContinueHiddenShelves, sourceID)
	if len(excluded) == 0 {
		return a.listContinueWatching(sourceID, limit)
	}
	list, err := a.listContinueWatching(sourceID, max(limit, min(limit, 50)*4))
	list = a.filterPlaybackShelves(list, excluded)
	return list[:min(len(list), limit)], err
}

// listContinueWatching 读取续播候选并合并待同步进度，随后再按展示设置筛选。
func (a *App) listContinueWatching(sourceID string, limit int) ([]model.ContinueWatchingItem, error) {
	list := make([]model.ContinueWatchingItem, 0)

	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) {
		return list, nil
	}
	if hp, ok := a.registry.AsHistory(src.Type); ok {
		remote, _, remoteErr := readHistoryWithSourceLine(a, *src, 12*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.ContinueWatchingItem, error) {
			return hp.ListContinueWatching(ctx, candidate, limit)
		})
		local, _ := a.store.ListContinueWatchingForSource(sourceID, limit)
		for i := range local {
			a.hydrateHistoryItemMedia(&local[i].Item)
		}
		list := a.withPendingPlayback(mergePlaybackLists(remote, local, limit, true), sourceID, limit, true)
		if len(list) > 0 {
			remoteErr = nil
		}
		return list, remoteErr
	}
	localList, err := a.store.ListContinueWatchingForSource(sourceID, limit)
	if err != nil {
		return nil, err
	}
	for i := range localList {
		a.hydrateHistoryItemMedia(&localList[i].Item)
		list = append(list, localList[i])
	}
	return a.withPendingPlayback(list, sourceID, limit, true), nil
}

// ListWatchHistory 返回统一观看记录（Emby/Jellyfin/Plex 纯走服务端历史，本地/ANI-RSS 走本地存储，全部视角按时间聚合）。
func (a *App) ListWatchHistory(sourceID string, limit int) ([]model.ContinueWatchingItem, error) {
	return a.loadWatchHistory(sourceID, limit, nil)
}

// RefreshWatchHistory 逐源显示已就绪的观看记录，再返回完整历史。
func (a *App) RefreshWatchHistory(sourceID string, limit, revision int) ([]model.ContinueWatchingItem, error) {
	return a.loadWatchHistory(sourceID, limit, func(items []model.ContinueWatchingItem) {
		a.publishBrowseUpdate(model.BrowseUpdate{Revision: revision, History: items})
	})
}

// loadWatchHistory 为隐藏媒体库预留补位空间，发布中间结果时仅展示已确认归属的条目。
func (a *App) loadWatchHistory(sourceID string, limit int, publish func([]model.ContinueWatchingItem)) ([]model.ContinueWatchingItem, error) {
	if limit <= 0 {
		limit = 60
	}
	cfg, _ := a.store.GetSettings()
	excluded := excludedShelvesBySource(cfg.HistoryHiddenShelves, sourceID)
	queryLimit := limit
	if len(excluded) != 0 {
		queryLimit = max(limit, min(limit, 50)*4)
	}
	var update func([]model.ContinueWatchingItem)
	if publish != nil {
		update = func(items []model.ContinueWatchingItem) {
			items = filterShelfEntriesWithLookup(a, items, excluded, func(record model.ContinueWatchingItem) model.MediaItem {
				return record.Item
			}, false)
			if len(items) > 0 {
				publish(items[:min(len(items), limit)])
			}
		}
	}
	list, err := a.listWatchHistory(sourceID, queryLimit, update)
	list = a.filterPlaybackShelves(list, excluded)
	return list[:min(len(list), limit)], err
}

// listWatchHistory 聚合并补齐原始记录，媒体库过滤在待同步进度合并之后执行。
func (a *App) listWatchHistory(sourceID string, limit int, publish func([]model.ContinueWatchingItem)) ([]model.ContinueWatchingItem, error) {
	if sourceID != "" {
		src, err := a.store.GetSource(sourceID)
		if err == nil && src != nil {
			if !a.isSourceVisible(*src) {
				return []model.ContinueWatchingItem{}, nil
			}
			if hp, ok := a.registry.AsHistory(src.Type); ok {
				remote, _, remoteErr := readHistoryWithSourceLine(a, *src, 15*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.ContinueWatchingItem, error) {
					return hp.ListWatchHistory(ctx, candidate, limit)
				})
				local, _ := a.store.ListWatchHistory(sourceID, limit)
				for i := range local {
					a.hydrateHistoryItemMedia(&local[i].Item)
				}
				list := a.withPendingPlayback(mergePlaybackLists(remote, local, limit, false), sourceID, limit, false)
				if len(list) > 0 {
					remoteErr = nil
				}
				return list, remoteErr
			}
		}
		list, err := a.store.ListWatchHistory(sourceID, limit)
		if err != nil {
			return nil, err
		}
		for i := range list {
			a.hydrateHistoryItemMedia(&list[i].Item)
		}
		return a.withPendingPlayback(list, sourceID, limit, false), nil
	}

	// 全部播放源仍使用本机历史和服务端历史的原有去重、排序与待同步进度合并规则。
	local, _ := a.store.ListContinueWatchingForSource("", limit)
	local = slices.DeleteFunc(local, func(record model.ContinueWatchingItem) bool {
		return isRemoteHistorySource(record.Item.SourceType)
	})
	for i := range local {
		a.hydrateHistoryItemMedia(&local[i].Item)
	}
	rawSources, _ := a.store.ListSources()
	sources := slices.DeleteFunc(a.filterVisibleSources(rawSources), func(src model.MediaSource) bool {
		_, supported := a.registry.AsHistory(src.Type)
		return !supported
	})
	collect := func(remote [][]model.ContinueWatchingItem) []model.ContinueWatchingItem {
		hidden := a.hiddenSourceIDSet()
		out := make([]model.ContinueWatchingItem, 0)
		seen := map[playbackHistoryKey]bool{}
		for _, record := range local {
			if !hidden[record.Item.SourceID] {
				seen[historyKey(record)] = true
				out = append(out, record)
			}
		}
		visible, _ := a.visibleBrowseSources()
		for i, batch := range remote {
			id := sources[i].ID
			if !visible[id] {
				continue
			}
			for _, record := range batch {
				record.Item.SourceID = id
				key := historyKey(record)
				if !seen[key] {
					seen[key] = true
					out = append(out, record)
				}
			}
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
		return a.withPendingPlayback(out[:min(len(out), limit)], sourceID, limit, false)
	}

	var update func([][]model.ContinueWatchingItem)
	if publish != nil {
		publish(collect(nil))
		update = func(remote [][]model.ContinueWatchingItem) { publish(collect(remote)) }
	}
	results := collectBrowseSources(sources, func(src model.MediaSource) []model.ContinueWatchingItem {
		provider, ok := a.registry.AsHistory(src.Type)
		if !ok {
			return nil
		}
		remote, _, _ := readHistoryWithSourceLine(a, src, 12*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.ContinueWatchingItem, error) {
			return provider.ListWatchHistory(ctx, candidate, limit)
		})
		return remote
	}, update)
	return collect(results), nil
}

// DeleteWatchHistory 删除单条观看记录（远端源同步清除服务端记录与续播进度，本地源删除本地记录）。
func (a *App) DeleteWatchHistory(historyID string) error {
	if revision, ok := strings.CutPrefix(historyID, "pending:"); ok {
		return a.store.DeletePendingPlaybackRevision(context.Background(), revision)
	}
	if strings.HasPrefix(historyID, "remote:") {
		parts := strings.SplitN(historyID, ":", 3)
		if len(parts) == 3 {
			src, err := a.store.GetSource(parts[1])
			if err != nil || src == nil {
				return errors.New("未找到对应的播放源")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			if hp, ok := a.registry.AsHistory(src.Type); ok {
				a.playbackSendMu.Lock()
				defer a.playbackSendMu.Unlock()
				if err := hp.ClearWatchHistory(ctx, *src, parts[2]); err != nil {
					return err
				}
				return a.store.DeletePlaybackCheckpoint(context.Background(), src.ID, playbackEpisodeKey(src.Type, parts[2]))
			}
		}
	}
	if err := a.store.DeleteWatchHistory(historyID); err != nil {
		return err
	}
	srcID := ""
	if idx := strings.IndexByte(historyID, ':'); idx > 0 {
		srcID = historyID[:idx]
	}
	a.scheduleAutoWebDAVPushForSource(srcID, "delete-history")
	return nil
}

// CanHideFromContinueWatching 返回指定播放源是否原生支持「移出继续观看」（不清除已看状态）。
func (a *App) CanHideFromContinueWatching(sourceID string) bool {
	if strings.TrimSpace(sourceID) == "" {
		return false
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) {
		return false
	}
	if src.Type == model.SourceJellyfin {
		return false
	}
	if _, ok := a.registry.AsResumeHider(src.Type); ok {
		return true
	}
	if _, isRemoteHistory := a.registry.AsHistory(src.Type); isRemoteHistory {
		return false
	}
	return true
}

// HideFromContinueWatching 将作品移出「继续观看」列表并保留已看记录（仅支持原生移出能力的源，不回退清除播放进度）。
func (a *App) HideFromContinueWatching(sourceID, itemID, episodeID string) error {
	if strings.TrimSpace(sourceID) == "" || strings.TrimSpace(itemID) == "" {
		return errors.New("缺少播放源或作品 ID")
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) {
		return errors.New("未找到可访问的播放源")
	}
	if src.Type == model.SourceJellyfin {
		return errors.New("Jellyfin 暂不支持移出继续观看")
	}
	defer a.invalidatePlayDetailCache(sourceID, itemID)

	if rh, ok := a.registry.AsResumeHider(src.Type); ok {
		a.playbackSendMu.Lock()
		defer a.playbackSendMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := rh.HideFromResume(ctx, *src, itemID, episodeID); err != nil {
			return err
		}
		_ = a.store.DeletePlaybackCheckpointsByItem(context.Background(), src.ID, itemID)
		if episodeID != "" {
			_ = a.store.DeletePlaybackCheckpoint(context.Background(), src.ID, playbackEpisodeKey(src.Type, episodeID))
		}
		return nil
	}
	if _, isRemoteHistory := a.registry.AsHistory(src.Type); isRemoteHistory {
		return errors.New("当前播放源不支持移出继续观看")
	}
	if err := a.store.HideFromContinueWatching(sourceID, itemID); err != nil {
		return err
	}
	_ = a.store.DeletePlaybackCheckpointsByItem(context.Background(), src.ID, itemID)
	a.scheduleAutoWebDAVPushForSource(sourceID, "delete-history")
	return nil
}

// DeleteMediaWatchHistory 清除指定作品或单集的历史、续播进度和已看状态。
func (a *App) DeleteMediaWatchHistory(sourceID, itemID, episodeID string) error {
	if strings.TrimSpace(sourceID) == "" || strings.TrimSpace(itemID) == "" {
		return errors.New("缺少播放源或作品 ID")
	}
	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) {
		return errors.New("未找到可访问的播放源")
	}
	defer a.invalidatePlayDetailCache(sourceID, itemID)

	if hp, ok := a.registry.AsHistory(src.Type); ok {
		a.playbackSendMu.Lock()
		defer a.playbackSendMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		targets := []string{episodeID}
		if episodeID == "" {
			provider, err := a.registry.Get(src.Type)
			if err != nil {
				return err
			}
			detail, err := provider.GetPlayDetail(ctx, *src, itemID)
			if err != nil {
				return err
			}
			if detail == nil {
				return errors.New("未找到对应的作品")
			}
			targets = targets[:0]
			bulkSeriesReset := src.Type == model.SourceEmby || src.Type == model.SourceJellyfin || src.Type == model.SourcePlex
			if bulkSeriesReset {
				// Emby/Jellyfin/Plex 对整部剧执行未看操作即可一次性重置全部分集的已看状态，
				// 仅需额外清除仍带有中途续播进度（PositionSec > 0）的分集，避免长篇剧集产生上百次串行请求。
				targets = append(targets, itemID)
				if detail.Item.MediaType == "series" {
					for _, ep := range detail.Episodes {
						if ep.PositionSec > 0 {
							targets = append(targets, ep.ID)
						}
					}
				}
			} else {
				if detail.Item.MediaType == "series" {
					// 其余远端插件可能按分集独立保存状态，重置剧集条目不能代替清除这些记录。
					for _, ep := range detail.Episodes {
						if ep.Played || ep.PositionSec > 0 {
							targets = append(targets, ep.ID)
						}
					}
				}
				targets = append(targets, itemID)
			}
		}

		seen := map[string]bool{}
		for _, id := range targets {
			// Emby/Jellyfin 和 Plex 的多个视频版本共享服务端观看记录。
			switch src.Type {
			case model.SourceEmby, model.SourceJellyfin, model.SourcePlex:
				id, _, _ = strings.Cut(id, "::")
			}
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			if err := hp.ClearWatchHistory(ctx, *src, id); err != nil {
				return fmt.Errorf("未能清除全部选定记录：%w", err)
			}
			_ = a.store.DeletePlaybackCheckpoint(context.Background(), src.ID, playbackEpisodeKey(src.Type, id))
		}
		if episodeID == "" {
			_ = a.store.DeletePlaybackCheckpointsByItem(context.Background(), src.ID, itemID)
		}
	}
	if err := a.store.SetPlayed(sourceID, itemID, episodeID, false); err != nil {
		return err
	}
	a.scheduleAutoWebDAVPushForSource(sourceID, "delete-history")
	return nil
}

// ClearWatchHistory 只操作确认框列出的远端源；空列表明确表示仅清理本机。
func (a *App) ClearWatchHistory(sourceID string, remoteIDs []string) error {
	// 先取得全部目标，远端不可用时不先删除本机数据。
	type plan struct {
		src model.MediaSource
		ids []string
	}
	var plans []plan
	seen := map[string]bool{}
	for _, id := range remoteIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		src, err := a.store.GetSource(id)
		if err != nil {
			return err
		}
		if src == nil || !isRemoteHistorySource(src.Type) || (sourceID != "" && sourceID != id) {
			return errors.New("播放源已变化，请重新确认")
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		var ids []string
		if src.Type == model.SourcePlex {
			ids, err = a.plex.HistoryTargets(ctx, *src)
		} else {
			ids, err = a.emby.HistoryTargets(ctx, *src)
		}
		cancel()
		if err != nil {
			return fmt.Errorf("读取 %s 的观看记录失败：%w", src.Name, err)
		}
		plans = append(plans, plan{*src, ids})
	}
	if sourceID != "" && len(plans) == 0 {
		src, err := a.store.GetSource(sourceID)
		if err != nil {
			return err
		}
		if src == nil || isRemoteHistorySource(src.Type) {
			return errors.New("请重新确认要清理的远端播放源")
		}
	}
	cleared := 0
	for _, p := range plans {
		for _, id := range p.ids {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			var err error
			if p.src.Type == model.SourcePlex {
				err = a.plex.ClearWatchRecord(ctx, p.src, id)
			} else {
				err = a.emby.ClearWatchRecord(ctx, p.src, id)
			}
			cancel()
			if err != nil {
				return fmt.Errorf("已处理 %d 条，清理 %s 失败：%w", cleared, p.src.Name, err)
			}
			cleared++
		}
	}
	// 服务端清除成功后，同步清除本机记录，避免旧快照恢复观看历史。
	if err := a.store.ClearWatchHistoryBySource(sourceID); err != nil {
		return err
	}
	a.scheduleAutoWebDAVPushForSource(sourceID, "clear-history")
	return nil
}

func (a *App) hydrateItemURLs(item *model.MediaItem) {
	item.PosterURL = a.stream.FileURL(item.PosterPath)
	item.BackdropURL = a.stream.FileURL(item.BackdropPath)
	item.LogoURL = a.stream.FileURL(item.LogoPath)
}

// collectLocalBackdropURLs 扫描本地作品目录及 extrafanart 子目录中的多张背景图，供详情页定时淡入淡出轮播。
func (a *App) collectLocalBackdropURLs(item *model.MediaItem) []string {
	if item == nil {
		return nil
	}
	seen := make(map[string]struct{}, 8)
	out := make([]string, 0, 8)
	addPath := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		key := filepath.Clean(p)
		if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if _, ok := seen[key]; ok {
			return
		}
		u := a.stream.FileURL(p)
		if u == "" {
			return
		}
		seen[key] = struct{}{}
		out = append(out, u)
	}

	if item.BackdropPath != "" {
		addPath(item.BackdropPath)
	}
	for _, bp := range item.BackdropPaths {
		addPath(bp)
	}
	dir := strings.TrimSpace(item.DirPath)
	if dir == "" {
		return out
	}
	isImgExt := func(name string) bool {
		switch strings.ToLower(filepath.Ext(name)) {
		case ".jpg", ".jpeg", ".png", ".webp", ".gif":
			return true
		default:
			return false
		}
	}
	isBackdropName := func(name string) bool {
		stem := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
		return strings.HasPrefix(stem, "fanart") ||
			strings.HasPrefix(stem, "backdrop") ||
			strings.HasPrefix(stem, "background")
	}

	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				if strings.EqualFold(e.Name(), "extrafanart") {
					subDir := filepath.Join(dir, e.Name())
					if subEntries, sErr := os.ReadDir(subDir); sErr == nil {
						for _, se := range subEntries {
							if !se.IsDir() && isImgExt(se.Name()) {
								addPath(filepath.Join(subDir, se.Name()))
								if len(out) >= 12 {
									return out
								}
							}
						}
					}
				}
				continue
			}
			if isImgExt(e.Name()) && isBackdropName(e.Name()) {
				addPath(filepath.Join(dir, e.Name()))
				if len(out) >= 12 {
					return out
				}
			}
		}
	}
	return out
}

// hydrateHistoryItemMedia 统一修复观看历史与继续观看条目的封面/剧照 URL：
// 1) 本地或已在本机扫描的远程文件系统源优先用本机 PosterPath/BackdropPath；
// 2) 本机索引没有图片时，用历史快照中的同步引用或旧地址恢复。
func (a *App) hydrateHistoryItemMedia(item *model.MediaItem) {
	if item == nil {
		return
	}
	if isLocalIndexedSource(item.SourceType) {
		if item.PosterPath != "" {
			item.PosterURL = a.stream.FileURL(item.PosterPath)
		} else {
			item.PosterURL = a.remapStreamURL(item.PosterURL)
		}
		if item.BackdropPath != "" {
			item.BackdropURL = a.stream.FileURL(item.BackdropPath)
		} else {
			item.BackdropURL = a.remapStreamURL(item.BackdropURL)
		}
		if item.LogoPath != "" {
			item.LogoURL = a.stream.FileURL(item.LogoPath)
		} else {
			item.LogoURL = a.remapStreamURL(item.LogoURL)
		}
		return
	}
	item.PosterURL = a.remapStreamURL(item.PosterURL)
	item.BackdropURL = a.remapStreamURL(item.BackdropURL)
	item.LogoURL = a.remapStreamURL(item.LogoURL)
}

// remapStreamURL 从同步图片引用生成访问地址，旧版保存在本机的快照也可在重启后继续使用。
func (a *App) remapStreamURL(raw string) string {
	if raw == "" || a.stream == nil {
		return raw
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "http://127.0.0.1:") {
		ref := model.PortableHistoryImageURL(raw)
		if name, ok := strings.CutPrefix(ref, model.HistoryTMDBImagePrefix); ok && a.paths != nil && a.paths.CacheDir != "" {
			return a.stream.FileURL(filepath.Join(a.paths.CacheDir, "tmdb", name))
		}
		if strings.HasPrefix(ref, model.HistoryRemoteImagePath+"?") {
			return a.stream.BaseURL() + ref
		}
		// 旧的本机快照仍可能指向当前设备的文件，只替换监听地址。
		if rest, ok := strings.CutPrefix(raw, "http://127.0.0.1:"); ok {
			if i := strings.IndexByte(rest, '/'); i > 0 {
				return a.stream.BaseURL() + rest[i:]
			}
		}
		return ""
	}
	return raw
}

const alternateCandidateLimit = 12

// FindAlternateSourceWorks 按 SQLite 索引、ANI-RSS 订阅身份或服务端元数据 ID 查找同一作品。
func (a *App) FindAlternateSourceWorks(sourceID string, work model.WorkIdentity, originalTitle string) (matches []model.MediaItem, err error) {
	defer func() {
		cfg, _ := a.store.GetSettings()
		matches = a.filterMediaShelves(matches, cfg.RelatedHiddenShelves, sourceID)
	}()
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return nil, err
	}
	if src == nil || !a.isSourceVisible(*src) {
		return []model.MediaItem{}, nil
	}
	if isLocalIndexedSource(src.Type) {
		items, err := a.store.FindIndexedWorkMatches(*src, work, alternateCandidateLimit)
		for i := range items {
			a.hydrateItemURLs(&items[i])
		}
		return items, err
	}
	if src.Type == model.SourceAniRSS {
		items, _, err := requestWithSourceLine(a, *src, 8*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.MediaItem, error) {
			return a.anirss.FindMatchingWorks(ctx, candidate, work, originalTitle, alternateCandidateLimit)
		})
		if !a.isSourceVisible(*src) {
			return []model.MediaItem{}, nil
		}
		return items, err
	}
	if work.TMDBID <= 0 && work.BangumiID <= 0 {
		return []model.MediaItem{}, nil
	}
	var find func(context.Context, model.MediaSource) ([]model.MediaItem, error)
	if isRemoteFavoriteSource(src.Type) {
		find = func(ctx context.Context, candidate model.MediaSource) ([]model.MediaItem, error) {
			return a.emby.FindMatchingWorksByID(ctx, candidate, work, alternateCandidateLimit)
		}
	} else if src.Type == model.SourcePlex {
		find = func(ctx context.Context, candidate model.MediaSource) ([]model.MediaItem, error) {
			return a.plex.FindMatchingWorksByID(ctx, candidate, work, alternateCandidateLimit)
		}
	} else if provider, err := a.registry.Get(src.Type); err == nil {
		if plugin, ok := provider.(interface {
			HasCapability(string) bool
			FindWorksByID(context.Context, model.MediaSource, model.WorkIdentity, int) ([]model.MediaItem, error)
		}); ok && plugin.HasCapability("workIdentity") {
			find = func(ctx context.Context, candidate model.MediaSource) ([]model.MediaItem, error) {
				return plugin.FindWorksByID(ctx, candidate, work, alternateCandidateLimit)
			}
		}
	}
	if find == nil {
		return []model.MediaItem{}, nil
	}
	items, _, err := requestWithSourceLine(a, *src, 8*time.Second, find)
	if err != nil || !a.isSourceVisible(*src) {
		return []model.MediaItem{}, err
	}
	work.Title = ""
	return slices.DeleteFunc(items, func(item model.MediaItem) bool {
		return !work.MatchesWork(item.MediaType, item.Title, item.Year, item.TMDBID, item.BangumiID)
	}), nil
}

// SearchAlternateSourceCandidates 使用较小的搜索上限，普通全库搜索继续沿用原有范围。
func (a *App) SearchAlternateSourceCandidates(sourceID, title string) (matches []model.MediaItem, err error) {
	defer func() {
		cfg, _ := a.store.GetSettings()
		matches = a.filterMediaShelves(matches, cfg.RelatedHiddenShelves, sourceID)
	}()
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return nil, err
	}
	if src == nil || !a.isSourceVisible(*src) || strings.TrimSpace(title) == "" {
		return []model.MediaItem{}, nil
	}
	provider, ok := a.registry.AsSearch(src.Type)
	if !ok {
		return []model.MediaItem{}, nil
	}
	items, _, err := requestWithSourceLine(a, *src, 8*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.MediaItem, error) {
		switch src.Type {
		case model.SourceEmby, model.SourceJellyfin:
			return a.emby.SearchItemsLimited(ctx, candidate, title, alternateCandidateLimit)
		case model.SourcePlex:
			return a.plex.SearchItemsLimited(ctx, candidate, title, alternateCandidateLimit)
		default:
			if limited, ok := provider.(interface {
				SearchItemsLimited(context.Context, model.MediaSource, string, int) ([]model.MediaItem, error)
			}); ok {
				return limited.SearchItemsLimited(ctx, candidate, title, alternateCandidateLimit)
			}
			return provider.SearchItems(ctx, candidate, title)
		}
	})
	if err != nil || !a.isSourceVisible(*src) {
		return []model.MediaItem{}, err
	}
	items = items[:min(len(items), alternateCandidateLimit)]
	for i := range items {
		items[i].SourceID = src.ID
	}
	return items, nil
}

// externalWorkTitles resolves shared metadata once when a Jellyfin source needs search hints.
func (a *App) externalWorkTitles(ctx context.Context, work model.WorkIdentity) []string {
	var bangumiTitles, tmdbTitles []string
	var jobs sync.WaitGroup
	if work.BangumiID > 0 && a.bangumi != nil {
		jobs.Go(func() {
			bangumiTitles, _ = a.bangumi.SubjectTitles(ctx, work.BangumiID)
		})
	}
	if cfg, err := a.store.GetSettings(); work.TMDBID > 0 && err == nil && strings.TrimSpace(cfg.TMDBAPIKey) != "" {
		jobs.Go(func() {
			client := scraper.NewClient(scraper.Config{APIKey: cfg.TMDBAPIKey, Language: cfg.TMDBLanguage})
			types := []string{work.MediaType}
			if work.MediaType == "" {
				types = []string{model.MediaSeries, model.MediaMovie}
			}
			for _, mediaType := range types {
				titles, _ := client.MediaTitles(ctx, work.TMDBID, mediaType)
				tmdbTitles = append(tmdbTitles, titles...)
			}
		})
	}
	jobs.Wait()
	var titles []string
	for _, title := range append(bangumiTitles, tmdbTitles...) {
		title = strings.TrimSpace(title)
		if title != "" && !slices.Contains(titles, title) {
			titles = append(titles, title)
		}
	}
	return titles
}

// ResolveMediaByExternalID 按 TMDB ID 或 Bangumi ID 在所有可见播放源（本地库 + Emby/Jellyfin/Plex）中定位作品。
func (a *App) ResolveMediaByExternalID(tmdbID, bangumiID int, mediaType string) (*model.MediaItem, error) {
	if tmdbID <= 0 && bangumiID <= 0 {
		return nil, errors.New("缺少 tmdbId 或 bangumiId")
	}

	// 1. 优先查本地索引库（本地目录 / WebDAV / SMB / NFS / OpenList）
	if item, err := a.store.FindLocalItemByExternalID(tmdbID, bangumiID, mediaType); err == nil && item != nil {
		if src, sErr := a.store.GetSource(item.SourceID); sErr == nil && a.isSourceVisible(*src) {
			a.hydrateItemURLs(item)
			return item, nil
		}
	}

	// 2. 并发查询可见源，Jellyfin 和 Plex 按需共用片名解析。
	sources, err := a.store.ListSources()
	if err != nil {
		return nil, err
	}
	var remoteSources []model.MediaSource
	for _, s := range sources {
		if !a.isSourceVisible(s) {
			continue
		}
		if (s.Type == model.SourceEmby || s.Type == model.SourceJellyfin) && a.emby != nil ||
			s.Type == model.SourcePlex && a.plex != nil {
			remoteSources = append(remoteSources, s)
		}
	}
	if len(remoteSources) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		work := model.WorkIdentity{MediaType: mediaType, TMDBID: tmdbID, BangumiID: bangumiID}
		getTitles := sync.OnceValue(func() []string {
			metadataCtx, cancelMetadata := context.WithTimeout(ctx, 3*time.Second)
			defer cancelMetadata()
			return a.externalWorkTitles(metadataCtx, work)
		})
		resCh := make(chan *model.MediaItem, len(remoteSources))
		var wg sync.WaitGroup
		for _, src := range remoteSources {
			wg.Add(1)
			go func(s model.MediaSource) {
				defer wg.Done()
				var found *model.MediaItem
				var lookupErr error
				switch s.Type {
				case model.SourcePlex:
					found, lookupErr = a.plex.FindByExternalID(ctx, s, work, getTitles)
				case model.SourceJellyfin:
					found, lookupErr = a.emby.FindByExternalID(ctx, s, work, getTitles())
				case model.SourceEmby:
					found, lookupErr = a.emby.FindByExternalID(ctx, s, work, nil)
				}
				if lookupErr == nil && found != nil {
					select {
					case resCh <- found:
					default:
					}
				}
			}(src)
		}
		go func() {
			wg.Wait()
			close(resCh)
		}()
		if found, ok := <-resCh; ok && found != nil {
			return found, nil
		}
	}

	return nil, errors.New("当前媒体库中未找到匹配的作品")
}

// ---- 播放内核与画质控制 ----
