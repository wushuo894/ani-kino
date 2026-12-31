package app

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

// queryShelfPageDefault 只接受播放源可以在分页前执行的筛选和排序。
func (a *App) queryShelfPageDefault(sourceID, shelfID, sortKey string, ascending bool, start int, filter model.ShelfFilter) (model.MediaShelfPage, error) {
	return a.queryShelfPage(context.Background(), sourceID, shelfID, sortKey, ascending, start, filter, "")
}

// QueryShelfBrowsePage 将插件游标绑定到当前页面的浏览会话。
func (a *App) QueryShelfBrowsePage(ctx context.Context, sourceID, shelfID, sortKey string, ascending bool, start int, filter model.ShelfFilter, session string) (model.MediaShelfPage, error) {
	return a.queryShelfPage(ctx, sourceID, shelfID, sortKey, ascending, start, filter, session)
}

// queryShelfPage 统一校验来源并沿用当前请求的取消信号。
func (a *App) queryShelfPage(ctx context.Context, sourceID, shelfID, sortKey string, ascending bool, start int, filter model.ShelfFilter, session string) (model.MediaShelfPage, error) {
	if err := ctx.Err(); err != nil {
		return model.MediaShelfPage{}, err
	}
	src, err := a.store.GetSourceContext(ctx, sourceID)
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
		if err != nil {
			return page, err
		}
		for i := range page.Items {
			// 被替换的搜索不再生成图片地址。
			if err := ctx.Err(); err != nil {
				return model.MediaShelfPage{}, err
			}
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
func (a *App) BrowseShelfFolder(ctx context.Context, sourceID, shelfID, folderID string, start int) (model.FolderBrowseResult, error) {
	out := model.FolderBrowseResult{FolderID: folderID, Entries: []model.FolderEntry{}}
	src, err := a.store.GetSourceContext(ctx, sourceID)
	if err != nil {
		return out, err
	}
	if src == nil || !a.isSourceVisible(*src) || start < 0 {
		return out, errors.New("当前媒体库无法浏览文件夹")
	}

	if isLocalIndexedSource(src.Type) {
		out, err = a.store.QueryLocalFolderContext(ctx, *src, shelfID, folderID, start)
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

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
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
func (a *App) ListShelfCollections(ctx context.Context, sourceID, shelfID string, start int, keyword string) (model.FolderBrowseResult, error) {
	out := model.FolderBrowseResult{Entries: []model.FolderEntry{}}
	src, err := a.store.GetSourceContext(ctx, sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) || shelfID == "" || start < 0 {
		return out, err
	}
	if isLocalIndexedSource(src.Type) {
		return a.store.ListLocalShelfCollectionsContext(ctx, *src, shelfID, keyword, start)
	}
	page, _, err := requestWithSourceLineContext(ctx, a, *src, 20*time.Second, func(ctx context.Context, candidate model.MediaSource) (model.FolderBrowseResult, error) {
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
func (a *App) ListCollectionPage(ctx context.Context, sourceID, shelfID, collectionID string, start int, keyword string) (model.MediaShelfPage, error) {
	out := model.MediaShelfPage{Start: start, Items: []model.MediaItem{}}
	src, err := a.store.GetSourceContext(ctx, sourceID)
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
		return a.queryShelfPage(ctx, sourceID, shelfID, "updated", false, start, filter, "")
	}
	page, _, err := requestWithSourceLineContext(ctx, a, *src, 20*time.Second, func(ctx context.Context, candidate model.MediaSource) (model.MediaShelfPage, error) {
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
