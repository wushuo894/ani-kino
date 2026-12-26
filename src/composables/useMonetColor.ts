import { ref } from 'vue'

const ambientImageUrl = ref('')
let monetEnabled = true
let lastRequestedUrl = ''

/** 控制是否启用莫奈氛围底图：关闭时不再响应切图更新，重新开启时自动恢复最近一次请求的底图 */
export function setMonetEnabled(enabled: boolean) {
  monetEnabled = enabled
  if (!enabled) {
    ambientImageUrl.value = ''
  } else if (lastRequestedUrl) {
    ambientImageUrl.value = lastRequestedUrl
  }
}

/** 更新整窗底层高斯模糊氛围图 URL */
export function applyMonetFromUrl(url?: string | null) {
  const next = (url || '').trim()
  lastRequestedUrl = next
  if (!monetEnabled) return
  ambientImageUrl.value = next
}

export function resetMonetColor() {
  lastRequestedUrl = ''
  ambientImageUrl.value = ''
}

export function useMonetColor() {
  return {
    ambientImageUrl,
    applyMonetFromUrl,
    resetMonetColor,
    setMonetEnabled,
  }
}
