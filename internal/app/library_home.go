package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/mediafs"
	"github.com/wushuo894/ani-kino/internal/model"
	"golang.org/x/sync/errgroup"
)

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
		if cleanItem == cleanRoot || strings.HasPrefix(cleanItem, strings.TrimRight(cleanRoot, sep)+sep) {
			if len(cleanRoot) > bestLen {
				bestLen = len(cleanRoot)
				bestIdx = i
			}
		}
	}
	return bestIdx
}
