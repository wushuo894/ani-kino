import type { HomeShelfSourceResult, MediaShelf, MediaSource } from '../mygo'

const SHELF_CATALOG_PREFIX = 'anikino:home-shelf-catalog:v1:'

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
