/** 将秒数格式化为 MM:SS 或 H:MM:SS（全站播放器、详情页与时间点分享共用）。 */
export function formatClock(sec: number): string {
  const s = Math.max(0, Math.floor(sec))
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const r = s % 60
  const pad = (n: number) => String(n).padStart(2, '0')
  return h > 0 ? `${h}:${pad(m)}:${pad(r)}` : `${pad(m)}:${pad(r)}`
}

/** 聚合视图将播放源名放在媒体库名前，未提供来源时显示原库名。 */
export function formatShelfTitle(title: string, sourceName?: string): string {
  return sourceName ? `${sourceName} · ${title}` : title
}
