package app

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"golang.org/x/sync/errgroup"
)

type watchHistoryShelfGroup struct {
	source     model.MediaSource
	excluded   map[string]bool
	aniMembers map[string]bool
}

type watchHistoryLibraryLookup struct {
	source    model.MediaSource
	itemID    string
	libraryID string
}

// excludedShelvesBySource 将保存的组合键拆成来源与媒体库，按当前请求范围筛选。
func excludedShelvesBySource(keys []string, sourceID string) map[string]map[string]bool {
	out := make(map[string]map[string]bool)
	for _, key := range keys {
		id, shelf, ok := strings.Cut(key, ":")
		if !ok || id == "" || shelf == "" || (sourceID != "" && sourceID != id) {
			continue
		}
		if out[id] == nil {
			out[id] = make(map[string]bool)
		}
		out[id][shelf] = true
	}
	return out
}

// filterShelfEntries 只补查有隐藏设置的来源，并为同一作品的多条结果复用媒体库归属。
func filterShelfEntries[T any](a *App, records []T, excluded map[string]map[string]bool, itemOf func(T) model.MediaItem) []T {
	return filterShelfEntriesWithLookup(a, records, excluded, itemOf, true)
}

// filterShelfEntriesWithLookup 在中间快照只使用已知归属，等待最终结果再补查缺失的媒体库。
func filterShelfEntriesWithLookup[T any](a *App, records []T, excluded map[string]map[string]bool, itemOf func(T) model.MediaItem, lookupMissing bool) []T {
	return filterShelfEntriesContext(context.Background(), a, records, excluded, itemOf, lookupMissing)
}

// filterShelfEntriesContext 在查询取消时同步停止媒体库归属补查。
func filterShelfEntriesContext[T any](parent context.Context, a *App, records []T, excluded map[string]map[string]bool, itemOf func(T) model.MediaItem, lookupMissing bool) []T {
	if len(records) == 0 || len(excluded) == 0 {
		return records
	}
	sources, _ := a.store.ListSources()
	groups := make(map[string]*watchHistoryShelfGroup)
	for _, src := range sources {
		if shelves := excluded[src.ID]; len(shelves) > 0 {
			groups[src.ID] = &watchHistoryShelfGroup{source: src, excluded: shelves}
		}
	}

	// 先收集历史响应已知的媒体库 ID，只有缺失时才向服务器补查。
	type workKey struct{ sourceID, itemID string }
	libraries := make(map[workKey]*watchHistoryLibraryLookup)
	aniSources := make(map[string]*watchHistoryShelfGroup)
	for _, record := range records {
		item := itemOf(record)
		group := groups[item.SourceID]
		switch {
		case group == nil || isLocalIndexedSource(group.source.Type):
		case group.source.Type == model.SourceAniRSS:
			if !group.excluded["all"] {
				aniSources[item.SourceID] = group
			}
		default:
			key := workKey{item.SourceID, item.ID}
			lookup := libraries[key]
			if lookup == nil {
				lookup = &watchHistoryLibraryLookup{source: group.source, itemID: item.ID}
				libraries[key] = lookup
			}
			if item.LibraryID != "" {
				lookup.libraryID = item.LibraryID
			}
		}
	}

	if lookupMissing {
		// 对补查统一限时和限并发，服务器慢或离线时仍可返回其他观看记录。
		ctx, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		var jobs errgroup.Group
		jobs.SetLimit(8)
		for _, group := range aniSources {
			if a.anirss != nil {
				jobs.Go(func() error {
					group.aniMembers, _, _ = readWithinSourceLineBudget(ctx, a, group.source, 5*time.Second, func(ctx context.Context, src model.MediaSource) (map[string]bool, error) {
						return a.anirss.ListShelfMemberIDs(ctx, src, group.excluded)
					})
					return nil
				})
			}
		}
		for _, lookup := range libraries {
			if lookup.libraryID == "" && lookup.itemID != "" && ctx.Err() == nil {
				jobs.Go(func() error {
					lookup.libraryID = a.lookupShelfLibrary(ctx, lookup.source, lookup.itemID)
					return nil
				})
			}
		}
		_ = jobs.Wait()
	}

	return slices.DeleteFunc(records, func(record T) bool {
		item := itemOf(record)
		group := groups[item.SourceID]
		switch {
		case group == nil:
			return !lookupMissing && len(excluded[item.SourceID]) > 0
		case isLocalIndexedSource(group.source.Type):
			// 当旧快照缺少路径时，只能确认未分目录的整库归属。
			if item.DirPath == "" && len(group.source.LocalPaths) > 0 {
				return !lookupMissing
			}
			return group.excluded[resolveLocalShelfID(group.source, item.DirPath)]
		case group.source.Type == model.SourceAniRSS:
			return !lookupMissing || group.excluded["all"] || group.aniMembers[item.ID]
		default:
			if item.LibraryID != "" {
				return group.excluded[item.LibraryID]
			}
			libraryID := libraries[workKey{item.SourceID, item.ID}].libraryID
			return (!lookupMissing && libraryID == "") || group.excluded[libraryID]
		}
	})
}

// filterMediaShelves 为直接返回作品的入口应用同一套媒体库筛选。
func (a *App) filterMediaShelves(items []model.MediaItem, keys []string, sourceID string) []model.MediaItem {
	return filterShelfEntries(a, items, excludedShelvesBySource(keys, sourceID), func(item model.MediaItem) model.MediaItem { return item })
}

// filterPlaybackShelves 保留历史和续播条目的分集、时间点等记录数据。
func (a *App) filterPlaybackShelves(records []model.ContinueWatchingItem, excluded map[string]map[string]bool) []model.ContinueWatchingItem {
	return filterShelfEntries(a, records, excluded, func(record model.ContinueWatchingItem) model.MediaItem { return record.Item })
}

// lookupShelfLibrary 仅补查元数据，沿用 Emby 的媒体库缓存与各提供方的轻量作品接口。
func (a *App) lookupShelfLibrary(ctx context.Context, src model.MediaSource, itemID string) string {
	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		return a.embyItemLibraryID(ctx, src, itemID)
	case model.SourcePlex:
		if a.plex != nil {
			item, _ := a.plex.GetWorkSummary(ctx, src, itemID)
			return item.LibraryID
		}
	default:
		if a.registry != nil {
			provider, err := a.registry.Get(src.Type)
			if adapter, ok := provider.(interface {
				HasCapability(string) bool
				GetWorkSummary(context.Context, model.MediaSource, string) (model.MediaItem, error)
			}); err == nil && ok && adapter.HasCapability("workSummary") {
				item, _ := adapter.GetWorkSummary(ctx, src, itemID)
				return item.LibraryID
			}
		}
	}
	return ""
}
