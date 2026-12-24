import { ref } from 'vue'

const ambientImageUrl = ref('')

/** 更新整窗底层高斯模糊氛围图 URL */
export function applyMonetFromUrl(url?: string | null) {
  ambientImageUrl.value = (url || '').trim()
}

export function resetMonetColor() {
  ambientImageUrl.value = ''
}

export function useMonetColor() {
  return {
    ambientImageUrl,
    applyMonetFromUrl,
    resetMonetColor,
  }
}
