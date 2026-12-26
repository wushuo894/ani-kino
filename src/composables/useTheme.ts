import { computed, watchEffect } from 'vue'
import { usePreferredDark, useStorage } from '@vueuse/core'
import { darkTheme } from 'naive-ui'

export type ThemeMode = 'system' | 'dark' | 'light'

const STORAGE_KEY = 'ani-kino-theme'

const mode = useStorage<ThemeMode>(STORAGE_KEY, 'dark')
const systemDark = usePreferredDark()

export function useTheme() {
  const isDark = computed(() => {
    if (mode.value === 'dark') return true
    if (mode.value === 'light') return false
    return systemDark.value
  })

  const naiveTheme = computed(() => (isDark.value ? darkTheme : null))

  const setThemeMode = (next: ThemeMode) => {
    mode.value = next
  }

  const cycleThemeMode = () => {
    const order: ThemeMode[] = ['dark', 'light', 'system']
    const idx = order.indexOf(mode.value)
    setThemeMode(order[(idx + 1) % order.length])
  }

  watchEffect(() => {
    document.documentElement.dataset.appearance = isDark.value ? 'dark' : 'light'
    document.documentElement.style.backgroundColor = ''
  })

  return {
    themeMode: mode,
    isDark,
    naiveTheme,
    setThemeMode,
    cycleThemeMode,
  }
}
