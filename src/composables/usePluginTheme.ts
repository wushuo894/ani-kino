import { ref } from 'vue'
import { App } from '../mygo'
import { clearAccentInlineVars, reapplyCurrentAccent } from './useAccent'

const STYLE_ELEMENT_ID = 'anikino-plugin-theme'

export interface ResolvedPluginThemeTokens {
  pluginId: string
  accent: string
  modalBg: string
  popoverBg: string
}

// 响应式主题插件 Token，供 App.vue 的 naiveThemeOverrides 实时联动全站按钮/开关/进度条配色
export const activePluginThemeTokens = ref<ResolvedPluginThemeTokens | null>(null)

/**
 * 从当前已注入的 CSS 变量中提取主题插件的主色与浮层底色（在启用或深浅色切换后调用）。
 */
export function syncPluginThemeTokens(): void {
  const root = document.documentElement
  const pluginId = root.getAttribute('data-plugin-theme')
  if (!pluginId) {
    activePluginThemeTokens.value = null
    return
  }
  const cs = getComputedStyle(root)
  const accent = cs.getPropertyValue('--accent').trim()
  const modalBg = cs.getPropertyValue('--bg-surface-strong').trim()
  const popoverBg = cs.getPropertyValue('--bg-floating-popover').trim()
  activePluginThemeTokens.value = {
    pluginId,
    accent,
    modalBg,
    popoverBg,
  }
}

/**
 * 拉取当前已启用的主题插件并将其 CSS 热注入到文档头部；
 * 若未启用任何主题插件，则移除注入样式并立即恢复内置主题色。
 */
export async function applyActivePluginTheme(): Promise<void> {
  try {
    const active = await App.getActivePluginTheme()
    const root = document.documentElement
    let el = document.getElementById(STYLE_ELEMENT_ID) as HTMLStyleElement | null

    if (!active || !active.css) {
      if (el) el.remove()
      root.removeAttribute('data-plugin-theme')
      activePluginThemeTokens.value = null
      reapplyCurrentAccent(root.getAttribute('data-appearance') === 'dark')
      return
    }

    // 清除内置 Accent 写入的行内样式，确保主题插件 CSS 变量优先级生效
    clearAccentInlineVars()

    if (!el) {
      el = document.createElement('style')
      el.id = STYLE_ELEMENT_ID
      document.head.appendChild(el)
    }
    el.textContent = active.css
    root.setAttribute('data-plugin-theme', active.pluginId)
    syncPluginThemeTokens()
  } catch {
    // 忽略读取异常，保持原生样式不受影响
  }
}
