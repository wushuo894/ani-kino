import type { DownloadTask } from '../mygo'

// 下载列表与分集行共用文件大小、进度和状态显示规则。
export function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let val = bytes
  let idx = 0
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx++
  }
  return val >= 100 || idx === 0 ? `${Math.round(val)} ${units[idx]}` : `${val.toFixed(1)} ${units[idx]}`
}

export function formatSpeed(bps?: number): string {
  if (!bps || bps <= 0) return '0 KB/s'
  return `${formatBytes(bps)}/s`
}

export function formatETA(t: DownloadTask): string {
  if (t.status !== 'downloading' || !t.speedBps || t.speedBps <= 0 || !t.totalBytes || t.totalBytes <= t.downloadedBytes) {
    return ''
  }
  const sec = Math.ceil((t.totalBytes - t.downloadedBytes) / t.speedBps)
  if (sec < 60) return `${sec}s`
  const min = Math.floor(sec / 60)
  const remSec = sec % 60
  if (min < 60) return `${min}m ${remSec}s`
  const hr = Math.floor(min / 60)
  return `${hr}h ${min % 60}m`
}

export function progressPct(t: DownloadTask): number {
  if (t.status === 'completed') return 100
  if (!t.totalBytes || t.totalBytes <= 0) return 0
  return Math.min(100, Math.round((t.downloadedBytes / t.totalBytes) * 100))
}

export function statusText(t: DownloadTask): string {
  switch (t.status) {
    case 'downloading':
      return t.errorMsg || formatSpeed(t.speedBps)
    case 'queued':
      return '排队中'
    case 'paused':
      return '已暂停'
    case 'failed':
      return t.errorMsg || '下载失败'
    default:
      return ''
  }
}

export function videoRangeClass(vr?: string): string {
  if (!vr) return ''
  if (vr === 'DV') return 'is-dv'
  if (vr === 'HDR10+' || vr === 'HDR Vivid' || vr === 'HDR10' || vr === 'HDR' || vr === 'HLG') return 'is-hdr'
  return ''
}
