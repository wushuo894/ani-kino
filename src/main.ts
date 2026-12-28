import { createApp } from 'vue'
import App from './App.vue'
import './styles/theme.css'
import { installImageFallback } from './utils/imageFallback'

installImageFallback()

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

// 按需拦截 Ctrl/Cmd + 滚轮缩放：平时不注册非 passive wheel 监听，避免阻塞合成线程滚动
let zoomWheelBound = false
const preventZoomWheel = (e: WheelEvent) => {
  if (e.ctrlKey || e.metaKey) {
    e.preventDefault()
  }
}
const bindZoomWheel = () => {
  if (zoomWheelBound) return
  zoomWheelBound = true
  window.addEventListener('wheel', preventZoomWheel, { passive: false, capture: true })
}
const unbindZoomWheel = () => {
  if (!zoomWheelBound) return
  zoomWheelBound = false
  window.removeEventListener('wheel', preventZoomWheel, true)
}

window.addEventListener(
  'keydown',
  (e) => {
    if (e.ctrlKey || e.metaKey) {
      bindZoomWheel()
    }
  },
  { capture: true, passive: true },
)
window.addEventListener(
  'keyup',
  (e) => {
    if (!e.ctrlKey && !e.metaKey) {
      unbindZoomWheel()
    }
  },
  { capture: true, passive: true },
)
window.addEventListener('blur', unbindZoomWheel)

for (const evt of ['gesturestart', 'gesturechange', 'gestureend'] as const) {
  window.addEventListener(
    evt,
    (e) => {
      e.preventDefault()
    },
    { passive: false },
  )
}

// 主界面挂载后，让启动画面的底色、柔光和猫标一起淡出。
function dismissStartupScreen() {
  const startup = document.getElementById('app-startup')
  if (!startup) return

  if (typeof startup.animate !== 'function' || window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
    startup.remove()
    return
  }

  startup.classList.add('is-leaving')
  startup.setAttribute('aria-hidden', 'true')

  // 动画结束或取消时都清理启动节点。
  const animation = startup.animate([{ opacity: 1 }, { opacity: 0 }], { duration: 650, easing: 'ease-in-out', fill: 'forwards' })
  const removeStartup = () => startup.remove()
  void animation.finished.then(removeStartup, removeStartup)
}

createApp(App).mount('#app')
dismissStartupScreen()
