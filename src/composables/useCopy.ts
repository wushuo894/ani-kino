import { useClipboard } from '@vueuse/core'
import { isMyGo } from 'mygo-runtime'
import { App } from '../mygo'

/**
 * 统一剪贴板复制：使用 @vueuse/core 的 useClipboard，并开启 legacy 模式以在非 HTTPS（http）环境下自动降级。
 * 若浏览器/WebView 权限受限失败，则兜底回退到桌面端原生剪贴板。
 */
export function useCopy() {
  const { copy, copied, isSupported } = useClipboard({ legacy: true })

  async function copyText(text: string): Promise<boolean> {
    if (!text) return false
    try {
      await copy(text)
      return true
    } catch {
      if (isMyGo()) {
        try {
          await App.copyText(text)
          return true
        } catch {
          return false
        }
      }
      return false
    }
  }

  return {
    copyText,
    copied,
    isSupported,
  }
}
