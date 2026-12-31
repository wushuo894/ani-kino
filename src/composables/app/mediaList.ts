import { computed, shallowReactive, shallowRef } from 'vue'
import type { MediaItem } from '../../mygo'

/** 仅跟踪海报顶层的收藏、已看和锁定标记，不为演员与图片等内嵌数组创建深层代理。 */
export function mediaRows(items: MediaItem[]) {
  return items.map(item => shallowReactive(item))
}

/** 列表按快照替换，顶层状态仍可由右键操作即时更新。 */
export function useMediaList() {
  const snapshot = shallowRef<MediaItem[]>([])
  return computed({
    get: () => snapshot.value,
    set: (items: MediaItem[]) => { snapshot.value = mediaRows(items) },
  })
}

// 同一媒体 ID 可能出现在不同服务端，预览和后续操作使用源与作品的组合标识。
export function mediaKey(item: Pick<MediaItem, 'sourceId' | 'id'>) {
  return JSON.stringify([item.sourceId, item.id])
}

/** 将请求错误整理为适合列表和播放面板的短提示。 */
export function formatLoadError(err: unknown): string {
  const raw = err instanceof Error ? err.message : typeof err === 'string' ? err : ''
  const cleaned = raw.replace(/\s+/g, ' ').trim()
  if (!cleaned) return '请求播放源失败，请检查网络连接或代理设置。'
  return cleaned.length > 180 ? cleaned.slice(0, 180) + '…' : cleaned
}
