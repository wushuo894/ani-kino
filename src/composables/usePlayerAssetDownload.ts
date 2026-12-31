import { onBeforeUnmount, ref } from 'vue'
import { App, type PlayerRuntimeStatus } from '../mygo'

type PlayerAssetDownloadKind = 'full' | 'av' | 'av-libass'

interface UsePlayerAssetDownloadOptions {
  /** 轮询间隔（毫秒），默认 400ms。 */
  intervalMs?: number
  /** 每次轮询拿到最新状态快照时回调。 */
  onStatus?: (status: PlayerRuntimeStatus) => void
  /** 下载自然结束（成功或失败）时回调。 */
  onFinish?: (status: PlayerRuntimeStatus) => void
}

/**
 * 统一管理播放器运行组件（libmpv / FFmpeg / libass / 着色器 / 兜底字体）的下载触发、轮询与取消。
 */
export function usePlayerAssetDownload(options: UsePlayerAssetDownloadOptions = {}) {
  const intervalMs = options.intervalMs ?? 400
  const downloading = ref(false)
  const stage = ref('')
  const progress = ref(0)
  const error = ref('')
  let pollTimer: ReturnType<typeof setTimeout> | undefined
  let generation = 0
  let disposed = false
  let cancelling = false

  /** 停止定时器并使已经发出的状态查询和启动请求失效。 */
  function stopPoll() {
    generation++
    clearTimeout(pollTimer)
    pollTimer = undefined
  }

  /** 等上一轮返回后才安排下一轮，避免慢请求导致状态回退或重复完成。 */
  function startPoll() {
    stopPoll()
    const current = generation
    const poll = async () => {
      if (current !== generation) return
      try {
        const st = await App.getPlayerStatus()
        if (current !== generation) return
        stage.value = st.downloadStage || stage.value
        progress.value = st.downloadProgress ?? progress.value
        options.onStatus?.(st)
        if (current !== generation || st.downloading) return
        stopPoll()
        downloading.value = false
        error.value = st.downloadError || ''
        options.onFinish?.(st)
      } catch {
        // 单轮查询失败后继续轮询，取消或卸载后不再重试。
      } finally {
        if (current === generation) pollTimer = setTimeout(poll, intervalMs)
      }
    }
    pollTimer = setTimeout(poll, intervalMs)
  }

  /** 接管后台已在进行中的下载任务（例如打开弹窗时后台已有下载）。 */
  function attachOngoing(st: PlayerRuntimeStatus) {
    if (disposed || cancelling || !st.downloading) return
    downloading.value = true
    error.value = ''
    stage.value = st.downloadStage || '正在下载播放组件...'
    progress.value = st.downloadProgress || 0
    startPoll()
  }

  /** 启动请求返回时只接管当前任务，防止取消后重新开始轮询。 */
  async function start(kind: PlayerAssetDownloadKind, initialStage?: string): Promise<boolean> {
    if (disposed || cancelling || downloading.value) return false
    stopPoll()
    const current = generation
    downloading.value = true
    error.value = ''
    progress.value = 2
    stage.value = initialStage || '正在准备下载播放组件...'

    try {
      if (kind === 'av-libass') {
        await App.downloadPlayerAVLibass()
      } else if (kind === 'av') {
        await App.downloadPlayerAVAssets()
      } else {
        await App.downloadPlayerAssets()
      }
      if (current !== generation) return false
      startPoll()
      return true
    } catch (err: any) {
      if (current !== generation) return false
      downloading.value = false
      error.value = err?.message || '启动组件下载失败'
      return false
    }
  }

  /** 取消确认前阻止再次启动，避免后台取消命中下一次下载。 */
  async function cancel() {
    if (disposed || cancelling) return
    cancelling = true
    stopPoll()
    downloading.value = false
    stage.value = ''
    progress.value = 0
    try {
      await App.cancelPlayerDownload()
    } catch {
      // 忽略取消异常
    } finally {
      cancelling = false
    }
  }

  onBeforeUnmount(() => {
    disposed = true
    stopPoll()
  })

  return {
    downloading,
    stage,
    progress,
    error,
    start,
    attachOngoing,
    cancel,
    stopPoll,
  }
}
