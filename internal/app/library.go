package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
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

// applyLocalFavorites 为使用本地收藏存储的播放源（Plex / ANI-RSS 等）回填收藏标记。
func (a *App) applyLocalFavorites(items []model.MediaItem) {
	if len(items) == 0 {
		return
	}
	favs, err := a.store.ListFavorites()
	if err != nil || len(favs) == 0 {
		return
	}
	favSet := make(map[string]bool, len(favs))
	for _, f := range favs {
		favSet[f.SourceID+":"+f.ItemID] = true
	}
	for i := range items {
		if !isRemoteFavoriteSource(items[i].SourceType) && favSet[items[i].SourceID+":"+items[i].ID] {
			items[i].Favorite = true
		}
	}
}

// ListLocalSearchItems 提供全库搜索使用的可见本地索引，不访问远端媒体服务。
func (a *App) ListLocalSearchItems() ([]model.MediaItem, error) {
	rawLocalItems, err := a.store.ListLocalItems("")
	if err != nil {
		return nil, err
	}
	hiddenSet := a.hiddenSourceIDSet()
	items := make([]model.MediaItem, 0, len(rawLocalItems))
	for i := range rawLocalItems {
		if hiddenSet[rawLocalItems[i].SourceID] {
			continue
		}
		a.hydrateItemURLs(&rawLocalItems[i])
		items = append(items, rawLocalItems[i])
	}
	return items, nil
}

// ListItems 返回指定播放源（为空时聚合全部播放源）的媒体列表。
func (a *App) ListItems(sourceID string) ([]model.MediaItem, error) {
	if sourceID != "" {
		src, err := a.store.GetSource(sourceID)
		if err != nil {
			return nil, err
		}
		if !a.isSourceVisible(*src) {
			return []model.MediaItem{}, nil
		}
		if !isLocalIndexedSource(src.Type) {
			provider, pErr := a.registry.Get(src.Type)
			if pErr != nil {
				return nil, pErr
			}
			list, _, err := requestWithSourceLine(a, *src, 20*time.Second, provider.ListItems)
			if err != nil {
				log.Printf("[AniKino][Library] ListItems(%s/%s) 失败：%v", src.Type, src.Name, err)
			} else if !a.hasRemoteFavorite(src.Type) {
				a.applyLocalFavorites(list)
			}
			return list, err
		}
		items, err := a.store.ListLocalItems(sourceID)
		if err != nil {
			return nil, err
		}
		for i := range items {
			items[i].SourceType = src.Type
			a.hydrateItemURLs(&items[i])
		}
		return items, nil
	}

	// 全部视图：合并本地播放源与所有已配置的 Emby / Jellyfin / Plex / ANI-RSS 源（跳过隐藏源）
	items, err := a.ListLocalSearchItems()
	if err != nil {
		return nil, err
	}
	rawSources, _ := a.store.ListSources()
	sources := a.filterVisibleSources(rawSources)
	if len(sources) > 0 {
		results := make([][]model.MediaItem, len(sources))
		var wg sync.WaitGroup
		for idx, src := range sources {
			if isLocalIndexedSource(src.Type) {
				continue
			}
			provider, pErr := a.registry.Get(src.Type)
			if pErr != nil {
				continue
			}
			wg.Add(1)
			go func(i int, s model.MediaSource, p interface {
				ListItems(context.Context, model.MediaSource) ([]model.MediaItem, error)
			}) {
				defer wg.Done()
				remoteItems, _, err := requestWithSourceLine(a, s, 12*time.Second, p.ListItems)
				if err == nil {
					if !a.hasRemoteFavorite(s.Type) {
						a.applyLocalFavorites(remoteItems)
					}
					results[i] = remoteItems
				} else {
					log.Printf("[AniKino][Library] ListItems(%s/%s) 失败：%v", s.Type, s.Name, err)
				}
			}(idx, src, provider)
		}
		wg.Wait()
		for _, batch := range results {
			if len(batch) > 0 {
				items = append(items, batch...)
			}
		}
	}
	return items, nil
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

	// 多个 ANI-RSS 实例时按星期合并
	var merged []model.ScheduleDay
	for _, src := range targets {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		days, err := a.anirss.ListSchedule(ctx, src, now)
		cancel()
		if err != nil || len(days) == 0 {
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

// ListHomeShelves 返回首页按媒体库分排展示的横向海报货架（Emby/Jellyfin/Plex 真实媒体库 + 本地源按添加的目录拆分媒体库）。
func (a *App) ListHomeShelves(sourceID string) ([]model.MediaShelf, error) {
	shelves := make([]model.MediaShelf, 0)

	buildLocalSourceShelves := func(src model.MediaSource) []model.MediaShelf {
		items, err := a.store.ListLocalItems(src.ID)
		if err != nil || len(items) == 0 {
			return nil
		}
		for i := range items {
			items[i].SourceType = src.Type
		}

		// 若未配置多目录，直接以播放源名称作为单个媒体库
		if len(src.LocalPaths) == 0 {
			return []model.MediaShelf{
				a.buildLocalDirShelf(
					fmt.Sprintf("local-dir:%s:all", src.ID),
					src.ID,
					src.Name,
					items,
				),
			}
		}

		buckets := make([][]model.MediaItem, len(src.LocalPaths))
		orphans := make([]model.MediaItem, 0)
		for _, it := range items {
			idx := matchLocalRootIndex(it.DirPath, src.LocalPaths)
			if idx >= 0 {
				buckets[idx] = append(buckets[idx], it)
			} else {
				orphans = append(orphans, it)
			}
		}

		out := make([]model.MediaShelf, 0, len(src.LocalPaths)+1)
		for idx, rootDir := range src.LocalPaths {
			if len(buckets[idx]) == 0 {
				continue
			}
			title := filepath.Base(filepath.Clean(rootDir))
			if title == "" || title == "." || title == string(filepath.Separator) {
				title = src.Name
			}
			out = append(out, a.buildLocalDirShelf(
				fmt.Sprintf("local-dir:%s:%d", src.ID, idx),
				src.ID,
				title,
				buckets[idx],
			))
		}
		if len(orphans) > 0 {
			out = append(out, a.buildLocalDirShelf(
				fmt.Sprintf("local-dir:%s:other", src.ID),
				src.ID,
				src.Name,
				orphans,
			))
		}
		return out
	}

	if sourceID != "" {
		src, err := a.store.GetSource(sourceID)
		if err != nil || !a.isSourceVisible(*src) {
			return shelves, nil
		}
		if sp, ok := a.registry.AsShelf(src.Type); ok {
			out, _, err := requestWithSourceLine(a, *src, 20*time.Second, sp.ListHomeShelves)
			if err != nil {
				log.Printf("[AniKino][Library] ListHomeShelves(%s/%s) 失败：%v", src.Type, src.Name, err)
			}
			return out, err
		}
		return append(shelves, buildLocalSourceShelves(*src)...), nil
	}

	rawShelfSources, _ := a.store.ListSources()
	sources := a.filterVisibleSources(rawShelfSources)
	if len(sources) > 0 {
		results := make([][]model.MediaShelf, len(sources))
		var wg sync.WaitGroup
		for idx, src := range sources {
			if sp, ok := a.registry.AsShelf(src.Type); ok {
				wg.Add(1)
				go func(i int, s model.MediaSource, provider interface {
					ListHomeShelves(context.Context, model.MediaSource) ([]model.MediaShelf, error)
				}) {
					defer wg.Done()
					remoteShelves, _, err := requestWithSourceLine(a, s, 15*time.Second, provider.ListHomeShelves)
					if err == nil {
						results[i] = remoteShelves
					} else {
						log.Printf("[AniKino][Library] ListHomeShelves(%s/%s) 失败：%v", s.Type, s.Name, err)
					}
				}(idx, src, sp)
			} else if isLocalIndexedSource(src.Type) {
				results[idx] = buildLocalSourceShelves(src)
			}
		}
		wg.Wait()
		for _, batch := range results {
			if len(batch) > 0 {
				shelves = append(shelves, batch...)
			}
		}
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

// ListShelfItems 按具体媒体库（shelfID）拉取该库全部作品。
func (a *App) ListShelfItems(sourceID, shelfID string) ([]model.MediaItem, error) {
	if strings.HasPrefix(shelfID, "local-dir:") {
		parts := strings.SplitN(shelfID, ":", 3)
		if len(parts) == 3 {
			sid := parts[1]
			key := parts[2]
			src, err := a.store.GetSource(sid)
			if err != nil {
				return nil, err
			}
			all, err := a.store.ListLocalItems(sid)
			if err != nil {
				return nil, err
			}
			out := make([]model.MediaItem, 0, len(all))
			for i := range all {
				a.hydrateItemURLs(&all[i])
				if key == "all" {
					out = append(out, all[i])
					continue
				}
				idx := matchLocalRootIndex(all[i].DirPath, src.LocalPaths)
				if key == "other" {
					if idx < 0 {
						out = append(out, all[i])
					}
					continue
				}
				if fmt.Sprintf("%d", idx) == key {
					out = append(out, all[i])
				}
			}
			return out, nil
		}
	}
	if strings.HasPrefix(shelfID, "local-movies-") || strings.HasPrefix(shelfID, "local-series-") {
		wantType := model.MediaSeries
		if strings.HasPrefix(shelfID, "local-movies-") {
			wantType = model.MediaMovie
		}
		all, err := a.store.ListLocalItems(sourceID)
		if err != nil {
			return nil, err
		}
		out := make([]model.MediaItem, 0)
		for i := range all {
			if all[i].MediaType == wantType {
				a.hydrateItemURLs(&all[i])
				out = append(out, all[i])
			}
		}
		return out, nil
	}

	if sourceID != "" {
		src, err := a.store.GetSource(sourceID)
		if err != nil {
			return nil, err
		}
		if !a.isSourceVisible(*src) {
			return []model.MediaItem{}, nil
		}
		if sp, ok := a.registry.AsShelf(src.Type); ok {
			// Emby 和 Jellyfin 的二级媒体库可能需要多次分页请求。
			timeout := 20 * time.Second
			if src.Type == model.SourceEmby || src.Type == model.SourceJellyfin {
				timeout = time.Minute
			}
			items, _, err := requestWithSourceLine(a, *src, timeout, func(ctx context.Context, candidate model.MediaSource) ([]model.MediaItem, error) {
				return sp.ListShelfItems(ctx, candidate, shelfID)
			})
			return items, err
		}
	}
	return a.ListItems(sourceID)
}

// BrowseShelfFolder 按文件夹层级浏览指定二级媒体库（支持 Emby / Jellyfin / Plex / 本地 / 网盘全播放源）。
// folderID 为空时返回该媒体库根目录内容；非空时进入对应子目录。
func (a *App) BrowseShelfFolder(sourceID, shelfID, folderID string) (model.FolderBrowseResult, error) {
	sid := strings.TrimSpace(sourceID)
	shID := strings.TrimSpace(shelfID)
	fID := strings.TrimSpace(folderID)

	// 1. 本地 / 远程盘（WebDAV / OpenList / SMB / NFS）按已索引作品的 DirPath 构造目录树
	if strings.HasPrefix(shID, "local-dir:") || strings.HasPrefix(shID, "local-movies-") || strings.HasPrefix(shID, "local-series-") {
		return a.browseLocalShelfFolder(sid, shID, fID)
	}

	if sid == "" {
		return model.FolderBrowseResult{FolderID: fID, Entries: []model.FolderEntry{}}, nil
	}
	src, err := a.store.GetSource(sid)
	if err != nil || src == nil {
		return model.FolderBrowseResult{FolderID: fID, Entries: []model.FolderEntry{}}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		targetID := fID
		if targetID == "" {
			targetID = shID
		}
		return a.emby.ListFolderEntries(ctx, *src, targetID)
	case model.SourcePlex:
		return a.plex.ListFolderEntries(ctx, *src, shID, fID)
	default:
		// 其余不支持多级文件夹的源（如 ANI-RSS），退化为根目录平铺作品
		list, err := a.ListShelfItems(sid, shID)
		if err != nil {
			return model.FolderBrowseResult{FolderID: fID, Entries: []model.FolderEntry{}}, err
		}
		entries := make([]model.FolderEntry, 0, len(list))
		for i := range list {
			mi := list[i]
			entries = append(entries, model.FolderEntry{
				ID:        mi.ID,
				Name:      mi.Title,
				Kind:      "item",
				PosterURL: mi.PosterURL,
				Item:      &mi,
			})
		}
		return model.FolderBrowseResult{FolderID: fID, Entries: entries}, nil
	}
}

func (a *App) browseLocalShelfFolder(sourceID, shelfID, relFolder string) (model.FolderBrowseResult, error) {
	out := model.FolderBrowseResult{
		FolderID: relFolder,
		Entries:  []model.FolderEntry{},
	}

	resolvedSID := sourceID
	rootPrefix := ""
	if strings.HasPrefix(shelfID, "local-dir:") {
		parts := strings.SplitN(shelfID, ":", 3)
		if len(parts) == 3 {
			resolvedSID = parts[1]
			if src, err := a.store.GetSource(resolvedSID); err == nil && src != nil {
				if idx, convErr := strconv.Atoi(parts[2]); convErr == nil && idx >= 0 && idx < len(src.LocalPaths) {
					rootPrefix = strings.TrimRight(filepath.ToSlash(filepath.Clean(src.LocalPaths[idx])), "/")
				}
			}
		}
	}

	items, err := a.ListShelfItems(resolvedSID, shelfID)
	if err != nil {
		return out, err
	}

	curRel := strings.Trim(filepath.ToSlash(strings.TrimSpace(relFolder)), "/")
	if curRel != "" {
		segs := strings.Split(curRel, "/")
		out.Title = segs[len(segs)-1]
	}

	type folderAgg struct {
		id     string
		name   string
		count  int
		poster string
	}
	folderMap := make(map[string]*folderAgg)
	directItems := make([]model.FolderEntry, 0)

	for i := range items {
		mi := items[i]
		dirNorm := strings.TrimRight(filepath.ToSlash(filepath.Clean(mi.DirPath)), "/")
		rel := dirNorm
		if rootPrefix != "" {
			if dirNorm == rootPrefix {
				rel = ""
			} else if strings.HasPrefix(dirNorm, rootPrefix+"/") {
				rel = strings.TrimPrefix(dirNorm, rootPrefix+"/")
			}
		}
		rel = strings.Trim(rel, "/")

		// 过滤掉不在当前浏览路径下的作品
		var sub string
		if curRel == "" {
			sub = rel
		} else if rel == curRel {
			sub = ""
		} else if strings.HasPrefix(rel, curRel+"/") {
			sub = strings.TrimPrefix(rel, curRel+"/")
		} else {
			continue
		}

		if sub == "" || !strings.Contains(sub, "/") {
			// 位于当前目录或其直接作品目录的作品，直接以海报卡片呈现（无需再为单部作品多点一层目录）
			miCopy := mi
			directItems = append(directItems, model.FolderEntry{
				ID:        mi.ID,
				Name:      mi.Title,
				Kind:      "item",
				PosterURL: mi.PosterURL,
				Item:      &miCopy,
			})
			continue
		}

		// 存在更深一层目录结构，提取首段作为当前层的子文件夹
		seg := strings.SplitN(sub, "/", 2)[0]
		nextID := seg
		if curRel != "" {
			nextID = curRel + "/" + seg
		}
		agg := folderMap[nextID]
		if agg == nil {
			agg = &folderAgg{id: nextID, name: seg}
			folderMap[nextID] = agg
		}
		agg.count++
		if agg.poster == "" && mi.PosterURL != "" {
			agg.poster = mi.PosterURL
		}
	}

	folders := make([]model.FolderEntry, 0, len(folderMap))
	for _, f := range folderMap {
		folders = append(folders, model.FolderEntry{
			ID:        f.id,
			Name:      f.name,
			Kind:      "folder",
			ItemCount: f.count,
			PosterURL: f.poster,
		})
	}
	sort.Slice(folders, func(i, j int) bool {
		return strings.ToLower(folders[i].Name) < strings.ToLower(folders[j].Name)
	})
	sort.Slice(directItems, func(i, j int) bool {
		return strings.ToLower(directItems[i].Name) < strings.ToLower(directItems[j].Name)
	})

	out.Entries = append(out.Entries, folders...)
	out.Entries = append(out.Entries, directItems...)
	return out, nil
}

// ListShelfCollections 返回指定二级媒体库下的真实合集列表（Emby/Jellyfin BoxSet、Plex Collections、本地按 TMDB 合集聚合）。
func (a *App) ListShelfCollections(sourceID, shelfID string) ([]model.FolderEntry, error) {
	sid := strings.TrimSpace(sourceID)
	shID := strings.TrimSpace(shelfID)

	if strings.HasPrefix(shID, "local-dir:") || strings.HasPrefix(shID, "local-movies-") || strings.HasPrefix(shID, "local-series-") {
		resolvedSID := sid
		if strings.HasPrefix(shID, "local-dir:") {
			parts := strings.SplitN(shID, ":", 3)
			if len(parts) == 3 {
				resolvedSID = parts[1]
			}
		}
		items, err := a.ListShelfItems(resolvedSID, shID)
		if err != nil {
			return nil, err
		}
		type colAgg struct {
			name   string
			count  int
			poster string
		}
		aggMap := make(map[string]*colAgg)
		for i := range items {
			name := strings.TrimSpace(items[i].Collection)
			if name == "" {
				continue
			}
			cur := aggMap[name]
			if cur == nil {
				cur = &colAgg{name: name}
				aggMap[name] = cur
			}
			cur.count++
			if cur.poster == "" && items[i].PosterURL != "" {
				cur.poster = items[i].PosterURL
			}
		}
		out := make([]model.FolderEntry, 0, len(aggMap))
		for _, c := range aggMap {
			out = append(out, model.FolderEntry{
				ID:        "local-col:" + c.name,
				Name:      c.name,
				Kind:      "collection",
				ItemCount: c.count,
				PosterURL: c.poster,
			})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].ItemCount != out[j].ItemCount {
				return out[i].ItemCount > out[j].ItemCount
			}
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		})
		return out, nil
	}

	if sid == "" {
		return []model.FolderEntry{}, nil
	}
	src, err := a.store.GetSource(sid)
	if err != nil || src == nil {
		return []model.FolderEntry{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		return a.emby.ListCollections(ctx, *src, shID)
	case model.SourcePlex:
		return a.plex.ListCollections(ctx, *src, shID)
	default:
		return []model.FolderEntry{}, nil
	}
}

// ListCollectionItems 返回指定合集内的全部作品列表。
func (a *App) ListCollectionItems(sourceID, shelfID, collectionID string) ([]model.MediaItem, error) {
	sid := strings.TrimSpace(sourceID)
	shID := strings.TrimSpace(shelfID)
	cid := strings.TrimSpace(collectionID)
	if cid == "" {
		return []model.MediaItem{}, nil
	}

	if strings.HasPrefix(cid, "local-col:") {
		wantName := strings.TrimPrefix(cid, "local-col:")
		resolvedSID := sid
		if strings.HasPrefix(shID, "local-dir:") {
			parts := strings.SplitN(shID, ":", 3)
			if len(parts) == 3 {
				resolvedSID = parts[1]
			}
		}
		items, err := a.ListShelfItems(resolvedSID, shID)
		if err != nil {
			return nil, err
		}
		out := make([]model.MediaItem, 0)
		for i := range items {
			if strings.TrimSpace(items[i].Collection) == wantName {
				out = append(out, items[i])
			}
		}
		return out, nil
	}

	if sid == "" {
		return []model.MediaItem{}, nil
	}
	src, err := a.store.GetSource(sid)
	if err != nil || src == nil {
		return []model.MediaItem{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		return a.emby.ListShelfItems(ctx, *src, cid)
	case model.SourcePlex:
		return a.plex.ListCollectionItems(ctx, *src, cid)
	default:
		return []model.MediaItem{}, nil
	}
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
				permissionCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				res.IsAdmin = a.isSourceAdmin(permissionCtx, *src)
				cancel()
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
		for j := range eps[i].Subtitles {
			eps[i].Subtitles[j].URL = a.stream.FileURL(eps[i].Subtitles[j].FilePath)
		}
	}

	detail.Item = *item
	detail.Episodes = eps
	detail.IsAdmin = true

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

// ToggleFavorite 切换作品收藏状态：Emby / Jellyfin 纯走服务端接口，其余源走本地存储。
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
func (a *App) SetPlayed(sourceID, itemID, episodeID string, played bool) error {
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
				if err := rp.SetPlayed(ctx, *src, itemID, targetEp, played); err != nil {
					return err
				}
				a.invalidatePlayDetailCache(sourceID, itemID)
				if err := a.store.SetPlayed(sourceID, itemID, episodeID, played); err != nil {
					return err
				}
				a.scheduleAutoWebDAVPushForSource(sourceID, "set-played")
				return nil
			}
		}
	}
	if err := a.store.SetPlayed(sourceID, itemID, episodeID, played); err != nil {
		return err
	}
	a.invalidatePlayDetailCache(sourceID, itemID)
	a.scheduleAutoWebDAVPushForSource(sourceID, "set-played")
	return nil
}

// ListContinueWatching 返回首页继续观看列表（Emby/Jellyfin/Plex 纯走服务端，本地/ANI-RSS 走本地存储）。
func (a *App) ListContinueWatching(sourceID string, limit int) ([]model.ContinueWatchingItem, error) {
	if limit <= 0 {
		limit = 24
	}
	list := make([]model.ContinueWatchingItem, 0)
	seen := map[[2]string]bool{}

	if sourceID == "" {
		hiddenSet := a.hiddenSourceIDSet()
		// 本机记录已在 SQL 限量前排除服务端快照，随后与各服务端的续播结果合并。
		if localList, err := a.store.ListContinueWatchingForSource("", limit); err == nil {
			for i := range localList {
				if isRemoteHistorySource(localList[i].Item.SourceType) {
					continue
				}
				if hiddenSet[localList[i].Item.SourceID] {
					continue
				}
				a.hydrateHistoryItemMedia(&localList[i].Item)
				seen[[2]string{localList[i].Item.SourceID, localList[i].Item.ID}] = true
				list = append(list, localList[i])
			}
		}
		rawSources, _ := a.store.ListSources()
		sources := a.filterVisibleSources(rawSources)
		if len(sources) > 0 {
			results := make([][]model.ContinueWatchingItem, len(sources))
			var wg sync.WaitGroup
			for idx, src := range sources {
				hp, ok := a.registry.AsHistory(src.Type)
				if !ok {
					continue
				}
				wg.Add(1)
				go func(i int, s model.MediaSource, p interface {
					ListContinueWatching(context.Context, model.MediaSource, int) ([]model.ContinueWatchingItem, error)
				}) {
					defer wg.Done()
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					if remote, err := p.ListContinueWatching(ctx, s, limit); err == nil {
						results[i] = remote
					}
				}(idx, src, hp)
			}
			wg.Wait()
			for i, remote := range results {
				for _, r := range remote {
					// 查询用的播放源是续播记录的归属，服务端作品 ID 只在该源内唯一。
					r.Item.SourceID = sources[i].ID
					k := [2]string{r.Item.SourceID, r.Item.ID}
					if !seen[k] {
						seen[k] = true
						list = append(list, r)
					}
				}
			}
		}
		sort.SliceStable(list, func(i, j int) bool {
			return list[i].UpdatedAt > list[j].UpdatedAt
		})
		if len(list) > limit {
			list = list[:limit]
		}
		return a.withPendingPlayback(list, sourceID, limit, true), nil
	}

	src, err := a.store.GetSource(sourceID)
	if err != nil || src == nil || !a.isSourceVisible(*src) {
		return list, nil
	}
	if hp, ok := a.registry.AsHistory(src.Type); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		remote, remoteErr := hp.ListContinueWatching(ctx, *src, limit)
		local, _ := a.store.ListContinueWatchingForSource(sourceID, limit)
		list := a.withPendingPlayback(mergePlaybackLists(remote, local, limit), sourceID, limit, true)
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
	if limit <= 0 {
		limit = 60
	}
	if sourceID != "" {
		src, err := a.store.GetSource(sourceID)
		if err == nil && src != nil {
			if !a.isSourceVisible(*src) {
				return []model.ContinueWatchingItem{}, nil
			}
			if hp, ok := a.registry.AsHistory(src.Type); ok {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				remote, remoteErr := hp.ListWatchHistory(ctx, *src, limit)
				local, _ := a.store.ListWatchHistory(sourceID, limit)
				list := a.withPendingPlayback(mergePlaybackLists(remote, local, limit), sourceID, limit, false)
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

	// 全部播放源视角：聚合本地源 + 各 Emby / Jellyfin / Plex 服务端观看记录（跳过隐藏源）
	hiddenSet := a.hiddenSourceIDSet()
	out := make([]model.ContinueWatchingItem, 0)
	seen := map[string]bool{}
	if localList, err := a.store.ListContinueWatchingForSource("", limit); err == nil {
		for i := range localList {
			if isRemoteHistorySource(localList[i].Item.SourceType) {
				continue
			}
			if hiddenSet[localList[i].Item.SourceID] {
				continue
			}
			a.hydrateHistoryItemMedia(&localList[i].Item)
			k := localList[i].Item.SourceID + ":" + localList[i].Item.ID
			seen[k] = true
			out = append(out, localList[i])
		}
	}
	rawHistorySources, _ := a.store.ListSources()
	sources := a.filterVisibleSources(rawHistorySources)
	if len(sources) > 0 {
		results := make([][]model.ContinueWatchingItem, len(sources))
		var wg sync.WaitGroup
		for idx, src := range sources {
			hp, ok := a.registry.AsHistory(src.Type)
			if !ok {
				continue
			}
			wg.Add(1)
			go func(i int, s model.MediaSource, p interface {
				ListWatchHistory(context.Context, model.MediaSource, int) ([]model.ContinueWatchingItem, error)
			}) {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				if remote, err := p.ListWatchHistory(ctx, s, limit); err == nil {
					results[i] = remote
				}
			}(idx, src, hp)
		}
		wg.Wait()
		for _, remote := range results {
			for _, r := range remote {
				k := r.Item.SourceID + ":" + r.Item.ID
				if !seen[k] {
					seen[k] = true
					out = append(out, r)
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return a.withPendingPlayback(out, sourceID, limit, false), nil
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
		case ".jpg", ".jpeg", ".png", ".webp":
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
// 2) 若本机尚未扫描（例如跨设备云同步刚拉取完），保留快照 URL 并自动重映射旧端口与跨设备 TMDB 缓存路径。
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

// remapStreamURL 将历史快照中可能残留的旧随机端口（http://127.0.0.1:<oldPort>）重映射为当前流服务地址，
// 并将跨设备同步过来的 TMDB 缓存图片路径重定位到本机缓存目录（支持缺失时自动回源下载）。
func (a *App) remapStreamURL(raw string) string {
	if raw == "" || !strings.HasPrefix(raw, "http://127.0.0.1:") {
		return raw
	}
	rest := strings.TrimPrefix(raw, "http://127.0.0.1:")
	slashIdx := strings.IndexByte(rest, '/')
	if slashIdx <= 0 {
		return raw
	}
	remapped := a.stream.BaseURL() + rest[slashIdx:]
	if a.paths == nil || a.paths.CacheDir == "" || !strings.HasPrefix(rest[slashIdx:], "/stream/file?") {
		return remapped
	}
	u, err := url.Parse(remapped)
	if err != nil {
		return remapped
	}
	encoded := u.Query().Get("p")
	if encoded == "" {
		return remapped
	}
	decodedBytes, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return remapped
	}
	normalized := strings.ReplaceAll(string(decodedBytes), "\\", "/")
	const tmdbMarker = "/tmdb/"
	idx := strings.LastIndex(normalized, tmdbMarker)
	if idx < 0 {
		return remapped
	}
	fileName := normalized[idx+len(tmdbMarker):]
	if fileName == "" || strings.Contains(fileName, "/") || strings.Contains(fileName, "..") {
		return remapped
	}
	localTMDBPath := filepath.Join(a.paths.CacheDir, "tmdb", fileName)
	return a.stream.FileURL(localTMDBPath)
}

// ResolveMediaByExternalID 按 TMDB ID 或 Bangumi ID 在所有可见播放源（本地库 + Emby/Jellyfin）中定位作品。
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

	// 2. 并发查询所有可见的 Emby / Jellyfin 播放源（利用原生 AnyProviderIdEquals 参数）
	sources, err := a.store.ListSources()
	if err != nil {
		return nil, err
	}
	var embySources []model.MediaSource
	for _, s := range sources {
		if !a.isSourceVisible(s) {
			continue
		}
		if s.Type == model.SourceEmby || s.Type == model.SourceJellyfin {
			embySources = append(embySources, s)
		}
	}
	if len(embySources) > 0 && a.emby != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		resCh := make(chan *model.MediaItem, len(embySources))
		var wg sync.WaitGroup
		for _, src := range embySources {
			wg.Add(1)
			go func(s model.MediaSource) {
				defer wg.Done()
				if found, fErr := a.emby.FindByExternalID(ctx, s, tmdbID, bangumiID, mediaType); fErr == nil && found != nil {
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
