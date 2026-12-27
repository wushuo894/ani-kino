import { App } from '../mygo'

const STYLE_ELEMENT_ID = 'anikino-plugin-theme'

/**
 * 拉取当前已启用的主题插件并将其 CSS 热注入到文档头部；
 * 若未启用任何主题插件，则移除注入样式并立即恢复原生主题。
 */
export async function applyActivePluginTheme(): Promise<void> {
  try {
    const active = await App.getActivePluginTheme()
    let el = document.getElementById(STYLE_ELEMENT_ID) as HTMLStyleElement | null

    if (!active || !active.css) {
      if (el) el.remove()
      document.documentElement.removeAttribute('data-plugin-theme')
      return
    }

    if (!el) {
      el = document.createElement('style')
      el.id = STYLE_ELEMENT_ID
      document.head.appendChild(el)
    }
    el.textContent = active.css
    document.documentElement.setAttribute('data-plugin-theme', active.pluginId)
  } catch {
    // 忽略读取异常，保持原生样式不受影响
  }
}
