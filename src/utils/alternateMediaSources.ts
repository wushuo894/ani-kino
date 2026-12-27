import type { ContinueWatchingItem, MediaItem } from '../mygo'

type WorkIdentity = Pick<MediaItem, 'mediaType' | 'title' | 'year' | 'tmdbId' | 'bangumiId'>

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
