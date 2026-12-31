import { computed } from 'vue'

/** 首次打开时才挂载异步弹窗，后续保留实例以完成关闭动画并沿用原有监听逻辑。 */
export function useLazyMount(visible: () => boolean) {
  return computed<boolean>(mounted => mounted || visible())
}
