import { computed, ref, watch } from 'vue'
import { createGlobalState, StorageSerializers, useStorage } from '@vueuse/core'
import { App, type PluginStoreCatalog } from '../mygo'
import {
  isPluginUpdatable,
  nextPluginCheckAt,
  PLUGIN_CHECK_RETRY_DELAY,
  PLUGIN_CHECK_STARTUP_DELAY,
  PLUGIN_UPDATE_TTL,
} from '../utils/pluginUpdatePolicy'

interface PluginStoreSnapshot {
  catalog: PluginStoreCatalog
  checkedAt: number
}

// 首页和设置共享商店缓存及唯一的网络请求。
export const usePluginStoreUpdates = createGlobalState(() => {
  const snapshot = useStorage<PluginStoreSnapshot | null>('anikino:plugin-store:snapshot:v1', null, undefined, {
    serializer: StorageSerializers.object,
  })
  const now = ref(Date.now())
  const localStatusReady = ref(false)
  const loading = ref(false)
  let request: Promise<PluginStoreCatalog> | undefined
  let installedRevision = 0

  const catalog = computed(() => snapshot.value?.catalog ?? null)
  const checkedAt = computed(() => snapshot.value?.checkedAt ?? 0)
  const validUntil = computed(() => checkedAt.value ? checkedAt.value + PLUGIN_UPDATE_TTL : 0)
  const updateCount = computed(() => localStatusReady.value && now.value < validUntil.value
    ? catalog.value?.plugins?.filter(isPluginUpdatable).length ?? 0
    : 0)

  // 手动刷新跳过缓存；有查询已在进行时共用结果。
  function refresh(force = false): Promise<PluginStoreCatalog> {
    now.value = Date.now()
    if (request) return request
    if (!force && catalog.value && localStatusReady.value && now.value < validUntil.value) {
      return Promise.resolve(catalog.value)
    }

    const initialRevision = installedRevision
    loading.value = true
    request = App.fetchPluginStore().then(async (result) => {
      const completedAt = Date.now()
      let appliedRevision = initialRevision
      // 下载索引期间发生了本地安装或卸载时，以当前安装状态为准。
      while (appliedRevision !== installedRevision) {
        appliedRevision = installedRevision
        result = await App.refreshPluginStoreStatus(result)
      }
      snapshot.value = { catalog: result, checkedAt: completedAt }
      localStatusReady.value = true
      return result
    }).finally(() => {
      now.value = Date.now()
      loading.value = false
      request = undefined
    })
    return request
  }

  // 插件状态变化时只重算本地标记，成功索引的有效期维持原来的时间。
  async function reconcileInstalled() {
    const revision = ++installedRevision
    const saved = snapshot.value
    now.value = Date.now()
    if (!saved) return
    try {
      const updated = await App.refreshPluginStoreStatus(saved.catalog)
      if (revision !== installedRevision || snapshot.value !== saved) return
      snapshot.value = { ...saved, catalog: updated }
      localStatusReady.value = true
    } catch {
      if (revision === installedRevision && snapshot.value === saved) localStatusReady.value = false
    }
  }

  // 仅由应用根组件启动。休眠恢复或切回前台时重新计算到期时间。
  function startAutomaticChecks() {
    const startupAt = Date.now() + PLUGIN_CHECK_STARTUP_DELAY
    let retryAt = 0
    let timer: ReturnType<typeof setTimeout> | undefined
    let checking = false
    let stopped = false

    function schedule() {
      clearTimeout(timer)
      now.value = Date.now()
      if (stopped || document.visibilityState === 'hidden') return
      const due = nextPluginCheckAt(startupAt, localStatusReady.value ? checkedAt.value : 0, retryAt)
      const expiry = validUntil.value > now.value ? validUntil.value : Infinity
      // 查询期间也要让过期徽标及时消失。
      const at = Math.min(checking ? Infinity : due, expiry)
      if (!Number.isFinite(at)) return
      timer = setTimeout(() => {
        if (stopped || document.visibilityState === 'hidden') return
        now.value = Date.now()
        if (checking || now.value < due) {
          schedule()
          return
        }
        checking = true
        void refresh().then(() => { retryAt = 0 }, () => {
          retryAt = Date.now() + PLUGIN_CHECK_RETRY_DELAY
        }).finally(() => {
          checking = false
          schedule()
        })
        schedule()
      }, Math.max(0, at - now.value))
    }

    const stopWatch = watch([checkedAt, localStatusReady], schedule)
    document.addEventListener('visibilitychange', schedule)
    window.addEventListener('focus', schedule)
    if (validUntil.value > now.value) void reconcileInstalled()
    schedule()

    return () => {
      stopped = true
      clearTimeout(timer)
      stopWatch()
      document.removeEventListener('visibilitychange', schedule)
      window.removeEventListener('focus', schedule)
    }
  }

  return { catalog, loading, updateCount, refresh, reconcileInstalled, startAutomaticChecks }
})
