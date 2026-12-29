import { onBeforeUnmount, ref } from 'vue'
import { App, type PlayerRuntimeStatus } from '../mygo'

export type PlayerAssetDownloadKind = 'full' | 'av' | 'av-libass'

export interface UsePlayerAssetDownloadOptions {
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
  let pollTimer: ReturnType<typeof setInterval> | null = null

  function stopPoll() {
    if (pollTimer) {
      clearInterval(pollTimer)
      pollTimer = null
    }
  }

  function startPoll() {
    stopPoll()
    pollTimer = setInterval(async () => {
      try {
        const st = await App.getPlayerStatus()
        options.onStatus?.(st)
        stage.value = st.downloadStage || stage.value
        progress.value = st.downloadProgress || progress.value
        if (!st.downloading) {
          stopPoll()
          downloading.value = false
          if (st.downloadError) {
            error.value = st.downloadError
          }
          options.onFinish?.(st)
        }
      } catch {
        // 忽略单次轮询抖动
      }
    }, intervalMs)
  }

  /** 接管后台已在进行中的下载任务（例如打开弹窗时后台已有下载）。 */
  function attachOngoing(st: PlayerRuntimeStatus) {
    if (!st.downloading) return
    downloading.value = true
    error.value = ''
    stage.value = st.downloadStage || '正在下载播放组件...'
    progress.value = st.downloadProgress || 0
    startPoll()
  }

  async function start(kind: PlayerAssetDownloadKind, initialStage?: string): Promise<boolean> {
    if (downloading.value) return false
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
      startPoll()
      return true
    } catch (err: any) {
      downloading.value = false
      error.value = err?.message || '启动组件下载失败'
      return false
    }
  }

  async function cancel() {
    stopPoll()
    downloading.value = false
    stage.value = ''
    progress.value = 0
    try {
      await App.cancelPlayerDownload()
    } catch {
      // 忽略取消异常
    }
  }

  onBeforeUnmount(() => {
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
