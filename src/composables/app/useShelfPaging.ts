import { computed, onBeforeUnmount, ref, shallowReactive, shallowRef, watch, type Ref } from 'vue'
import { watchDebounced } from '@vueuse/core'
import type { ShelfSubTab } from '../../components/layout/TopNavBar.vue'
import { App as Backend, type MediaItem, type MediaShelf, type MediaShelfPage, type MediaSource } from '../../mygo'
import { trackFirstBatch } from '../../utils/loadTiming'
import { isIndexedSourceType } from '../../utils/sourceTypes'
import { SHELF_PAGE_SIZE, shelfPageStart, supportsNativeTitleIndex, supportsShelfFilters, supportsShelfPaging, type ShelfPageOrder, type ShelfRange } from '../../utils/shelfPaging'
import { formatLoadError, mediaRows, useMediaList } from './mediaList'

/** 管理媒体库视口、分页缓存、字母跳转及随机选片。 */
export function useShelfPaging({
  activeShelf, shelfSubTab, sources, activeDetail,
  actorFilter, searchKeyword, globalSearchActive, browsePageVisible,
  handleOpenDetail, clearDetailNavigation, notifyAppError,
}: {
  activeShelf: Ref<MediaShelf | null>
  shelfSubTab: Ref<ShelfSubTab>
  sources: Ref<MediaSource[]>
  activeDetail: Readonly<Ref<unknown>>
  actorFilter: Ref<string>
  searchKeyword: Ref<string>
  globalSearchActive: Readonly<Ref<boolean>>
  browsePageVisible: () => boolean
  handleOpenDetail: (sourceId: string, itemId: string, item: MediaItem) => void
  clearDetailNavigation: () => void
  notifyAppError: (message: string) => void
}) {
  const shelfItems = useMediaList()
  const shelfLoading = ref(false)
  const activeShelfOrder = ref<ShelfPageOrder>()
  const shelfTotal = ref<number>()
  const shelfTotalExact = ref(false)
  // Map 仅追踪分页的增删替换，单页海报保留顶层交互状态。
  const shelfPages = shallowRef(shallowReactive(new Map<number, MediaItem[]>()))
  const shelfTitlePrefixes = ref<string[]>([])
  const randomShelfCacheTTL = 60 * 1000
  const randomShelfBatches = new Map<string, { items: MediaItem[]; next: number; expiresAt: number }>()
  const randomShelfPendingRevision = ref<number>()
  const shelfTitleJump = ref<{ index: number }>()
  let shelfTitleOffsets = new Map<string, number>()
  let pendingShelfTitleOffsets = new Map<string, Promise<number>>()
  const shelfPageError = ref('')
  const shelfPageFailures = ref(new Map<number, string>())
  // 按媒体库请求代次隔离并发任务，滚动时只保留最新窗口的待取页。
  let shelfRange: ShelfRange = { start: 0, end: 0 }
  let shelfPendingPages = new Set<number>()
  let shelfJumpRevision = 0
  const loadedShelfItems = computed(() => [...shelfPages.value.values()].flat())
  const shelfRevision = ref(0)
  let shelfBrowseSession = 0
  let shelfBrowseAbort = new AbortController()

  // 关闭媒体库或切换来源时，中断旧窗口的索引、文件目录及远端页请求。
  watch([() => activeShelf.value?.sourceId, () => activeShelf.value?.id], () => {
    shelfRevision.value++
    shelfBrowseAbort.abort()
    shelfBrowseAbort = new AbortController()
    if (!activeShelf.value) {
      // 返回首页或锁定来源时立即释放页快照。
      shelfPages.value.clear()
      shelfItems.value = []
      randomShelfPendingRevision.value = undefined
    }
  }, { flush: 'sync' })

  let shelfQueryReady = false
  const activeShelfSourceType = computed(() => {
    const shelf = activeShelf.value
    return sources.value.find(source => source.id === shelf?.sourceId)?.type || shelf?.sourceType
  })
  const nativeShelfBrowser = computed(() => {
    const type = activeShelfSourceType.value || ''
    return isIndexedSourceType(type) || type === 'emby' || type === 'jellyfin' || type === 'plex'
  })
  const shelfCollectionsAvailable = computed(() => nativeShelfBrowser.value || Boolean(activeShelf.value?.nativeCollections))
  const shelfFoldersAvailable = computed(() => nativeShelfBrowser.value || Boolean(activeShelf.value?.nativeFolders))
  const shelfRecordsStart = ref(0)
  const shelfRecordsNext = ref(0)
  const shelfRecordMode = computed(() => {
    const subTab = shelfSubTab.value
    if (!activeShelf.value || (subTab !== 'favorites' && subTab !== 'continue') ||
        activeShelf.value.nativeFilters || supportsShelfFilters(activeShelfSourceType.value)) return ''
    return subTab
  })

  // 书架和请求序号同时匹配才写入结果，防止切库或切换排序时迟到的请求覆盖新页面。
  function isCurrentShelf(shelf: MediaShelf, revision: number) {
    return revision === shelfRevision.value && activeShelf.value?.sourceId === shelf.sourceId && activeShelf.value.id === shelf.id
  }

  // 为一次查询重置请求和索引状态；静默刷新保留视口，直到当前页返回。
  function resetShelfPaging(silent = false) {
    shelfBrowseAbort.abort()
    shelfBrowseAbort = new AbortController()
    shelfPendingPages = new Set()
    shelfJumpRevision++
    shelfTitleOffsets = new Map()
    pendingShelfTitleOffsets = new Map()
    shelfPageFailures.value = new Map()
    shelfPageError.value = ''
    if (silent) return
    shelfBrowseSession++
    shelfRange = { start: 0, end: 0 }
    shelfPages.value = shallowReactive(new Map<number, MediaItem[]>())
    shelfTitleJump.value = undefined
    shelfTotal.value = undefined
    shelfTotalExact.value = false
    shelfTitlePrefixes.value = []
  }

  // 有总数时直接使用服务端的绝对范围，缺少总数时只向后预留一页。
  function updateShelfTotal(page: MediaShelfPage) {
    const end = page.start + page.items.length
    if (page.total > 0) {
      shelfTotal.value = page.total
      shelfTotalExact.value = true
    } else if (page.nextStart > 0) {
      if (!shelfTotalExact.value) shelfTotal.value = Math.max(shelfTotal.value ?? 0, end + SHELF_PAGE_SIZE)
    } else if (page.items.length || !page.start) {
      shelfTotal.value = end
      shelfTotalExact.value = true
    } else if (!shelfTotalExact.value) {
      shelfTotal.value = Math.min(shelfTotal.value ?? page.start, page.start)
    }
  }

  // 以 50 条为一块缓存。服务端限制单次条数时先展示已收到的海报，再继续补齐。
  async function fetchShelfPage(shelf: MediaShelf, order: ShelfPageOrder, start: number, revision: number, reportFirst?: () => void) {
    const queryPage = Backend.queryShelfBrowsePage.with({ signal: shelfBrowseAbort.signal })
    const session = String(shelfBrowseSession)
    const first = await queryPage(shelf.sourceId, shelf.id, order.by, order.asc, start, order.filter, session)
    const items = [...(first.items ?? [])]
    let next = first.nextStart
    while (next > 0 && items.length < SHELF_PAGE_SIZE && isCurrentShelf(shelf, revision)) {
      if (next !== start + items.length || !items.length) throw new Error('服务端返回了无效的媒体库分页')
      cacheShelfPage(start, [...items])
      updateShelfTotal({ ...first, items, nextStart: next })
      reportFirst?.()
      const page = await queryPage(shelf.sourceId, shelf.id, order.by, order.asc, next, order.filter, session)
      if (!page.items?.length || page.nextStart === next) throw new Error('服务端未返回完整的媒体库分页')
      items.push(...page.items.slice(0, SHELF_PAGE_SIZE - items.length))
      next = page.nextStart
    }
    if (first.total && items.length < Math.max(0, Math.min(SHELF_PAGE_SIZE, first.total - start))) {
      throw new Error('服务端未返回完整的媒体库分页')
    }
    return { ...first, items, nextStart: next }
  }

  // 上游无法在普通媒体页筛选记录时，单独读取有界的收藏或续播页。
  async function loadShelfRecords(start = 0, silent = false) {
    const shelf = activeShelf.value
    const mode = shelfRecordMode.value
    if (!shelf || !mode) return
    const revision = ++shelfRevision.value
    activeShelfOrder.value = undefined
    shelfQueryReady = false
    // 自动同步当前续播页时保留旧列表与翻页按钮，等新的结果一起替换。
    resetShelfPaging(silent)
    if (!silent) {
      shelfItems.value = []
      shelfRecordsStart.value = start
      shelfRecordsNext.value = 0
    }
    shelfLoading.value = true
    try {
      const page = await Backend.listShelfPlaybackPage(shelf.sourceId, shelf.id, mode, searchKeyword.value.trim(), start)
      if (!isCurrentShelf(shelf, revision)) return
      shelfItems.value = page.items ?? []
      shelfRecordsNext.value = page.nextStart
    } catch (error) {
      if (isCurrentShelf(shelf, revision)) shelfPageError.value = formatLoadError(error)
    } finally {
      if (isCurrentShelf(shelf, revision)) shelfLoading.value = false
    }
  }

  watch(shelfRecordMode, mode => {
    if (mode) void loadShelfRecords()
  })
  watchDebounced(searchKeyword, () => {
    if (shelfRecordMode.value && !globalSearchActive.value) void loadShelfRecords()
  }, { debounce: 320 })

  // 首屏只读取一个数据块，完整列表模式继续使用原有缓存。
  async function reloadShelf(shelf: MediaShelf, silent = false) {
    if (shelfRecordMode.value) return loadShelfRecords(silent ? shelfRecordsStart.value : 0, silent)
    const revision = ++shelfRevision.value
    const order = activeShelfOrder.value
    const preservePosition = Boolean(silent && order && shelfTotal.value !== undefined)
    const start = preservePosition ? shelfPageStart(shelfRange.start) : 0
    resetShelfPaging(preservePosition)
    if (!preservePosition && !silent) shelfItems.value = []
    // 缺少分页接口时使用首页已有的预览，不启动整库请求。
    if (!order) {
      shelfItems.value = shelf.items ?? []
      shelfLoading.value = false
      return
    }

    shelfLoading.value = true
    const reportFirst = trackFirstBatch('shelf', () => isCurrentShelf(shelf, revision) && browsePageVisible())
    try {
      if (order.by === 'title' && supportsNativeTitleIndex(activeShelfSourceType.value) && !Object.keys(order.filter).length) {
        // 字母索引独立读取，不挡住首批海报。
        void Backend.listShelfTitlePrefixes(shelf.sourceId, shelf.id, order.asc).then(prefixes => {
          if (isCurrentShelf(shelf, revision)) shelfTitlePrefixes.value = prefixes ?? []
        }).catch(() => {})
      }
      const page = await fetchShelfPage(shelf, order, start, revision, reportFirst)
      if (!isCurrentShelf(shelf, revision)) return
      shelfPages.value = shallowReactive(new Map([[start, mediaRows(page.items)]]))
      shelfTitleJump.value = undefined
      updateShelfTotal(page)
      if (page.items.length) reportFirst()
    } catch (error) {
      if (isCurrentShelf(shelf, revision)) {
        if (shelfPages.value.has(start)) {
          shelfPageFailures.value.set(start, formatLoadError(error))
        } else {
          if (!silent) shelfItems.value = shelf.items || []
          shelfPageError.value = formatLoadError(error)
        }
      }
    } finally {
      if (isCurrentShelf(shelf, revision)) {
        shelfLoading.value = false
        loadShelfRange(shelfRange)
      }
    }
  }

  // 鼠标悬停和点击共用定位请求，成功的绝对位置可在同一排序下直接复用。
  function requestShelfTitleOffset(target: string) {
    const shelf = activeShelf.value
    const order = activeShelfOrder.value
    if (!shelf || order?.by !== 'title' || Object.keys(order.filter).length) return
    const cached = shelfTitleOffsets.get(target)
    if (cached !== undefined) return cached
    const pending = pendingShelfTitleOffsets
    const existing = pending.get(target)
    if (existing) return existing
    const revision = shelfRevision.value
    const request = Backend.getShelfTitleOffset(shelf.sourceId, shelf.id, target, order.asc).then(index => {
      if (isCurrentShelf(shelf, revision)) shelfTitleOffsets.set(target, index)
      return index
    }).finally(() => pending.delete(target))
    pending.set(target, request)
    return request
  }

  // 悬停只预取位置，海报仍只按当前滚动窗口加载。
  function prefetchShelfTitle(target: string) {
    const result = requestShelfTitleOffset(target)
    if (typeof result === 'object') void result.catch(() => {})
  }

  // 一拿到绝对位置就滚动，目标行的海报由正常分页补齐。
  async function jumpShelfTitle(target: string) {
    const revision = shelfRevision.value
    const jump = ++shelfJumpRevision
    try {
      const result = requestShelfTitleOffset(target)
      if (result === undefined) return
      const index = typeof result === 'number' ? result : await result
      if (revision !== shelfRevision.value || jump !== shelfJumpRevision) return
      shelfTitleJump.value = { index }
    } catch (error) {
      if (revision === shelfRevision.value && jump === shelfJumpRevision) notifyAppError(formatLoadError(error))
    }
  }

  // 保留最近的分页。远距离拖动无需让已浏览过的整库数据一直占用内存。
  function cacheShelfPage(start: number, items: MediaItem[]) {
    const pages = shelfPages.value
    pages.set(start, mediaRows(items))
    if (pages.size <= 16) return
    const center = (shelfRange.start + shelfRange.end) / 2
    let farthest = start
    for (const offset of pages.keys()) {
      if (Math.abs(offset - center) > Math.abs(farthest - center)) farthest = offset
    }
    pages.delete(farthest)
  }

  // 直接请求渲染窗口覆盖的块。快速拖动时，完成中的请求继续复用，待取块随窗口更新。
  function loadShelfRange(range: ShelfRange) {
    shelfRange = range
    const shelf = activeShelf.value
    const order = activeShelfOrder.value
    const total = shelfTotal.value
    if (!shelf || !order || !total || shelfLoading.value || range.end <= range.start) return
    const revision = shelfRevision.value
    const pending = shelfPendingPages
    const starts: number[] = []
    const end = Math.min(total, range.end)
    for (let start = shelfPageStart(range.start); start < end; start += SHELF_PAGE_SIZE) starts.push(start)
    const center = shelfPageStart((range.start + end - 1) / 2)
    starts.sort((a, b) => Math.abs(a - center) - Math.abs(b - center))
    for (const start of starts) {
      if (pending.size >= 3) break
      const size = shelfPages.value.get(start)?.length ?? 0
      if (pending.has(start) || size >= Math.min(SHELF_PAGE_SIZE, total - start) || shelfPageFailures.value.has(start)) continue
      pending.add(start)
      void fetchShelfPage(shelf, order, start, revision).then(page => {
        if (!isCurrentShelf(shelf, revision)) return
        updateShelfTotal(page)
        cacheShelfPage(start, page.items)
      }).catch(error => {
        if (isCurrentShelf(shelf, revision)) shelfPageFailures.value.set(start, formatLoadError(error))
      }).finally(() => {
        pending.delete(start)
        if (isCurrentShelf(shelf, revision)) loadShelfRange(shelfRange)
      })
    }
  }

  // 重试视口内失败的块，也支持在首屏读取失败后重新载入媒体库。
  function retryShelfPage(start?: number) {
    if (start !== undefined) {
      shelfPageFailures.value.delete(start)
      loadShelfRange(shelfRange)
    } else if (activeShelf.value) {
      void reloadShelf(activeShelf.value)
    }
  }

  // 同一媒体库和筛选复用随机批次，先走完整批次，再循环使用这批结果。
  async function pickFromRandomShelfBatch(shelf: MediaShelf, order: ShelfPageOrder, revision: number) {
    const key = JSON.stringify([shelf.sourceId, shelf.id, order.filter])
    let batch = randomShelfBatches.get(key)
    if (!batch || batch.expiresAt <= Date.now()) {
      const items = await Backend.listRandomShelfItems(shelf.sourceId, shelf.id, order.by, order.asc, order.filter, shelfTotalExact.value ? (shelfTotal.value ?? 0) : 0)
      if (!isCurrentShelf(shelf, revision)) return
      const unique = [...new Map((items ?? []).map(item => [item.id, item])).values()]
      const now = Date.now()
      for (const [cachedKey, cached] of randomShelfBatches) {
        if (cached.expiresAt <= now) randomShelfBatches.delete(cachedKey)
      }
      batch = { items: unique, next: 0, expiresAt: now + randomShelfCacheTTL }
      randomShelfBatches.set(key, batch)
    }
    if (!batch.items.length) return
    const item = batch.items[batch.next]
    batch.next = (batch.next + 1) % batch.items.length
    return item
  }

  // 同一视图内连续点击只发起一次选片，切换视图后丢弃迟到的结果。
  async function pickRandomShelfItem() {
    const shelf = activeShelf.value
    const order = activeShelfOrder.value
    if (!shelf || !order || shelfLoading.value) return
    const revision = shelfRevision.value
    if (randomShelfPendingRevision.value === revision) return
    randomShelfPendingRevision.value = revision
    const detail = activeDetail.value
    try {
      const item = await pickFromRandomShelfBatch(shelf, order, revision)
      if (item && activeDetail.value === detail && isCurrentShelf(shelf, revision)) handleOpenDetail(item.sourceId, item.id, item)
    } catch (error) {
      if (isCurrentShelf(shelf, revision)) notifyAppError(formatLoadError(error))
    } finally {
      if (randomShelfPendingRevision.value === revision) randomShelfPendingRevision.value = undefined
    }
  }

  // 子页面按当前排序和筛选决定使用服务端分页还是完整列表。
  function handleShelfQuery(sourceId: string, shelfId: string, order?: ShelfPageOrder) {
    const shelf = activeShelf.value
    if (!shelf || shelf.sourceId !== sourceId || shelf.id !== shelfId) return
    if (shelfQueryReady && JSON.stringify(order) === JSON.stringify(activeShelfOrder.value)) return
    shelfQueryReady = true
    activeShelfOrder.value = order
    void reloadShelf(shelf)
  }

  /** 打开媒体库并重置旧窗口的排序和翻页状态。 */
  async function handleOpenShelf(shelf: MediaShelf, forceRefresh = false, silent = false) {
    const sameShelf = isCurrentShelf(shelf, shelfRevision.value)
    if (!silent) clearDetailNavigation()
    if (sameShelf) {
      if (forceRefresh) await reloadShelf(shelf, silent)
      return
    }
    actorFilter.value = ''
    activeShelf.value = shelf
    shelfSubTab.value = 'all'
    shelfQueryReady = false
    activeShelfOrder.value = undefined
    shelfItems.value = []
    resetShelfPaging()
    shelfLoading.value = true
    if (!supportsShelfPaging(activeShelfSourceType.value, shelf.nativePaging)) {
      await reloadShelf(shelf, silent)
    }
  }

  const shelfRandomPending = computed(() => randomShelfPendingRevision.value === shelfRevision.value)

  /** 切换隐私状态时丢弃可能包含已隐藏来源的随机批次。 */
  function clearRandomShelfBatches() {
    randomShelfBatches.clear()
  }

  onBeforeUnmount(() => {
    shelfRevision.value++
    shelfBrowseAbort.abort()
  })

  return {
    shelfItems, shelfLoading, activeShelfOrder, shelfTotal,
    shelfTotalExact, shelfPages, shelfTitlePrefixes, shelfRandomPending,
    clearRandomShelfBatches, shelfTitleJump, shelfPageError, shelfPageFailures,
    loadedShelfItems, activeShelfSourceType, shelfCollectionsAvailable, shelfFoldersAvailable,
    shelfRecordsStart, shelfRecordsNext, shelfRecordMode, loadShelfRecords,
    reloadShelf, prefetchShelfTitle, jumpShelfTitle, loadShelfRange,
    retryShelfPage, pickRandomShelfItem, handleShelfQuery, handleOpenShelf,
  }
}
