<script setup lang="ts">
import { imageURL, remapStreamImageURL, streamBaseURL } from './utils/imageURL'
import { trackFirstBatch } from './utils/loadTiming'
import { applyWindowFrame, startWindowFrameTracking, windowFrame } from './composables/useWindowFrame'
import { usePluginStoreUpdates } from './composables/usePluginStoreUpdates'
import { isIndexedSourceType } from './utils/sourceTypes'
import type { DetailNavigationState } from './utils/detailNavigation'
import { computed, defineAsyncComponent, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useEventListener, watchDebounced } from '@vueuse/core'
import { dateZhCN, NConfigProvider, NDialogProvider, NMessageProvider, zhCN, type GlobalThemeOverrides, type MessageProviderInst } from 'naive-ui'
import { isMyGo, runtime } from 'mygo-runtime'
import { version as bundledAppVersion } from '../mygo.json'
import TopNavBar, { type NavTab, type ShelfSubTab } from './components/layout/TopNavBar.vue'
import AppConfirmModal from './components/common/AppConfirmModal.vue'
import PluginInstallModal from './components/common/PluginInstallModal.vue'
import AppToastDetails from './components/common/AppToastDetails.vue'
import { useDeepLinkHandler } from './composables/useDeepLink'
import type { SourcePrefill } from './components/sources/SourceEditorModal.vue'
import { activePluginThemeTokens, applyActivePluginTheme, syncPluginThemeTokens } from './composables/usePluginTheme'
import HomeView from './views/HomeView.vue'
import type DetailViewType from './views/DetailView.vue'
import type SettingsViewType from './views/SettingsView.vue'
import type SourcesViewType from './views/SourcesView.vue'

// 非首屏视图与弹窗按需异步加载，减小首屏主包体积并加快冷启动解析速度
const UpdateModal = defineAsyncComponent(() => import('./components/layout/UpdateModal.vue'))
const DonateModal = defineAsyncComponent(() => import('./components/layout/DonateModal.vue'))
const PrivacyUnlockModal = defineAsyncComponent(() => import('./components/common/PrivacyUnlockModal.vue'))
const DownloadManagerModal = defineAsyncComponent(() => import('./components/layout/DownloadManagerModal.vue'))
const BatchDownloadModal = defineAsyncComponent(() => import('./components/common/BatchDownloadModal.vue'))
const PlayerAssetsRequiredModal = defineAsyncComponent(() => import('./components/player/PlayerAssetsRequiredModal.vue'))
const DetailView = defineAsyncComponent(() => import('./views/DetailView.vue'))
const HistoryView = defineAsyncComponent(() => import('./views/HistoryView.vue'))
const loadPlayerViewChunk = () => import('./views/PlayerView.vue')
const PlayerView = defineAsyncComponent(loadPlayerViewChunk)
let playerChunkPreloaded = false
function preloadPlayerView() {
  if (playerChunkPreloaded) return
  playerChunkPreloaded = true
  void loadPlayerViewChunk().catch(() => {
    playerChunkPreloaded = false
  })
}
const SettingsView = defineAsyncComponent(() => import('./views/SettingsView.vue'))
const SourcesView = defineAsyncComponent(() => import('./views/SourcesView.vue'))
import { useTheme, type ThemeMode } from './composables/useTheme'
import { useAccent, applyAccentCssVars } from './composables/useAccent'
import { useMonetColor } from './composables/useMonetColor'
import { formatShelfTitle } from './utils/format'
import { usePlaybackAssetsGate } from './composables/app/usePlaybackAssetsGate'
import { filterSearchPreviews, pruneHomeShelfCatalog, updateHomeSourceShelves, writeHomeShelfCatalog } from './utils/homeShelves'
import { SHELF_PAGE_SIZE, shelfPageStart, supportsNativeTitleIndex, supportsShelfFilters, supportsShelfPaging, type ShelfPageOrder, type ShelfRange } from './utils/shelfPaging'
import {
  App as Backend,
  events,
  type AppSettings,
  type MediaShelfPage,
  type AppUpdateStatus,
  type ContinueWatchingItem,
  type DeepLinkAction,
  type DownloadTask,
  type EpisodeItem,
  type HomeShelfSourceResult,
  type MediaItem,
  type PlaybackFailureNotice,
  type MediaShelf,
  type MediaSource,
  type PlayerRuntimeStatus,
  type PrivacyStatus,
  type RemoteSearchResult,
  type ScanProgress,
  type ScheduleDay,
} from './mygo'

const { isDark, naiveTheme, setThemeMode } = useTheme()
const { accentId, currentAccent, setAccentColor } = useAccent()
const { ambientImageUrl } = useMonetColor()
const appMessageProvider = ref<MessageProviderInst | null>(null)

export interface UIPreferences {
  enableMonetBg: boolean
  homeShowHero: boolean
  homeShowContinue: boolean
  homeShowSchedule: boolean
  homeShowMyMedia: boolean
  myMediaCoverStyle: string
  homeSectionOrder: string[]
  homeShelfOrder: string[]
  homeHiddenShelves: string[]
  homeHiddenMediaShelves: string[]
  heroExcludedShelves: string[]
  heroAutoPlay: boolean
  heroAutoPlaySec: number
  posterDensity: 'compact' | 'normal' | 'large'
  defaultSortBy: 'updated' | 'rating' | 'year' | 'title'
  showPosterBadges: boolean
  showRatingBadge: boolean
  showOriginalTitle: boolean
}

const uiPrefs = ref<UIPreferences>({
  enableMonetBg: true,
  homeShowHero: true,
  homeShowContinue: true,
  homeShowSchedule: true,
  homeShowMyMedia: true,
  myMediaCoverStyle: 'wall',
  homeSectionOrder: ['continue', 'schedule', 'mymedia', 'shelves'],
  homeShelfOrder: [],
  homeHiddenShelves: [],
  homeHiddenMediaShelves: [],
  heroExcludedShelves: [],
  heroAutoPlay: true,
  heroAutoPlaySec: 8,
  posterDensity: 'normal',
  defaultSortBy: 'updated',
  showPosterBadges: true,
  showRatingBadge: true,
  showOriginalTitle: false,
})

let historyHiddenShelves: string[] = []
const continueHiddenShelves = ref(new Set<string>())
const searchHiddenShelves = ref(new Set<string>())
const relatedVisibilityKey = ref('')
const continueVisibilityKey = computed(() => continueHiddenShelves.value.size ? JSON.stringify([...continueHiddenShelves.value]) : '')

function syncUIPrefsFromSettings(cfg: AppSettings | null | undefined) {
  if (!cfg) return
  historyHiddenShelves = [...(cfg.historyHiddenShelves ?? [])].sort()
  continueHiddenShelves.value = new Set([...(cfg.continueHiddenShelves ?? [])].sort())
  searchHiddenShelves.value = new Set([...(cfg.searchHiddenShelves ?? [])].sort())
  relatedVisibilityKey.value = JSON.stringify([...(cfg.relatedHiddenShelves ?? [])].sort())
  setAccentColor(cfg.accentColor || 'indigo', isDark.value)
  uiPrefs.value = {
    enableMonetBg: cfg.enableMonetBg ?? true,
    homeShowHero: cfg.homeShowHero ?? true,
    homeShowContinue: cfg.homeShowContinue ?? true,
    homeShowSchedule: cfg.homeShowSchedule ?? true,
    homeShowMyMedia: cfg.homeShowMyMedia ?? true,
    myMediaCoverStyle: cfg.myMediaCoverStyle || 'wall',
    homeSectionOrder:
      Array.isArray(cfg.homeSectionOrder) && cfg.homeSectionOrder.length > 0
        ? [...cfg.homeSectionOrder]
        : ['continue', 'schedule', 'mymedia', 'shelves'],
    homeShelfOrder: Array.isArray(cfg.homeShelfOrder) ? [...cfg.homeShelfOrder] : [],
    homeHiddenShelves: Array.isArray(cfg.homeHiddenShelves) ? [...cfg.homeHiddenShelves] : [],
    homeHiddenMediaShelves: Array.isArray(cfg.homeHiddenMediaShelves) ? [...cfg.homeHiddenMediaShelves] : [],
    heroExcludedShelves: Array.isArray(cfg.heroExcludedShelves) ? [...cfg.heroExcludedShelves] : [],
    heroAutoPlay: cfg.heroAutoPlay ?? true,
    heroAutoPlaySec: cfg.heroAutoPlaySec > 0 ? cfg.heroAutoPlaySec : 8,
    posterDensity: (cfg.posterDensity as UIPreferences['posterDensity']) || 'normal',
    defaultSortBy: (cfg.defaultSortBy as UIPreferences['defaultSortBy']) || 'updated',
    showPosterBadges: cfg.showPosterBadges ?? true,
    showRatingBadge: cfg.showRatingBadge ?? true,
    showOriginalTitle: cfg.showOriginalTitle ?? false,
  }
}

watch(
  [isDark, accentId],
  ([dark, id]) => {
    applyAccentCssVars(id, dark)
  },
  { immediate: true },
)

// 统一覆盖 Naive UI 默认 Vue 亮绿色，随当前剧场强调色动态联动
const naiveThemeOverrides = computed<GlobalThemeOverrides>(() => {
  const acc = currentAccent.value
  const pt = activePluginThemeTokens.value
  const primary = pt?.accent || (isDark.value ? acc.dark : acc.light)
  const hover = pt?.accent || (isDark.value ? acc.darkHover : acc.lightHover)
  const pressed = pt?.accent || (isDark.value ? acc.darkPressed : acc.lightPressed)
  return isDark.value
    ? {
        common: {
          primaryColor: primary,
          primaryColorHover: hover,
          primaryColorPressed: pressed,
          primaryColorSuppl: primary,
          borderRadius: '10px',
          modalColor: pt?.modalBg || '#161b26',
          popoverColor: pt?.popoverBg || '#181e2c',
        },
        Switch: {
          railColorActive: pressed,
        },
        Progress: {
          fillColor: primary,
        },
      }
    : {
        common: {
          primaryColor: primary,
          primaryColorHover: hover,
          primaryColorPressed: pressed,
          primaryColorSuppl: hover,
          borderRadius: '10px',
        },
        Switch: {
          railColorActive: acc.light,
        },
        Progress: {
          fillColor: acc.light,
        },
      }
})

// macOS、Windows 与 Linux 均启用沉浸式无标题栏（macOS 左侧避让红绿灯，Windows/Linux 右侧使用自绘毛玻璃胶囊控制按钮）
const platformName = isMyGo() ? runtime().platform : ''
const macImmersive = platformName === 'darwin'
const winImmersive = platformName === 'win32'
const linuxImmersive = platformName === 'linux'
if (typeof document !== 'undefined') {
  const ua = navigator.userAgent || ''
  const resolvedPlatform =
    platformName ||
    (/Windows/i.test(ua) ? 'win32' : /Linux/i.test(ua) && !/Android/i.test(ua) ? 'linux' : '')
  if (resolvedPlatform) {
    document.documentElement.dataset.platform = resolvedPlatform
  }
}
const customControlsImmersive = winImmersive || linuxImmersive
const immersiveWindow = macImmersive || customControlsImmersive

// 自绘外角使用创建原生窗口时的同一平台判断。
const isDocumentFullscreen = ref(false)
const webviewRounded = computed(
  () => windowFrame.value.webViewCorners &&
    !windowFrame.value.maximized && !windowFrame.value.fullscreen && !isDocumentFullscreen.value,
)

watch(
  webviewRounded,
  (val) => {
    document.documentElement.classList.toggle('webview-rounded', val)
  },
  { immediate: true },
)

const activeTab = ref<NavTab>('home')
const { updateCount: pluginUpdateCount, startAutomaticChecks: startPluginUpdateChecks } = usePluginStoreUpdates()
let stopPluginUpdateChecks: (() => void) | undefined
const settingsOpen = ref(false)
const settingsPluginUpdates = ref(false)
watch(settingsOpen, open => {
  if (!open) settingsPluginUpdates.value = false
})
const activeSourceId = ref('')
interface DetailRoute {
  sourceId: string
  itemId: string
  preview?: MediaItem
  returnState?: DetailNavigationState
}

const activeDetail = ref<DetailRoute | null>(null)
const detailHistory = ref<DetailRoute[]>([])
const detailSearchOpen = ref(false)
watch(activeDetail, () => { detailSearchOpen.value = false }, { flush: 'sync' })

// 离开详情浏览链时一起清理返回记录。
function clearDetailNavigation() {
  activeDetail.value = null
  detailHistory.value = []
}
const quickBatchDownload = ref<{
  show: boolean
  sourceId: string
  itemId: string
  title: string
}>({ show: false, sourceId: '', itemId: '', title: '' })
const activePlayer = ref<{
  sourceId: string
  itemId: string
  episodeId: string
  title: string
  media?: MediaItem
  episodes: EpisodeItem[]
  presetId: string
  offlineOnly?: boolean
  directURL?: string
  directSubURL?: string
} | null>(null)

watch(
  activePlayer,
  (val) => {
    document.documentElement.classList.toggle('player-transparent', !!val)
  },
  { immediate: true },
)
const activeShelf = ref<MediaShelf | null>(null)
const shelfSubTab = ref<ShelfSubTab>('all')
const shelfItems = ref<MediaItem[]>([])
const shelfLoading = ref(false)
const activeShelfOrder = ref<ShelfPageOrder>()
const shelfTotal = ref<number>()
const shelfTotalExact = ref(false)
const shelfPages = ref(new Map<number, MediaItem[]>())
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
let shelfRevision = 0
let shelfBrowseSession = 0
let shelfBrowseAbort = new AbortController()

// 关闭媒体库或切换来源时，中断旧窗口的索引、文件目录及远端页请求。
watch([() => activeShelf.value?.sourceId, () => activeShelf.value?.id], () => {
  shelfBrowseAbort.abort()
  shelfBrowseAbort = new AbortController()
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
const actorFilter = ref('')
const searchKeyword = ref('')
const searchAll = ref(false)
const searchIncludeHidden = ref(false)
const searchShelfBlocked = computed(() => Boolean(activeShelf.value && searchKeyword.value.trim() && !searchIncludeHidden.value &&
  searchHiddenShelves.value.has(`${activeShelf.value.sourceId}:${activeShelf.value.id}`)))
const continueShelfBlocked = computed(() => Boolean(activeShelf.value && shelfSubTab.value === 'continue' &&
  continueHiddenShelves.value.has(`${activeShelf.value.sourceId}:${activeShelf.value.id}`)))
const localSearchScope = computed(() => activeShelf.value ? '当前媒体库' : activeSourceId.value ? '当前播放源' : undefined)
const globalSearchActive = computed(() => searchAll.value && Boolean(searchKeyword.value.trim()))
const shelfSearchKey = computed(() => activeShelf.value && !globalSearchActive.value
  ? JSON.stringify([activeShelf.value.sourceId, activeShelf.value.id])
  : '')
const searchVisibilityEpoch = ref(0)
const searchPending = ref(false)
const searchFailedSources = ref(0)
const allLocalSearchItems = ref<MediaItem[]>([])
const playerFailure = ref<PlaybackFailureNotice | null>(null)

const homeViewKey = computed(() => `tab:${activeTab.value}:${activeSourceId.value}`)

const sources = ref<MediaSource[]>([])
const items = ref<MediaItem[]>([])
const remoteSearchItems = ref<MediaItem[]>([])
const continueWatching = ref<ContinueWatchingItem[]>([])
let homeContinueCandidates: ContinueWatchingItem[] = []
const watchHistory = ref<ContinueWatchingItem[]>([])
const homeShelves = ref<MediaShelf[]>([])
const homeShelfFailures = ref(new Set<string>())
const homeShelfPending = ref(new Set<string>())
const aniRSSHomeHero = ref<MediaItem[]>([])
const animeSchedule = ref<ScheduleDay[]>([])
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

function hasCurrentHomeContent(): boolean {
  return hasHomeContent({
    items: items.value, homeShelves: homeShelves.value, continueWatching: continueWatching.value,
    aniRSSHomeHero: aniRSSHomeHero.value, animeSchedule: animeSchedule.value,
  })
}

function remapMediaItem(it: MediaItem, base: string): MediaItem {
  if (!base) return it
  return {
    ...it,
    posterUrl: remapStreamImageURL(it.posterUrl, base),
    backdropUrl: remapStreamImageURL(it.backdropUrl, base),
    logoUrl: remapStreamImageURL(it.logoUrl, base),
  }
}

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

function writeHomeCache(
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
      continueCandidates: sourceId ? undefined : homeContinueCandidates.filter(entry => isPublic(entry.item)),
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

function clearAllHomeCache() {
  homeContinueCandidates = []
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
  homeContinueCandidates = sourceId ? [] : (cached.continueCandidates ?? []).filter(isVisible)
}

// 切到另一来源且无对应快照时，避免在新来源下显示旧来源的数据。
function resetHomeSections() {
  items.value = []
  continueWatching.value = []
  homeContinueCandidates = []
  homeShelves.value = []
  aniRSSHomeHero.value = []
  animeSchedule.value = []
}

// 挂载前同步利用上次启动记录的固定流端口与默认源恢复首页快照，消灭窗口弹出瞬间的骨架屏闪烁
const initialBootHints = readLastBootHints()
if (initialBootHints) {
  if (initialBootHints.streamBaseURL) {
    streamBaseURL.value = initialBootHints.streamBaseURL
  }
  activeTab.value = initialBootHints.startTab
  activeSourceId.value = initialBootHints.sourceId
  if (applyHomeCache(initialBootHints.sourceId)) {
    loadingItems.value = false
  }
}
const playerStatus = ref<PlayerRuntimeStatus | null>(null)
const defaultPresetId = ref('original')
const showUpdateModal = ref(false)
const showDonateModal = ref(false)
const donateWatchedEpisodes = ref(0)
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
const sourcesViewRef = ref<InstanceType<typeof SourcesViewType> | null>(null)
const detailViewRef = ref<InstanceType<typeof DetailViewType> | null>(null)
const settingsViewRef = ref<InstanceType<typeof SettingsViewType> | null>(null)
const detailRefreshing = ref(false)
const showUnsavedSettingsModal = ref(false)
const unsavedSaving = ref(false)
let pendingLeaveAction: (() => void) | null = null

function guardSettingsLeave(action: () => void) {
  if (settingsOpen.value && settingsViewRef.value?.isDirty) {
    pendingLeaveAction = action
    showUnsavedSettingsModal.value = true
    return
  }
  action()
}

function handleStayInSettings() {
  showUnsavedSettingsModal.value = false
  pendingLeaveAction = null
}

function handleDiscardAndLeave() {
  settingsViewRef.value?.discard()
  showUnsavedSettingsModal.value = false
  const fn = pendingLeaveAction
  pendingLeaveAction = null
  fn?.()
}

async function handleSaveAndLeave() {
  unsavedSaving.value = true
  try {
    const ok = await settingsViewRef.value?.save()
    if (!ok) return
    showUnsavedSettingsModal.value = false
    const fn = pendingLeaveAction
    pendingLeaveAction = null
    fn?.()
  } finally {
    unsavedSaving.value = false
  }
}

const isRefreshing = computed(() => detailRefreshing.value || (activeShelf.value ? shelfLoading.value : loadingItems.value))

async function handleTopRefresh() {
  if (activeDetail.value && detailViewRef.value) {
    detailRefreshing.value = true
    try {
      await detailViewRef.value.reload({ preserveState: true, refreshRecommendations: true })
    } finally {
      detailRefreshing.value = false
    }
    return
  }
  if (activeShelf.value) {
    await handleOpenShelf(activeShelf.value, true)
    return
  }
  if (activeTab.value === 'history') {
    await refreshWatchHistory()
    return
  }
  await refreshItems()
}

const mainTabTitle = computed(() => {
  if (activeSourceId.value) {
    const src = sources.value.find((s) => s.id === activeSourceId.value)
    return src ? src.name : '播放源'
  }
  if (activeTab.value === 'favorites') return '我的收藏'
  if (activeTab.value === 'library') return '媒体库'
  return 'AniKino 影院'
})

const detailVisible = computed(() => Boolean(activeDetail.value) && !settingsOpen.value && !detailSearchOpen.value)

// 二级媒体库显示其所属来源，查询和跳转仍使用原媒体库对象。
const activeShelfTitle = computed(() => {
  const shelf = activeShelf.value
  if (!shelf) return undefined
  const sourceName = activeSourceId.value ? undefined : sources.value.find(source => source.id === shelf.sourceId)?.name
  return formatShelfTitle(shelf.title, sourceName)
})

const canGoBack = computed(() => settingsOpen.value || !!activeDetail.value || !!activeShelf.value)
const backLabel = computed(() => {
  const shelfBackLabel = activeShelfTitle.value ? `返回 ${activeShelfTitle.value}` : '返回'
  if (settingsOpen.value) {
    if (activeDetail.value) return '返回剧集'
    return shelfBackLabel
  }
  if (activeDetail.value && detailSearchOpen.value) return '返回详情'
  if (activeDetail.value && detailHistory.value.length) return '返回上一部作品'
  if (activeDetail.value && (searchKeyword.value.trim() || actorFilter.value)) return '返回搜索结果'
  if (activeDetail.value) return shelfBackLabel
  if (activeShelf.value && globalSearchActive.value) return shelfBackLabel
  if (activeShelf.value) return '返回首页'
  return '返回'
})

const privacyStatus = ref<PrivacyStatus>({
  lockEnabled: false,
  unlocked: false,
  hiddenSourceCount: 0,
  biometricAvailable: false,
})
const privacyUnlockShow = ref(false)
const downloadModalShow = ref(false)
const downloadTasks = ref<DownloadTask[]>([])
const downloadActiveCount = ref(0)
const downloadTotalSpeed = ref(0)
let stopDownloadListener: (() => void) | null = null
let notifyAppInfo: ((msg: string) => void) | null = null

async function refreshDownloadTasks() {
  try {
    const list = await Backend.listDownloadTasks()
    downloadTasks.value = Array.isArray(list) ? list : []
    downloadActiveCount.value = downloadTasks.value.filter(
      (t) => t.status === 'downloading' || t.status === 'queued',
    ).length
    downloadTotalSpeed.value = downloadTasks.value.reduce(
      (acc, t) => acc + (t.status === 'downloading' ? t.speedBps || 0 : 0),
      0,
    )
  } catch {
    downloadTasks.value = []
    downloadActiveCount.value = 0
    downloadTotalSpeed.value = 0
  }
}

// 已下载任务以原作品身份直接续播，保留剧集列表和观看进度。
async function handlePlayDownloadedLocal(task: DownloadTask) {
  if (!task?.savePath || task.fileMissing) return
  downloadModalShow.value = false
  await handleQuickPlay(task.sourceId, task.itemId, task.episodeId, task)
}

async function refreshPrivacyStatus() {
  try {
    privacyStatus.value = await Backend.getPrivacyStatus()
  } catch {
    // 忽略初始化失败
  }
}

async function applyPrivacyVisibilityChange(status: PrivacyStatus) {
  privacyStatus.value = status
  searchVisibilityEpoch.value++
  if (!status.unlocked) {
    // 即刻清理搜索与浏览快照，避免等待网络期间继续显示刚锁定的内容。
    const hiddenIds = new Set(sources.value.filter(source => source.hidden).map(source => source.id))
    if (activeShelf.value && hiddenIds.has(activeShelf.value.sourceId)) {
      shelfRevision++
      activeShelf.value = null
    }
    detailHistory.value = detailHistory.value.filter(entry => !hiddenIds.has(entry.sourceId))
    browseFavoritesRevision++
    watchHistoryRequest++
    randomShelfBatches.clear()
    browseFavorites.value = browseFavorites.value.filter(item => !hiddenIds.has(item.sourceId))
    items.value = items.value.filter(item => !hiddenIds.has(item.sourceId))
    shelfItems.value = shelfItems.value.filter(item => !hiddenIds.has(item.sourceId))
    homeShelves.value = homeShelves.value.filter(shelf => !hiddenIds.has(shelf.sourceId))
    aniRSSHomeHero.value = aniRSSHomeHero.value.filter(item => !hiddenIds.has(item.sourceId))
    continueWatching.value = continueWatching.value.filter(entry => !hiddenIds.has(entry.item.sourceId))
    watchHistory.value = watchHistory.value.filter(entry => !hiddenIds.has(entry.item.sourceId))
    downloadTasks.value = downloadTasks.value.filter(task => !hiddenIds.has(task.sourceId))
    animeSchedule.value = []
    homeRefreshRevision++
  }
  clearAllHomeCache()
  await refreshSources()
  // 若锁定后当前停留的二级媒体库或详情页归属于已隐藏的播放源，立即退回安全页面防止内容残留
  if (!status.unlocked) {
    const visibleIds = new Set(sources.value.map((s) => s.id))
    if (activeShelf.value && !visibleIds.has(activeShelf.value.sourceId)) {
      activeShelf.value = null
    }
    if (activeDetail.value && !visibleIds.has(activeDetail.value.sourceId)) {
      clearDetailNavigation()
    }
  }
  await Promise.all([refreshItems(true), refreshWatchHistory(), refreshDownloadTasks()])
}

async function handlePrivacyUnlocked(status: PrivacyStatus) {
  await applyPrivacyVisibilityChange(status)
  notifyAppInfo?.('已解锁显示隐藏播放源')
}

async function handleLockPrivacy() {
  try {
    const status = await Backend.lockPrivacy()
    await applyPrivacyVisibilityChange(status)
    notifyAppInfo?.('已重新锁定隐藏播放源')
  } catch (err: any) {
    notifyAppError?.(err?.message || '锁定失败')
  }
}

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

let sourceListRequest = 0
let sourceListReady = false
let sourceStatsPending = false
let sourceStatsRefreshTimer: ReturnType<typeof setTimeout> | undefined

// 合并同时完成的统计通知，新一批快照不必等待其余播放源完成远端计数。
function scheduleSourceStatsRefresh() {
  if (!sourceListReady) {
    sourceStatsPending = true
    return
  }
  if (sourceStatsRefreshTimer !== undefined) return
  sourceStatsRefreshTimer = setTimeout(() => {
    sourceStatsRefreshTimer = undefined
    void refreshSources()
  }, 30)
}

// 只接受最新的源列表快照，避免先发出的请求覆盖刚完成的统计。
async function refreshSources() {
  const request = ++sourceListRequest
  try {
    const list = await Backend.listSources()
    if (request !== sourceListRequest) return
    sources.value = list
    pruneHomeShelfCatalog(list)
    // 若当前选中的播放源已被删除或隐藏，自动回退到全部播放源
    if (activeSourceId.value && !sources.value.some((s) => s.id === activeSourceId.value)) {
      activeSourceId.value = ''
    }
  } catch {
    if (request !== sourceListRequest) return
    sources.value = []
    activeSourceId.value = ''
  }
}

// 删除记录后刷新历史、继续观看和当前书架，保留详情页与书架位置。
async function refreshAfterHistoryDeletion() {
  clearAllHomeCache()
  const shelf = activeShelf.value
  await Promise.all([
    refreshWatchHistory(),
    refreshItems(true),
    shelf && reloadShelf(shelf, true),
  ])
}

// 只采集用户所在页面的首批数据，后台补刷不计入页面样本。
function browsePageVisible() {
  return !settingsOpen.value && !activeDetail.value && !activePlayer.value && document.visibilityState === 'visible'
}

let watchHistoryRequest = 0
const watchHistoryLoading = ref(false)
const watchHistorySource = ref<string>()

// 逐批显示观看记录，旧范围与旧进度的结果均由本轮请求编号拦截。
async function refreshWatchHistory() {
  const sid = activeSourceId.value
  const request = ++watchHistoryRequest
  const isCurrent = () => request === watchHistoryRequest && sid === activeSourceId.value
  const reportFirst = trackFirstBatch('history', () => isCurrent() && activeTab.value === 'history' && browsePageVisible())
  watchHistoryLoading.value = true
  const applyHistory = (list: ContinueWatchingItem[]) => {
    if (!isCurrent()) return
    watchHistory.value = list ?? []
    watchHistorySource.value = sid
    if (list?.length) reportFirst()
  }
  const stop = events.browseUpdated.on((update) => {
    if (update.revision === request && update.history) applyHistory(update.history)
  })
  try {
    applyHistory(await Backend.refreshWatchHistory(sid, 50, request))
  } catch {
    applyHistory([])
  } finally {
    stop()
    if (request === watchHistoryRequest) watchHistoryLoading.value = false
  }
}

function formatLoadError(err: unknown): string {
  const raw = err instanceof Error ? err.message : typeof err === 'string' ? err : ''
  const cleaned = raw.replace(/\s+/g, ' ').trim()
  if (!cleaned) return '请求播放源失败，请检查网络连接或代理设置。'
  return cleaned.length > 180 ? cleaned.slice(0, 180) + '…' : cleaned
}

// 首页直接使用各媒体库预览，比对同源同作品时保持预览顺序。
function shelfPreviewItems(shelves: MediaShelf[]) {
  const preview = new Map<string, MediaItem>()
  for (const shelf of shelves) {
    for (const item of shelf.items || []) preview.set(mediaKey(item), item)
  }
  return [...preview.values()]
}

const browseFavorites = ref<MediaItem[]>([])
const browseFavoriteNext = ref(0)
const browseFavoritesLoading = ref(false)
const favoriteBrowseScope = computed(() => JSON.stringify([activeSourceId.value, searchKeyword.value.trim()]))
const favoriteResultScope = ref('')
const favoriteListLoading = computed(() =>
  browseFavoritesLoading.value || favoriteResultScope.value !== favoriteBrowseScope.value,
)
let browseFavoritesRevision = 0

// 收藏页逐源显示本页数据，所有来源返回后再提交下一页偏移。
async function loadBrowseFavorites(start = 0) {
  if (start && browseFavoritesLoading.value) return
  const revision = ++browseFavoritesRevision
  const scope = favoriteBrowseScope.value
  const isCurrent = () => revision === browseFavoritesRevision && scope === favoriteBrowseScope.value
  const reportFirst = trackFirstBatch('favorites', () => isCurrent() && activeTab.value === 'favorites' && browsePageVisible())
  const previous = favoriteResultScope.value === scope ? browseFavorites.value : []
  if (favoriteResultScope.value !== scope) browseFavoriteNext.value = 0
  const applyPage = (items: MediaItem[], keepPrevious: boolean) => {
    if (!isCurrent()) return
    const list = keepPrevious ? [...previous, ...items] : items
    browseFavorites.value = [...new Map(list.map(item => [mediaKey(item), item])).values()]
    favoriteResultScope.value = scope
    if (items.length) reportFirst()
  }
  browseFavoritesLoading.value = true
  const stop = events.browseUpdated.on((update) => {
    if (update.revision === revision && update.favorites) applyPage(update.favorites.items, true)
  })
  try {
    const page = await Backend.refreshBrowseFavoritesPage(activeSourceId.value, start, searchKeyword.value.trim(), revision)
    if (!isCurrent()) return
    applyPage(page.items, start > 0)
    browseFavoriteNext.value = page.nextStart
  } catch (error) {
    if (!isCurrent()) return
    if (favoriteResultScope.value !== scope) {
      browseFavorites.value = []
      browseFavoriteNext.value = 0
      favoriteResultScope.value = scope
    }
    notifyAppError(formatLoadError(error))
  } finally {
    stop()
    if (revision === browseFavoritesRevision) browseFavoritesLoading.value = false
  }
}

watchDebounced(() => searchKeyword.value.trim(), () => {
  if (activeTab.value === 'favorites') void loadBrowseFavorites()
}, { debounce: 250 })

let homeRefreshRevision = 0
let onHomeContinueUpdate: ((revision: number, items: ContinueWatchingItem[]) => void) | undefined
let homeShelvesRevision = 0
let homeShelvesScope: string | undefined
const confirmedHomeSources = new Set<string>()

// 聚合首页并行请求每个来源，已完成的海报行独立发布，单源重试不会中止其他请求。
async function refreshHomeShelves(scope: string, target?: string, onUpdate?: () => void) {
  const homeRevision = homeRefreshRevision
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
  const isCurrent = () => revision === homeShelvesRevision && homeRevision === homeRefreshRevision && scope === activeSourceId.value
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

// 各首页分区独立提交，失败只影响对应区域；快照仍按同一次刷新保存。
async function refreshItems(silent = false) {
  const sid = activeSourceId.value
  const revision = ++homeRefreshRevision
  if (!activeShelf.value) loadingItems.value = !silent && !hasCurrentHomeContent()
  // 收藏首批数据与首页分区并行请求。
  if (activeTab.value === 'favorites') void loadBrowseFavorites()
  const isCurrent = () => revision === homeRefreshRevision && sid === activeSourceId.value
  const reportFirst = trackFirstBatch('home', () => isCurrent() && activeTab.value === 'home' && !activeShelf.value && browsePageVisible())
  let anySuccess = false

  const showReadySection = (hasContent: boolean) => {
    anySuccess = true
    if (hasContent && !activeShelf.value) {
      loadingItems.value = false
      reportFirst()
    }
  }

  // 同一绘制帧内合并逐源结果，切换范围或更改显隐配置后丢弃上一轮事件。
  const visibility = continueVisibilityKey.value
  const canUpdateContinue = () => isCurrent() && visibility === continueVisibilityKey.value
  const showContinue = (list: ContinueWatchingItem[]) => {
    if (!canUpdateContinue()) return
    const visible = new Set(sources.value.filter(source => !source.hidden || privacyStatus.value.unlocked).map(source => source.id))
    const candidates = list.filter(entry => visible.has(entry.item.sourceId))
    if (!sid) homeContinueCandidates = candidates
    continueWatching.value = candidates.slice(0, 24)
    showReadySection(continueWatching.value.length > 0)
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
  const continueRequest = sid
    ? Backend.listContinueWatching(sid, 24)
    : Backend.refreshHomeContinueWatching(revision, homeContinueCandidates, [...continueHiddenShelves.value])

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
    continueRequest.then(list => showContinue(list ?? [])).catch(() => {}).finally(() => {
      if (continueFrame) cancelAnimationFrame(continueFrame)
      if (onHomeContinueUpdate === handleProgress) onHomeContinueUpdate = undefined
    }),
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

async function bootstrap() {
  // 同步阶段已恢复快照时，后台刷新无需切换到加载画面。
  const hadPreloadedCache = hasCurrentHomeContent()
  if (!hadPreloadedCache) {
    loadingItems.value = true
  }
  try {
    // 播放器状态探测放到后台执行，避免阻塞首屏缓存渲染。
    void Backend.getPlayerStatus()
      .then((st) => {
        playerStatus.value = st
      })
      .catch(() => {})

    // 首屏关键路径仅并行拉取纯本地极速接口（流端口、全局设置、本地播放源列表），毫秒级完成
    const [baseUrl, cfg, srcList] = await Promise.all([
      Backend.getStreamBaseURL().catch(() => ''),
      Backend.getSettings().catch(() => null),
      Backend.listSources().catch(() => [] as MediaSource[]),
    ])
    const portChanged = Boolean(baseUrl && streamBaseURL.value && baseUrl !== streamBaseURL.value)
    streamBaseURL.value = baseUrl
    sources.value = srcList
    pruneHomeShelfCatalog(srcList)
    sourceListReady = true
    if (sourceStatsPending) {
      sourceStatsPending = false
      scheduleSourceStatsRefresh()
    }
    if (cfg?.theme === 'system' || cfg?.theme === 'dark' || cfg?.theme === 'light') {
      setThemeMode(cfg.theme as ThemeMode)
    }
    const previousContinueVisibility = continueVisibilityKey.value
    syncUIPrefsFromSettings(cfg)
    if (previousContinueVisibility !== continueVisibilityKey.value) {
      continueWatching.value = []
      homeContinueCandidates = []
    }

    // 应用默认启动页面
    const startTab: NavTab =
      cfg?.defaultStartTab === 'home' ||
      cfg?.defaultStartTab === 'library' ||
      cfg?.defaultStartTab === 'history' ||
      cfg?.defaultStartTab === 'favorites'
        ? cfg.defaultStartTab
        : 'home'
    activeTab.value = startTab

    // 校验默认首页源是否仍存在；若已删除则回退到全部播放源并清理失效配置
    let preferredSourceId = cfg?.defaultHomeSourceId || ''
    if (preferredSourceId && !sources.value.some((s) => s.id === preferredSourceId)) {
      preferredSourceId = ''
      if (cfg) {
        Backend.saveSettings({ ...cfg, defaultHomeSourceId: '' }).catch(() => {})
      }
    }
    const sourceChanged = activeSourceId.value !== preferredSourceId
    activeSourceId.value = preferredSourceId

    writeLastBootHints({
      streamBaseURL: baseUrl,
      sourceId: preferredSourceId,
      startTab,
    })

    // 若尚未恢复缓存、或本次端口/默认源与上次预加载不一致，则重新应用并重写端口
    let hasCache = hadPreloadedCache && !portChanged && !sourceChanged
    if (!hasCache) {
      hasCache = applyHomeCache(preferredSourceId)
      if (!hasCache && sourceChanged) resetHomeSections()
    } else {
      const cached = readHomeCache(preferredSourceId)
      if (cached) applyCachedContinue(preferredSourceId, cached)
    }
    if (hasCache) {
      loadingItems.value = false
    }

    // 冷启动协议动作只等待本地配置与来源，远端首页刷新自行完成。
    const refreshPromise = refreshItems(hasCache)
    const revision = homeRefreshRevision
    void refreshPromise.catch(() => {
      if (revision === homeRefreshRevision) loadingItems.value = false
    })
    if (activeTab.value === 'history') {
      void refreshWatchHistory()
    }
  } catch {
    loadingItems.value = false
  }
}

// 首页的徽标直接打开插件商店的待更新筛选。
function handleOpenPluginUpdates() {
  settingsPluginUpdates.value = true
  settingsOpen.value = true
}

function handleSelectTab(tab: NavTab) {
  // 设置页作为独立覆盖层打开，不销毁底下的二级媒体库与剧集详情页；再次点击设置按钮直接返回上一页
  if (tab === 'settings') {
    if (settingsOpen.value) {
      handleGoBack()
    } else {
      settingsOpen.value = true
    }
    return
  }
  if (!settingsOpen.value && tab === activeTab.value && !activeDetail.value && !activeShelf.value) return
  guardSettingsLeave(() => {
    settingsOpen.value = false
    clearDetailNavigation()
    activeShelf.value = null
    shelfItems.value = []
    shelfSubTab.value = 'all'
    actorFilter.value = ''
    activeTab.value = tab
    if (tab === 'history') {
      refreshWatchHistory()
    } else if (tab === 'home' || tab === 'library' || tab === 'favorites') {
      refreshItems()
    }
  })
}

function handleSelectSource(sourceId: string) {
  guardSettingsLeave(() => {
    const sameSource = activeSourceId.value === sourceId
    settingsOpen.value = false
    clearDetailNavigation()
    activeShelf.value = null
    shelfItems.value = []
    shelfSubTab.value = 'all'
    activeSourceId.value = sourceId
    actorFilter.value = ''
    loadError.value = ''
    if (activeTab.value === 'sources') {
      activeTab.value = 'home'
    }
    // 切换源时优先恢复该源缓存，无缓存时清空旧源内容。
    const hasCache = (sameSource && hasCurrentHomeContent()) || applyHomeCache(sourceId)
    if (!hasCache) resetHomeSections()
    void refreshItems(hasCache)
    if (activeTab.value === 'history') {
      refreshWatchHistory()
    }
  })
}

// 同一媒体 ID 可能出现在不同服务端，预览和后续操作使用源与作品的组合标识。
function mediaKey(item: Pick<MediaItem, 'sourceId' | 'id'>) {
  return JSON.stringify([item.sourceId, item.id])
}

function findPreviewItem(sourceId: string, itemId: string): MediaItem | undefined {
  const matches = (item: MediaItem) => item.sourceId === sourceId && item.id === itemId
  for (const list of [remoteSearchItems.value, allLocalSearchItems.value, loadedShelfItems.value, shelfItems.value, items.value]) {
    const found = list.find(matches)
    if (found) return found
  }
  for (const shelf of homeShelves.value) {
    const found = shelf.items.find(matches)
    if (found) return found
  }
  return continueWatching.value.find(entry => matches(entry.item))?.item ||
    watchHistory.value.find(entry => matches(entry.item))?.item
}

// 从其他源切入时直接复用搜索结果，让目标详情加载前也有作品预览。
function handleOpenDetail(sourceId: string, itemId: string, candidate?: MediaItem) {
  detailHistory.value = []
  openDetailRoute(sourceId, itemId, candidate)
}

// 从推荐、同系列或切换来源进入时，保留原详情的浏览状态。
function handleOpenDetailFromDetail(sourceId: string, itemId: string, candidate?: MediaItem) {
  const current = activeDetail.value
  if (current?.sourceId === sourceId && current.itemId === itemId) return
  if (current) {
    detailHistory.value = [
      ...detailHistory.value.slice(-7),
      { ...current, returnState: detailViewRef.value?.captureNavigationState() },
    ]
  }
  openDetailRoute(sourceId, itemId, candidate)
}

function openDetailRoute(sourceId: string, itemId: string, candidate?: MediaItem) {
  const preview = candidate ?? findPreviewItem(sourceId, itemId)
  // 详情盖在浏览页面上，保留原来的搜索请求、筛选状态和结果。
  preloadPlayerView()
  activeDetail.value = { sourceId, itemId, preview }
}

function handleOpenBatchDownload(sourceId: string, itemId: string) {
  const preview = findPreviewItem(sourceId, itemId)
  quickBatchDownload.value = {
    show: true,
    sourceId,
    itemId,
    title: preview?.title || '',
  }
}

// 书架和请求序号同时匹配才写入结果，防止切库或切换排序时迟到的请求覆盖新页面。
function isCurrentShelf(shelf: MediaShelf, revision: number) {
  return revision === shelfRevision && activeShelf.value?.sourceId === shelf.sourceId && activeShelf.value.id === shelf.id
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
  shelfPages.value = new Map()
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
async function loadShelfRecords(start = 0) {
  const shelf = activeShelf.value
  const mode = shelfRecordMode.value
  if (!shelf || !mode) return
  const revision = ++shelfRevision
  activeShelfOrder.value = undefined
  shelfQueryReady = false
  resetShelfPaging()
  shelfItems.value = []
  shelfRecordsStart.value = start
  shelfRecordsNext.value = 0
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
  if (shelfRecordMode.value) return loadShelfRecords(silent ? shelfRecordsStart.value : 0)
  const revision = ++shelfRevision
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
    shelfPages.value = new Map([[start, page.items]])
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
  const revision = shelfRevision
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
  const revision = shelfRevision
  const jump = ++shelfJumpRevision
  try {
    const result = requestShelfTitleOffset(target)
    if (result === undefined) return
    const index = typeof result === 'number' ? result : await result
    if (revision !== shelfRevision || jump !== shelfJumpRevision) return
    shelfTitleJump.value = { index }
  } catch (error) {
    if (revision === shelfRevision && jump === shelfJumpRevision) notifyAppError(formatLoadError(error))
  }
}

// 保留最近的分页。远距离拖动无需让已浏览过的整库数据一直占用内存。
function cacheShelfPage(start: number, items: MediaItem[]) {
  const pages = shelfPages.value
  pages.set(start, items)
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
  const revision = shelfRevision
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
  const revision = shelfRevision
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

async function handleOpenShelf(shelf: MediaShelf, forceRefresh = false, silent = false) {
  const sameShelf = isCurrentShelf(shelf, shelfRevision)
  if (!silent) clearDetailNavigation()
  if (sameShelf) {
    if (forceRefresh) await reloadShelf(shelf, silent)
    return
  }
  actorFilter.value = ''
  activeShelf.value = shelf
  shelfSubTab.value = 'all'
  shelfRevision++
  shelfQueryReady = false
  activeShelfOrder.value = undefined
  shelfItems.value = []
  resetShelfPaging()
  shelfLoading.value = true
  if (!supportsShelfPaging(activeShelfSourceType.value, shelf.nativePaging)) {
    await reloadShelf(shelf, silent)
  }
}

function handleGoBack() {
  if (settingsOpen.value) {
    guardSettingsLeave(() => {
      settingsOpen.value = false
    })
    return
  }
  if (activeDetail.value && detailSearchOpen.value) {
    detailSearchOpen.value = false
    return
  }
  if (!activeDetail.value && activeShelf.value && globalSearchActive.value) {
    searchKeyword.value = ''
    return
  }
  if (activeDetail.value) {
    while (detailHistory.value.length) {
      const previous = detailHistory.value.pop()!
      if (detailSources.value.some(source => source.id === previous.sourceId)) {
        activeDetail.value = previous
        return
      }
    }
    clearDetailNavigation()
    return
  }
  if (activeShelf.value) {
    activeShelf.value = null
    shelfItems.value = []
    shelfSubTab.value = 'all'
  }
}

const pendingOpenAddSource = ref(false)
const pendingAddSourcePrefill = ref<SourcePrefill | null>(null)

watch(sourcesViewRef, (inst) => {
  if (inst && pendingOpenAddSource.value) {
    pendingOpenAddSource.value = false
    const draft = pendingAddSourcePrefill.value
    pendingAddSourcePrefill.value = null
    inst.openCreate(draft)
  }
})

function handleOpenAddSource(prefill?: SourcePrefill | null) {
  guardSettingsLeave(() => {
    settingsOpen.value = false
    clearDetailNavigation()
    activeShelf.value = null
    activeTab.value = 'sources'
    if (sourcesViewRef.value) {
      pendingOpenAddSource.value = false
      pendingAddSourcePrefill.value = null
      sourcesViewRef.value.openCreate(prefill ?? null)
    } else {
      pendingAddSourcePrefill.value = prefill ?? null
      pendingOpenAddSource.value = true
    }
  })
}

let playRequestSeq = 0
let playbackTiming: { seq: number; clickedAt: number; dispatchedAt: number } | undefined

// 以播放页确认可出画为终点，分别记录组件校验与内核等待。
function handlePlaybackReady(engine: string) {
  const timing = playbackTiming
  if (!timing || timing.seq !== playRequestSeq) return
  playbackTiming = undefined
  const dispatchMs = Math.round(timing.dispatchedAt - timing.clickedAt)
  const readyMs = Math.round(performance.now() - timing.clickedAt)
  void Backend.recordLoadTiming('playback', dispatchMs, readyMs, engine).catch(() => {})
}
const playerLaunching = ref(false)
let notifyAppError: (msg: string) => void = () => {}

// 进入播放器前校验当前首选内核所需组件是否全部就绪，未补全则弹出引导弹窗
const {
  showModal: showPlayerAssetsModal,
  targetTitle: assetsModalTargetTitle,
  ensureReady: ensurePlayerAssetsReady,
  handleShowChange: handlePlayerAssetsModalShowChange,
  handleReady: handlePlayerAssetsReady,
} = usePlaybackAssetsGate(playerStatus)

function isCanceledPlayError(err: unknown): boolean {
  const msg = err instanceof Error ? err.message : typeof err === 'string' ? err : ''
  return /context canceled|canceled/i.test(msg)
}

// 起播失败留在播放器内，重试时仍使用原本的续播位置与画质设置。
function showPlaybackStartFailure(error: unknown, fallback: string) {
  const current = activePlayer.value
  if (!current || playerFailure.value) return
  const message = error instanceof Error ? error.message : typeof error === 'string' ? error : ''
  playerFailure.value = {
    sourceId: current.sourceId,
    itemId: current.itemId,
    episodeId: current.episodeId,
    presetId: current.presetId,
    positionSec: -1,
    hasLocalCopy: !current.offlineOnly && downloadTasks.value.some(task =>
      task.status === 'completed' && !task.fileMissing && task.sourceId === current.sourceId &&
      task.itemId === current.itemId && task.episodeId === current.episodeId,
    ),
    message: message.trim() ? formatLoadError(message) : fallback,
  }
}

async function handleQuickPlay(sourceId: string, itemId: string, episodeId: string, download?: DownloadTask) {
  const clickedAt = performance.now()
  const preview = findPreviewItem(sourceId, itemId)
  const cwHit =
    continueWatching.value.find((c) => c.item.sourceId === sourceId && c.item.id === itemId) ||
    watchHistory.value.find((c) => c.item.sourceId === sourceId && c.item.id === itemId)
  const baseTitle = preview?.title || cwHit?.item.title || download?.title || 'AniKino'
  const initEpTitle = download?.episodeTitle || cwHit?.episodeTitle || ''
  const initFullTitle =
    initEpTitle && initEpTitle !== baseTitle ? `${baseTitle} · ${initEpTitle}` : baseTitle

  const ready = await ensurePlayerAssetsReady(initFullTitle, () =>
    startQuickPlay(sourceId, itemId, episodeId, download, performance.now()),
  )
  if (!ready) return
  await startQuickPlay(sourceId, itemId, episodeId, download, clickedAt)
}

async function startQuickPlay(sourceId: string, itemId: string, episodeId: string, download: DownloadTask | undefined, clickedAt: number) {
  const seq = ++playRequestSeq
  const presetId = defaultPresetId.value
  const preview = findPreviewItem(sourceId, itemId)
  const cwHit =
    continueWatching.value.find((c) => c.item.sourceId === sourceId && c.item.id === itemId) ||
    watchHistory.value.find((c) => c.item.sourceId === sourceId && c.item.id === itemId)
  const baseTitle = preview?.title || cwHit?.item.title || download?.title || 'AniKino'
  const initEpTitle = download?.episodeTitle || cwHit?.episodeTitle || ''
  const initFullTitle =
    initEpTitle && initEpTitle !== baseTitle ? `${baseTitle} · ${initEpTitle}` : baseTitle

  const offline = Boolean(download || (episodeId && downloadTasks.value.some(task =>
    task.status === 'completed' && !task.fileMissing && task.sourceId === sourceId &&
    task.itemId === itemId && task.episodeId === episodeId,
  )))
  // 本地副本起播和详情均走离线入口，避免向不可用的服务端等待请求。
  playerFailure.value = null
  playerLaunching.value = true
  activePlayer.value = {
    sourceId,
    itemId,
    episodeId,
    title: initFullTitle,
    media: cwHit?.item ?? preview,
    episodes: [],
    presetId,
    offlineOnly: Boolean(download),
  }

  const detailPromise = (offline ? Backend.getDownloadedPlayDetail(sourceId, itemId) : Backend.getPlayDetail(sourceId, itemId))
    .then((detail) => {
      if (seq !== playRequestSeq || !activePlayer.value) return
      const eps = detail?.episodes ?? []
      const ep = episodeId && detail.episodeNextStart
        ? eps.find(e => e.id === episodeId)
        : eps.find(e => e.id === episodeId) ?? eps.find(e => e.id === detail.lastEpisodeId) ?? eps[0]
      const titleBase = detail?.item.title || baseTitle
      const fullTitle =
        ep?.episodeTitle && ep.episodeTitle !== titleBase ? `${titleBase} · ${ep.episodeTitle}` : titleBase
      activePlayer.value = {
        ...activePlayer.value,
        episodeId: ep?.id || activePlayer.value.episodeId,
        title: fullTitle,
        media: detail.item,
        episodes: eps,
      }
    })
    .catch(() => {})

  try {
    playbackTiming = { seq, clickedAt, dispatchedAt: performance.now() }
    if (download) await Backend.playDownloadedEpisodeAt(sourceId, itemId, episodeId, presetId, -1)
    else await Backend.playEpisode(sourceId, itemId, episodeId, presetId)
    if (seq !== playRequestSeq) return
    playerLaunching.value = false
    void detailPromise
    // 从媒体库播放本地副本时，首帧之后可再补齐远端选集，不阻塞续播。
    if (offline && !download) {
      void Backend.getPlayDetail(sourceId, itemId).then(detail => {
        if (seq === playRequestSeq && activePlayer.value && detail.episodes.length > 0) {
          activePlayer.value.episodes = detail.episodes
        }
      }).catch(() => {})
    }
  } catch (err: any) {
    if (seq !== playRequestSeq) return
    playerLaunching.value = false
    if (isCanceledPlayError(err)) activePlayer.value = null
    else showPlaybackStartFailure(err, '无法开始播放')
  }
}

async function handlePlayStarted(payload: {
  sourceId: string
  itemId: string
  episodeId: string
  title: string
  media?: MediaItem
  episodes: EpisodeItem[]
  presetId: string
}) {
  const clickedAt = performance.now()
  const ready = await ensurePlayerAssetsReady(payload.title, () => startPlayEpisode(payload, performance.now()))
  if (!ready) return
  await startPlayEpisode(payload, clickedAt)
}

async function startPlayEpisode(payload: {
  sourceId: string
  itemId: string
  episodeId: string
  title: string
  media?: MediaItem
  episodes: EpisodeItem[]
  presetId: string
}, clickedAt: number) {
  const seq = ++playRequestSeq
  // 点击瞬间切入播放页，后台异步启动内核，消除 1-2 秒等待停顿
  playerFailure.value = null
  playerLaunching.value = true
  activePlayer.value = payload
  try {
    playbackTiming = { seq, clickedAt, dispatchedAt: performance.now() }
    await Backend.playEpisode(payload.sourceId, payload.itemId, payload.episodeId, payload.presetId)
    if (seq !== playRequestSeq) return
    playerLaunching.value = false
  } catch (err: any) {
    if (seq !== playRequestSeq) return
    playerLaunching.value = false
    if (isCanceledPlayError(err)) activePlayer.value = null
    else showPlaybackStartFailure(err, '无法开始播放')
  }
}

async function handlePlayerSwitchEpisode(nextEpId: string) {
  const cur = activePlayer.value
  if (!cur) return
  const seq = ++playRequestSeq
  const ep = cur.episodes.find((e) => e.id === nextEpId)
  const baseTitle = cur.media?.title || cur.title
  const fullTitle = ep?.episodeTitle && ep.episodeTitle !== baseTitle ? `${baseTitle} · ${ep.episodeTitle}` : baseTitle
  playerLaunching.value = true
  activePlayer.value = {
    ...cur,
    episodeId: nextEpId,
    title: fullTitle,
  }
  try {
    playerFailure.value = null
    if (cur.offlineOnly) await Backend.playDownloadedEpisodeAt(cur.sourceId, cur.itemId, nextEpId, cur.presetId, -1)
    else await Backend.playEpisode(cur.sourceId, cur.itemId, nextEpId, cur.presetId)
    if (seq !== playRequestSeq) return
    playerLaunching.value = false
  } catch (err: any) {
    if (seq !== playRequestSeq) return
    playerLaunching.value = false
    if (!isCanceledPlayError(err)) {
      showPlaybackStartFailure(err, '切换剧集失败')
    }
  }
}

// 统一处理双击本地文件、拖入窗口与 anikino://play 直链播放，保留起播加载态与失败恢复面板。
async function startDirectPlayback(
  url: string,
  title: string,
  subUrl: string,
  startSec: number,
  presetId: string,
) {
  const seq = ++playRequestSeq
  const displayTitle = title || '外部直链播放'
  playerFailure.value = null
  playerLaunching.value = true
  activeDetail.value = null
  activePlayer.value = {
    sourceId: 'direct',
    itemId: 'direct',
    episodeId: 'direct',
    title: displayTitle,
    episodes: [
      {
        id: 'direct',
        itemId: 'direct',
        season: 1,
        seasonTitle: '外部唤起',
        episode: 1,
        episodeTitle: displayTitle,
        overview: '',
        aired: '',
        runtime: '',
        filePath: '',
        fileName: displayTitle,
        extName: '',
        fileSize: 0,
        thumbPath: '',
        thumbUrl: '',
        streamUrl: url,
        versionLabel: '',
        danmakuPath: '',
        subtitles: [],
        played: false,
        positionSec: startSec || 0,
        durationSec: 0,
        lastModify: 0,
      },
    ],
    presetId,
    directURL: url,
    directSubURL: subUrl || '',
  }
  try {
    await Backend.playDirectURL(url, title || '', subUrl || '', startSec || 0, presetId)
    if (seq !== playRequestSeq) return
    playerLaunching.value = false
  } catch (err: any) {
    if (seq !== playRequestSeq) return
    playerLaunching.value = false
    if (!isCanceledPlayError(err)) {
      showPlaybackStartFailure(err, '直链播放启动失败')
    }
  }
}

// 保留中断分集及时间点，在当前播放器内重试、切换线路或改播本地副本。
async function handlePlaybackRetry(local = false, lineId?: string) {
  const failure = playerFailure.value
  const current = activePlayer.value
  if (!failure || !current || playerLaunching.value) return
  const seq = ++playRequestSeq
  playerLaunching.value = true
  try {
    if (current.sourceId === 'direct' && current.directURL) {
      await Backend.playDirectURL(
        current.directURL,
        current.title,
        current.directSubURL || '',
        Math.max(0, failure.positionSec),
        current.presetId,
      )
    } else {
      if (lineId) await Backend.switchSourceLine(failure.sourceId, lineId)
      if (seq !== playRequestSeq) return
      if (local || current.offlineOnly) {
        await Backend.playDownloadedEpisodeAt(failure.sourceId, failure.itemId, failure.episodeId, failure.presetId, failure.positionSec)
        if (seq === playRequestSeq && activePlayer.value) activePlayer.value.offlineOnly = true
        void Backend.getDownloadedPlayDetail(failure.sourceId, failure.itemId).then(detail => {
          if (seq === playRequestSeq && activePlayer.value) activePlayer.value.episodes = detail.episodes
        }).catch(() => {})
      } else {
        await Backend.playEpisodeAt(failure.sourceId, failure.itemId, failure.episodeId, failure.presetId, failure.positionSec)
      }
    }
    if (seq === playRequestSeq && playerFailure.value === failure) playerFailure.value = null
  } catch (error) {
    if (seq === playRequestSeq && playerFailure.value === failure) {
      playerFailure.value = { ...failure, message: formatLoadError(error) }
    }
  } finally {
    if (seq === playRequestSeq) playerLaunching.value = false
  }
}

const closingPlaybackSeq = ref<number>()

// 给 WebView 留出一帧绘制退出底色，后台窗口则用超时继续释放视频层。
async function waitForPlaybackExitBackground() {
  await nextTick()
  if (document.hidden) return
  await new Promise<void>((resolve) => {
    let frame = window.requestAnimationFrame(() => {
      frame = window.requestAnimationFrame(finish)
    })
    const timeout = window.setTimeout(finish, 100)

    function finish() {
      window.cancelAnimationFrame(frame)
      window.clearTimeout(timeout)
      resolve()
    }
  })
}

// 返回按钮、播放结束与协议控制都等后端释放视频层并恢复窗口后再切换页面。
async function handlePlayerClosed() {
  if (closingPlaybackSeq.value === playRequestSeq) return
  const seq = ++playRequestSeq
  const closed = activePlayer.value
  closingPlaybackSeq.value = seq
  try {
    if (closed) await waitForPlaybackExitBackground()
    if (seq !== playRequestSeq || activePlayer.value !== closed) return
    const frame = await Backend.stopPlayback()
    // Win10 返回系统已经恢复的窗口状态，在切换页面前恢复外角。
    if (frame) applyWindowFrame(frame)
  } catch {
    // 窗口仍允许返回，避免后端异常把用户留在播放页。
  } finally {
    if (closingPlaybackSeq.value === seq) closingPlaybackSeq.value = undefined
  }
  if (seq !== playRequestSeq || activePlayer.value !== closed) return
  playerFailure.value = null
  playerLaunching.value = false
  activePlayer.value = null
  refreshWatchHistory()
  if (activeDetail.value && detailViewRef.value) {
    const focusEpisodeId =
      closed && closed.sourceId === activeDetail.value.sourceId && closed.itemId === activeDetail.value.itemId
        ? closed.episodeId
        : undefined
    // 等待 v-show="!activePlayer" 恢复显示后再刷新详情，保留当前选集/季、展开态与滚动位置
    void nextTick(() => {
      void detailViewRef.value?.reload({ preserveState: true, focusEpisodeId })
    })
  } else {
    refreshItems()
  }
  // 退出播放回到界面后延迟检查观影里程碑，绝不打断看番或与其他弹窗冲突
  window.setTimeout(async () => {
    if (activePlayer.value || settingsOpen.value || showUpdateModal.value || showDonateModal.value) return
    try {
      const st = await Backend.checkDonatePrompt()
      if (st?.shouldShow) {
        donateWatchedEpisodes.value = st.watchedEpisodes || 0
        showDonateModal.value = true
      }
    } catch {
      // 忽略异常
    }
  }, 420)
}

function handleFilterActor(name: string) {
  clearDetailNavigation()
  searchKeyword.value = ''
  actorFilter.value = name
  activeTab.value = 'library'
  refreshItems()
}

// 观看记录在后端筛选，保存隐藏设置后让仍在请求中的旧列表失效。
function handleSettingsSaved(cfg: AppSettings) {
  const previous = historyHiddenShelves
  const previousContinue = continueVisibilityKey.value
  const previousSearch = JSON.stringify([...searchHiddenShelves.value])
  syncUIPrefsFromSettings(cfg)
  if (JSON.stringify(previous) !== JSON.stringify(historyHiddenShelves)) {
    watchHistoryRequest++
    watchHistory.value = []
    watchHistorySource.value = undefined
    watchHistoryLoading.value = false
    if (activeTab.value === 'history') void refreshWatchHistory()
  }
  if (previousContinue !== continueVisibilityKey.value) {
    continueWatching.value = []
    homeContinueCandidates = []
    void refreshItems(true)
  }
  if (previousSearch !== JSON.stringify([...searchHiddenShelves.value])) {
    searchIncludeHidden.value = false
    searchVisibilityEpoch.value++
  }
}

function revealSearchResultsIfNeeded() {
  const isNonBrowseTab = activeTab.value === 'history' || activeTab.value === 'sources'
  if (!settingsOpen.value && !activeDetail.value && !isNonBrowseTab) return

  const doReveal = () => {
    settingsOpen.value = false
    if (activeDetail.value) detailSearchOpen.value = true
    if ((!activeShelf.value || globalSearchActive.value) && isNonBrowseTab) {
      activeTab.value = 'home'
      if (items.value.length === 0) {
        refreshItems()
      }
    }
  }

  if (settingsOpen.value) {
    guardSettingsLeave(doReveal)
  } else {
    doReveal()
  }
}

function handleSearchKeywordUpdate(val: string) {
  searchKeyword.value = val
  if (val.trim()) {
    revealSearchResultsIfNeeded()
  } else {
    detailSearchOpen.value = false
  }
}

function handleSearchSubmit() {
  if (searchKeyword.value.trim()) {
    revealSearchResultsIfNeeded()
  }
}

// 切换范围后复用现有查询，并在需要时打开结果页。
function handleSearchScopeChange(all: boolean) {
  searchAll.value = all
  if (searchKeyword.value.trim()) revealSearchResultsIfNeeded()
}

const baseBrowseItems = computed<MediaItem[]>(() => {
  const byId = new Map<string, MediaItem>()
  for (const item of [...items.value, ...allLocalSearchItems.value, ...remoteSearchItems.value]) {
    const key = mediaKey(item)
    const existing = byId.get(key)
    if (!existing) byId.set(key, item)
    else if ((!existing.tmdbId && item.tmdbId) || (!existing.bangumiId && item.bangumiId) || (!existing.year && item.year)) {
      // 聚合结果补全同源海报已有的元数据，供跨源匹配使用。
      byId.set(key, {
        ...existing,
        tmdbId: existing.tmdbId || item.tmdbId,
        bangumiId: existing.bangumiId || item.bangumiId,
        year: existing.year || item.year,
      })
    }
  }
  return [...byId.values()]
})
// 其他播放源仍可展示预览中已有的收藏，避免为补全收藏而下载整个媒体库。
const favoriteBrowseItems = computed(() => {
  const scoped = favoriteResultScope.value === favoriteBrowseScope.value ? browseFavorites.value : []
  const combined = new Map(scoped.map(item => [mediaKey(item), item]))
  for (const item of baseBrowseItems.value) {
    if (item.favorite && !combined.has(mediaKey(item))) combined.set(mediaKey(item), item)
  }
  return [...combined.values()]
})

const remoteSearchKeys = computed(() => new Set([...remoteSearchItems.value, ...allLocalSearchItems.value].map(mediaKey)))
// 保留未被排除的缓存作品，也允许后端确认可见的结果补全未知归属。
const visibleBrowseSearchItems = computed(() => {
  const items = !globalSearchActive.value && activeTab.value === 'favorites' ? favoriteBrowseItems.value : baseBrowseItems.value
  if (!searchHiddenShelves.value.size || searchIncludeHidden.value || (!searchKeyword.value.trim() && !actorFilter.value)) return items
  return filterSearchPreviews(items, homeShelves.value, searchHiddenShelves.value, remoteSearchKeys.value)
})
const visibleSearchSources = computed(() => JSON.stringify(sources.value.map(source => source.id).sort()))
const searchContext = () => [
  searchKeyword.value,
  activeSourceId.value,
  shelfSearchKey.value,
  globalSearchActive.value,
  searchVisibilityEpoch.value,
  visibleSearchSources.value,
] as const

const indexedSearchNext = ref(0)
const indexedSearchLoading = ref(false)
const indexedSearchFailed = ref(false)
let searchGeneration = 0
let searchAbort = new AbortController()
let reportFirstSearchBatch: (() => void) | undefined

// 关键词、演职员、来源或隐私状态变化都会使旧响应失效。
const indexedSearchContext = () => [...searchContext(), actorFilter.value, searchIncludeHidden.value] as const
watch(indexedSearchContext, ([value, , shelfKey, , , , actor]) => {
  const generation = ++searchGeneration
  searchAbort.abort()
  searchAbort = new AbortController()
  reportFirstSearchBatch = trackFirstBatch('search', () => generation === searchGeneration && !settingsOpen.value && !activePlayer.value && document.visibilityState === 'visible')
  remoteSearchItems.value = []
  allLocalSearchItems.value = []
  indexedSearchNext.value = 0
  indexedSearchLoading.value = false
  indexedSearchFailed.value = false
  searchFailedSources.value = 0
  searchPending.value = Boolean((value.trim() || actor) && !shelfKey)
  if (!value.trim()) searchAll.value = false
  if (!value.trim() && !actor) searchIncludeHidden.value = false
}, { flush: 'sync' })

// 本地索引和演职员查询独立续页，普通远端关键词结果不会重复请求。
async function loadIndexedSearchPage(start = 0) {
  const [value, sourceId, shelfKey, all, , , actor, includeHidden] = indexedSearchContext()
  if ((!value.trim() && !actor) || shelfKey || indexedSearchLoading.value) return
  const generation = searchGeneration
  indexedSearchLoading.value = true
  indexedSearchFailed.value = false
  try {
    const page = await Backend.searchIndexedPage.with({ signal: searchAbort.signal })(all ? '' : sourceId, value.trim(), actor, start, includeHidden)
    if (generation !== searchGeneration) return
    const entries = [...allLocalSearchItems.value, ...(page.items ?? [])]
    allLocalSearchItems.value = [...new Map(entries.map(item => [mediaKey(item), item])).values()]
    indexedSearchNext.value = page.nextStart
    if (page.items.length) reportFirstSearchBatch?.()
  } catch {
    if (generation === searchGeneration) indexedSearchFailed.value = true
  } finally {
    if (generation === searchGeneration) indexedSearchLoading.value = false
  }
}

// 远端结果与本地索引并行，远端快照包含当前已完成来源的累计结果。
watchDebounced(indexedSearchContext, async ([value, sourceId, shelfKey, all, , , actor, includeHidden]) => {
  const keyword = value.trim()
  if ((!keyword && !actor) || shelfKey) return
  const generation = searchGeneration
  const indexed = loadIndexedSearchPage()
  if (keyword && !actor) {
    const applyRemote = (result: RemoteSearchResult) => {
      if (generation !== searchGeneration) return
      remoteSearchItems.value = result.items
      searchFailedSources.value = result.failedSources
      if (result.items.length) reportFirstSearchBatch?.()
    }
    const stop = events.browseUpdated.on((update) => {
      if (update.revision === generation && update.search) applyRemote(update.search)
    })
    try {
      applyRemote(await Backend.refreshRemoteSearch.with({ signal: searchAbort.signal })(all ? '' : sourceId, keyword, includeHidden, generation))
    } catch {
      if (generation === searchGeneration) searchFailedSources.value++
    } finally {
      stop()
    }
  }
  await indexed
  if (generation === searchGeneration) searchPending.value = false
}, { debounce: 320 })

async function handleCheckUpdates(silent = false) {
  if (!silent) {
    updateStatus.value = { ...updateStatus.value, state: 'checking', error: '' }
    showUpdateModal.value = true
  }
  try {
    const st = await Backend.checkForUpdates()
    updateStatus.value = st
    if (silent && st.state === 'available') {
      showUpdateModal.value = true
    }
  } catch (err: any) {
    if (!silent) {
      updateStatus.value = {
        ...updateStatus.value,
        state: 'error',
        error: err?.message || '检查更新失败',
      }
    }
  }
}

const { handleDeepLinkAction } = useDeepLinkHandler({
  sources,
  activeSourceId,
  activeTab,
  activeDetail,
  activePlayer,
  activeShelf,
  settingsOpen,
  downloadModalShow,
  defaultPresetId,
  selectSettingsPlugins: () => settingsViewRef.value?.selectGroup('plugins'),
  handleSelectTab,
  handleSearchKeywordUpdate,
  handleOpenAddSource,
  handlePlayerSwitchEpisode,
  handlePlayerClosed,
  ensurePlayerAssetsReady,
  startDirectPlayback,
  refreshSources,
  refreshItems,
  applyActivePluginTheme,
  notifyInfo: (msg) => notifyAppInfo?.(msg),
  notifyError: (msg) => notifyAppError(msg),
})

let stopDeepLinkListener: (() => void) | null = null
let stopScanProgressListener: (() => void) | null = null
let stopWebDAVSyncListener: (() => void) | null = null
let stopPlaybackProgressListener: (() => void) | null = null
let stopPlaybackFailureListener: (() => void) | null = null
let stopPlaybackEndedListener: (() => void) | null = null
let stopSourceLineSwitchedListener: (() => void) | null = null
let stopSourceStatsListener: (() => void) | null = null
let stopHomeContinueListener: (() => void) | undefined
let stopWindowFrameListener: (() => void) | undefined
const scanTasks = ref<ScanProgress[]>([])
const scanLiveRefreshAt = new Map<string, number>()
let scanLiveRefreshInFlight = false
const SCAN_LIVE_REFRESH_INTERVAL_MS = 15000

async function refreshAfterScanProgress(sourceId: string, isFinal = false) {
  // 刮削途中若上一次静默刷新尚未返回，跳过本次避免请求堆积；终态（完成/中止）则始终执行
  if (!isFinal && scanLiveRefreshInFlight) return

  // 仅当当前视图正在查看「全部播放源」或该正在扫描的播放源时才拉取列表，避免切去别的源时做无用请求
  const viewingAffectedSource = !activeSourceId.value || activeSourceId.value === sourceId
  if (!isFinal && !viewingAffectedSource) {
    return
  }

  scanLiveRefreshInFlight = true
  try {
    if (activeShelf.value && activeShelf.value.sourceId === sourceId) {
      await handleOpenShelf(activeShelf.value, true, true)
      if (isFinal) {
        await refreshSources()
      }
      return
    }
    if (isFinal) {
      await refreshSources()
      if (viewingAffectedSource) {
        await refreshItems(true)
      }
      return
    }
    // 刮削途中的静默增量刷新：只刷新 items 与 homeShelves，不重拉继续观看和追番时间表，避免页面抖动
    if (viewingAffectedSource) await refreshHomeShelves(activeSourceId.value, sourceId)
  } catch {
    // 忽略刮削中途静默刷新偶发错误
  } finally {
    scanLiveRefreshInFlight = false
  }
}

function upsertScanTask(prog: ScanProgress) {
  if (!prog?.sourceId) return
  const idx = scanTasks.value.findIndex((t) => t.sourceId === prog.sourceId)
  const prev = idx >= 0 ? scanTasks.value[idx] : null
  const wasRunning = prev ? prev.running : false
  if (idx >= 0) {
    scanTasks.value.splice(idx, 1, prog)
  } else {
    scanTasks.value.unshift(prog)
  }
  scanTasks.value.sort((a, b) => {
    if (a.running !== b.running) return a.running ? -1 : 1
    return (b.updatedAt || 0) - (a.updatedAt || 0)
  })

  // 扫描与刮削途中：首次发现作品立即刷新一次，之后严格按 15 秒节流 + 防并发堆积静默增量更新
  if (prog.running && !activePlayer.value) {
    const now = Date.now()
    const lastAt = scanLiveRefreshAt.get(prog.sourceId) || 0
    const firstItemDiscovered = prog.stage === 'scanning' && prog.items > 0 && (!prev || prev.items === 0)
    const moreItemsDiscovered = prog.stage === 'scanning' && prog.items > (prev?.items ?? 0)
    const scrapeProgressed = prog.stage === 'scraping' && prog.done > (prev?.done ?? 0)
    if (
      firstItemDiscovered ||
      ((moreItemsDiscovered || scrapeProgressed) && now - lastAt >= SCAN_LIVE_REFRESH_INTERVAL_MS)
    ) {
      scanLiveRefreshAt.set(prog.sourceId, now)
      void refreshAfterScanProgress(prog.sourceId, false)
    }
  }

  // 扫描/刮削结束时自动静默刷新媒体库数据与当前二级媒体库
  if (wasRunning && !prog.running && prog.stage !== 'error') {
    scanLiveRefreshAt.delete(prog.sourceId)
    void refreshAfterScanProgress(prog.sourceId, true)
  }
}

async function handleCancelScan(sourceId: string) {
  try {
    await Backend.cancelLocalScan(sourceId)
  } catch {
    // 忽略已结束任务
  }
}

function handleClearFinishedScans() {
  scanTasks.value = scanTasks.value.filter((t) => t.running)
}

if (customControlsImmersive) {
  useEventListener(document, 'fullscreenchange', () => {
    isDocumentFullscreen.value = !!document.fullscreenElement
  })
}

// 全局隐私锁快捷键：macOS ⌘⇧P / Win & Linux Ctrl+Shift+P 快速解锁或重新锁定隐藏播放源
useEventListener(window, 'keydown', (e: KeyboardEvent) => {
  if ((e.metaKey || e.ctrlKey) && e.shiftKey && !e.altKey && e.key.toLowerCase() === 'p') {
    const tag = (e.target as HTMLElement | null)?.tagName?.toLowerCase()
    if (tag === 'input' || tag === 'textarea') return
    e.preventDefault()
    handleOpenPrivacyUnlock()
  }
})

// 云端拉取由后端统一节流，避免频繁聚焦或切换标签时连续请求。
useEventListener(window, 'focus', () => { void Backend.pullCloudUpdatesIfIdle().catch(() => {}) })
watch([activeTab, shelfSubTab], ([tab, subTab]) => {
  if (tab === 'home' || tab === 'history' || subTab === 'continue') {
    void Backend.pullCloudUpdatesIfIdle().catch(() => {})
  }
})

onMounted(async () => {
  stopPluginUpdateChecks = startPluginUpdateChecks()
  void applyActivePluginTheme()
  watch(isDark, () => {
    setTimeout(syncPluginThemeTokens, 0)
  })
  if (customControlsImmersive) {
    stopWindowFrameListener = startWindowFrameTracking()
  }
  let startupLinks: DeepLinkAction[] | undefined = []
  stopDeepLinkListener = events.deeplink.on((action) => {
    if (startupLinks) startupLinks.push(action)
    else void handleDeepLinkAction(action)
  })
  stopScanProgressListener = events.scanProgress.on((prog) => {
    upsertScanTask(prog)
  })
  stopSourceStatsListener = events.sourceStatsUpdated.on(scheduleSourceStatsRefresh)
  stopHomeContinueListener = events.homeContinueUpdated.on(update => onHomeContinueUpdate?.(update.revision, update.items ?? []))
  // 后台事件和页面操作共用同一个消息队列，避免同时出现时互相遮挡。
  const appMessage = appMessageProvider.value
  notifyAppError = (msg: string) => {
    appMessage?.error(msg)
  }
  notifyAppInfo = (msg: string) => {
    appMessage?.info(msg)
  }
  void refreshPrivacyStatus()
  void refreshDownloadTasks()
  stopDownloadListener = events.downloadProgress.on((ev) => {
    if (!ev) return
    downloadActiveCount.value = ev.activeCount || 0
    downloadTotalSpeed.value = ev.totalSpeed || 0
    if (ev.task) {
      const idx = downloadTasks.value.findIndex((t) => t.id === ev.task!.id)
      if (idx >= 0) {
        downloadTasks.value[idx] = ev.task
      } else {
        downloadTasks.value = [ev.task, ...downloadTasks.value]
      }
    } else {
      void refreshDownloadTasks()
    }
  })
  stopSourceLineSwitchedListener = events.sourceLineSwitched.on((ev) => {
    if (!ev) return
    if (ev.auto) {
      appMessage?.info(
        `「${ev.sourceName}」已自动切换至「${ev.lineName}」（${ev.latencyMs} ms）`,
        { duration: 4500 },
      )
    }
    clearAllHomeCache()
    const shelf = activeShelf.value
    if (shelf?.sourceId === ev.sourceId) void reloadShelf(shelf)
    void refreshSources()
  })
  // 当前作品中断时保留播放器，允许在原进度恢复。
  stopPlaybackFailureListener = events.playbackFailure.on(failure => {
    const current = activePlayer.value
    if (current?.sourceId === failure.sourceId && current.itemId === failure.itemId) {
      playerFailure.value = failure
    }
  })
  // 自然播完且无下一集自动连播时，立刻走不透明退出流程，避免等待轮询期间露出透明窗口。
  stopPlaybackEndedListener = events.playbackEnded.on(() => {
    if (activePlayer.value && !playerLaunching.value && !playerFailure.value) {
      void handlePlayerClosed()
    }
  })
  // 停止上报或补传晚于播放器关闭时，重新读取服务器进度。
  stopPlaybackProgressListener = events.playbackProgressSaved.on((sourceId) => {
    if (activePlayer.value || playerLaunching.value) return
    if (!activeSourceId.value || activeSourceId.value === sourceId) {
      void refreshWatchHistory()
      void refreshItems(true)
    }
    if (activeDetail.value?.sourceId === sourceId) {
      void detailViewRef.value?.reload({ preserveState: true })
    }
  })
  stopWebDAVSyncListener = events.webdavSync.on((res) => {
    if (res?.action === 'auto-error' || res?.error) {
      appMessage?.warning(`自动云同步失败：${res.error || '请检查云同步配置'}`, { duration: 5000 })
      return
    }
    if (res?.summary) {
      appMessage?.info(`云同步已更新：${res.summary}`, { duration: 4000 })
    }
    void Backend.getSettings()
      .then((cfg) => {
        if (cfg) handleSettingsSaved(cfg)
      })
      .catch(() => {})
    void refreshSources().then(() => {
      if (res?.action === 'auto-pull' || res?.action === 'pull' || res?.action === 'restore') {
        void refreshItems(true)
        if (activeTab.value === 'history') void refreshWatchHistory()
      }
    })
  })
  Backend.listScanProgresses()
    .then((list) => {
      if (Array.isArray(list) && list.length > 0) {
        scanTasks.value = list
      }
    })
    .catch(() => {})
  await bootstrap()
  // 启动期间收到的动作也可能出现在后端待处理槽中，同一个动作只分发一次。
  const pendingLink = await Backend.consumePendingDeepLink().catch(() => undefined)
  const links = startupLinks
  startupLinks = undefined
  if (pendingLink && !links.some(action => JSON.stringify(action) === JSON.stringify(pendingLink))) links.unshift(pendingLink)
  for (const action of links) void handleDeepLinkAction(action)
  // 启动后延迟静默检查一次更新，仅当有新版本时才弹出自定义更新窗；同时空闲预热播放页组件包
  setTimeout(() => {
    preloadPlayerView()
    handleCheckUpdates(true)
  }, 3500)
})

onBeforeUnmount(() => {
  searchAbort.abort()
  shelfBrowseAbort.abort()
  stopPluginUpdateChecks?.()
  if (stopDeepLinkListener) {
    stopDeepLinkListener()
    stopDeepLinkListener = null
  }
  if (stopScanProgressListener) {
    stopScanProgressListener()
    stopScanProgressListener = null
  }
  if (stopWebDAVSyncListener) {
    stopWebDAVSyncListener()
    stopWebDAVSyncListener = null
  }
  stopPlaybackFailureListener?.()
  stopPlaybackEndedListener?.()
  stopPlaybackProgressListener?.()
  stopPlaybackProgressListener = null
  if (stopSourceLineSwitchedListener) {
    stopSourceLineSwitchedListener()
    stopSourceLineSwitchedListener = null
  }
  stopSourceStatsListener?.()
  stopHomeContinueListener?.()
  onHomeContinueUpdate = undefined
  clearTimeout(sourceStatsRefreshTimer)
  if (stopDownloadListener) {
    stopDownloadListener()
    stopDownloadListener = null
  }
  stopWindowFrameListener?.()
})
</script>

<template>
  <NConfigProvider :theme="naiveTheme" :theme-overrides="naiveThemeOverrides" :locale="zhCN" :date-locale="dateZhCN">
    <NMessageProvider
      ref="appMessageProvider"
      container-class="app-toast-stack"
      :container-style="{ top: '66px' }"
      closable
      keep-alive-on-hover
    >
      <AppToastDetails />
      <NDialogProvider>
        <div
          class="app-shell"
          :class="{
            'immersive-window': immersiveWindow,
            'webview-rounded': webviewRounded,
            'is-dark': isDark,
            'is-light': !isDark,
            'player-mode': !!activePlayer,
            'player-closing': !!activePlayer && closingPlaybackSeq !== undefined,
          }"
        >
          <!-- Vue 自制透明影院播放页（覆盖在无边框 mpv 视频窗口正上方） -->
          <PlayerView
            v-if="activePlayer"
            :immersive-window="macImmersive"
            :windows-immersive="customControlsImmersive"
            :launching="playerLaunching"
            :offline-only="activePlayer.offlineOnly"
            :failure="playerFailure"
            @retry="handlePlaybackRetry"
            :source-id="activePlayer.sourceId"
            :item-id="activePlayer.itemId"
            :episode-id="activePlayer.episodeId"
            :title="activePlayer.title"
            :media="activePlayer.media"
            :episodes="activePlayer.episodes"
            :initial-preset-id="activePlayer.presetId"
            :preferred-engine="playerStatus?.avPlayerAvailable ? playerStatus.preferredEngine : 'libmpv'"
            @close="handlePlayerClosed"
            @switch-episode="handlePlayerSwitchEpisode"
            @playback-ready="handlePlaybackReady"
          />

          <!-- 主界面保持挂载（进入播放器或详情页时仅隐藏），避免返回二级媒体库时丢失排序、筛选与滚动位置 -->
          <div v-show="!activePlayer" class="app-browse-host">
          <!-- 仅首页与详情页且开启莫奈底图时启用整窗剧照高斯模糊底图 -->
          <div
            v-if="uiPrefs.enableMonetBg && ambientImageUrl && (activeDetail || activeTab === 'home')"
            class="ambient-blur-layer"
            :class="isDark ? 'is-dark' : 'is-light'"
            aria-hidden="true"
          >
            <img :src="imageURL(ambientImageUrl)" alt="" class="ambient-blur-img" />
            <div class="ambient-blur-veil" />
          </div>

          <TopNavBar
            :immersive-window="macImmersive"
            :windows-immersive="customControlsImmersive"
            :is-dark="isDark"
            :active-tab="activeTab"
            :active-source-id="activeSourceId"
            :in-detail="detailVisible"
            :in-settings="settingsOpen"
            :shelf-title="globalSearchActive ? undefined : activeShelfTitle"
            :shelf-sub-tab="shelfSubTab"
            :shelf-collections="shelfCollectionsAvailable"
            :shelf-folders="shelfFoldersAvailable"
            :can-go-back="canGoBack"
            :back-label="backLabel"
            :sources="sources"
            :search-keyword="searchKeyword"
            :local-search-scope="localSearchScope"
            :search-all="searchAll"
            :player-status="playerStatus"
            :refreshing="isRefreshing"
            :scan-tasks="scanTasks"
            :privacy-unlocked="privacyStatus.unlocked"
            :download-active-count="downloadActiveCount"
            :download-total-speed="downloadTotalSpeed"
            :download-task-count="downloadTasks.length"
            :plugin-update-count="pluginUpdateCount"
            @select-tab="handleSelectTab"
            @select-source="handleSelectSource"
            @update:shelf-sub-tab="(t) => (shelfSubTab = t)"
            @add-source="handleOpenAddSource"
            @update:search-keyword="handleSearchKeywordUpdate"
            @update:search-all="handleSearchScopeChange"
            @submit-search="handleSearchSubmit"
            @back-detail="handleGoBack"
            @refresh="handleTopRefresh"
            @cancel-scan="handleCancelScan"
            @clear-finished-scans="handleClearFinishedScans"
            @lock-privacy="handleLockPrivacy"
            @open-downloads="downloadModalShow = true"
            @open-plugin-updates="handleOpenPluginUpdates"
            @sources-updated="clearAllHomeCache(); refreshPrivacyStatus(); refreshSources().then(() => refreshItems())"
          />

          <main class="app-main">
            <div v-show="!settingsOpen && !detailVisible && (!activeShelf || globalSearchActive)" class="main-tab-layer">
              <Transition name="page-fade" mode="out-in">
                <HistoryView
                  v-if="activeTab === 'history'"
                  key="tab:history"
                  :records="watchHistorySource === activeSourceId ? watchHistory : []"
                  :loading="watchHistoryLoading || watchHistorySource !== activeSourceId"
                  :active-source-id="activeSourceId"
                  :sources="sources"
                  :catalog="baseBrowseItems"
                  :visible="!settingsOpen && !detailVisible && !activePlayer"
                  @open-detail="handleOpenDetail"
                  @quick-play="handleQuickPlay"
                  @updated="refreshWatchHistory"
                />
                <SourcesView
                  v-else-if="activeTab === 'sources'"
                  ref="sourcesViewRef"
                  key="tab:sources"
                  :sources="sources"
                  :privacy-status="privacyStatus"
                  @updated="clearAllHomeCache(); refreshPrivacyStatus(); refreshSources().then(() => refreshItems())"
                  @privacy-changed="applyPrivacyVisibilityChange"
                  @request-unlock="handleOpenPrivacyUnlock"
                  @lock-privacy="handleLockPrivacy"
                  @open-source="handleSelectSource"
                />
                <HomeView
                  v-else
                  :key="homeViewKey"
                  :visible="!settingsOpen && !detailVisible && (!activeShelf || globalSearchActive) && !activePlayer"
                  :items="visibleBrowseSearchItems"
                  :favorites-has-more="favoriteResultScope === favoriteBrowseScope && Boolean(browseFavoriteNext)"
                  :favorites-loading="browseFavoritesLoading"
                  @load-more-favorites="loadBrowseFavorites(browseFavoriteNext)"
                  :continue-watching="continueWatching"
                  :sources="sources"
                  :aggregate-sources="!activeSourceId"
                  :shelves="homeShelves"
                  :home-shelf-failures="homeShelfFailures"
                  :home-shelf-pending="homeShelfPending"
                  :ani-rss-home-hero="aniRSSHomeHero"
                  :schedule="animeSchedule"
                  :ui-prefs="uiPrefs"
                  :is-dark="isDark"
                  :loading="!globalSearchActive && activeTab === 'favorites' ? favoriteListLoading : loadingItems"
                  :has-sources="sources.length > 0"
                  :load-error="loadError"
                  :title="mainTabTitle"
                  :keyword="searchKeyword"
                  :remote-search-keys="remoteSearchKeys"
                  :search-pending="searchPending"
                  :has-hidden-search-shelves="searchHiddenShelves.size > 0"
                  :include-hidden-search="searchIncludeHidden"
                  :search-failed-sources="searchFailedSources + Number(indexedSearchFailed)"
                  :indexed-search-has-more="indexedSearchNext > 0"
                  :indexed-search-loading="indexedSearchLoading"
                  @load-more-indexed-search="loadIndexedSearchPage(indexedSearchNext)"
                  :can-search-all="!searchAll && Boolean(localSearchScope)"
                  :mode="!globalSearchActive && activeTab === 'favorites' ? 'favorites' : activeTab === 'library' ? 'library' : 'home'"
                  shelf-sub-tab="all"
                  :actor-filter="globalSearchActive ? '' : actorFilter"
                  @open-detail="handleOpenDetail"
                  @open-batch-download="handleOpenBatchDownload"
                  @open-shelf="handleOpenShelf"
                  @quick-play="handleQuickPlay"
                  @add-source="handleOpenAddSource"
                  @clear-actor="actorFilter = ''"
                  @clear-search="handleSearchKeywordUpdate('')"
                  @search-all="handleSearchScopeChange(true)"
                  @toggle-hidden-search="searchIncludeHidden = !searchIncludeHidden"
                  @switch-tab="handleSelectTab"
                  @refresh="refreshItems()"
                  @retry-home-source="retryHomeShelfSource"
                  @history-deleted="refreshAfterHistoryDeletion"
                />
              </Transition>
            </div>

            <!-- 独立二级媒体库覆盖层：进入媒体库时不销毁首页，进入详情页或设置页时不销毁二级媒体库 -->
            <div v-if="activeShelf" v-show="!settingsOpen && !detailVisible && !globalSearchActive" class="shelf-overlay-layer">
              <HomeView
                :key="JSON.stringify([activeShelf.sourceId, activeShelf.id])"
                :visible="!settingsOpen && !detailVisible && !activePlayer && !globalSearchActive"
                :items="shelfTotal === undefined ? shelfItems : loadedShelfItems"
                :continue-watching="continueWatching"
                :shelves="homeShelves"
                :schedule="animeSchedule"
                :ui-prefs="uiPrefs"
                :is-dark="isDark"
                :loading="shelfLoading"
                :has-sources="sources.length > 0"
                :title="activeShelfTitle ?? activeShelf.title"
                :keyword="searchKeyword"
                :include-hidden-search="searchIncludeHidden"
                :shelf-search-blocked="searchShelfBlocked"
                :shelf-continue-blocked="continueShelfBlocked"
                :can-search-all="!searchAll && Boolean(localSearchScope)"
                mode="library"
                :shelf-sub-tab="shelfSubTab"
                :shelf-source-id="activeShelf.sourceId"
                :shelf-source-type="activeShelfSourceType"
                :sources="sources"
                :shelf-id="activeShelf.id"
                :shelf-page-order="activeShelfOrder"
                :shelf-record-mode="Boolean(shelfRecordMode)"
                :shelf-records-start="shelfRecordsStart"
                :shelf-records-next="shelfRecordsNext"
                @load-shelf-records="loadShelfRecords"
                :shelf-total="shelfTotal"
                :shelf-total-exact="shelfTotalExact"
                :shelf-random-pending="randomShelfPendingRevision === shelfRevision"
                :shelf-native-paging="activeShelf.nativePaging"
                :shelf-native-random="activeShelf.nativeRandom"
                :shelf-native-filters="activeShelf.nativeFilters"
                :shelf-native-keyword="activeShelf.nativeKeyword"
                :shelf-pages="shelfPages"
                :shelf-title-prefixes="shelfTitlePrefixes"
                :shelf-title-jump="shelfTitleJump"
                :shelf-page-failures="shelfPageFailures"
                :shelf-page-error="shelfPageError"
                actor-filter=""
                @open-detail="handleOpenDetail"
                @open-batch-download="handleOpenBatchDownload"
                @open-shelf="handleOpenShelf"
                @quick-play="handleQuickPlay"
                @clear-search="handleSearchKeywordUpdate('')"
                @search-all="handleSearchScopeChange(true)"
                @toggle-hidden-search="searchIncludeHidden = !searchIncludeHidden"
                @add-source="handleOpenAddSource"
                @clear-actor="actorFilter = ''"
                @switch-tab="handleSelectTab"
                @refresh="handleOpenShelf(activeShelf, true)"
                @history-deleted="refreshAfterHistoryDeletion"
                @shelf-query="handleShelfQuery"
                @load-shelf-range="loadShelfRange"
                @pick-random-shelf-item="pickRandomShelfItem"
                @retry-shelf-page="retryShelfPage"
                @jump-shelf-title="jumpShelfTitle"
                @prefetch-shelf-title="prefetchShelfTitle"
              />
            </div>

            <Transition name="detail-fade">
              <DetailView
                v-if="activeDetail"
                v-show="detailVisible"
                ref="detailViewRef"
                :key="'detail:' + activeDetail.sourceId + ':' + activeDetail.itemId"
                class="detail-overlay-layer"
                :visible="detailVisible && !activePlayer"
                :source-id="activeDetail.sourceId"
                :item-id="activeDetail.itemId"
                :preview-item="activeDetail.preview"
                :return-state="activeDetail.returnState"
                :related-visibility-key="relatedVisibilityKey"
                :sources="detailSources"
                :default-preset-id="defaultPresetId"
                :show-original-title="uiPrefs.showOriginalTitle"
                :download-tasks="downloadTasks"
                @back="handleGoBack"
                @favorite-changed="refreshItems"
                @history-deleted="refreshAfterHistoryDeletion"
                @filter-actor="handleFilterActor"
                @open-detail="handleOpenDetailFromDetail"
                @play-started="handlePlayStarted"
                @open-downloads="downloadModalShow = true"
              />
            </Transition>

            <!-- 独立设置页覆盖层：打开设置时不销毁二级媒体库与剧集详情页，返回时无损恢复原位置 -->
            <Transition name="page-fade">
              <div v-if="settingsOpen" class="settings-overlay-layer">
                <SettingsView
                  ref="settingsViewRef"
                  :sources="sources"
                  :privacy-status="privacyStatus"
                  :open-plugin-updates="settingsPluginUpdates"
                :read-cached-home-shelves="readCachedHomeShelvesForSource"
                  @settings-saved="handleSettingsSaved"
                  @status-updated="(st) => (playerStatus = st)"
                  @check-updates="handleCheckUpdates(false)"
                  @open-sources="handleSelectTab('sources')"
                  @sources-changed="refreshSources"
                  @privacy-changed="applyPrivacyVisibilityChange"
                  @request-unlock="handleOpenPrivacyUnlock"
                  @lock-privacy="handleLockPrivacy"
                />
              </div>
            </Transition>
          </main>
          </div>
        </div>
        <UpdateModal
          v-model:show="showUpdateModal"
          :status="updateStatus"
          @status-change="(st) => (updateStatus = st)"
        />
        <DonateModal
          v-model:show="showDonateModal"
          :watched-episodes="donateWatchedEpisodes"
        />
        <PrivacyUnlockModal
          v-model:show="privacyUnlockShow"
          :lock-enabled="privacyStatus.lockEnabled"
          :hidden-count="privacyStatus.hiddenSourceCount"
          :biometric-available="privacyStatus.biometricAvailable"
          @unlocked="handlePrivacyUnlocked"
        />
        <DownloadManagerModal
          v-model:show="downloadModalShow"
          :tasks="downloadTasks"
          @play-local="handlePlayDownloadedLocal"
          @refresh="refreshDownloadTasks"
        />
        <BatchDownloadModal
          v-model:show="quickBatchDownload.show"
          :source-id="quickBatchDownload.sourceId"
          :item-id="quickBatchDownload.itemId"
          :title="quickBatchDownload.title"
          :download-tasks="downloadTasks"
        />
        <PlayerAssetsRequiredModal
          :show="showPlayerAssetsModal"
          :status="playerStatus"
          :target-title="assetsModalTargetTitle"
          @update:show="handlePlayerAssetsModalShowChange"
          @status-updated="(st) => (playerStatus = st)"
          @ready="handlePlayerAssetsReady"
        />
        <AppConfirmModal />
        <PluginInstallModal />

        <!-- 离开设置页未保存确认弹窗（无动画居中毛玻璃风格） -->
        <div
          v-if="showUnsavedSettingsModal"
          class="unsaved-modal-mask"
          @mousedown.self="handleStayInSettings"
        >
          <div class="unsaved-modal-card" role="dialog" aria-modal="true">
            <h3 class="unsaved-modal-title">有未保存的设置更改</h3>
            <p class="unsaved-modal-desc">你对偏好设置做了修改但尚未保存，离开前是否保存这些更改？</p>
            <div class="unsaved-modal-actions">
              <button type="button" class="unsaved-btn ghost" :disabled="unsavedSaving" @click="handleStayInSettings">
                取消
              </button>
              <button type="button" class="unsaved-btn danger" :disabled="unsavedSaving" @click="handleDiscardAndLeave">
                放弃更改
              </button>
              <button type="button" class="unsaved-btn primary" :disabled="unsavedSaving" @click="handleSaveAndLeave">
                {{ unsavedSaving ? '保存中...' : '保存并离开' }}
              </button>
            </div>
          </div>
        </div>
      </NDialogProvider>
    </NMessageProvider>
  </NConfigProvider>
</template>

<style scoped>
/* 沿用启动层的三色光晕，让首屏交接时底色一致。 */
.app-shell {
  position: relative;
  width: 100vw;
  height: 100vh;
  overflow: hidden;
  background-color: var(--bg-canvas);
  background-image: var(--app-ambient-background);
}

.app-shell.webview-rounded {
  border-radius: var(--window-corner-radius);
}

.app-shell.webview-rounded.is-light:not(.player-mode) {
  box-shadow: inset 0 0 0 1px rgba(15, 23, 42, 0.14);
}

.app-shell.webview-rounded.is-dark:not(.player-mode) {
  box-shadow: inset 0 0 0 1px rgba(255, 255, 255, 0.12);
}

.app-shell.player-mode {
  background-color: transparent !important;
  background-image: none !important;
}

/* 视频层释放到浏览页恢复显示之间，沿用播放器载入时的不透明底色。 */
.app-shell.player-mode.player-closing {
  background-color: #0b0e14 !important;
}

.ambient-blur-layer {
  position: absolute;
  inset: 0;
  z-index: 0;
  pointer-events: none;
  overflow: hidden;
}

.ambient-blur-img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center 20%;
  transform: scale(1.12);
  transition: filter 0.45s ease, opacity 0.45s ease;
}

.ambient-blur-layer.is-light .ambient-blur-img {
  filter: blur(48px) saturate(138%) brightness(1.18);
  opacity: 0.92;
}

.ambient-blur-layer.is-dark .ambient-blur-img {
  filter: blur(48px) saturate(132%) brightness(0.58);
  opacity: 0.88;
}

/* 浅色模式清透明亮柔白罩，深色模式沉静深炭罩 */
.ambient-blur-veil {
  position: absolute;
  inset: 0;
  transition: background 0.45s ease;
}

.ambient-blur-layer.is-light .ambient-blur-veil {
  background: rgba(250, 252, 255, 0.56);
}

.ambient-blur-layer.is-dark .ambient-blur-veil {
  background: rgba(10, 13, 19, 0.64);
}

.app-browse-host {
  position: relative;
  width: 100%;
  height: 100%;
}

.app-main {
  position: absolute;
  inset: 0;
  z-index: 1;
  width: 100%;
  height: 100%;
  overflow: hidden;
}

.main-tab-layer,
.shelf-overlay-layer,
.detail-overlay-layer,
.settings-overlay-layer {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
}

.shelf-overlay-layer {
  z-index: 2;
}

.detail-overlay-layer {
  z-index: 4;
}

.settings-overlay-layer {
  z-index: 6;
}

/* 页面平滑淡入微缩放转场，消除首页与详情页切换时的跳变闪烁 */
.page-fade-enter-active,
.page-fade-leave-active {
  transition: opacity 0.2s cubic-bezier(0.22, 1, 0.36, 1), transform 0.22s cubic-bezier(0.22, 1, 0.36, 1);
}

.page-fade-enter-from {
  opacity: 0;
  transform: scale(0.992);
}

.page-fade-leave-to {
  opacity: 0;
  transform: scale(1.006);
}

/* 详情页内部包含 position: fixed 全屏背景图，禁止对其祖先施加 transform，避免动画结束瞬间坐标系跳变导致背景闪烁 */
.detail-fade-enter-active,
.detail-fade-leave-active {
  transition: opacity 0.18s cubic-bezier(0.22, 1, 0.36, 1);
}

@media (prefers-reduced-motion: reduce) {
  .page-fade-enter-active,
  .page-fade-leave-active,
  .detail-fade-enter-active,
  .detail-fade-leave-active {
    transition: none;
  }
}

.detail-fade-enter-from,
.detail-fade-leave-to {
  opacity: 0;
}

.unsaved-modal-mask {
  position: fixed;
  inset: 0;
  z-index: 3000;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
  background: rgba(15, 23, 42, 0.34);
  backdrop-filter: blur(12px);
  -webkit-backdrop-filter: blur(12px);
}

:root[data-appearance="dark"] .unsaved-modal-mask {
  background: rgba(5, 8, 16, 0.62);
}

.unsaved-modal-card {
  width: 400px;
  max-width: calc(100vw - 36px);
  padding: 22px 24px 20px;
  border-radius: 20px;
  background: var(--bg-modal-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(28px) saturate(170%);
  -webkit-backdrop-filter: blur(28px) saturate(170%);
  box-shadow:
    0 24px 64px rgba(15, 23, 42, 0.16),
    0 4px 16px rgba(15, 23, 42, 0.06);
}

:root[data-appearance="dark"] .unsaved-modal-card {
  box-shadow:
    0 32px 80px rgba(0, 0, 0, 0.52),
    0 2px 10px rgba(0, 0, 0, 0.22);
}

.unsaved-modal-title {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
  color: var(--ink-primary);
}

.unsaved-modal-desc {
  margin: 10px 0 20px;
  font-size: 13.5px;
  line-height: 1.6;
  color: var(--ink-secondary);
}

.unsaved-modal-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
}

.unsaved-btn {
  border: none;
  border-radius: 999px;
  padding: 7px 15px;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
}

.unsaved-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.unsaved-btn.ghost {
  background: transparent;
  color: var(--ink-secondary);
}

.unsaved-btn.ghost:hover:not(:disabled) {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.unsaved-btn.danger {
  background: rgba(239, 68, 68, 0.14);
  color: #f87171;
}

.unsaved-btn.danger:hover:not(:disabled) {
  background: rgba(239, 68, 68, 0.22);
}

.unsaved-btn.primary {
  background: var(--accent);
  color: #ffffff;
}

.unsaved-btn.primary:hover:not(:disabled) {
  filter: brightness(1.08);
}
</style>
