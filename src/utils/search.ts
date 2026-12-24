import { pinyin } from 'pinyin-pro'
import type { MediaItem } from '../mygo'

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

function normalizeText(input: string): string {
  if (!input) return ''
  let out = ''
  for (const ch of input.toLowerCase()) {
    out += TRAD_TO_SIMP[ch] ?? ch
  }
  return out
}

const indexCache = new WeakMap<MediaItem, string>()

function buildSearchIndex(item: MediaItem): string {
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
  const fullPinyin = pinyin(item.title || '', { toneType: 'none', type: 'array' }).join('')
  const firstLetters = pinyin(item.title || '', { pattern: 'first', toneType: 'none', type: 'array' }).join('')

  const index = `${combined.toLowerCase()} ${normalized} ${fullPinyin} ${firstLetters}`
  indexCache.set(item, index)
  return index
}

/** 支持原文、繁简通搜、中文全拼与拼音首字母（如 zsdzz）检索 */
export function matchMediaItem(item: MediaItem, query: string): boolean {
  const q = query.trim().toLowerCase()
  if (!q) return true
  const normQ = normalizeText(q)
  const idx = buildSearchIndex(item)
  if (idx.includes(q) || idx.includes(normQ)) return true
  // 若用户输入了繁体/简体中文，同时比较查询词的拼音首字母
  const qFirst = pinyin(q, { pattern: 'first', toneType: 'none', type: 'array' }).join('')
  return qFirst.length >= 2 && idx.includes(qFirst)
}
