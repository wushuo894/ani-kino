import { computed, ref } from 'vue'

export interface AccentPreset {
  id: string
  label: string
  light: string
  lightHover: string
  lightPressed: string
  lightSoft: string
  lightBorder: string
  dark: string
  darkHover: string
  darkPressed: string
  darkSoft: string
  darkBorder: string
}

export const ACCENT_PRESETS: AccentPreset[] = [
  {
    id: 'indigo',
    label: '剧场靛蓝',
    light: '#4f46e5',
    lightHover: '#6366f1',
    lightPressed: '#4338ca',
    lightSoft: 'rgba(79, 70, 229, 0.14)',
    lightBorder: 'rgba(79, 70, 229, 0.34)',
    dark: '#818cf8',
    darkHover: '#a5b4fc',
    darkPressed: '#6366f1',
    darkSoft: 'rgba(129, 140, 248, 0.18)',
    darkBorder: 'rgba(129, 140, 248, 0.38)',
  },
  {
    id: 'sakura',
    label: '樱花绯红',
    light: '#e11d48',
    lightHover: '#f43f5e',
    lightPressed: '#be123c',
    lightSoft: 'rgba(225, 29, 72, 0.12)',
    lightBorder: 'rgba(225, 29, 72, 0.32)',
    dark: '#fb7185',
    darkHover: '#fda4af',
    darkPressed: '#f43f5e',
    darkSoft: 'rgba(251, 113, 133, 0.18)',
    darkBorder: 'rgba(251, 113, 133, 0.38)',
  },
  {
    id: 'sky',
    label: '晴空天青',
    light: '#0284c7',
    lightHover: '#0ea5e9',
    lightPressed: '#0369a1',
    lightSoft: 'rgba(2, 132, 199, 0.13)',
    lightBorder: 'rgba(2, 132, 199, 0.32)',
    dark: '#38bdf8',
    darkHover: '#7dd3fc',
    darkPressed: '#0ea5e9',
    darkSoft: 'rgba(56, 189, 248, 0.18)',
    darkBorder: 'rgba(56, 189, 248, 0.38)',
  },
  {
    id: 'teal',
    label: '松石碧绿',
    light: '#0d9488',
    lightHover: '#14b8a6',
    lightPressed: '#0f766e',
    lightSoft: 'rgba(13, 148, 136, 0.13)',
    lightBorder: 'rgba(13, 148, 136, 0.32)',
    dark: '#2dd4bf',
    darkHover: '#5eead4',
    darkPressed: '#14b8a6',
    darkSoft: 'rgba(45, 212, 191, 0.18)',
    darkBorder: 'rgba(45, 212, 191, 0.38)',
  },
  {
    id: 'amber',
    label: '琥珀暖金',
    light: '#d97706',
    lightHover: '#f59e0b',
    lightPressed: '#b45309',
    lightSoft: 'rgba(217, 119, 6, 0.14)',
    lightBorder: 'rgba(217, 119, 6, 0.34)',
    dark: '#fbbf24',
    darkHover: '#fcd34d',
    darkPressed: '#f59e0b',
    darkSoft: 'rgba(251, 191, 36, 0.18)',
    darkBorder: 'rgba(251, 191, 36, 0.38)',
  },
  {
    id: 'violet',
    label: '星云暮紫',
    light: '#7c3aed',
    lightHover: '#8b5cf6',
    lightPressed: '#6d28d9',
    lightSoft: 'rgba(124, 58, 237, 0.14)',
    lightBorder: 'rgba(124, 58, 237, 0.34)',
    dark: '#a78bfa',
    darkHover: '#c4b5fd',
    darkPressed: '#8b5cf6',
    darkSoft: 'rgba(167, 139, 250, 0.18)',
    darkBorder: 'rgba(167, 139, 250, 0.38)',
  },
]

const accentId = ref('indigo')

export function getAccentPreset(id: string): AccentPreset {
  return ACCENT_PRESETS.find((p) => p.id === id) ?? ACCENT_PRESETS[0]
}

export function applyAccentCssVars(id: string, isDark: boolean) {
  // 若当前启用了主题插件，优先由主题插件的 CSS 变量接管，不写入行内样式覆盖
  if (document.documentElement.hasAttribute('data-plugin-theme')) {
    clearAccentInlineVars()
    return
  }
  const preset = getAccentPreset(id)
  const root = document.documentElement
  root.style.setProperty('--accent', isDark ? preset.dark : preset.light)
  root.style.setProperty('--accent-soft', isDark ? preset.darkSoft : preset.lightSoft)
  root.style.setProperty('--accent-border', isDark ? preset.darkBorder : preset.lightBorder)
}

export function clearAccentInlineVars() {
  const root = document.documentElement
  root.style.removeProperty('--accent')
  root.style.removeProperty('--accent-soft')
  root.style.removeProperty('--accent-border')
}

export function reapplyCurrentAccent(isDark: boolean) {
  applyAccentCssVars(accentId.value, isDark)
}

export function useAccent() {
  const currentAccent = computed(() => getAccentPreset(accentId.value))
  function setAccentColor(id: string, isDark: boolean) {
    accentId.value = getAccentPreset(id).id
    applyAccentCssVars(accentId.value, isDark)
  }
  return {
    accentId,
    currentAccent,
    setAccentColor,
    presets: ACCENT_PRESETS,
  }
}
