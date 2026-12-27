import type { ContinueWatchingItem, MediaItem } from '../mygo'

type WorkIdentity = Pick<MediaItem, 'mediaType' | 'title' | 'year' | 'tmdbId' | 'bangumiId'>

// 只补足历史快照的作品身份，播放和删除仍走原记录。
export function catalogWorkIdentity(item: MediaItem, catalogItem?: MediaItem): WorkIdentity {
  if (!catalogItem) return item
  return {
    mediaType: item.mediaType,
    title: catalogItem.title || item.title,
    year: catalogItem.year || item.year,
    tmdbId: item.tmdbId || catalogItem.tmdbId,
    bangumiId: item.bangumiId || catalogItem.bangumiId,
  }
}

// 搜索和详情共用选源菜单的作品说明，集数使用该来源实际提供的数据。
export function sourceWorkDescription(item: MediaItem): string {
  const episodeCount = item.episodeCount || item.totalEpisodes
  return [item.title, item.year || '', item.mediaType === 'series' && episodeCount ? `${episodeCount} 集` : '']
    .filter(Boolean).join(' · ')
}

// 优先按共同的元数据 ID 匹配，兜底时要求显示片名和已填写的年份完全相等。
export function alternateWorkMatch(current: WorkIdentity, candidate: WorkIdentity): number {
  if (current.mediaType !== candidate.mediaType) return 0
  let hasSharedId = false
  for (const key of ['tmdbId', 'bangumiId'] as const) {
    const a = current[key]
    const b = candidate[key]
    if (a && b) {
      if (a !== b) return 0
      hasSharedId = true
    }
  }
  if (hasSharedId) return 3
  return current.title && current.title === candidate.title && current.year > 0 && current.year === candidate.year ? 2 : 0
}

// 保留传入顺序。新来源必须与组内每项匹配，避免通过中间项跨过冲突 ID。
export function groupCrossSourceWorks<T>(
  entries: T[],
  itemOf: (entry: T) => MediaItem,
  identityOf: (item: MediaItem) => WorkIdentity = item => item,
): T[][] {
  const groups: { entries: T[]; identities: WorkIdentity[] }[] = []
  for (const entry of entries) {
    const item = itemOf(entry)
    const identity = identityOf(item)
    let bestGroup: (typeof groups)[number] | undefined
    let bestScore = 0
    for (const group of groups) {
      if (group.entries.some(other => itemOf(other).sourceId === item.sourceId)) continue
      const scores = group.identities.map(other => alternateWorkMatch(identity, other))
      if (scores.includes(0)) continue
      const score = Math.max(...scores)
      if (score > bestScore) {
        bestScore = score
        bestGroup = group
      }
    }
    if (bestGroup) {
      bestGroup.entries.push(entry)
      bestGroup.identities.push(identity)
    } else {
      groups.push({ entries: [entry], identities: [identity] })
    }
  }
  return groups.map(group => group.entries)
}

// 续播以最新观看记录为主，搜索结果则沿用当前排序。
export function groupContinueWatching(
  entries: ContinueWatchingItem[],
  identityOf?: (item: MediaItem) => WorkIdentity,
): ContinueWatchingItem[][] {
  return groupCrossSourceWorks([...entries].sort((a, b) => b.updatedAt - a.updatedAt), entry => entry.item, identityOf)
}

// 兼容秒和毫秒时间戳，让多源记录按实际观看时间排序。
function historyTimestamp(entry: ContinueWatchingItem): number {
  return entry.updatedAt > 1e12 ? entry.updatedAt : entry.updatedAt * 1000
}

// 同源同作品先归桶，只有匹配到其他来源时才折叠，保留每条记录供播放或删除。
export function groupWatchHistory(
  entries: ContinueWatchingItem[],
  identityOf?: (item: MediaItem) => WorkIdentity,
): ContinueWatchingItem[][] {
  const ordered = [...entries].sort((a, b) => historyTimestamp(b) - historyTimestamp(a))
  const bySourceWork = new Map<string, ContinueWatchingItem[]>()
  for (const entry of ordered) {
    const key = JSON.stringify([entry.item.sourceId, entry.item.id])
    const bucket = bySourceWork.get(key)
    if (bucket) bucket.push(entry)
    else bySourceWork.set(key, [entry])
  }

  const cards = groupCrossSourceWorks([...bySourceWork.values()], bucket => bucket[0].item, identityOf)
    .flatMap(buckets => buckets.length > 1
      ? [buckets.flat().sort((a, b) => historyTimestamp(b) - historyTimestamp(a))]
      : buckets[0].map(entry => [entry]))
  return cards.sort((a, b) => historyTimestamp(b[0]) - historyTimestamp(a[0]))
}
