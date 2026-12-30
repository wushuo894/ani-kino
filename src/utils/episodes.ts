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
