import type { EpisodeItem, RelatedMedia } from '../mygo'

export interface DetailNavigationState {
  scrollTop: number
  episodeId: string
  season: number
  episodes: EpisodeItem[]
  episodeNextStart?: number
  relatedMedia: RelatedMedia | null
  relatedVisibilityKey?: string
}
