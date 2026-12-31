import { computed, ref, type Ref } from 'vue'
import { App as Backend, type MediaSource, type PrivacyStatus } from '../../mygo'

/** 统一管理锁定状态和可见来源，具体页面清理由应用层协调。 */
export function usePrivacy({
  sources, applyPrivacyVisibilityChange, notifyAppInfo, notifyAppError,
}: {
  sources: Ref<MediaSource[]>
  applyPrivacyVisibilityChange: (status: PrivacyStatus) => Promise<void>
  notifyAppInfo: (message: string) => void
  notifyAppError: (message: string) => void
}) {
  const privacyStatus = ref<PrivacyStatus>({
    lockEnabled: false,
    unlocked: false,
    hiddenSourceCount: 0,
    biometricAvailable: false,
  })
  const privacyUnlockShow = ref(false)

  /** 读取后台隐私状态，短暂失败不改变当前锁定状态。 */
  async function refreshPrivacyStatus() {
    try {
      privacyStatus.value = await Backend.getPrivacyStatus()
    } catch {
      // 忽略初始化失败
    }
  }

  /** 等待隐私相关内容刷新后提示解锁。 */
  async function handlePrivacyUnlocked(status: PrivacyStatus) {
    await applyPrivacyVisibilityChange(status)
    notifyAppInfo?.('已解锁显示隐藏播放源')
  }

  /** 请求重新锁定并同步所有可见内容。 */
  async function handleLockPrivacy() {
    try {
      const status = await Backend.lockPrivacy()
      await applyPrivacyVisibilityChange(status)
      notifyAppInfo?.('已重新锁定隐藏播放源')
    } catch (err: any) {
      notifyAppError?.(err?.message || '锁定失败')
    }
  }

  /** 按当前锁定状态选择解锁或重新锁定。 */
  function handleOpenPrivacyUnlock() {
    if (privacyStatus.value.unlocked) {
      void handleLockPrivacy()
      return
    }
    if (privacyStatus.value.hiddenSourceCount <= 0) {
      notifyAppInfo?.('当前没有已隐藏的播放源')
      return
    }
    privacyUnlockShow.value = true
  }

  const detailSources = computed(() => sources.value.filter(source => privacyStatus.value.unlocked || !source.hidden))

  return {
    privacyStatus, privacyUnlockShow, refreshPrivacyStatus, handlePrivacyUnlocked,
    handleLockPrivacy, handleOpenPrivacyUnlock, detailSources,
  }
}
