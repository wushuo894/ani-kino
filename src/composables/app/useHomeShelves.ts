import { onBeforeUnmount, ref, shallowRef, watch, type Ref } from 'vue'
import { useEventListener } from '@vueuse/core'
import type { NavTab } from '../../components/layout/TopNavBar.vue'
import { App as Backend, events, type ContinueWatchingItem, type HomeShelfSourceResult,
  type MediaItem, type MediaShelf, type MediaSource, type PrivacyStatus, type ScheduleDay } from '../../mygo'
import { updateHomeSourceShelves, writeHomeShelfCatalog } from '../../utils/homeShelves'
import { remapStreamImageURL, streamBaseURL } from '../../utils/imageURL'
import { trackFirstBatch } from '../../utils/loadTiming'
import { mediaKey, useMediaList } from './mediaList'

/** 管理首屏快照、逐源刷新、失败重试和续播进度。 */
export function useHomeShelves({
  activeSourceId, activeTab, browsePageVisible, activeShelf,
  sources, detailSources, privacyStatus, continueVisibilityKey,
  continueHiddenShelves, uiPrefs, loadBrowseFavorites,
}: {
  activeSourceId: Ref<string>
  activeTab: Ref<NavTab>
  browsePageVisible: () => boolean
  activeShelf: Ref<MediaShelf | null>
  sources: Ref<MediaSource[]>
  detailSources: Readonly<Ref<MediaSource[]>>
  privacyStatus: Ref<PrivacyStatus>
  continueVisibilityKey: Readonly<Ref<string>>
  continueHiddenShelves: Ref<Set<string>>
  uiPrefs: Readonly<Ref<{ homeShowHero: boolean }>>
  loadBrowseFavorites: () => Promise<void>
}) {
  const items = useMediaList()
  const continueWatching = ref<ContinueWatchingItem[]>([])
  const homeContinueCandidates = shallowRef<ContinueWatchingItem[]>([])
  const homeShelves = ref<MediaShelf[]>([])
  const homeShelfFailures = ref(new Set<string>())
  const homeShelfPending = ref(new Set<string>())
  const aniRSSHomeHero = useMediaList()
  const animeSchedule = shallowRef<ScheduleDay[]>([])
  // 初始置为加载中，避免读缓存前闪现「添加播放源」空态页。
  const loadingItems = ref(true)
  const loadError = ref('')

  const HOME_CACHE_PREFIX = 'anikino:home-cache:v1:'
  const LAST_BOOT_KEY = 'anikino:last-boot:v1'

  interface LastBootHints {
    streamBaseURL: string
    sourceId: string
    startTab: NavTab
  }

  /** 校验启动提示后恢复上次浏览范围。 */
  function readLastBootHints(): LastBootHints | null {
    try {
      const raw = localStorage.getItem(LAST_BOOT_KEY)
      if (!raw) return null
      const parsed = JSON.parse(raw) as Partial<LastBootHints>
      return {
        streamBaseURL: typeof parsed.streamBaseURL === 'string' ? parsed.streamBaseURL : '',
        sourceId: typeof parsed.sourceId === 'string' ? parsed.sourceId : '',
        startTab:
          parsed.startTab === 'home' ||
          parsed.startTab === 'library' ||
          parsed.startTab === 'history' ||
          parsed.startTab === 'favorites'
            ? parsed.startTab
            : 'home',
      }
    } catch {
      return null
    }
  }

  /** 保存启动范围，不缓存凭据。 */
  function writeLastBootHints(hints: LastBootHints) {
    try {
      localStorage.setItem(LAST_BOOT_KEY, JSON.stringify(hints))
    } catch {
      // 忽略存储异常
    }
  }

  interface HomeCacheSnapshot {
    items: MediaItem[]
    continueWatching: ContinueWatchingItem[]
    continueCandidates?: ContinueWatchingItem[]
    continueVisibilityKey?: string
    homeShelves: MediaShelf[]
    aniRSSHomeHero?: MediaItem[]
    animeSchedule?: ScheduleDay[]
  }

  // 只要有任一首页分区可展示，就能复用快照或保持当前内容。
  function hasHomeContent(snapshot: Partial<HomeCacheSnapshot>): boolean {
    return Boolean(snapshot.items?.length || snapshot.homeShelves?.length || snapshot.continueWatching?.length ||
      snapshot.aniRSSHomeHero?.length || snapshot.animeSchedule?.some(day => day.items?.length))
  }

  /** 判断已有内容能否覆盖首次加载。 */
  function hasCurrentHomeContent(): boolean {
    return hasHomeContent({
      items: items.value, homeShelves: homeShelves.value, continueWatching: continueWatching.value,
      aniRSSHomeHero: aniRSSHomeHero.value, animeSchedule: animeSchedule.value,
    })
  }

  /** 将缓存中的图片地址切换至当前流端口。 */
  function remapMediaItem(it: MediaItem, base: string): MediaItem {
    if (!base) return it
    return {
      ...it,
      posterUrl: remapStreamImageURL(it.posterUrl, base),
      backdropUrl: remapStreamImageURL(it.backdropUrl, base),
      logoUrl: remapStreamImageURL(it.logoUrl, base),
    }
  }

  /** 读取指定来源的可用快照。 */
  function readHomeCache(sourceId: string): HomeCacheSnapshot | null {
    try {
      const raw = localStorage.getItem(HOME_CACHE_PREFIX + (sourceId || 'all'))
      if (!raw) return null
      const parsed = JSON.parse(raw) as HomeCacheSnapshot
      if (!parsed || !hasHomeContent(parsed)) return null
      const base = streamBaseURL.value
      // 媒体库显隐配置一致时才复用已筛选的续播候选。
      const remapContinue = (records: ContinueWatchingItem[] = []) =>
        continueVisibilityKey.value === (parsed.continueVisibilityKey ?? '') ? records.map(cw => ({
          ...cw,
          item: remapMediaItem(cw.item, base),
        })) : []
      return {
        items: (parsed.items || []).map((it) => remapMediaItem(it, base)),
        aniRSSHomeHero: (parsed.aniRSSHomeHero || []).map(it => remapMediaItem(it, base)),
        continueWatching: remapContinue(parsed.continueWatching),
        continueCandidates: remapContinue(parsed.continueCandidates ?? parsed.continueWatching),
        homeShelves: (parsed.homeShelves || []).map((sh) => ({
          ...sh,
          coverUrl: remapStreamImageURL(sh.coverUrl, base),
          items: (sh.items || []).map((it) => remapMediaItem(it, base)),
        })),
        animeSchedule: (parsed.animeSchedule || []).map((day) => ({
          ...day,
          items: (day.items || []).map((si) => ({
            ...si,
            item: remapMediaItem(si.item, base),
          })),
        })),
      }
    } catch {
      return null
    }
  }

  // 复用当前范围已有的海报行，再尝试单源或聚合首页的旧快照。
  function readCachedHomeShelvesForSource(sourceId: string): MediaShelf[] {
    const current = homeShelves.value.filter(shelf => shelf.sourceId === sourceId)
    if (current.length) return current
    const perSource = readHomeCache(sourceId)?.homeShelves.filter(shelf => shelf.sourceId === sourceId) ?? []
    if (perSource.length) return perSource
    return readHomeCache('')?.homeShelves.filter(shelf => shelf.sourceId === sourceId) ?? []
  }

  // 多个来源和分区在同一时间返回时只序列化最后一份快照，避免阻塞首屏绘制。
  let cacheTimer: number | undefined
  let pendingCache: (() => void) | undefined

  // 隐私锁定、删除记录时同时作废排队中的旧快照。
  function cancelHomeWrite() {
    window.clearTimeout(cacheTimer)
    cacheTimer = undefined
    pendingCache = undefined
  }

  // 页面即将隐藏时立刻提交已就绪的快照。
  function flushHomeWrite() {
    const save = pendingCache
    cancelHomeWrite()
    save?.()
  }

  // 用固定合并窗口控制写入频率，持续有来源返回时也能定期保存。
  function writeHomeCache(...args: Parameters<typeof saveHomeCache>) {
    const visibility = continueVisibilityKey.value
    pendingCache = () => {
      if (args[0] === activeSourceId.value && visibility === continueVisibilityKey.value) saveHomeCache(...args)
    }
    cacheTimer ??= window.setTimeout(flushHomeWrite, 180)
  }
  useEventListener(window, 'pagehide', flushHomeWrite)

  /** 写入当前首页公开内容。 */
  function saveHomeCache(
    sourceId: string,
    list: MediaItem[],
    cw: ContinueWatchingItem[],
    shelves: MediaShelf[],
    schedule: ScheduleDay[],
  ) {
    const key = HOME_CACHE_PREFIX + (sourceId || 'all')
    // 隐藏来源在解锁时可浏览，但不会随逐源更新写入首页缓存。
    const publicIds = new Set(sources.value.filter(source => !source.hidden).map(source => source.id))
    const isPublic = (item: MediaItem) => publicIds.has(item.sourceId)
    try {
      const payload: HomeCacheSnapshot = {
        items: list.filter(isPublic).slice(0, 60),
        continueWatching: cw.filter(entry => isPublic(entry.item)).slice(0, 24),
        continueCandidates: sourceId ? undefined : homeContinueCandidates.value.filter(entry => isPublic(entry.item)),
        continueVisibilityKey: continueVisibilityKey.value,
        homeShelves: shelves.filter(shelf => publicIds.has(shelf.sourceId)),
        aniRSSHomeHero: aniRSSHomeHero.value.filter(isPublic),
        animeSchedule: schedule.map(day => ({ ...day, items: (day.items ?? []).filter(entry => isPublic(entry.item)) })),
      }
      if (!hasHomeContent(payload)) {
        localStorage.removeItem(key)
        return
      }
      localStorage.setItem(key, JSON.stringify(payload))
    } catch {
      // 忽略存储配额等异常，不影响正常使用
    }
  }

  /** 清理所有来源快照和续播候选。 */
  function clearAllHomeCache() {
    cancelHomeWrite()
    homeContinueCandidates.value = []
    try {
      for (let i = localStorage.length - 1; i >= 0; i--) {
        const k = localStorage.key(i)
        if (k && k.startsWith(HOME_CACHE_PREFIX)) {
          localStorage.removeItem(k)
        }
      }
    } catch {
      // ignore
    }
  }

  /** 同步恢复缓存，避免首屏闪烁。 */
  function applyHomeCache(sourceId: string): boolean {
    const cached = readHomeCache(sourceId)
    if (!cached) return false
    items.value = cached.items
    applyCachedContinue(sourceId, cached)
    homeShelves.value = cached.homeShelves
    aniRSSHomeHero.value = cached.aniRSSHomeHero ?? []
    animeSchedule.value = cached.animeSchedule || []
    return true
  }

  // 确认当前源可见后再展示快照里的续播记录，冷启动时先等本机来源列表。
  function applyCachedContinue(sourceId: string, cached: HomeCacheSnapshot) {
    const visible = new Set(sources.value.filter(source => !source.hidden).map(source => source.id))
    const isVisible = (entry: ContinueWatchingItem) => visible.has(entry.item.sourceId)
    continueWatching.value = cached.continueWatching.filter(isVisible)
    homeContinueCandidates.value = sourceId ? [] : (cached.continueCandidates ?? []).filter(isVisible)
  }

  // 切到另一来源且无对应快照时，避免在新来源下显示旧来源的数据。
  function resetHomeSections() {
    items.value = []
    continueWatching.value = []
    homeContinueCandidates.value = []
    homeShelves.value = []
    aniRSSHomeHero.value = []
    animeSchedule.value = []
  }

  // 首页直接使用各媒体库预览，比对同源同作品时保持预览顺序。
  function shelfPreviewItems(shelves: MediaShelf[]) {
    const preview = new Map<string, MediaItem>()
    for (const shelf of shelves) {
      for (const item of shelf.items || []) preview.set(mediaKey(item), item)
    }
    return [...preview.values()]
  }

  const homeRefreshRevision = ref(0)
  let onHomeContinueUpdate: ((revision: number, items: ContinueWatchingItem[]) => void) | undefined
  let homeShelvesRevision = 0
  let homeShelvesScope: string | undefined
  const confirmedHomeSources = new Set<string>()

  // 聚合首页并行请求每个来源，已完成的海报行独立发布，单源重试不会中止其他请求。
  async function refreshHomeShelves(scope: string, target?: string, onUpdate?: () => void) {
    const homeRevision = homeRefreshRevision.value
    const scopeChanged = homeShelvesScope !== scope
    const sourceIds = () => detailSources.value.map(source => source.id).filter(id => !scope || id === scope)
    if (!target || scopeChanged) {
      homeShelvesRevision++
      homeShelvesScope = scope
      homeShelfPending.value = new Set()
      const ids = new Set(sourceIds())
      if (scopeChanged) confirmedHomeSources.clear()
      homeShelfFailures.value = new Set(scopeChanged ? [] : [...homeShelfFailures.value].filter(id => ids.has(id)))
      const visible = homeShelves.value.filter(shelf => ids.has(shelf.sourceId))
      if (visible.length !== homeShelves.value.length) {
        homeShelves.value = visible
        items.value = shelfPreviewItems(visible)
      }
    }

    const revision = homeShelvesRevision
    const isCurrent = () => revision === homeShelvesRevision && homeRevision === homeRefreshRevision.value && scope === activeSourceId.value
    const targets = sourceIds().filter(id => (!target || id === target) && !homeShelfPending.value.has(id))
    await Promise.all(targets.map(async id => {
      homeShelfPending.value.add(id)
      const showShelves = (result: HomeShelfSourceResult) => {
        const ids = sourceIds()
        if (!isCurrent() || !ids.includes(id)) return
        const shelves = updateHomeSourceShelves(ids, homeShelves.value, result,
          sourceId => confirmedHomeSources.has(sourceId) ? [] : readCachedHomeShelvesForSource(sourceId))
        homeShelves.value = shelves
        items.value = shelfPreviewItems(shelves)
        return shelves
      }
      // 预览快照只影响显示，完整结果到达后再写入媒体库目录。
      const stop = events.browseUpdated.on((update) => {
        if (update.revision === revision && update.homeShelves?.sourceId === id && showShelves(update.homeShelves)) {
          onUpdate?.()
        }
      })
      try {
        const result: HomeShelfSourceResult = await Backend.refreshSourceHomeShelves(id, revision)
          .catch(() => ({ sourceId: id, unavailable: true }))
        const shelves = showShelves(result)
        if (!shelves) return
        if (result.unavailable) {
          homeShelfFailures.value.add(id)
        } else {
          confirmedHomeSources.add(id)
          homeShelfFailures.value.delete(id)
          const opened = activeShelf.value
          const latest = opened?.sourceId === id ? result.shelves?.find(shelf => shelf.id === opened.id) : undefined
          if (opened && latest) activeShelf.value = { ...opened, canScan: latest.canScan, totalCount: latest.totalCount }
          writeHomeShelfCatalog([result], sources.value)
          writeHomeCache(scope, items.value, continueWatching.value, shelves, animeSchedule.value)
        }
        onUpdate?.()
      } finally {
        stop()
        if (revision === homeShelvesRevision) homeShelfPending.value.delete(id)
      }
    }))
  }

  // 重试失败来源的货架请求，保留其余来源、搜索结果和当前页面位置。
  async function retryHomeShelfSource(sourceId: string) {
    const scope = activeSourceId.value
    await refreshHomeShelves(scope, sourceId)
    if (scope === activeSourceId.value && !homeShelfFailures.value.size) loadError.value = ''
  }

  let continueRevision = 0
  const continueLoading = ref(false)

  // 续播独立于海报行和追番日历刷新，退出播放时可以更新被详情页遮住的首页。
  async function refreshContinueWatching(onReady?: (hasContent: boolean) => void) {
    const sid = activeSourceId.value
    const scope = homeRefreshRevision.value
    const revision = ++continueRevision
    continueLoading.value = true
    // 同一绘制帧内合并逐源结果，切换范围或更改显隐配置后丢弃上一轮事件。
    const visibility = continueVisibilityKey.value
    const canUpdateContinue = () => revision === continueRevision && scope === homeRefreshRevision.value &&
      sid === activeSourceId.value && visibility === continueVisibilityKey.value
    const showContinue = (list: ContinueWatchingItem[]) => {
      if (!canUpdateContinue()) return
      const visible = new Set(sources.value.filter(source => !source.hidden || privacyStatus.value.unlocked).map(source => source.id))
      const candidates = list.filter(entry => visible.has(entry.item.sourceId))
      if (!sid) homeContinueCandidates.value = candidates
      continueWatching.value = candidates.slice(0, 24)
      onReady?.(continueWatching.value.length > 0)
    }
    let queuedContinue: ContinueWatchingItem[] | undefined
    let continueFrame = 0
    const handleProgress = (updateRevision: number, list: ContinueWatchingItem[]) => {
      if (updateRevision !== revision || !canUpdateContinue()) return
      queuedContinue = list
      if (!continueFrame) {
        continueFrame = requestAnimationFrame(() => {
          continueFrame = 0
          if (queuedContinue) showContinue(queuedContinue)
        })
      }
    }
    onHomeContinueUpdate = sid ? undefined : handleProgress
    try {
      const list = sid
        ? await Backend.listContinueWatching(sid, 24)
        : await Backend.refreshHomeContinueWatching(revision, homeContinueCandidates.value, [...continueHiddenShelves.value])
      if (!canUpdateContinue()) return
      showContinue(list ?? [])
      // 整页刷新会统一保存快照，单独更新时沿用原有来源和隐私过滤。
      if (!onReady) writeHomeCache(sid, items.value, continueWatching.value, homeShelves.value, animeSchedule.value)
    } catch {
      // 网络暂不可用时保留上次正常显示的进度。
    } finally {
      if (continueFrame) cancelAnimationFrame(continueFrame)
      if (onHomeContinueUpdate === handleProgress) onHomeContinueUpdate = undefined
      if (revision === continueRevision) continueLoading.value = false
    }
  }

  // 各首页分区独立提交，失败只影响对应区域；快照仍按同一次刷新保存。
  async function refreshItems(silent = false) {
    const sid = activeSourceId.value
    const revision = ++homeRefreshRevision.value
    if (!activeShelf.value) loadingItems.value = !silent && !hasCurrentHomeContent()
    // 收藏首批数据与首页分区并行请求。
    if (activeTab.value === 'favorites') void loadBrowseFavorites()
    const isCurrent = () => revision === homeRefreshRevision.value && sid === activeSourceId.value
    const reportFirst = trackFirstBatch('home', () => isCurrent() && activeTab.value === 'home' && !activeShelf.value && browsePageVisible())
    let anySuccess = false

    const showReadySection = (hasContent: boolean) => {
      anySuccess = true
      if (hasContent && !activeShelf.value) {
        loadingItems.value = false
        reportFirst()
      }
    }

    // 轮播补图单独返回，远端详情慢时仍可先显示媒体库和续播。
    if (uiPrefs.value.homeShowHero && (!sid || sources.value.some(source => source.id === sid && source.type === 'anirss'))) {
      void Backend.listAniRSSHomeHero(sid).then(items => {
        if (!isCurrent()) return
        aniRSSHomeHero.value = items ?? []
        if (aniRSSHomeHero.value.length) showReadySection(true)
        if (anySuccess) writeHomeCache(sid, shelfPreviewItems(homeShelves.value), continueWatching.value, homeShelves.value, animeSchedule.value)
      }).catch(() => {})
    }
    await Promise.all([
      refreshContinueWatching(showReadySection),
      refreshHomeShelves(sid, undefined, () => {
        if (!isCurrent()) return
        if (homeShelves.value.length > 0 || homeShelfFailures.value.size > 0) loadingItems.value = false
        if (homeShelves.value.length) reportFirst()
      }),
      Backend.listAnimeSchedule(sid).then(list => {
        if (!isCurrent()) return
        animeSchedule.value = list ?? []
        showReadySection(animeSchedule.value.length > 0)
      }).catch(() => {}),
    ])
    if (!isCurrent()) return
    loadError.value = homeShelfFailures.value.size > 0 && items.value.length === 0 && homeShelves.value.length === 0
      ? '暂时无法刷新部分播放源，请稍后重试。'
      : ''
    if (anySuccess) writeHomeCache(sid, items.value, continueWatching.value, homeShelves.value, animeSchedule.value)
    if (!activeShelf.value) loadingItems.value = false
  }

  /** 首页续播监听随作用域释放，已排队的刷新回调同时失效。 */
  function subscribeHomeContinue() {
    return events.homeContinueUpdated.on(update => onHomeContinueUpdate?.(update.revision, update.items ?? []))
  }

  // 连接由 Go 侧维护。只把可见源的 ID 交给订阅器，切换线路时重建相应连接。
  const nativeSources = () => detailSources.value.filter(source => source.type === 'emby' &&
    source.extra?.aniKinoFeatures?.split(',').includes('LibraryEvents'))
  let subscriptions = Promise.resolve()
  watch(() => JSON.stringify(nativeSources().map(s => [s.id, s.url, s.userId, s.updatedAt])), () => {
    const ids = nativeSources().map(s => s.id)
    subscriptions = subscriptions.then(() => Backend.syncNativeSources(ids)).catch(() => {})
  }, { immediate: true })

  // 扫描与批量编辑可能连续发来多条通知，按来源和库合并，旧请求不能覆盖新一轮全量刷新。
  const nativeTimers = new Map<string, number>()
  const nativeRequests = new Map<string, symbol>()
  function scheduleLibraryChange(sourceId: string, libraryId: string) {
    const key = JSON.stringify([sourceId, libraryId])
    window.clearTimeout(nativeTimers.get(key))
    const request = Symbol()
    nativeRequests.set(key, request)
    const scope = activeSourceId.value
    const relevant = () => (!scope || scope === sourceId) && scope === activeSourceId.value &&
      nativeSources().some(source => source.id === sourceId) && nativeRequests.get(key) === request
    nativeTimers.set(key, window.setTimeout(async () => {
      nativeTimers.delete(key)
      try {
        if (!relevant()) return
        if (homeShelfPending.value.has(sourceId)) {
          scheduleLibraryChange(sourceId, libraryId)
          return
        }
        if (!libraryId || !confirmedHomeSources.has(sourceId)) {
          await refreshHomeShelves(scope, sourceId)
          return
        }
        const revision = homeShelvesRevision
        const batch = await Backend.refreshNativeLibrary(sourceId, libraryId)
        if (!relevant() || revision !== homeShelvesRevision || homeShelfPending.value.has(sourceId)) return
        // 返回空数组代表删除或撤权，其他来源和同源的其余媒体库保持原样。
        const shelves = homeShelves.value.filter(shelf => shelf.sourceId === sourceId)
        const index = shelves.findIndex(shelf => shelf.id === libraryId)
        if (index >= 0) shelves.splice(index, 1, ...(batch ?? []))
        else shelves.push(...(batch ?? []))
        const ids = detailSources.value.map(source => source.id).filter(id => !scope || scope === id)
        const result = { sourceId, shelves }
        homeShelves.value = updateHomeSourceShelves(ids, homeShelves.value, result, () => [])
        items.value = shelfPreviewItems(homeShelves.value)
        writeHomeShelfCatalog([result], sources.value)
        writeHomeCache(scope, items.value, continueWatching.value, homeShelves.value, animeSchedule.value)
      } catch {
        // 局部刷新失败保留旧卡片，用户可以沿用首页重试入口。
        if (relevant()) homeShelfFailures.value.add(sourceId)
      } finally {
        if (nativeRequests.get(key) === request) nativeRequests.delete(key)
      }
    }, 420))
  }
  const stopNativeEvents = events.nativeChanged.on(({ sourceId, libraryId, kind }) => {
    if (kind === 'LibraryChanged' || kind === 'Reconnected') scheduleLibraryChange(sourceId, libraryId)
  })

  onBeforeUnmount(() => {
    stopNativeEvents()
    for (const timer of nativeTimers.values()) window.clearTimeout(timer)
    nativeRequests.clear()
    void subscriptions.then(() => Backend.syncNativeSources([])).catch(() => {})
    flushHomeWrite()
    homeRefreshRevision.value++
    onHomeContinueUpdate = undefined
  })

  return {
    items, continueWatching, homeContinueCandidates, homeShelves,
    homeShelfFailures, homeShelfPending, aniRSSHomeHero, animeSchedule,
    loadingItems, loadError, readLastBootHints, writeLastBootHints,
    hasCurrentHomeContent, readHomeCache, readCachedHomeShelvesForSource, clearAllHomeCache, applyHomeCache,
    applyCachedContinue, resetHomeSections, homeRefreshRevision, refreshHomeShelves,
    retryHomeShelfSource, refreshItems, subscribeHomeContinue, refreshContinueWatching, continueLoading,
  }
}
