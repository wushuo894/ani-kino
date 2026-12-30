import { isIndexedSourceType, supportsNativeTitleIndex } from './sourceTypes'

export { supportsNativeTitleIndex }

import type { ShelfFilter } from '../mygo'

export interface ShelfPageOrder {
  by: string
  asc: boolean
  filter: ShelfFilter
}

/** 只有可在服务端或 SQLite 先筛选再分页的来源提供全库筛选。 */
export function supportsShelfFilters(type = '') {
  return type === 'emby' || type === 'jellyfin' || isIndexedSourceType(type)
}

/** 每个播放源只显示它能在分页前执行的排序。 */
export function supportsShelfSort(type: string, key: string) {
  if (key === 'updated') return true
  const indexed = isIndexedSourceType(type)
  const server = type === 'emby' || type === 'jellyfin'
  if (key === 'lastEpisodeReleased') return type === 'emby' || indexed
  if (key === 'lastEpisodeAdded' || key === 'officialRating' || key === 'criticRating' || key === 'lastPlayed') return server
  return (server || indexed) && ['title', 'rating', 'year', 'premiered', 'runtime'].includes(key)
}

/** 播放源能按远端分页，或能从本机扫描索引按页读取。 */
export function supportsShelfPaging(sourceType = '', pluginPaging = false): boolean {
  return pluginPaging || isIndexedSourceType(sourceType) ||
    sourceType === 'emby' || sourceType === 'jellyfin' || sourceType === 'plex' || sourceType === 'anirss'
}

export const SHELF_PAGE_SIZE = 50

export interface ShelfRange {
  start: number
  end: number
}

/** 把绝对作品位置对齐到服务端每批 50 条的分页起点。 */
export function shelfPageStart(index: number) {
  return Math.floor(index / SHELF_PAGE_SIZE) * SHELF_PAGE_SIZE
}
