import { ref, watch } from 'vue'
import { App, type MediaItem, type MediaShelf } from '../mygo'

export function isRemoteServerType(srcType?: string): boolean {
  return srcType === 'emby' || srcType === 'jellyfin' || srcType === 'plex'
}

// 统一管理首页各播放源的远端管理员权限、离线下载能力与继续观看隐藏能力探测及会话缓存。
export function useSourceCapabilities(getShelves: () => MediaShelf[]) {
  const sourceAdminMap = ref<Record<string, boolean>>({})
  const sourceAdminPending = new Set<string>()
  const sourceDownloadMap = ref<Record<string, boolean>>({})
  const sourceDownloadPending = new Set<string>()
  const sourceHideResumeMap = ref<Record<string, boolean>>({})
  const sourceHideResumePending = new Set<string>()

  watch(getShelves, () => {
    sourceAdminMap.value = {}
    sourceDownloadMap.value = {}
    sourceHideResumeMap.value = {}
  })

  function ensureSourceAdminChecked(sourceId: string, srcType?: string) {
    if (!sourceId || !isRemoteServerType(srcType)) return
    if (sourceId in sourceAdminMap.value || sourceAdminPending.has(sourceId)) return
    const matchedShelf = getShelves().find((s) => s.sourceId === sourceId)
    if (matchedShelf) {
      sourceAdminMap.value = { ...sourceAdminMap.value, [sourceId]: Boolean(matchedShelf.canScan) }
      return
    }
    sourceAdminPending.add(sourceId)
    void App.checkSourceAdmin(sourceId)
      .then((ok) => {
        sourceAdminMap.value = { ...sourceAdminMap.value, [sourceId]: Boolean(ok) }
      })
      .catch(() => {})
      .finally(() => {
        sourceAdminPending.delete(sourceId)
      })
  }

  function ensureSourceHideResumeChecked(sourceId: string) {
    if (!sourceId) return
    if (sourceId in sourceHideResumeMap.value || sourceHideResumePending.has(sourceId)) return
    sourceHideResumePending.add(sourceId)
    void App.canHideFromContinueWatching(sourceId)
      .then((ok) => {
        sourceHideResumeMap.value = { ...sourceHideResumeMap.value, [sourceId]: Boolean(ok) }
      })
      .catch(() => {})
      .finally(() => {
        sourceHideResumePending.delete(sourceId)
      })
  }

  function ensureSourceDownloadChecked(sourceId: string, srcType?: string) {
    if (!sourceId || srcType === 'local') return
    if (sourceId in sourceDownloadMap.value || sourceDownloadPending.has(sourceId)) return
    sourceDownloadPending.add(sourceId)
    void App.canDownloadSource(sourceId)
      .then((ok) => {
        sourceDownloadMap.value = { ...sourceDownloadMap.value, [sourceId]: Boolean(ok) }
      })
      .catch(() => {})
      .finally(() => {
        sourceDownloadPending.delete(sourceId)
      })
  }

  function canDownloadItem(item: MediaItem): boolean {
    if (!item.sourceId || item.sourceType === 'local') return false
    if (item.sourceId in sourceDownloadMap.value) {
      return Boolean(sourceDownloadMap.value[item.sourceId])
    }
    // OpenList / WebDAV / SMB / NFS / ANI-RSS 无需向远端查账号权限，直接允许下载，避免首次右键菜单缺失下载项。
    switch (item.sourceType) {
      case 'openlist':
      case 'webdav':
      case 'smb':
      case 'nfs':
      case 'anirss':
        return true
      default:
        return false
    }
  }

  function isRemoteAdminForItem(item: MediaItem): boolean {
    if (!isRemoteServerType(item.sourceType)) return false
    const matchedShelf = getShelves().find((s) => s.sourceId === item.sourceId)
    if (matchedShelf) return Boolean(matchedShelf.canScan)
    return Boolean(sourceAdminMap.value[item.sourceId])
  }

  function canHideFromContinueWatching(item: MediaItem): boolean {
    if (!item.sourceId) return false
    if (item.sourceId in sourceHideResumeMap.value) {
      return Boolean(sourceHideResumeMap.value[item.sourceId])
    }
    switch (item.sourceType) {
      case 'emby':
      case 'plex':
      case 'local':
      case 'webdav':
      case 'openlist':
      case 'smb':
      case 'nfs':
      case 'anirss':
        return true
      default:
        return false
    }
  }

  function canScanItem(item: MediaItem): boolean {
    if (
      item.sourceType === 'local' ||
      item.sourceType === 'webdav' ||
      item.sourceType === 'openlist' ||
      item.sourceType === 'smb' ||
      item.sourceType === 'nfs' ||
      item.sourceType === 'anirss'
    ) {
      return true
    }
    return isRemoteAdminForItem(item)
  }

  return {
    sourceAdminMap,
    sourceDownloadMap,
    sourceHideResumeMap,
    ensureSourceAdminChecked,
    ensureSourceHideResumeChecked,
    ensureSourceDownloadChecked,
    canDownloadItem,
    isRemoteAdminForItem,
    canHideFromContinueWatching,
    canScanItem,
  }
}
