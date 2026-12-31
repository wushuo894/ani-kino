import { ref } from 'vue'
import { version as bundledAppVersion } from '../../../mygo.json'
import { App as Backend, type AppUpdateStatus } from '../../mygo'

/** 管理更新弹窗与检查结果，忽略过期的后台检查。 */
export function useAppUpdates() {
  const showUpdateModal = ref(false)
  const updateStatus = ref<AppUpdateStatus>({
    state: 'idle',
    builtinEnabled: false,
    currentVersion: bundledAppVersion,
    latestVersion: '',
    releaseNotes: '',
    publishedAt: '',
    releaseUrl: 'https://github.com/wushuo894/ani-kino/releases/latest',
    downloaded: 0,
    total: 0,
    progressPct: 0,
    error: '',
  })

  let revision = 0
  /** 静默检查只在有更新时展示弹窗，手动检查保留错误提示。 */
  async function handleCheckUpdates(silent = false) {
    if (silent && showUpdateModal.value) return
    const current = ++revision
    if (!silent) {
      updateStatus.value = { ...updateStatus.value, state: 'checking', error: '' }
      showUpdateModal.value = true
    }
    try {
      const st = await Backend.checkForUpdates()
      if (revision !== current) return
      updateStatus.value = st
      if (silent && st.state === 'available') {
        showUpdateModal.value = true
      }
    } catch (err: any) {
      if (current === revision && !silent) {
        updateStatus.value = {
          ...updateStatus.value,
          state: 'error',
          error: err?.message || '检查更新失败',
        }
      }
    }
  }

  return {
    showUpdateModal, updateStatus, handleCheckUpdates,
  }
}
