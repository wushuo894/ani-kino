import type { OnlineSubtitleItem } from '../mygo'

export interface SubtitleContext {
  title: string
  originalTitle?: string
  mediaType?: string
  year?: number
  season: number
  episode: number
  fileName?: string
  versionLabel?: string
}

export const matchLabels = ['低匹配', '普通匹配', '高匹配', '精准匹配'] as const
export type RankedSubtitle = OnlineSubtitleItem & { level: number }

// 匹配时忽略全半角、大小写及常见分隔符，不改写发给字幕源的原始标题。
function key(text: string) {
  return text.normalize('NFKC').toLowerCase().replace(/[\s._·\-()[\]【】]+/gu, '')
}

// 只使用文件名，跳过 URL、路径、纯集数和没有辨识度的短名称。
function videoStem(fileName = '') {
  if (fileName.includes('://')) return ''
  const stem = fileName.split(/[?#]/)[0].split(/[\\/]/).pop()?.replace(/\.[a-z0-9]{2,5}$/i, '').trim() || ''
  return /^(?:s\d+)?(?:ep?|sp)?\d+(?:\.\d+)?$/i.test(stem) ? '' : stem
}

const digits = '零一二三四五六七八九'
const seasonPattern = /第\s*([零一二三四五六七八九十两〇\d]+)\s*季|(?<![a-z])(?:season[ ._-]*|s)(\d{1,2})(?!\d)/i

// 识别第七话、第二十三集等常用中文编号。
function numberOf(raw: string) {
  if (/^\d+(?:\.\d+)?$/.test(raw)) return Number(raw)
  const value = raw.replace(/两/g, '二').replace(/〇/g, '零')
  if (value.includes('十')) {
    const [tens, units] = value.split('十')
    return (tens ? digits.indexOf(tens) : 1) * 10 + (units ? digits.indexOf(units) : 0)
  }
  return Number([...value].map(c => digits.indexOf(c)).join(''))
}

// 常见季度用中文表达，保留第 0 季特别篇和小数集数。
function seasonName(n: number) {
  const num = n < 10 ? digits[n] : n < 20 ? '十' + (n === 10 ? '' : digits[n % 10]) : String(n)
  return `第${num}季`
}

// 生成按优先级排列的检索词。媒体库无产地字段，以原名文字和发行文件命名推断格式。
function subtitleQueryBatches(ctx: SubtitleContext): string[][] {
  const title = ctx.title.trim()
  const original = ctx.originalTitle?.trim() || ''
  const file = videoStem(ctx.fileName)
  const { season, episode, year } = ctx
  let primary = [title, original]
  let fallback = [file]
  if (ctx.mediaType === 'movie') {
    const withYear = (t: string) => t && year && year > 0 && !t.includes(String(year)) ? `${t} ${year}` : t
    primary = [withYear(title), withYear(original), file]
    fallback = [title, original]
  } else if (episode > 0 && season >= 0 && ctx.mediaType === 'series') {
    const ep = episode < 10 ? '0' + episode : String(episode)
    const code = `S${String(season).padStart(2, '0')}E${ep}`
    const base = title.replace(seasonPattern, '').trim() || title
    const localized = season > 1 && !seasonPattern.test(title) ? `${title} ${seasonName(season)}` : title
    const short = season === 0 ? 'SP' + ep : ep
    const compact = `${localized} ${short}`
    const standard = `${base} ${code}`
    const western = /^[a-z]/i.test(original || title) && !/[\u3040-\u30ff\u3400-\u9fff]/u.test(original || title)
    primary = [
      ...(western && season > 0 ? [standard, compact] : [compact, standard]),
      original && `${original} ${western && season > 0 ? code : short}`,
    ]
    fallback = [file, base]
  }
  const seen = new Set<string>()
  const dedup = (group: string[]) => group.filter(term => {
    const id = key(term)
    if (!id || seen.has(id)) return false
    seen.add(id)
    return true
  })
  // 去重前保留分批边界，原名缺失时也不会提前搜索视频文件名。
  return [dedup(primary), dedup(fallback)].filter(group => group.length)
}

// 返回去重后的候选词，第一项用作搜索框默认值。
export function subtitleQueries(ctx: SubtitleContext) {
  return subtitleQueryBatches(ctx).flat()
}

// 按来源和关键词拆分请求，全局限制同时在途的请求数；每个结果独立合并并立即展示。
export async function searchSubtitleBatches(
  ctx: SubtitleContext,
  query: string,
  providers: string[],
  search: (provider: string, term: string) => Promise<OnlineSubtitleItem[]>,
  active: () => boolean,
  show: (items: RankedSubtitle[], expanding: boolean) => void,
) {
  const defaults = subtitleQueryBatches(ctx)
  const batches = query === defaults[0]?.[0] ? defaults : [[query]]
  const ranking = createSubtitleRanking(query, ctx)
  let ranked: RankedSubtitle[] = []
  let firstError: unknown
  const started = Date.now()
  for (const [index, terms] of batches.entries()) {
    if (!active() || (index && Date.now() - started > 12000)) break
    if (index) show(ranked, true)
    const jobs = terms.flatMap(term => providers.map(provider => ({ provider, term })))
    let cursor = 0
    let succeeded = false
    let pending: ReturnType<typeof setTimeout> | undefined
    // 首个结果立即展示，随后在同一帧内合并列表更新，批次结束前强制刷新。
    function flush() {
      pending = undefined
      if (!active()) return
      ranked = ranking.visible()
      show(ranked, index > 0)
    }
    // 部分来源失败不影响其余请求；取消后停止领取新任务，并丢弃迟到的响应。
    async function worker() {
      while (active() && cursor < jobs.length) {
        const { provider, term } = jobs[cursor++]
        let batch: OnlineSubtitleItem[]
        try {
          batch = await search(provider, term)
          succeeded = true
        } catch (err) {
          firstError ??= err
          continue
        }
        if (!active()) return
        if (!batch?.length || !ranking.add(batch)) continue
        if (!ranked.length) flush()
        else if (pending === undefined) pending = setTimeout(flush, 16)
      }
    }
    await Promise.all(Array.from({ length: Math.min(index ? 2 : 3, jobs.length) }, worker))
    if (pending !== undefined) {
      clearTimeout(pending)
      flush()
    }
    if (!succeeded || ranked.filter(item => item.level >= 2).length >= 3) break
  }
  if (active() && !ranked.length && firstError) throw firstError
}

// 优先识别显式季集号，再识别字幕组常用的方括号、短横线和独立数字。
function episodeInfo(text: string) {
  // 先排除分辨率和编码标记，避免 E07.1080p 被当成第 7.108 集。
  const name = text.normalize('NFKC').replace(/\d+(?:p|i|bit|fps)\b|[xh][. ]?26[45]\b/gi, ' ')
  const s = name.match(seasonPattern)
  const season = s ? numberOf(s[1] || s[2]) : undefined
  const special = name.match(/(?:^|[^a-z])sp[ ._-]*(\d+(?:\.\d+)?)/i)
  if (special) return { season: 0, episode: Number(special[1]) }
  const chinese = name.match(/第\s*([零一二三四五六七八九十两〇\d.]+)\s*[话話集]/)
  if (chinese) return { season, episode: numberOf(chinese[1]) }
  const explicit = name.match(/(?:^|[^a-z])ep?[ ._-]*(\d{1,4}(?:\.\d+)?)(?!\d)/i)
  if (explicit) return { season, episode: Number(explicit[1]) }
  const rest = name.replace(seasonPattern, ' ').replace(/(?:19|20)\d{2}|(?:x|h[. ]?)?26[45]|[48]k|\d+(?:p|i|bit|fps)\b/gi, ' ')
  const bare = rest.match(/(?:^|[\s._\-[【(])(\d{1,3}(?:\.\d+)?)(?:v\d+)?(?=$|[\s._\-\]】)])/i)
  return { season, episode: bare ? Number(bare[1]) : undefined }
}

// 以下载链接消除跨轮重复项；没有直链的插件按来源与字幕 ID 区分。
export function subtitleKey(item: OnlineSubtitleItem) {
  return item.downloadUrl || `${item.providerId}:${item.id}`
}

// 版本特征仅用于提升已匹配的结果，不能抵消明确的季集或年份冲突。
function releaseBonus(video: string, name: string) {
  const group = video.match(/^\[([^\]]+)\]/)?.[1]
  const edition = /blu[ .-]?ray|bd(?:rip|remux)?|web[ .-]?(?:dl|rip)|hdtv/i
  const source = video.match(edition)?.[0]
  return (group && name.includes(group) ? 10 : 0) +
    (source && key(source) === key(name.match(edition)?.[0] || '') ? 10 : 0)
}

// 评论轨与正片台词不同，只有用户明确检索评论轨时才按普通候选参与匹配。
function isCommentary(text: string) {
  return /(?:评论|評論|讲评|講評|解说|解說)(?:音轨|音軌|轨|軌|音声|音聲)|副音声|副音聲|\bcommentary\b/i.test(text)
}

// 对合并后的结果分级，同级按发布时间倒序，缺少时间时稳定保留原顺序。
export function rankSubtitles(items: OnlineSubtitleItem[], query: string, ctx: SubtitleContext): RankedSubtitle[] {
  const ranking = createSubtitleRanking(query, ctx)
  ranking.add(items)
  return ranking.visible()
}

// 一次查询共用片名和版本上下文，仅对新增或发布日期更新的记录评分。
function createSubtitleRanking(query: string, ctx: SubtitleContext) {
  const title = key(ctx.title)
  const baseTitle = ctx.title.replace(seasonPattern, '').trim()
  const base = key(baseTitle)
  const original = key(ctx.originalTitle || '')
  const keyword = key(query)
  const manualKeyword = keyword.length >= 2 && keyword !== key(subtitleQueries(ctx)[0] || '')
  const file = videoStem(ctx.fileName)
  // 先移除片名本身的数字，例如《86》与《2001 太空漫游》，保留独立季号。
  const titles = [baseTitle, ctx.originalTitle?.replace(seasonPattern, '').trim()]
    .filter((t): t is string => !!t).sort((a, b) => b.length - a.length)
  const queryCommentary = isCommentary(query)
  function scoreItem(item: OnlineSubtitleItem, order: number) {
    const name = item.title || ''
    const normalized = key(name)
    const exact = file && key(file) === key(name.replace(/\.(ass|ssa|srt|vtt|zip)$/i, '').replace(/(?:[._-](?:chs|cht|sc|tc|zh|en))+$/i, ''))
    const main = (title && normalized.includes(title)) || (base && normalized.includes(base))
    const alias = original && normalized.includes(original)
    let score = main ? 40 : alias ? 35 : 0
    const pinned = !!(score && keyword && normalized.includes(keyword))
    const metadata = titles.reduce((rest, t) => rest.replace(t, ' '), name)
    let conflict = false
    let identified = false
    if (ctx.mediaType === 'series' && ctx.episode > 0) {
      const info = episodeInfo(metadata)
      const wrongSeason = info.season !== undefined && info.season !== ctx.season
      const wrongEpisode = info.episode !== undefined && info.episode !== ctx.episode
      conflict = wrongSeason || wrongEpisode
      identified = info.episode === ctx.episode
      if (identified) score += 35
      if (info.season === ctx.season) score += 20
    } else if (ctx.mediaType === 'movie' && ctx.year) {
      const year = metadata.match(/(?:^|\D)((?:19|20)\d{2})(?!\d)/)?.[1]
      conflict = !!year && Number(year) !== ctx.year
      identified = Number(year) === ctx.year
      if (identified) score += 15
    }
    score += releaseBonus(file + ' ' + (ctx.versionLabel || ''), name)
    const precise = identified && score >= (ctx.mediaType === 'movie' ? 55 : 85)
    let level = 0
    if (!conflict) {
      if (exact) level = 3
      else if (main || alias) level = precise ? 3 : identified || pinned ? 2 : 1
      // 用户手动输入的译名或罗马音也可为集数匹配提供片名依据。
      else if (manualKeyword && identified && normalized.includes(keyword)) level = 2
    }
    const secondary = isCommentary(name) && !queryCommentary
    if (secondary) level = Math.min(level, 1)
    return { item: { ...item, level }, pinned: pinned && !conflict && !secondary, order, keys: new Set<string>() }
  }

  type Entry = ReturnType<typeof scoreItem>
  const byKey = new Map<string, Entry>()
  let nextOrder = 0
  let ranked: Entry[] = []

  // 同级同日期时保留首次出现的顺序，即使较新记录替换了旧数据。
  function compare(a: Entry, b: Entry) {
    return b.item.level - a.item.level || Number(b.pinned) - Number(a.pinned) ||
      (b.item.publishedAt || 0) - (a.item.publishedAt || 0) || a.order - b.order
  }

  // 同时识别相同链接与同源重复上传项，缺少标题和链接时回退到来源 ID。
  function dedupKeys(item: OnlineSubtitleItem) {
    const normTitle = (item.title || '').trim().toLowerCase()
    const keys: string[] = []
    if (item.downloadUrl) keys.push(JSON.stringify(['url', item.downloadUrl]))
    if (normTitle) {
      keys.push(JSON.stringify(['file', item.providerId, normTitle, (item.format || '').trim().toLowerCase(), item.fileSize || 0]))
    }
    return keys.length ? keys : [JSON.stringify(['id', item.providerId, item.id])]
  }

  // 同一个链接可能带有不同描述，先保留匹配更可信的描述，再比较元数据。
  function isBetterDuplicate(nextEntry: Entry, prevEntry: Entry) {
    const next = nextEntry.item
    const prev = prevEntry.item
    if (next.level !== prev.level) return next.level > prev.level
    if (nextEntry.pinned !== prevEntry.pinned) return nextEntry.pinned
    if ((next.publishedAt || 0) !== (prev.publishedAt || 0)) {
      return (next.publishedAt || 0) > (prev.publishedAt || 0)
    }
    if ((next.downloads || 0) !== (prev.downloads || 0)) {
      return (next.downloads || 0) > (prev.downloads || 0)
    }
    return (next.score || 0) > (prev.score || 0)
  }

  // 仅排序本批的变更项，再与已有序列表线性合并。
  function add(batch: OnlineSubtitleItem[]) {
    const changed = new Set<Entry>()
    const replaced = new Set<Entry>()
    for (const item of batch) {
      const keys = dedupKeys(item)
      const matches = new Set(keys.map(key => byKey.get(key)).filter((row): row is Entry => row !== undefined))
      const candidate = scoreItem(item, nextOrder++)
      let winner = candidate
      let order = candidate.order
      for (const old of matches) {
        order = Math.min(order, old.order)
        if (!isBetterDuplicate(winner, old)) winner = old
      }
      if (matches.size === 1 && matches.has(winner)) {
        for (const key of keys) {
          winner.keys.add(key)
          byKey.set(key, winner)
        }
        continue
      }
      // 把同一结果已知的链接与元数据键都指向保留项，后续批次仍可按任一键去重。
      const entry = { ...winner, order, keys: new Set(keys) }
      for (const old of matches) {
        if (!changed.delete(old)) replaced.add(old)
        for (const key of old.keys) entry.keys.add(key)
      }
      for (const key of entry.keys) byKey.set(key, entry)
      changed.add(entry)
    }
    if (!changed.size) return false
    const incoming = [...changed].sort(compare)
    const merged: Entry[] = []
    let i = 0
    for (const row of ranked) {
      if (replaced.has(row)) continue
      while (i < incoming.length && compare(incoming[i], row) < 0) merged.push(incoming[i++])
      merged.push(row)
    }
    while (i < incoming.length) merged.push(incoming[i++])
    ranked = merged
    return true
  }

  // 先排序再限制每个来源的展示数，保留末尾返回的高匹配字幕。
  function visible() {
    const counts = new Map<string, number>()
    const result: RankedSubtitle[] = []
    for (const { item } of ranked) {
      const count = counts.get(item.providerId) || 0
      if (count >= 30) continue
      counts.set(item.providerId, count + 1)
      result.push(item)
    }
    return result
  }
  return { add, visible }
}

// 仅识别有明确字幕组标识或常见署名的括号内容，避免把片名和压制参数当成字幕组。
function fansubGroup(name: string) {
  for (const match of name.matchAll(/[【\[]([^】\]]{2,48})[】\]]/gu)) {
    const text = match[1].trim()
    if (/字幕[组組社]|字幕工作室|喵萌奶茶屋|悠哈璃羽|诸神字幕|諸神字幕|^ANi$|^DMG$|^桜都$|^SweetSub$|^\w+[- ]?Fansubs?$/i.test(text)) return text
  }
  return ''
}

// 区分简繁与双语，多个语言代码表示可用语种，只有明确的双语标记才标注双语。
function languageLabel(name: string, language = '') {
  const hint = `${language} ${name}`.replace(/_/g, '-')
  if (/简日|簡日|日简|日簡|\b(?:(?:chs|sc)[._-]?jpn?|jpn?[._-]?(?:chs|sc))\b/i.test(hint)) return '简日双语'
  if (/繁日|日繁|\b(?:(?:cht|tc)[._-]?jpn?|jpn?[._-]?(?:cht|tc))\b/i.test(hint)) return '繁日双语'
  if (/简英|簡英|英简|英簡|\b(?:(?:chs|sc)[._-]?eng?|eng?[._-]?(?:chs|sc))\b/i.test(hint)) return '简英双语'
  if (/繁英|英繁|\b(?:(?:cht|tc)[._-]?eng?|eng?[._-]?(?:cht|tc))\b/i.test(hint)) return '繁英双语'
  if (/中日|日中/.test(hint)) return '中日双语'
  if (/中英|英中/.test(hint)) return '中英双语'
  const simplified = /Chinese[ ._-]*Simplified|\.sc\.|简体|簡體|简中|簡中|\b(?:chs|zh[-_]?(?:hans|cn))\b/i.test(hint)
  const traditional = /Chinese[ ._-]*Traditional|\.tc\.|繁体|繁體|繁中|\b(?:cht|zh[-_]?(?:hant|tw))\b/i.test(hint)
  if (simplified && traditional) return '简繁'
  if (simplified) return '简体'
  if (traditional) return '繁体'
  return language.trim()
}

const trackLanguageNames = new Intl.DisplayNames(['zh-CN'], { type: 'language', fallback: 'none' })
const trackLanguageAliases = new Map(Object.entries({
  chinese: 'zh', chi: 'zh', zho: 'zh', cmn: 'zh', zh: 'zh', mandarin: 'cmn', cantonese: 'yue',
  chs: 'zh-hans', sc: 'zh-hans', 'cmn-hans': 'zh-hans',
  cht: 'zh-hant', tc: 'zh-hant', 'cmn-hant': 'zh-hant', 'zh-hk': 'zh-hant',
  japanese: 'ja', jpn: 'ja', ja: 'ja', english: 'en', eng: 'en', en: 'en', korean: 'ko', kor: 'ko', ko: 'ko',
  french: 'fr', german: 'de', spanish: 'es', russian: 'ru', portuguese: 'pt',
}))

/** 把片源语言标签转成中文。轨道未标语言时，从标题开头识别常见语言名。 */
export function formatTrackLanguage(language = '', title = ''): string {
  const raw = language.trim().toLowerCase().replace(/_/g, '-')
  const titlePrefix = title.trim().toLowerCase().split(/[\s([]/, 1)[0].replace(/_/g, '-')
  for (const tag of [trackLanguageAliases.get(raw) ?? raw, trackLanguageAliases.get(titlePrefix)]) {
    if (tag === 'zh-hans') return '简体中文'
    if (tag === 'zh-hant') return '繁体中文'
    if (tag && tag !== 'und' && /^[a-z]{2,3}(?:-[a-z0-9]{2,8})*$/i.test(tag)) {
      try {
        const localized = trackLanguageNames.of(tag)
        if (localized) return localized
      } catch {
        // 非标准语言标签继续尝试轨道标题。
      }
    }
  }
  return ''
}

/** 转换媒体字幕轨的语言代码，优先保留标题中明确标注的简繁或双语。 */
export function formatSubtitleLanguage(title = '', language = ''): string {
  const raw = language.trim()
  const variant = languageLabel(title, raw)
  if (variant && variant !== raw) {
    if (variant === '简体') return '简体中文'
    if (variant === '繁体') return '繁体中文'
    return variant
  }

  return formatTrackLanguage(raw, title)
}

// 明确写有全集时才标为全集，集数区间只能说明是合集。压缩包也可能只含单集。
function subtitleScope(name: string, scope: string, series: boolean) {
  if (scope) return ({ single: '单集', batch: '合集', complete: '全集' } as Record<string, string>)[scope] || scope
  if (/全集|全季|全\s*\d+\s*[集话話]|\bcomplete\b/i.test(name)) return '全集'
  if (/合集|合辑|合輯|\bbatch\b|(?:^|[^\d])\d{1,3}\s*[-~～至]\s*(?:E|EP)?\d{1,3}(?!\d)/i.test(name)) return '合集'
  if (series && episodeInfo(name).episode !== undefined) return '单集'
  return ''
}

// 列表标签优先采用字幕源元数据，缺少可靠线索时不显示对应项。
export function subtitleMetadata(item: OnlineSubtitleItem, ctx: SubtitleContext) {
  let name = (item.title || '').normalize('NFKC')
  for (const t of [ctx.title, ctx.originalTitle]) {
    if (t) name = name.replace(t.normalize('NFKC'), ' ')
  }
  const edition = name.match(/BDRip|BDRemux|Blu[ ._-]?Ray|WEB[ ._-]?DL|WEB[ ._-]?Rip|TVRip|HDTV|DVDRip|\bBD\b/i)?.[0]
  const source = item.videoSource || edition?.replace(/[ ._-]/g, '').toUpperCase()
  const labels: Record<string, string> = { BDRIP: 'BDRip', BDREMUX: 'BDRemux', BLURAY: 'Blu-ray', WEBDL: 'WEB-DL', WEBRIP: 'WEBRip', TVRIP: 'TVRip', DVDRIP: 'DVDRip' }
  const resolution = name.replace(/_/g, ' ').match(/(?:^|[^\d])((?:4320|2160|1440|1080|720|576|480)[pi]|[48]K)\b/i)?.[1]
  return {
    group: item.groupName?.trim() || fansubGroup(name),
    tags: [
      languageLabel(name, item.language),
      isCommentary(name) && '评论音轨',
      source && (labels[source] || source),
      item.resolution || resolution?.toLowerCase().replace('k', 'K'),
      subtitleScope(name, item.scope?.trim() || '', ctx.mediaType === 'series'),
    ].filter(Boolean),
  }
}
