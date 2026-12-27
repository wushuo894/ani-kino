import { ref } from 'vue'
import { App } from '../mygo'

// 全局响应式缓存：sourceType -> 插件自带 iconDataUrl
const pluginIconMap = ref<Record<string, string>>({})
let initialized = false
let inflight: Promise<void> | null = null

/**
 * 从后端拉取已启用媒体源插件的图标映射，供全站 SourceTypeIcon 动态渲染。
 */
export async function refreshPluginIcons(): Promise<void> {
  if (inflight) return inflight
  inflight = (async () => {
    try {
      const list = (await App.listPluginSources()) || []
      const next: Record<string, string> = {}
      for (const p of list) {
        if (p.sourceType && p.iconDataUrl) {
          next[p.sourceType.toLowerCase()] = p.iconDataUrl
        }
      }
      pluginIconMap.value = next
      initialized = true
    } catch {
      // 忽略首次拉取失败，后续插件变更时仍可重试
    } finally {
      inflight = null
    }
  })()
  return inflight
}

/**
 * 获取指定播放源类型对应的插件自带图标 DataURL（首次访问自动触发一次后台加载）。
 */
export function getPluginIcon(sourceType: string): string {
  if (!initialized && !inflight) {
    void refreshPluginIcons()
  }
  return pluginIconMap.value[(sourceType || '').toLowerCase()] || ''
}
