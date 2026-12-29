import type { ContinueWatchingItem, HomeShelfSourceResult, MediaItem, MediaShelf, MediaSource } from '../mygo'

const SHELF_CATALOG_PREFIX = 'anikino:home-shelf-catalog:v1:'

// 首页排序、显隐和轮播共用来源与媒体库组合键。
export function homeShelfKey(shelf: Pick<MediaShelf, 'sourceId' | 'id'>): string {
  return `${shelf.sourceId}:${shelf.id}`
}

// 搜索回退只限制设置了排除项的来源，优先使用作品的媒体库 ID，其次使用首页书架的归属。
export function filterSearchPreviews<T extends MediaItem>(
  items: T[], shelves: MediaShelf[], hiddenShelves: ReadonlySet<string>, matchedKeys: ReadonlySet<string>,
): T[] {
  const restrictedSources = new Set([...hiddenShelves].map(key => key.slice(0, key.indexOf(':'))))
  const visiblePreviews = new Set<string>()
  const hiddenPreviews = new Set<string>()
  for (const shelf of shelves) {
    if (!restrictedSources.has(shelf.sourceId)) continue
    const previews = hiddenShelves.has(homeShelfKey(shelf)) ? hiddenPreviews : visiblePreviews
    for (const item of shelf.items ?? []) previews.add(JSON.stringify([shelf.sourceId, item.id]))
  }
  return items.filter(item => {
    if (!restrictedSources.has(item.sourceId)) return true
    const key = JSON.stringify([item.sourceId, item.id])
    if (item.libraryId) return !hiddenShelves.has(homeShelfKey({ sourceId: item.sourceId, id: item.libraryId }))
    if (hiddenPreviews.has(key)) return false
    return visiblePreviews.has(key) || matchedKeys.has(key)
  })
}

interface HomeHeroCandidates {
  publicSourceIds: readonly string[]
  excludedShelfKeys: readonly string[]
  shelves: MediaShelf[]
  items: MediaItem[]
  enrichedItems: MediaItem[]
  continueWatching: ContinueWatchingItem[]
}

// 缓存、补图和续播候选走相同的来源与媒体库过滤；有排除项的来源需要确认作品归属。
export function selectHomeHeroItems({
  publicSourceIds, excludedShelfKeys, shelves, items, enrichedItems, continueWatching,
}: HomeHeroCandidates): MediaItem[] {
  const publicSources = new Set(publicSourceIds)
  const excludedShelves = new Set(excludedShelfKeys)
  const restrictedSources = new Set(publicSourceIds.filter(id => excludedShelfKeys.some(key => key.startsWith(`${id}:`))))
  const allowedShelves = shelves.filter(shelf => publicSources.has(shelf.sourceId) && !excludedShelves.has(homeShelfKey(shelf)))
  const allowedShelfKeys = new Set(allowedShelves.map(homeShelfKey))
  const itemKey = (item: MediaItem) => JSON.stringify([item.sourceId, item.id])
  const allowedShelfItems = allowedShelves.flatMap(shelf => shelf.items ?? [])
  const allowedItemKeys = new Set(allowedShelfItems.map(itemKey))

  // 有明确媒体库 ID 时优先判断；其余作品通过当前媒体库预览确认归属。
  function isEligible(item: MediaItem): boolean {
    if (!publicSources.has(item.sourceId)) return false
    if (!restrictedSources.has(item.sourceId)) return true
    if (item.libraryId) {
      const key = homeShelfKey({ sourceId: item.sourceId, id: item.libraryId })
      if (excludedShelves.has(key)) return false
      if (allowedShelfKeys.has(key)) return true
    }
    return allowedItemKeys.has(itemKey(item))
  }

  // 同一来源的补图可以替换原候选，缺图作品不会阻断后续回退。
  function collectArtwork(entries: MediaItem[]): MediaItem[] {
    const artwork = new Map<string, MediaItem>()
    for (const item of entries) {
      if (isEligible(item) && (item.backdropUrl || item.posterUrl)) artwork.set(itemKey(item), item)
    }
    return [...artwork.values()]
  }

  const primary = collectArtwork([...items, ...enrichedItems])
  if (primary.length) return primary
  const shelfArtwork = collectArtwork(allowedShelfItems)
  if (shelfArtwork.length) return shelfArtwork
  return collectArtwork(continueWatching.map(entry => entry.item))
}

// 目录快照只缓存管理页所需的媒体库资料，空数组代表此前确认过没有媒体库。
export function readHomeShelfCatalog(sourceId: string, storage?: Storage): MediaShelf[] | null {
  try {
    const raw = (storage ?? localStorage).getItem(SHELF_CATALOG_PREFIX + sourceId)
    if (raw === null) return null
    const shelves = JSON.parse(raw) as MediaShelf[]
    return Array.isArray(shelves) ? shelves.filter(shelf => shelf?.sourceId === sourceId) : null
  } catch {
    return null
  }
}

// 只更新请求成功的公开来源。离线来源保留上次快照，隐藏来源仅在解锁期间驻留内存。
export function writeHomeShelfCatalog(
  results: HomeShelfSourceResult[],
  sources: MediaSource[],
  storage?: Storage,
) {
  const publicIds = new Set(sources.filter(source => !source.hidden).map(source => source.id))
  for (const result of results) {
    if (result.unavailable || !publicIds.has(result.sourceId)) continue
    const catalog = (result.shelves ?? []).map(({ id, sourceId, sourceType, title, collection, canScan, totalCount }) => ({
      id, sourceId, sourceType, title, collection, canScan, totalCount, coverUrl: '', items: [],
    }))
    try {
      const cache = storage ?? localStorage
      cache.setItem(SHELF_CATALOG_PREFIX + result.sourceId, JSON.stringify(catalog))
    } catch {
      // 本地存储不可用时继续使用本次请求结果。
    }
  }
}

// 同步播放源清单时，清掉已删除或已转为隐藏来源的目录快照。
export function pruneHomeShelfCatalog(sources: MediaSource[], storage?: Storage) {
  const publicIds = new Set(sources.filter(source => !source.hidden).map(source => source.id))
  try {
    const cache = storage ?? localStorage
    for (let index = cache.length - 1; index >= 0; index--) {
      const key = cache.key(index)
      if (key?.startsWith(SHELF_CATALOG_PREFIX) && !publicIds.has(key.slice(SHELF_CATALOG_PREFIX.length))) {
        cache.removeItem(key)
      }
    }
  } catch {
    // 隐私可见性仍由当前播放源清单控制。
  }
}

// 只为本次仍可见但刷新失败的来源补旧数据，成功返回空列表的来源应清空。
export function mergeHomeShelves(
  results: HomeShelfSourceResult[],
  previous: MediaShelf[],
  readSavedShelves: (sourceId: string) => MediaShelf[],
): MediaShelf[] {
  const previousBySource = new Map<string, MediaShelf[]>()
  for (const shelf of previous) {
    const group = previousBySource.get(shelf.sourceId)
    if (group) group.push(shelf)
    else previousBySource.set(shelf.sourceId, [shelf])
  }
  return results.flatMap(result => {
    if (!result.unavailable) return result.shelves ?? []
    return previousBySource.get(result.sourceId) ?? readSavedShelves(result.sourceId)
  })
}

// 发布单个来源的结果，同时保留其他来源的快照和默认排列顺序。
export function updateHomeSourceShelves(
  sourceIds: string[],
  previous: MediaShelf[],
  result: HomeShelfSourceResult,
  readSavedShelves: (sourceId: string) => MediaShelf[],
): MediaShelf[] {
  const updated = mergeHomeShelves([result], previous, readSavedShelves)
  const rows = new Map<string, MediaShelf[]>()
  for (const shelf of previous) {
    if (shelf.sourceId === result.sourceId) continue
    const group = rows.get(shelf.sourceId) ?? []
    group.push(shelf)
    rows.set(shelf.sourceId, group)
  }
  rows.set(result.sourceId, updated)
  return sourceIds.flatMap(id => rows.get(id) ?? [])
}
