/** 将秒数格式化为 MM:SS 或 H:MM:SS（全站播放器、详情页与时间点分享共用）。 */
export function formatClock(sec: number): string {
  const s = Math.max(0, Math.floor(sec))
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const r = s % 60
  const pad = (n: number) => String(n).padStart(2, '0')
  return h > 0 ? `${h}:${pad(m)}:${pad(r)}` : `${pad(m)}:${pad(r)}`
}

/** 紧凑显示媒体总时长，例如「1小时48分钟」。 */
export function formatMediaDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return ''

  const minutes = Math.floor(seconds / 60)
  if (minutes === 0) return `${Math.max(1, Math.floor(seconds))}秒`

  const hours = Math.floor(minutes / 60)
  const remainingMinutes = minutes % 60
  const hourLabel = hours ? `${hours}小时` : ''
  const minuteLabel = remainingMinutes ? `${remainingMinutes}分钟` : ''
  return hourLabel + minuteLabel
}

/** 聚合视图将播放源名放在媒体库名前，未提供来源时显示原库名。 */
export function formatShelfTitle(title: string, sourceName?: string): string {
  return sourceName ? `${sourceName} · ${title}` : title
}

/** 按二进制单位格式化文件大小。 */
export function formatFileSize(bytes: number): string {
  if (!bytes || bytes <= 0) return ''
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let size = bytes
  let idx = 0
  while (size >= 1024 && idx < units.length - 1) {
    size /= 1024
    idx++
  }
  return `${size.toFixed(idx === 0 ? 0 : 2)} ${units[idx]}`
}

/** 提取日期开头的年月日并转换为中文显示。 */
export function formatDateCN(raw: string): string {
  if (!raw) return ''
  const match = raw.match(/^(\d{4})-(\d{1,2})-(\d{1,2})/)
  if (!match) return raw
  return `${match[1]}年${Number(match[2])}月${Number(match[3])}日`
}
