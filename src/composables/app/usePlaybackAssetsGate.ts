import { ref, watch, type Ref } from 'vue'
import { App as Backend, type PlayerRuntimeStatus } from '../../mygo'
import { arePlayerAssetsComplete } from '../../utils/playerAssets'

/**
 * 统一管理进入播放器前的组件完整性校验：
 * 缺少当前首选内核必需组件时，拦截进入播放器并弹出补全弹窗；补全完成后自动执行挂起的播放动作。
 */
export function usePlaybackAssetsGate(playerStatus: Ref<PlayerRuntimeStatus | null>) {
  const showModal = ref(false)
  const targetTitle = ref('')
  let pendingPlayAction: (() => void | Promise<void>) | null = null

  // 启动和设置页都能提供新快照。只短暂复用已就绪的组件，缺失和下载中始终重新探测。
  let checkedAt = 0
  watch(playerStatus, (status) => {
    checkedAt = status && !status.downloading && arePlayerAssetsComplete(status) ? Date.now() : 0
  }, { immediate: true, flush: 'sync' })

  // 保存内核或路径配置后，下一次起播必须按新设置检查组件。
  function invalidateAssets() {
    checkedAt = 0
  }

  // 已就绪的快照可直接进入播放器，未就绪时保留原来的补全流程。
  async function ensureReady(
    title: string,
    onReady: () => void | Promise<void>,
  ): Promise<boolean> {
    if (checkedAt && Date.now() - checkedAt < 30_000 && arePlayerAssetsComplete(playerStatus.value)) return true
    try {
      const st = await Backend.getPlayerStatus()
      playerStatus.value = st
      if (arePlayerAssetsComplete(st)) {
        return true
      }
    } catch {
      if (arePlayerAssetsComplete(playerStatus.value)) {
        return true
      }
    }
    pendingPlayAction = onReady
    targetTitle.value = title
    showModal.value = true
    return false
  }

  // 手动关闭安装窗口后取消上次挂起的起播动作。
  function handleShowChange(visible: boolean) {
    showModal.value = visible
    if (!visible) {
      pendingPlayAction = null
      targetTitle.value = ''
    }
  }

  // 组件补全后仅恢复最后一次请求。
  function handleReady(st: PlayerRuntimeStatus) {
    playerStatus.value = st
    const action = pendingPlayAction
    pendingPlayAction = null
    targetTitle.value = ''
    if (action) {
      void action()
    }
  }

  return {
    showModal,
    targetTitle,
    ensureReady,
    invalidateAssets,
    handleShowChange,
    handleReady,
  }
}
