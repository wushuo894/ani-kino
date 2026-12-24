import { computed, ref, watchEffect } from 'vue'
import { darkTheme } from 'naive-ui'

export type ThemeMode = 'system' | 'dark' | 'light'

const STORAGE_KEY = 'ani-kino-theme'

const mode = ref<ThemeMode>((localStorage.getItem(STORAGE_KEY) as ThemeMode) || 'dark')
const systemDark = ref(window.matchMedia?.('(prefers-color-scheme: dark)').matches ?? true)

const media = window.matchMedia?.('(prefers-color-scheme: dark)')
if (media) {
  media.addEventListener('change', (e) => {
    systemDark.value = e.matches
  })
}

export function useTheme() {
  const isDark = computed(() => {
    if (mode.value === 'dark') return true
    if (mode.value === 'light') return false
    return systemDark.value
  })

  const naiveTheme = computed(() => (isDark.value ? darkTheme : null))

  const setThemeMode = (next: ThemeMode) => {
    mode.value = next
    localStorage.setItem(STORAGE_KEY, next)
  }

  const cycleThemeMode = () => {
    const order: ThemeMode[] = ['dark', 'light', 'system']
    const idx = order.indexOf(mode.value)
    setThemeMode(order[(idx + 1) % order.length])
  }

  watchEffect(() => {
    document.documentElement.dataset.appearance = isDark.value ? 'dark' : 'light'
  })

  return {
    themeMode: mode,
    isDark,
    naiveTheme,
    setThemeMode,
    cycleThemeMode,
  }
}
