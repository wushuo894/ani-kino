import type { EpisodeItem } from '../mygo'

export interface EpisodeGroup {
  key: string
  primary: EpisodeItem
  versions: EpisodeItem[]
}

// 格式化单集或多集单文件的集号（如 "1" 或 "1-2"）。
export function formatEpisodeNumber(ep: Pick<EpisodeItem, 'episode' | 'episodeEnd'>): string {
  if (ep.episodeEnd && ep.episodeEnd > ep.episode) {
    return `${ep.episode}-${ep.episodeEnd}`
  }
  return String(ep.episode)
}

// 生成同集多版本分组键，包含 season / episode / episodeEnd，避免多集单文件与普通单集误合并。
export function getEpisodeGroupKey(
  episode: Pick<EpisodeItem, 'season' | 'episode' | 'episodeEnd'>,
): string {
  const end = episode.episodeEnd && episode.episodeEnd > episode.episode ? episode.episodeEnd : 0
  return `${episode.season}:${episode.episode}:${end}`
}

// 保持输入顺序和同集首个版本，让调用方保留各自的排序与默认选择。
export function groupEpisodeVersions(episodes: readonly EpisodeItem[]): EpisodeGroup[] {
  const groups = new Map<string, EpisodeGroup>()
  for (const episode of episodes) {
    // 每个版本只有首卷进入选集卡片和版本列表，其他分卷仍保留在播放队列。
    if ((episode.partIndex ?? 1) > 1) continue
    const key = getEpisodeGroupKey(episode)
    const group = groups.get(key)
    if (group) {
      group.versions.push(episode)
    } else {
      groups.set(key, { key, primary: episode, versions: [episode] })
    }
  }
  return [...groups.values()]
}

// 查找指定分集所属的多版本列表，确保与 groupEpisodeVersions 使用同一套分组键。
export function findEpisodeGroupVersions(
  groups: readonly EpisodeGroup[],
  episode: EpisodeItem | null | undefined,
): EpisodeItem[] {
  if (!episode) return []
  const key = getEpisodeGroupKey(episode)
  return groups.find((g) => g.key === key)?.versions ?? [episode]
}

// 根据调用方传入的剧集统计分季，分别支持特别篇置后与按季号排序。
export function getEpisodeSeasons(episodes: readonly EpisodeItem[], specialsLast = false) {
  const seasons = new Map<number, { season: number; title: string; count: number }>()
  for (const episode of episodes) {
    const { season, seasonTitle } = episode
    const option = seasons.get(season)
    if (option) {
      option.count++
    } else {
      seasons.set(season, { season, title: seasonTitle || (season === 0 ? '特别篇' : `第 ${season} 季`), count: 1 })
    }
  }
  return [...seasons.values()].sort((a, b) => {
    if (specialsLast && (a.season === 0 || b.season === 0)) return Number(a.season === 0) - Number(b.season === 0)
    return a.season - b.season
  })
}

/** 返回选中版本的独立分卷，以服务端顺序为准。普通文件没有分卷菜单。 */
export function getEpisodeParts(episodes: readonly EpisodeItem[], current?: EpisodeItem | null): EpisodeItem[] {
  if (!current?.partGroupId) return []
  return episodes.filter(ep => ep.partGroupId === current.partGroupId)
}

/** 一次遍历建立分卷索引，避免分集较多时为每张卡片扫描整季。 */
function indexEpisodeParts(episodes: readonly EpisodeItem[]) {
  const parts = new Map<string, EpisodeItem[]>()
  for (const ep of episodes) {
    if (!ep.partGroupId) continue
    const group = parts.get(ep.partGroupId)
    if (group) group.push(ep)
    else parts.set(ep.partGroupId, [ep])
  }
  return parts
}

/** 卡片跟随已选分卷，默认指向尚未看完的一卷。任一版本全部播完才计为已看一集。 */
export function episodeCards(episodes: readonly EpisodeItem[], groups: readonly EpisodeGroup[], selected?: EpisodeItem | null) {
  const parts = indexEpisodeParts(episodes)
  return groups.map(group => {
    if (!group.versions.some(version => version.partGroupId)) return { ...group, completed: group.primary.played }
    const completed = group.versions.some(version => {
      const files = parts.get(version.id)
      return files ? files.every(file => file.played) : version.played
    })
    const selectedId = selected?.partGroupId || selected?.id
    const files = parts.get(group.primary.id)
    const primary = selected && group.versions.some(version => version.id === selectedId)
      ? selected
      : files?.find(file => !file.played && file.positionSec > 5) ?? files?.find(file => !file.played) ?? group.primary
    return { ...group, primary, completed }
  })
}

/** 上下集、快捷键和系统媒体键共用同一队列。当前集走所选版本，其余集走默认版本。 */
export function playbackQueue(episodes: readonly EpisodeItem[], current?: EpisodeItem | null): EpisodeItem[] {
  const activeKey = current && getEpisodeGroupKey(current)
  const parts = indexEpisodeParts(episodes)
  return groupEpisodeVersions(episodes).flatMap(group => {
    const version = current && group.key === activeKey ? current : group.primary
    return (version.partGroupId && parts.get(version.partGroupId)) || [version]
  })
}

// 分卷信息尚未展开时，卡片先展示服务端给出的数量。
export function needsEpisodeParts(episode?: EpisodeItem | null): boolean {
  return Boolean(episode && (episode.partCount ?? 0) > 1 && !episode.partGroupId)
}

// 只替换等待中的首卷。过期请求、重复响应和其他版本的数据不能破坏已有队列。
export function mergeEpisodeParts(episodes: EpisodeItem[], root: string, parts: EpisodeItem[]): EpisodeItem[] {
  const index = episodes.findIndex(ep => ep.id === root && needsEpisodeParts(ep))
  if (index < 0 || parts?.[0]?.id !== root) return episodes
  return [...episodes.slice(0, index), ...parts, ...episodes.slice(index + 1)]
}
