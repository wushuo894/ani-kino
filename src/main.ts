import { createApp } from 'vue'
import App from './App.vue'
import './styles/theme.css'

// 全局禁用浏览器原生右键菜单，但保留输入框与显式可选文字区域的复制/粘贴菜单
document.addEventListener('contextmenu', (e) => {
  const target = e.target as HTMLElement | null
  if (target?.closest('input, textarea, [contenteditable="true"]')) {
    return
  }
  if (target?.closest('.selectable-text') && window.getSelection()?.toString()) {
    return
  }
  e.preventDefault()
})

// 屏蔽 WebView 网页缩放与页面刷新快捷键
window.addEventListener(
  'keydown',
  (e) => {
    const mod = e.metaKey || e.ctrlKey
    const key = e.key
    const lowerKey = key.toLowerCase()
    const code = e.code

    // 1. 禁止页面刷新（F5、Cmd/Ctrl + R、Cmd/Ctrl + Shift + R）
    if (key === 'F5' || code === 'F5' || (mod && !e.altKey && (lowerKey === 'r' || code === 'KeyR'))) {
      e.preventDefault()
      return
    }

    // 2. 禁止网页缩放（Cmd/Ctrl + +/-/0，含小键盘）
    if (
      mod &&
      !e.altKey &&
      (key === '+' ||
        key === '=' ||
        key === '-' ||
        key === '_' ||
        key === '0' ||
        code === 'Equal' ||
        code === 'Minus' ||
        code === 'Digit0' ||
        code === 'NumpadAdd' ||
        code === 'NumpadSubtract' ||
        code === 'Numpad0')
    ) {
      e.preventDefault()
    }
  },
  { capture: true },
)

window.addEventListener(
  'wheel',
  (e) => {
    if (e.ctrlKey || e.metaKey) {
      e.preventDefault()
    }
  },
  { passive: false, capture: true },
)

for (const evt of ['gesturestart', 'gesturechange', 'gestureend'] as const) {
  window.addEventListener(
    evt,
    (e) => {
      e.preventDefault()
    },
    { passive: false },
  )
}

createApp(App).mount('#app')
