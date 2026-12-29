import type { PlayerChapter } from '../mygo'

export interface ChapterSpanInfo {
  index: number
  title: string
  startSec: number
  endSec: number
  startPct: number
  widthPct: number
  kind: 'op' | 'ed' | 'normal'
}

const OP_CHAPTER_RE = /(?:^|\b|[\s【[(])(op|opening|avant|prologue)(?:\b|\d|[\s】\])])|片头|オープニング|前奏/i
const ED_CHAPTER_RE = /(?:^|\b|[\s【[(])(ed|ending|credits|preview|next\s*episode)(?:\b|\d|[\s】\])])|片尾|エンディング|次回予告|下集预告|预告/i

export function classifyChapterKind(title?: string): 'op' | 'ed' | 'normal' {
  const t = (title || '').trim()
  if (!t) return 'normal'
  if (OP_CHAPTER_RE.test(t)) return 'op'
  if (ED_CHAPTER_RE.test(t)) return 'ed'
  return 'normal'
}

export function findChapterIndexAt(chapters: PlayerChapter[] | undefined, sec: number, toleranceSec = 0): number {
  const chs = chapters || []
  if (chs.length === 0) return -1
  for (let i = chs.length - 1; i >= 0; i--) {
    if (sec + toleranceSec >= chs[i].time) {
      return i
    }
  }
  return 0
}

export function buildChapterSpans(chapters: PlayerChapter[] | undefined, durationSec: number): ChapterSpanInfo[] {
  const chs = chapters || []
  if (durationSec <= 0 || chs.length === 0) return []
  return chs.map((cur, idx) => {
    const startSec = Math.max(0, Math.min(durationSec, cur.time))
    const nextStart = idx + 1 < chs.length ? Math.min(durationSec, Math.max(startSec, chs[idx + 1].time)) : durationSec
    const title = cur.title?.trim() || `第 ${idx + 1} 章`
    return {
      index: idx,
      title,
      startSec,
      endSec: nextStart,
      startPct: (startSec / durationSec) * 100,
      widthPct: Math.max(0, ((nextStart - startSec) / durationSec) * 100),
      kind: classifyChapterKind(cur.title),
    }
  })
}

export function resolveChapterSpanAt(
  chapters: PlayerChapter[] | undefined,
  durationSec: number,
  sec: number,
): ChapterSpanInfo | null {
  const spans = buildChapterSpans(chapters, durationSec)
  if (spans.length === 0) return null
  const idx = findChapterIndexAt(chapters, sec, 0)
  return spans[idx >= 0 ? idx : 0] || null
}

export function resolveSpecialChapterSpans(
  chapters: PlayerChapter[] | undefined,
  durationSec: number,
): ChapterSpanInfo[] {
  return buildChapterSpans(chapters, durationSec).filter(
    (sp) => sp.kind !== 'normal' && sp.widthPct > 0.3 && sp.widthPct < 45,
  )
}
