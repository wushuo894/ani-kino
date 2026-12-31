package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
	"github.com/wushuo894/ani-kino/internal/scraper"
)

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
