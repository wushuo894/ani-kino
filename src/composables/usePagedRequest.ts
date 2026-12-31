import { onBeforeUnmount, ref } from 'vue'

// 共用分页加载状态。切换目录或筛选条件后，只允许最新请求更新页面。
export function usePagedRequest() {
  const loading = ref(false)
  const loadErr = ref('')
  let sequence = 0
  let controller: AbortController | undefined

  /** 取消上一次后端请求，保留序号校验以兼容已返回的结果。 */
  async function load<T>(request: (signal: AbortSignal) => Promise<T>, apply: (result: T) => void, fallback: string) {
    const current = ++sequence
    controller?.abort()
    controller = new AbortController()
    loading.value = true
    loadErr.value = ''
    try {
      const result = await request(controller.signal)
      if (current === sequence) apply(result)
    } catch (error) {
      if (current === sequence) {
        const message = (error as { message?: unknown } | null)?.message
        loadErr.value = typeof message === 'string' && message ? message : fallback
      }
    } finally {
      if (current === sequence) {
        controller = undefined
        loading.value = false
      }
    }
  }

  // 返回上一级时，丢弃仍在等待的分页结果。
  function invalidate() {
    sequence++
    controller?.abort()
    controller = undefined
    loading.value = false
    loadErr.value = ''
  }

  onBeforeUnmount(invalidate)
  return { loading, loadErr, load, invalidate }
}
