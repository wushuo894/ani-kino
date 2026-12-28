import { computed, readonly, shallowRef } from 'vue'
import { App as Backend, events, type WindowFrameState } from '../mygo'

const frame = shallowRef<WindowFrameState>({
  revision: 0,
  maximized: false,
  fullscreen: false,
  webViewCorners: false,
})
export const windowFrame = readonly(frame)
export const windowMaximized = computed(() => frame.value.maximized)

// 同一份状态驱动窗口控制和圆角。忽略晚于新状态送达的旧事件或查询结果。
export function applyWindowFrame(value: WindowFrameState) {
  if (value.revision > frame.value.revision) frame.value = value
}

// 先订阅原生窗口事件，再读取初始状态，覆盖页面加载期间发生的状态变化。
export function startWindowFrameTracking() {
  let stopped = false
  const stop = events.windowFrameChanged.on(applyWindowFrame)
  void Backend.getWindowFrameState().then(value => {
    if (!stopped) applyWindowFrame(value)
  }).catch(() => {})
  return () => {
    stopped = true
    stop()
  }
}
