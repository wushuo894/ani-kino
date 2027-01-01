import { onMounted } from 'vue'
import { useEventListener } from '@vueuse/core'
import { isMyGo } from 'mygo-runtime'

const editable = 'input, textarea, select, [contenteditable]:not([contenteditable="false"]), [role="combobox"]'
const overlays = [
  'dialog[open]', '[role="dialog"]', '[role="menu"]', '[role="listbox"]', '[aria-modal="true"]',
  '.n-modal-mask', '.n-dropdown-menu', '.n-base-select-menu', '.rounded-popover',
  '.filter-popover', '.quality-popover', '.episode-drawer', '.context-menu',
].join(',')

// 同时检查焦点和指针位置，忽略由 v-show 保留的隐藏弹层。
function navigationBlocked(target: EventTarget | null) {
  if (document.activeElement?.closest(editable) || (target instanceof Element && target.closest(editable))) return true
  return Array.from(document.querySelectorAll(overlays)).some(el =>
    el.getClientRects().length > 0 && getComputedStyle(el).visibility !== 'hidden')
}

// 各平台可能把同一次侧键操作同时报告为鼠标、浏览器按键和历史跳转。
export function useSideNavigation(back: () => void, forward: () => void) {
  let last: { direction: number; channel: string; time: number } | undefined

  // 只合并不同通道的重复通知，连续按同一侧键仍可逐级导航。
  function navigate(direction: number, channel: string, target: EventTarget | null) {
    const time = performance.now()
    if (last?.direction === direction && last.channel !== channel && time - last.time < 250) return
    last = { direction, channel, time }
    if (navigationBlocked(target)) return
    if (direction < 0) back()
    else forward()
  }

  // 按下时先于焦点变化和菜单的外部点击处理判断是否允许导航。
  function handleMouse(event: MouseEvent) {
    if (event.button !== 3 && event.button !== 4) return
    event.preventDefault()
    event.stopPropagation()
    if (event.type === 'mousedown') navigate(event.button === 3 ? -1 : 1, 'mouse', event.target)
  }

  useEventListener(window, 'mousedown', handleMouse, true)
  useEventListener(window, 'mouseup', handleMouse, true)
  useEventListener(window, 'auxclick', handleMouse, true)
  useEventListener(window, 'keydown', event => {
    if (event.key !== 'BrowserBack' && event.key !== 'BrowserForward') return
    event.preventDefault()
    event.stopPropagation()
    if (!event.repeat) navigate(event.key === 'BrowserBack' ? -1 : 1, 'key', event.target)
  }, true)

  // 部分桌面 WebView 只执行原生前进/后退。用同文档的相邻历史项接收方向，
  // 每次回到中间项，实际页面状态只留在应用内，避免把媒体数据写进浏览器历史。
  if (!isMyGo()) return
  useEventListener(window, 'popstate', event => {
    const direction = event.state?.aniKinoDirection
    if (direction !== -1 && direction !== 1) return
    history.go(-direction)
    navigate(direction, 'history', document.elementFromPoint(pointerX, pointerY))
  })
  let pointerX = -1
  let pointerY = -1
  // 原生历史事件没有鼠标目标，保留最后的指针坐标用于输入框保护。
  useEventListener(window, 'pointermove', event => {
    pointerX = event.clientX
    pointerY = event.clientY
  })
  onMounted(() => {
    if (history.state?.aniKinoDirection === 0) return
    history.replaceState({ aniKinoDirection: -1 }, '')
    history.pushState({ aniKinoDirection: 0 }, '')
    history.pushState({ aniKinoDirection: 1 }, '')
    history.back()
  })
}
