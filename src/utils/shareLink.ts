import type { MediaItem } from '../mygo'
import { formatClock } from './format'

export interface ShareLinkOptions {
  item?: Partial<MediaItem> | null
  sourceId?: string
  itemId?: string
  season?: number
  episode?: number
  pos?: number
}

export interface ShareLinkResult {
  url: string
  mode: 'tmdb' | 'bangumi' | 'local'
}

/**
 * 构建 anikino://open 作品或时间点分享链接：
 * 1. 优先使用 tmdbId（附带 type=movie|series），跨设备通用；
 * 2. 其次使用 bangumiId；
 * 3. 若无外部 ID，则降级为本机 source + item 链接。
 */
export function buildShareLink(opts: ShareLinkOptions): ShareLinkResult {
  const params = new URLSearchParams()
  const item = opts.item
  let mode: 'tmdb' | 'bangumi' | 'local' = 'local'

  const tmdbId = Number(item?.tmdbId || 0)
  const bangumiId = Number(item?.bangumiId || 0)

  if (tmdbId > 0) {
    mode = 'tmdb'
    params.set('tmdbId', String(tmdbId))
    if (item?.mediaType === 'movie' || item?.mediaType === 'series') {
      params.set('type', item.mediaType)
    }
  } else if (bangumiId > 0) {
    mode = 'bangumi'
    params.set('bangumiId', String(bangumiId))
  } else {
    const srcId = (opts.sourceId || item?.sourceId || '').trim()
    const itId = (opts.itemId || item?.id || '').trim()
    if (srcId) params.set('source', srcId)
    if (itId) params.set('item', itId)
  }

  const isSeries = item?.mediaType !== 'movie'
  if (isSeries && typeof opts.episode === 'number' && opts.episode > 0) {
    if (typeof opts.season === 'number' && opts.season >= 0) {
      params.set('season', String(opts.season))
    }
    params.set('episode', Number.isInteger(opts.episode) ? String(opts.episode) : String(opts.episode))
  }

  if (typeof opts.pos === 'number' && Number.isFinite(opts.pos) && opts.pos >= 1) {
    params.set('pos', String(Math.floor(opts.pos)))
  }

  return {
    url: `anikino://open?${params.toString()}`,
    mode,
  }
}

/** 格式化秒数为 MM:SS 或 H:MM:SS，用于分享提示文案（复用公共 formatClock）。 */
export const formatShareTimestamp = formatClock

/** 格式化季集标签（如 S01E07）。 */
export function formatShareEpisodeTag(season?: number, episode?: number): string {
  if (typeof episode !== 'number' || episode <= 0) return ''
  const s = typeof season === 'number' && season >= 0 ? season : 1
  const sStr = String(s).padStart(2, '0')
  const eStr = Number.isInteger(episode) ? String(episode).padStart(2, '0') : String(episode)
  return `S${sStr}E${eStr}`
}

/** 生成用于社交平台或群聊粘贴的推荐文案。 */
export function buildShareSummary(opts: {
  title: string
  season?: number
  episode?: number
  pos?: number
}): string {
  const name = (opts.title || '这部作品').trim()
  const parts: string[] = [`《${name}》`]
  const epTag = formatShareEpisodeTag(opts.season, opts.episode)
  if (epTag) parts.push(epTag)
  if (typeof opts.pos === 'number' && opts.pos >= 1) {
    parts.push(`(${formatShareTimestamp(opts.pos)})`)
  }
  return `正在用 AniKino 看 ${parts.join(' ')}`
}

export type SocialSharePlatform = 'telegram' | 'x' | 'weibo' | 'qq' | 'reddit' | 'email'

/** 构造各主流社交平台的分享跳转链接（Telegram 优先直唤客户端，未安装时调用方可回退网页版）。 */
export function buildSocialShareUrl(
  platform: SocialSharePlatform,
  payload: { title: string; summary: string; url: string },
): { primary: string; fallback?: string } {
  const fullText = `${payload.summary}\n${payload.url}`
  switch (platform) {
    case 'telegram':
      return {
        primary: `tg://msg_url?url=${encodeURIComponent(payload.url)}&text=${encodeURIComponent(payload.summary)}`,
        fallback: `https://t.me/share/url?url=${encodeURIComponent(payload.url)}&text=${encodeURIComponent(payload.summary)}`,
      }
    case 'x':
      return { primary: `https://x.com/intent/tweet?text=${encodeURIComponent(fullText)}` }
    case 'weibo':
      return { primary: `https://service.weibo.com/share/share.php?title=${encodeURIComponent(fullText)}` }
    case 'qq':
      return {
        primary: `https://connect.qq.com/widget/shareqq/index.html?title=${encodeURIComponent(payload.title || 'AniKino 作品分享')}&summary=${encodeURIComponent(fullText)}&url=${encodeURIComponent('https://ani-kino.wushuo.top/')}`,
      }
    case 'reddit':
      return {
        primary: `https://www.reddit.com/submit?title=${encodeURIComponent(payload.summary)}&text=${encodeURIComponent(fullText)}`,
      }
    case 'email':
      return {
        primary: `mailto:?subject=${encodeURIComponent(payload.summary)}&body=${encodeURIComponent(fullText)}`,
      }
  }
}
