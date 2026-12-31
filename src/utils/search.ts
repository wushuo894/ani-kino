import { shallowRef } from 'vue'
import type { MediaItem } from '../mygo'

type Pinyin = typeof import('pinyin-pro')['pinyin']
const pinyinReady = shallowRef<Pinyin>()
let loading = false

/** 搜索或按标题排序时才请求词典，加载完成自动更新依赖它的计算属性。 */
function getPinyin() {
  if (!pinyinReady.value && !loading) {
    loading = true
    void import('pinyin-pro').then(({ pinyin }) => {
      pinyinReady.value = pinyin
    }).catch(() => {
      // 分包加载失败时保留原文检索，下一次查询允许重试。
      loading = false
    })
  }
  return pinyinReady.value
}

// 高频繁简字对照，结合拼音同音匹配实现轻量繁简通搜。
const TRAD_TO_SIMP: Record<string, string> = {
  轉: '转', 戰: '战', 國: '国', 動: '动', 畫: '画', 劇: '剧', 場: '场', 學: '学',
  園: '园', 戀: '恋', 愛: '爱', 異: '异', 世: '世', 界: '界', 魔: '魔', 劍: '剑',
  聖: '圣', 龍: '龙', 靈: '灵', 魂: '魂', 鬼: '鬼', 滅: '灭', 進: '进', 擊: '击',
  無: '无', 職: '职', 葬: '葬', 蓮: '莲', 銀: '银', 偵: '侦', 探: '探', 柯: '柯',
  蒼: '苍', 藍: '蓝', 紅: '红', 黃: '黄', 黑: '黑', 櫻: '樱', 夢: '梦', 響: '响',
  樂: '乐', 隊: '队', 獨: '独', 孤: '孤', 搖: '摇', 滾: '滚', 輝: '辉', 傳: '传',
  說: '说', 記: '记', 錄: '录', 紀: '纪', 終: '终', 末: '末', 啟: '启', 機: '机',
  械: '械', 裝: '装', 甲: '甲', 騎: '骑', 士: '士', 勇: '勇', 惡: '恶', 役: '役',
  千: '千', 金: '金', 實: '实', 際: '际', 關: '关', 係: '系', 總: '总', 歸: '归',
  來: '来', 時: '时', 間: '间', 空: '空', 門: '门', 開: '开', 閉: '闭', 飛: '飞',
  鳥: '鸟', 魚: '鱼', 貓: '猫', 獸: '兽', 華: '华', 麗: '丽', 邊: '边', 緣: '缘',
}

/** 统一大小写和常用繁简字。 */
function normalizeText(input: string): string {
  if (!input) return ''
  let out = ''
  for (const ch of input.toLowerCase()) {
    out += TRAD_TO_SIMP[ch] ?? ch
  }
  return out
}

const indexCache = new WeakMap<MediaItem, string>()
const initialCache = new WeakMap<MediaItem, string>()
const sortKeyCache = new WeakMap<MediaItem, string>()

// 去除开头的空白与常见书名号/括号，便于准确提取标题有效首字
const LEADING_PUNCT_RE = /^[\s《》【】\[\]()（）「」『』"'“”‘’·•\-—_]+/

/** 提取媒体标题的拼音/英文首字母（A-Z，非字母/数字/假名归入 #） */
export function getTitleInitial(item: MediaItem): string {
  const cached = initialCache.get(item)
  if (cached) return cached

  const raw = (item.title || '').replace(LEADING_PUNCT_RE, '')
  let initial = '#'
  if (raw.length > 0) {
    const ch = raw[0]
    if (/^[a-zA-Z]$/.test(ch)) {
      initial = ch.toUpperCase()
    } else if (/[\u4e00-\u9fff\u3400-\u4dbf]/.test(ch)) {
      const pinyin = getPinyin()
      if (!pinyin) return '#' // 临时结果不能进入缓存。
      const first = pinyin(normalizeText(ch), { pattern: 'first', toneType: 'none' }).trim()
      if (first && /^[a-zA-Z]/.test(first[0])) {
        initial = first[0].toUpperCase()
      }
    }
  }
  initialCache.set(item, initial)
  return initial
}

/** 生成与首字母拼音检索严格一致的排序键（# 排最前，A-Z 按完整无声调拼音排序） */
export function getTitleSortKey(item: MediaItem): string {
  const cached = sortKeyCache.get(item)
  if (cached) return cached

  const initial = getTitleInitial(item)
  const cleanTitle = (item.title || '').replace(LEADING_PUNCT_RE, '')
  const pinyin = getPinyin()
  if (!pinyin) return cleanTitle.toLowerCase()
  const py = pinyin(normalizeText(cleanTitle), { toneType: 'none', type: 'array' })
    .join('')
    .toLowerCase()
  const prefix = initial === '#' ? '0' : `1${initial}`
  const key = `${prefix}|${py}|${cleanTitle.toLowerCase()}`
  sortKeyCache.set(item, key)
  return key
}

/** 词典就绪后才缓存完整索引，避免首次输入永久缺少拼音。 */
function buildSearchIndex(item: MediaItem, pinyin?: Pinyin): string {
  const cached = indexCache.get(item)
  if (cached) return cached

  const rawParts = [
    item.title,
    item.originalTitle,
    item.collection,
    ...(item.genres || []),
    ...(item.actors || []).map((a) => `${a.name} ${a.role}`),
  ].filter(Boolean)

  const combined = rawParts.join(' ')
  const normalized = normalizeText(combined)
  if (!pinyin) return combined.toLowerCase() + ' ' + normalized
  const fullPinyin = pinyin(item.title || '', { toneType: 'none', type: 'array' }).join('')
  const firstLetters = pinyin(item.title || '', { pattern: 'first', toneType: 'none', type: 'array' }).join('')

  const index = `${combined.toLowerCase()} ${normalized} ${fullPinyin} ${firstLetters}`
  indexCache.set(item, index)
  return index
}

/** 每个关键词只做一次繁简转换和拼音缩写，多个分页复用同一匹配器。 */
export function createMediaMatcher(query: string) {
  const q = query.trim().toLowerCase()
  if (!q) return (_item: MediaItem) => true
  const normQ = normalizeText(q)
  const pinyin = getPinyin()
  const qFirst = pinyin ? pinyin(q, { pattern: 'first', toneType: 'none', type: 'array' }).join('') : ''
  return (item: MediaItem) => {
    const idx = buildSearchIndex(item, pinyin)
    return idx.includes(q) || (normQ !== q && idx.includes(normQ)) ||
      (qFirst.length >= 2 && idx.includes(qFirst))
  }
}
