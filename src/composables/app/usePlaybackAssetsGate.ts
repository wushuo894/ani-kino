import { ref, type Ref } from 'vue'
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

  async function ensureReady(
    title: string,
    onReady: () => void | Promise<void>,
  ): Promise<boolean> {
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

  function handleShowChange(visible: boolean) {
    showModal.value = visible
    if (!visible) {
      pendingPlayAction = null
      targetTitle.value = ''
    }
  }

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
    handleShowChange,
    handleReady,
  }
}
