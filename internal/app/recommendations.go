package app

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wushuo894/ani-kino/internal/bangumi"
	"github.com/wushuo894/ani-kino/internal/model"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"
)

const (
	similarLimit = 12
	seriesLimit  = 24
)

type recommendationResult struct {
	media   model.RelatedMedia
	expires time.Time
}

type recommendationCache struct {
	mu       sync.Mutex
	entries  map[string]recommendationResult
	revision uint64
	loads    singleflight.Group
}

// invalidate drops recommendations after metadata or source changes. Old requests may finish but cannot refill the cache.
func (c *recommendationCache) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.revision++
	clear(c.entries)
}

// load combines duplicate calls and keeps only a bounded set of short-lived recommendations.
func (c *recommendationCache) load(key string, fetch func() model.RelatedMedia) model.RelatedMedia {
	c.mu.Lock()
	revision := c.revision
	key = fmt.Sprintf("%d:%s", revision, key)
	entry, hit := c.entries[key]
	c.mu.Unlock()
	if hit && time.Now().Before(entry.expires) {
		return entry.media
	}

	value, _, _ := c.loads.Do(key, func() (any, error) {
		c.mu.Lock()
		entry, hit := c.entries[key]
		c.mu.Unlock()
		if hit && time.Now().Before(entry.expires) {
			return entry.media, nil
		}
		media := fetch()
		c.mu.Lock()
		defer c.mu.Unlock()
		if revision != c.revision {
			return media, nil
		}
		if c.entries == nil {
			c.entries = make(map[string]recommendationResult)
		}
		if len(c.entries) >= 48 {
			var oldest string
			var expiry time.Time
			for key, entry := range c.entries {
				if expiry.IsZero() || entry.expires.Before(expiry) {
					oldest, expiry = key, entry.expires
				}
			}
			delete(c.entries, oldest)
		}
		ttl := time.Minute
		if len(media.SimilarItems) == 0 && len(media.CollectionItems) == 0 {
			ttl = 10 * time.Second
		}
		c.entries[key] = recommendationResult{media: media, expires: time.Now().Add(ttl)}
		return media, nil
	})
	return value.(model.RelatedMedia)
}

func emptyRecommendations() model.RelatedMedia {
	return model.RelatedMedia{CollectionItems: []model.MediaItem{}, SimilarItems: []model.MediaItem{}}
}

// GetRelatedItems returns the current source first. A manual detail refresh also refreshes this cache.
func (a *App) GetRelatedItems(sourceID, itemID string, refresh bool) (model.RelatedMedia, error) {
	if refresh {
		a.recommendations.invalidate()
	}
	return a.getVisibleRecommendations(sourceID, itemID, false, false)
}

// GetExpandedRelatedItems adds confirmed anime relations and optionally fills the recommendations from other sources.
func (a *App) GetExpandedRelatedItems(sourceID, itemID string, crossSource bool) (model.RelatedMedia, error) {
	return a.getVisibleRecommendations(sourceID, itemID, true, crossSource)
}

// getVisibleRecommendations 按当前设置过滤同系列与推荐结果，保留可复用的原始缓存。
func (a *App) getVisibleRecommendations(sourceID, itemID string, expanded, crossSource bool) (model.RelatedMedia, error) {
	out, err := a.getDetailRecommendations(sourceID, itemID, expanded, crossSource)
	cfg, _ := a.store.GetSettings()
	excluded := excludedShelvesBySource(cfg.RelatedHiddenShelves, "")
	if len(excluded) == 0 {
		return out, err
	}
	type entry struct {
		item       model.MediaItem
		collection bool
	}
	entries := make([]entry, 0, len(out.CollectionItems)+len(out.SimilarItems))
	for _, item := range out.CollectionItems {
		entries = append(entries, entry{item: item, collection: true})
	}
	for _, item := range out.SimilarItems {
		entries = append(entries, entry{item: item})
	}
	out.CollectionItems = []model.MediaItem{}
	out.SimilarItems = []model.MediaItem{}
	for _, entry := range filterShelfEntries(a, entries, excluded, func(entry entry) model.MediaItem { return entry.item }) {
		if entry.collection {
			out.CollectionItems = append(out.CollectionItems, entry.item)
		} else {
			out.SimilarItems = append(out.SimilarItems, entry.item)
		}
	}
	return out, err
}

func (a *App) getDetailRecommendations(sourceID, itemID string, expanded, crossSource bool) (model.RelatedMedia, error) {
	src, err := a.store.GetSource(sourceID)
	if err != nil {
		return emptyRecommendations(), err
	}
	if src == nil || !a.isSourceVisible(*src) || src.Type == "iptv" || itemID == "" {
		return emptyRecommendations(), nil
	}
	sources := []model.MediaSource{*src}
	if crossSource {
		all, err := a.store.ListSources()
		if err == nil {
			for _, target := range a.filterVisibleSources(all) {
				if target.ID != src.ID && target.Type != "iptv" {
					sources = append(sources, target)
				}
			}
		}
	}
	var key strings.Builder
	fmt.Fprintf(&key, "%q:%t:%t:%d", itemID, expanded, crossSource, a.store.SourceVersion())
	// 涉及本地索引的推荐随已提交的媒体变更失效，旧请求写回的缓存不会被新版本命中。
	if crossSource || isLocalIndexedSource(src.Type) {
		fmt.Fprintf(&key, ":library=%d", a.store.LibraryVersion())
	}
	for _, source := range sources {
		fmt.Fprintf(&key, ":%q:%q:%d", source.ID, source.ActiveLineID, source.UpdatedAt)
	}
	out := a.recommendations.load(key.String(), func() model.RelatedMedia {
		ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
		defer cancel()
		cur := a.recommendationWork(ctx, *src, itemID)
		if cur.ID == "" {
			return emptyRecommendations()
		}
		if !expanded {
			return a.recommendationsForSource(ctx, *src, cur)
		}
		base, _ := a.getDetailRecommendations(sourceID, itemID, false, false)
		return a.expandRecommendations(ctx, sources, cur, base)
	})

	// Privacy may have changed after a source request started. Recheck against current source settings.
	visible := make(map[string]bool, len(sources))
	for _, source := range sources {
		current, err := a.store.GetSource(source.ID)
		visible[source.ID] = err == nil && current != nil && a.isSourceVisible(*current)
		if !visible[source.ID] {
			out.CollectionName = ""
		}
	}
	if !visible[src.ID] {
		return emptyRecommendations(), nil
	}
	filter := func(items []model.MediaItem) []model.MediaItem {
		result := make([]model.MediaItem, 0, len(items))
		for _, item := range items {
			if visible[item.SourceID] {
				result = append(result, item)
			}
		}
		return result
	}
	out.CollectionItems = filter(out.CollectionItems)
	out.SimilarItems = filter(out.SimilarItems)
	return out, nil
}

// recommendationWork reuses the loaded metadata without requesting the episode list or warming a stream.
func (a *App) recommendationWork(ctx context.Context, src model.MediaSource, itemID string) model.MediaItem {
	if isLocalIndexedSource(src.Type) {
		item, err := a.store.GetLocalItemContext(ctx, itemID)
		if err == nil && item != nil && item.SourceID == src.ID {
			item.SourceType = src.Type
			return *item
		}
		return model.MediaItem{}
	}
	a.detailCacheMu.Lock()
	cached, ok := a.detailCache[playDetailCacheKey(src.ID, itemID)]
	a.detailCacheMu.Unlock()
	if ok && cached.detail.Item.ID == itemID && cached.detail.Item.SourceID == src.ID {
		return cached.detail.Item
	}
	if src.Type == model.SourceAniRSS {
		items, _ := a.anirss.RecommendationCandidates(ctx, src)
		for _, item := range items {
			if item.ID == itemID {
				return item
			}
		}
		return model.MediaItem{}
	}
	return a.relatedWorkSummary(ctx, src, itemID)
}

// relatedWorkSummary uses a metadata-only provider entry point when detail metadata was evicted.
func (a *App) relatedWorkSummary(ctx context.Context, src model.MediaSource, itemID string) model.MediaItem {
	var item model.MediaItem
	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		item, _ = a.emby.GetWorkSummary(ctx, src, itemID)
	case model.SourcePlex:
		item, _ = a.plex.GetWorkSummary(ctx, src, itemID)
	default:
		if provider, err := a.registry.Get(src.Type); err == nil {
			if summary, ok := provider.(interface {
				HasCapability(string) bool
				GetWorkSummary(context.Context, model.MediaSource, string) (model.MediaItem, error)
			}); ok && summary.HasCapability("workSummary") {
				item, _ = summary.GetWorkSummary(ctx, src, itemID)
			}
		}
	}
	if item.ID == itemID {
		item.SourceID, item.SourceType = src.ID, src.Type
		return item
	}
	return model.MediaItem{}
}

// recommendationsForSource reads the series and native recommendation rows independently.
func (a *App) recommendationsForSource(ctx context.Context, src model.MediaSource, cur model.MediaItem) model.RelatedMedia {
	var name string
	var collection, similar []model.MediaItem
	var jobs sync.WaitGroup
	jobs.Go(func() { name, collection = a.relatedCollection(ctx, src, cur) })
	jobs.Go(func() {
		similar = a.relatedSimilar(ctx, src, cur, similarLimit+4)
		if len(similar) == 0 {
			switch src.Type {
			case model.SourceEmby, model.SourceJellyfin, model.SourcePlex, "fnos", "zspace":
				similar = a.searchRelatedCandidates(ctx, src, cur)
			}
		}
	})
	jobs.Wait()
	sortRelatedSeries(collection, nil)
	return a.finalizeRecommendations(cur, name, collection, similar)
}

func (a *App) relatedCollection(ctx context.Context, src model.MediaSource, cur model.MediaItem) (string, []model.MediaItem) {
	if isLocalIndexedSource(src.Type) {
		name := strings.TrimSpace(cur.Collection)
		if name == "" {
			return "", nil
		}
		page, _ := a.store.QueryLocalShelfContext(ctx, src, "", "premiered", true, 0, seriesLimit+1, model.ShelfFilter{Collection: name})
		return name, page.Items
	}
	type row struct {
		name  string
		items []model.MediaItem
	}
	result, _, _ := readWithinSourceLineBudget(ctx, a, src, 6*time.Second, func(ctx context.Context, candidate model.MediaSource) (row, error) {
		var name string
		var items []model.MediaItem
		var err error
		switch candidate.Type {
		case model.SourceEmby, model.SourceJellyfin:
			name, items, err = a.emby.ListWorkCollection(ctx, candidate, cur, seriesLimit+1)
		case model.SourcePlex:
			name, items, err = a.plex.ListWorkCollection(ctx, candidate, cur, seriesLimit+1)
		default:
			if p, lookupErr := a.registry.Get(candidate.Type); lookupErr == nil {
				if adapter, ok := p.(interface {
					HasCapability(string) bool
					ListWorkCollection(context.Context, model.MediaSource, model.MediaItem, int) (string, []model.MediaItem, error)
				}); ok && adapter.HasCapability("workCollection") {
					name, items, err = adapter.ListWorkCollection(ctx, candidate, cur, seriesLimit+1)
				}
			}
		}
		return row{name, items}, err
	})
	return result.name, result.items
}

// relatedSimilar uses only the source's native recommendation or the existing local index.
func (a *App) relatedSimilar(ctx context.Context, src model.MediaSource, cur model.MediaItem, limit int) []model.MediaItem {
	if isLocalIndexedSource(src.Type) {
		if len(cur.Genres) == 0 && len(cur.Actors) == 0 {
			return nil
		}
		items, _ := a.store.ListIndexedSimilarItems(ctx, src, cur, limit)
		return items
	}
	items, _, _ := readWithinSourceLineBudget(ctx, a, src, 6*time.Second, func(ctx context.Context, candidate model.MediaSource) ([]model.MediaItem, error) {
		switch candidate.Type {
		case model.SourceEmby, model.SourceJellyfin:
			return a.emby.ListSimilar(ctx, candidate, cur.ID, limit)
		case model.SourcePlex:
			return a.plex.ListSimilar(ctx, candidate, cur.ID, limit)
		case model.SourceAniRSS:
			if len(cur.Genres) == 0 && len(cur.Actors) == 0 && cur.Director == "" {
				return nil, nil
			}
			items, err := a.anirss.RecommendationCandidates(ctx, candidate)
			return rankRelated(cur, items, limit), err
		default:
			if p, err := a.registry.Get(candidate.Type); err == nil {
				if adapter, ok := p.(interface {
					HasCapability(string) bool
					ListSimilar(context.Context, model.MediaSource, string, int) ([]model.MediaItem, error)
				}); ok && adapter.HasCapability("similarItems") {
					return adapter.ListSimilar(ctx, candidate, cur.ID, limit)
				}
			}
			return nil, nil
		}
	})
	return items
}

func (a *App) expandRecommendations(ctx context.Context, sources []model.MediaSource, cur model.MediaItem, base model.RelatedMedia) model.RelatedMedia {
	var relations []bangumi.AnimeRelation
	if cur.BangumiID > 0 && a.bangumi != nil {
		relationCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		relations, _ = a.bangumi.ListAnimeRelations(relationCtx, cur.BangumiID)
		cancel()
		relations = relations[:min(len(relations), 4)]
	}
	type additions struct {
		name            string
		series, similar []model.MediaItem
	}
	results := make([]additions, len(sources))
	baseGroups := relatedGroups(cur, base.SimilarItems)
	fill := len(baseGroups) < similarLimit
	var work errgroup.Group
	work.SetLimit(3)
	for i, src := range sources {
		if ctx.Err() != nil {
			break
		}
		work.Go(func() error {
			sourceCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if i != 0 && (fill || len(base.CollectionItems) == 0) {
				match := a.findRelatedWork(sourceCtx, src, cur)
				if match.ID != "" && len(base.CollectionItems) == 0 {
					name, items := a.relatedCollection(sourceCtx, src, match)
					results[i].name = name
					results[i].series = append(results[i].series, items...)
				}
				if fill {
					results[i].similar = a.fillSourceRecommendations(sourceCtx, src, cur, match, baseGroups)
				}
			}
			for _, relation := range relations {
				if sourceCtx.Err() != nil {
					break
				}
				results[i].series = append(results[i].series, a.findRelatedAnime(sourceCtx, src, relation)...)
			}
			return nil
		})
	}
	_ = work.Wait()

	name := base.CollectionName
	collection := slices.Clone(base.CollectionItems)
	similar := slices.Clone(base.SimilarItems)
	for _, result := range results {
		if result.name != "" && name != "" && name != result.name {
			// A second source can add public relations, while its separately named list stays separate.
			result.series = slices.DeleteFunc(result.series, func(item model.MediaItem) bool {
				return !slices.ContainsFunc(relations, func(relation bangumi.AnimeRelation) bool { return relation.ID == item.BangumiID })
			})
		}
		if result.name != "" && name == "" {
			name = result.name
		}
		collection = append(collection, result.series...)
	}
	for offset := 0; offset < similarLimit; offset++ {
		for _, result := range results {
			if offset < len(result.similar) {
				similar = append(similar, result.similar[offset])
			}
		}
	}
	sortRelatedSeries(collection, relations)
	return a.finalizeRecommendations(cur, name, collection, similar)
}

// fillSourceRecommendations only uses a foreign native recommendation endpoint after verifying the current work there.
func (a *App) fillSourceRecommendations(ctx context.Context, src model.MediaSource, cur, match model.MediaItem, known [][]model.MediaItem) []model.MediaItem {
	var items []model.MediaItem
	if isLocalIndexedSource(src.Type) || src.Type == model.SourceAniRSS {
		items = a.relatedSimilar(ctx, src, cur, 12)
	} else if src.Type != "quark" {
		if match.ID != "" {
			items = a.relatedSimilar(ctx, src, match, 12)
		}
		if len(items) == 0 {
			items = a.searchRelatedCandidates(ctx, src, cur)
		}
	}
	// Give verified copies priority before adding new cards, including sources such as Quark.
	var copies []model.MediaItem
	for _, group := range known[:min(len(known), 2)] {
		if ctx.Err() != nil {
			break
		}
		if match := a.findRelatedWork(ctx, src, group[0]); match.ID != "" {
			copies = append(copies, match)
		}
	}
	return append(copies, items[:min(len(items), 12-len(copies))]...)
}

// limitedRelatedSearch never dispatches to a provider without a candidate limit.
func (a *App) limitedRelatedSearch(ctx context.Context, src model.MediaSource, title string) []model.MediaItem {
	const limit = 8
	if strings.TrimSpace(title) == "" || ctx.Err() != nil {
		return nil
	}
	var items []model.MediaItem
	switch src.Type {
	case model.SourceEmby, model.SourceJellyfin:
		items, _ = a.emby.SearchItemsLimited(ctx, src, title, limit)
	case model.SourcePlex:
		items, _ = a.plex.SearchItemsLimited(ctx, src, title, limit)
	default:
		if p, err := a.registry.Get(src.Type); err == nil {
			if adapter, ok := p.(interface {
				HasCapability(string) bool
				SearchItemsLimited(context.Context, model.MediaSource, string, int) ([]model.MediaItem, error)
			}); ok && adapter.HasCapability("boundedSearch") {
				items, _ = adapter.SearchItemsLimited(ctx, src, title, limit)
			}
		}
	}
	return items[:min(len(items), limit)]
}

// searchRelatedCandidates applies relevance rules to bounded title and genre searches.
func (a *App) searchRelatedCandidates(ctx context.Context, src model.MediaSource, cur model.MediaItem) []model.MediaItem {
	if len(cur.Genres) == 0 && len(cur.Actors) == 0 && cur.Director == "" {
		return nil
	}
	items := a.limitedRelatedSearch(ctx, src, cur.Title)
	if len(cur.Genres) > 0 && cur.Genres[0] != cur.Title {
		if isRemoteFavoriteSource(src.Type) {
			genre, _ := a.emby.ListGenreCandidates(ctx, src, cur.Genres[0], 8)
			items = append(items, genre...)
		} else {
			items = append(items, a.limitedRelatedSearch(ctx, src, cur.Genres[0])...)
		}
	}
	if src.Type == "fnos" {
		// 只补齐前三个缺少属性的不同候选，不发生逐部拉取完整详情。
		seen := map[string]bool{}
		for i := range items {
			item := items[i]
			if len(seen) >= 3 || ctx.Err() != nil {
				break
			}
			if item.ID == "" || seen[item.ID] || item.MediaType != cur.MediaType || relatedMatch(cur, item) || len(item.Genres) > 0 {
				continue
			}
			seen[item.ID] = true
			if summary := a.relatedWorkSummary(ctx, src, item.ID); summary.ID != "" {
				items[i] = summary
			}
		}
	}
	return rankRelated(cur, items, 12)
}

// findRelatedWork verifies metadata identity after every provider lookup, including title-only searches.
func (a *App) findRelatedWork(ctx context.Context, src model.MediaSource, target model.MediaItem) model.MediaItem {
	work := relatedIdentity(target)
	var items []model.MediaItem
	switch {
	case isLocalIndexedSource(src.Type):
		items, _ = a.store.FindIndexedWorkMatches(src, work, 4)
	case src.Type == model.SourceAniRSS:
		items, _ = a.anirss.FindMatchingWorks(ctx, src, work, target.OriginalTitle, 4)
	case src.Type == model.SourceJellyfin:
		// 只搜索一次，优先使用候选中实际返回的外部 ID。
		items = a.limitedRelatedSearch(ctx, src, target.Title)
		work.Title = ""
		for _, item := range items {
			if work.MatchesWork(item.MediaType, item.Title, item.Year, item.TMDBID, item.BangumiID) {
				return item
			}
		}
	default:
		items = a.lookupRelatedByID(ctx, src, work)
		for _, item := range items {
			if relatedMatch(target, item) {
				return item
			}
		}
		items = a.limitedRelatedSearch(ctx, src, target.Title)
	}
	for _, item := range items {
		if relatedMatch(target, item) {
			return item
		}
	}
	return model.MediaItem{}
}

func (a *App) lookupRelatedByID(ctx context.Context, src model.MediaSource, work model.WorkIdentity) []model.MediaItem {
	if work.TMDBID <= 0 && work.BangumiID <= 0 {
		return nil
	}
	var items []model.MediaItem
	switch src.Type {
	case model.SourceEmby:
		items, _ = a.emby.FindMatchingWorksByID(ctx, src, work, 4)
	case model.SourcePlex:
		items, _ = a.plex.FindMatchingWorksByID(ctx, src, work, 4)
	default:
		if p, err := a.registry.Get(src.Type); err == nil {
			if adapter, ok := p.(interface {
				HasCapability(string) bool
				FindWorksByID(context.Context, model.MediaSource, model.WorkIdentity, int) ([]model.MediaItem, error)
			}); ok && adapter.HasCapability("workIdentity") {
				items, _ = adapter.FindWorksByID(ctx, src, work, 4)
			}
		}
	}
	return items
}

// findRelatedAnime matches an explicitly related Bangumi subject by ID, including films and OVA.
func (a *App) findRelatedAnime(ctx context.Context, src model.MediaSource, relation bangumi.AnimeRelation) []model.MediaItem {
	name := relation.NameCN
	if name == "" {
		name = relation.Name
	}
	items := make([]model.MediaItem, 0, 2)
	for _, mediaType := range []string{model.MediaSeries, model.MediaMovie} {
		if item := a.findRelatedWork(ctx, src, model.MediaItem{Title: name, MediaType: mediaType, BangumiID: relation.ID}); item.ID != "" {
			items = append(items, item)
			break
		}
	}
	return items
}

func relatedIdentity(item model.MediaItem) model.WorkIdentity {
	return model.WorkIdentity{MediaType: item.MediaType, Title: item.Title, Year: item.Year, TMDBID: item.TMDBID, BangumiID: item.BangumiID}
}

func relatedMatch(a, b model.MediaItem) bool {
	return a.ID != "" && a.ID == b.ID && a.SourceID != "" && a.SourceID == b.SourceID ||
		relatedIdentity(a).MatchesWork(b.MediaType, b.Title, b.Year, b.TMDBID, b.BangumiID)
}

// relatedGroups preserves provider ranking and requires each member to match all sources in its group.
func relatedGroups(cur model.MediaItem, candidates []model.MediaItem) [][]model.MediaItem {
	var groups [][]model.MediaItem
	seen := map[[2]string]bool{}
	for _, item := range candidates {
		key := [2]string{item.SourceID, item.ID}
		if item.SourceID == "" || item.ID == "" || seen[key] || relatedMatch(cur, item) ||
			(item.MediaType != model.MediaMovie && item.MediaType != model.MediaSeries) {
			continue
		}
		seen[key] = true
		placed := false
		for i, group := range groups {
			if !slices.ContainsFunc(group, func(member model.MediaItem) bool { return !relatedMatch(member, item) }) {
				if !slices.ContainsFunc(group, func(member model.MediaItem) bool { return member.SourceID == item.SourceID }) {
					groups[i] = append(group, item)
				}
				placed = true
				break
			}
		}
		if !placed {
			groups = append(groups, []model.MediaItem{item})
		}
	}
	return groups
}

// finalizeRecommendations limits the number of cards, keeping verified alternate sources for each card.
func (a *App) finalizeRecommendations(cur model.MediaItem, name string, collection, similar []model.MediaItem) model.RelatedMedia {
	out := emptyRecommendations()
	seriesGroups := relatedGroups(cur, collection)
	similar = slices.DeleteFunc(slices.Clone(similar), func(item model.MediaItem) bool {
		for _, group := range seriesGroups {
			if slices.ContainsFunc(group, func(member model.MediaItem) bool { return relatedMatch(member, item) }) {
				return true
			}
		}
		return false
	})
	flatten := func(groups [][]model.MediaItem, limit int) []model.MediaItem {
		items := make([]model.MediaItem, 0, limit)
		for _, group := range groups[:min(limit, len(groups))] {
			slices.SortStableFunc(group, func(left, right model.MediaItem) int {
				if left.SourceID == cur.SourceID && right.SourceID != cur.SourceID {
					return -1
				}
				if right.SourceID == cur.SourceID && left.SourceID != cur.SourceID {
					return 1
				}
				return 0
			})
			for _, item := range group {
				if isLocalIndexedSource(item.SourceType) {
					a.hydrateItemURLs(&item)
				}
				items = append(items, item)
			}
		}
		return items
	}
	out.CollectionName = name
	out.CollectionItems = flatten(seriesGroups, seriesLimit)
	out.SimilarItems = flatten(relatedGroups(cur, similar), similarLimit)
	return out
}

func sortRelatedSeries(items []model.MediaItem, relations []bangumi.AnimeRelation) {
	order := map[int]int{}
	for _, relation := range relations {
		switch relation.Relation {
		case "前传":
			order[relation.ID] = -1
		case "续集", "续作":
			order[relation.ID] = 1
		default:
			order[relation.ID] = 2
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if order[a.BangumiID] != order[b.BangumiID] {
			return order[a.BangumiID] < order[b.BangumiID]
		}
		if a.Year != b.Year {
			return a.Year != 0 && (b.Year == 0 || a.Year < b.Year)
		}
		if a.Premiered != b.Premiered {
			return a.Premiered != "" && (b.Premiered == "" || a.Premiered < b.Premiered)
		}
		return a.Title < b.Title
	})
}

// rankRelated requires a shared genre, director or cast member. Ratings only break close matches.
func rankRelated(cur model.MediaItem, items []model.MediaItem, limit int) []model.MediaItem {
	type ranked struct {
		item  model.MediaItem
		score float64
	}
	var candidates []ranked
	contains := func(values []string, name string) bool {
		return strings.TrimSpace(name) != "" && slices.ContainsFunc(values, func(value string) bool {
			return strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(name))
		})
	}
	actors := make([]string, 0, len(cur.Actors))
	for _, actor := range cur.Actors {
		actors = append(actors, actor.Name)
	}
	for _, item := range items {
		if relatedMatch(cur, item) {
			continue
		}
		score := 0.0
		if cur.Director != "" && strings.EqualFold(cur.Director, item.Director) {
			score += 8
		}
		for _, genre := range item.Genres {
			if contains(cur.Genres, genre) {
				score += 3
			}
		}
		for _, actor := range item.Actors {
			if contains(actors, actor.Name) {
				score += 2.5
			}
		}
		if score == 0 {
			continue
		}
		if item.MediaType == cur.MediaType {
			score += 2
		}
		candidates = append(candidates, ranked{item, score + item.Rating*0.2})
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].score > candidates[j].score })
	out := make([]model.MediaItem, 0, limit)
	for _, item := range candidates[:min(len(candidates), limit)] {
		out = append(out, item.item)
	}
	return out
}
