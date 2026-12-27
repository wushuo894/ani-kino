<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useEventListener, watchDebounced } from '@vueuse/core'
import { dateZhCN, NConfigProvider, NDialogProvider, NMessageProvider, zhCN, type GlobalThemeOverrides, type MessageProviderInst } from 'naive-ui'
import { isMyGo, runtime } from 'mygo-runtime'
import { version as bundledAppVersion } from '../mygo.json'
import TopNavBar, { type NavTab, type ShelfSubTab } from './components/layout/TopNavBar.vue'
import AppConfirmModal from './components/common/AppConfirmModal.vue'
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
import {
  App as Backend,
  events,
  type AppSettings,
  type AppUpdateStatus,
  type ContinueWatchingItem,
  type DownloadTask,
  type EpisodeItem,
  type MediaItem,
  type PlaybackFailureNotice,
  type MediaShelf,
  type MediaSource,
  type PlayerRuntimeStatus,
  type PrivacyStatus,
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
  heroAutoPlay: true,
  heroAutoPlaySec: 8,
  posterDensity: 'normal',
  defaultSortBy: 'updated',
  showPosterBadges: true,
  showRatingBadge: true,
  showOriginalTitle: false,
})

function syncUIPrefsFromSettings(cfg: AppSettings | null | undefined) {
  if (!cfg) return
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

// Windows 10 与 Linux 无边框透明窗口缺少系统原生圆角，前端在非最大化/非全屏时启用抗锯齿圆角窗口
const isWin10 = ref(false)
const isWinFullOrMax = ref(false)
const isNativeFullscreen = ref(false)
const win10Rounded = computed(
  () => ((winImmersive && isWin10.value) || linuxImmersive) && !isWinFullOrMax.value && !isNativeFullscreen.value,
)

function syncWinMaximizedState() {
  if (!customControlsImmersive) return
  const full = !!document.fullscreenElement || isNativeFullscreen.value
  const nearMaxOuter =
    window.outerWidth >= window.screen.availWidth - 2 &&
    window.outerHeight >= window.screen.availHeight - 2
  const nearMaxInner =
    window.innerWidth >= window.screen.width - 2 &&
    window.innerHeight >= window.screen.height - 2
  isWinFullOrMax.value = full || nearMaxOuter || nearMaxInner
}

async function detectWindows10() {
  if (!winImmersive) return
  try {
    const uaData = (navigator as any).userAgentData
    if (uaData?.getHighEntropyValues) {
      const info = await uaData.getHighEntropyValues(['platformVersion'])
      const major = parseInt(String(info?.platformVersion || '').split('.')[0] || '0', 10)
      // Chromium UA-CH 规范：Windows 11 platformVersion >= 13，Windows 10 为 1..10
      isWin10.value = major > 0 && major < 13
      return
    }
  } catch {
    // 忽略高熵接口异常
  }
  isWin10.value = false
}

watch(
  win10Rounded,
  (val) => {
    document.documentElement.classList.toggle('win10-rounded', val)
  },
  { immediate: true },
)

const activeTab = ref<NavTab>('home')
const settingsOpen = ref(false)
const activeSourceId = ref('')
const activeDetail = ref<{ sourceId: string; itemId: string; preview?: MediaItem } | null>(null)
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
const shelfCache = new Map<string, MediaItem[]>()
const actorFilter = ref('')
const searchKeyword = ref('')
const searchAll = ref(false)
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
const watchHistory = ref<ContinueWatchingItem[]>([])
const homeShelves = ref<MediaShelf[]>([])
const animeSchedule = ref<ScheduleDay[]>([])
// 初始置为加载中，避免冷启动首帧尚未完成 bootstrap/读缓存前闪现「添加播放源」空态页
const loadingItems = ref(true)
const loadError = ref('')
const streamBaseURL = ref('')

const HOME_CACHE_PREFIX = 'anikino:home-cache:v1:'
const LAST_BOOT_KEY = 'anikino:last-boot:v1'
const LOOPBACK_ORIGIN_RE = /^http:\/\/127\.0\.0\.1:\d+/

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
  homeShelves: MediaShelf[]
  animeSchedule?: ScheduleDay[]
  savedAt: number
}

function remapLocalURL(raw: string, base: string): string {
  if (!raw || !base) return raw
  return LOOPBACK_ORIGIN_RE.test(raw) ? raw.replace(LOOPBACK_ORIGIN_RE, base) : raw
}

function remapMediaItem(it: MediaItem, base: string): MediaItem {
  if (!base) return it
  return {
    ...it,
    posterUrl: remapLocalURL(it.posterUrl, base),
    backdropUrl: remapLocalURL(it.backdropUrl, base),
    logoUrl: remapLocalURL(it.logoUrl, base),
  }
}

function readHomeCache(sourceId: string): HomeCacheSnapshot | null {
  try {
    const raw = localStorage.getItem(HOME_CACHE_PREFIX + (sourceId || 'all'))
    if (!raw) return null
    const parsed = JSON.parse(raw) as HomeCacheSnapshot
    if (!parsed || (!parsed.items?.length && !parsed.homeShelves?.length)) return null
    const base = streamBaseURL.value
    return {
      items: (parsed.items || []).map((it) => remapMediaItem(it, base)),
      continueWatching: (parsed.continueWatching || []).map((cw) => ({
        ...cw,
        item: remapMediaItem(cw.item, base),
      })),
      homeShelves: (parsed.homeShelves || []).map((sh) => ({
        ...sh,
        coverUrl: remapLocalURL(sh.coverUrl, base),
        items: (sh.items || []).map((it) => remapMediaItem(it, base)),
      })),
      animeSchedule: (parsed.animeSchedule || []).map((day) => ({
        ...day,
        items: (day.items || []).map((si) => ({
          ...si,
          item: remapMediaItem(si.item, base),
        })),
      })),
      savedAt: parsed.savedAt || 0,
    }
  } catch {
    return null
  }
}

function writeHomeCache(
  sourceId: string,
  list: MediaItem[],
  cw: ContinueWatchingItem[],
  shelves: MediaShelf[],
  schedule: ScheduleDay[],
) {
  const key = HOME_CACHE_PREFIX + (sourceId || 'all')
  try {
    if (list.length === 0 && shelves.length === 0) {
      localStorage.removeItem(key)
      return
    }
    const payload: HomeCacheSnapshot = {
      items: list.slice(0, 60),
      continueWatching: cw.slice(0, 24),
      homeShelves: shelves,
      animeSchedule: schedule,
      savedAt: Date.now(),
    }
    localStorage.setItem(key, JSON.stringify(payload))
  } catch {
    // 忽略存储配额等异常，不影响正常使用
  }
}

function clearAllHomeCache() {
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
  continueWatching.value = cached.continueWatching
  homeShelves.value = cached.homeShelves
  animeSchedule.value = cached.animeSchedule || []
  return true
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

const isRefreshing = computed(() => loadingItems.value || detailRefreshing.value)

async function handleTopRefresh() {
  if (activeDetail.value && detailViewRef.value) {
    detailRefreshing.value = true
    try {
      await detailViewRef.value.reload({ preserveState: true })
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

const detailVisible = computed(() => Boolean(activeDetail.value) && !settingsOpen.value && !searchKeyword.value.trim())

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
  if (activeShelf.value && globalSearchActive.value) return shelfBackLabel
  if (activeDetail.value && searchKeyword.value.trim()) return '返回剧集'
  if (activeDetail.value) return shelfBackLabel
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
    items.value = items.value.filter(item => !hiddenIds.has(item.sourceId))
    shelfItems.value = shelfItems.value.filter(item => !hiddenIds.has(item.sourceId))
    homeShelves.value = homeShelves.value.filter(shelf => !hiddenIds.has(shelf.sourceId))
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
      activeDetail.value = null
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

async function refreshSources() {
  try {
    sources.value = await Backend.listSources()
    // 若当前选中的播放源已被删除或隐藏，自动回退到全部播放源
    if (activeSourceId.value && !sources.value.some((s) => s.id === activeSourceId.value)) {
      activeSourceId.value = ''
    }
  } catch {
    sources.value = []
    activeSourceId.value = ''
  }
}

// 删除记录后刷新历史、继续观看和当前书架，保留详情页与书架位置。
async function refreshAfterHistoryDeletion() {
  clearAllHomeCache()
  shelfCache.clear()
  const shelf = activeShelf.value
  await Promise.all([
    refreshWatchHistory(),
    refreshItems(true),
    shelf && Backend.listShelfItems(shelf.sourceId, shelf.id).then((list) => {
      if (activeShelf.value !== shelf) return
      shelfItems.value = list
      shelfCache.set(`${shelf.sourceId}:${shelf.id}`, list)
    }).catch(() => {}),
  ])
}

let watchHistoryRequest = 0

// 只接受最新一次历史请求，避免停止上报之后的新进度被较慢的旧请求覆盖。
async function refreshWatchHistory() {
  const sid = activeSourceId.value
  const request = ++watchHistoryRequest
  try {
    const list = await Backend.listWatchHistory(sid, 50)
    if (request !== watchHistoryRequest || sid !== activeSourceId.value) return
    watchHistory.value = list
  } catch {
    if (request === watchHistoryRequest && sid === activeSourceId.value) {
      watchHistory.value = []
    }
  }
}

function formatLoadError(err: unknown): string {
  const raw = err instanceof Error ? err.message : typeof err === 'string' ? err : ''
  const cleaned = raw.replace(/\s+/g, ' ').trim()
  if (!cleaned) return '请求播放源失败，请检查网络连接或代理设置。'
  return cleaned.length > 180 ? cleaned.slice(0, 180) + '…' : cleaned
}

let homeRefreshRevision = 0

// 各首页分区独立提交，失败只影响对应区域；快照仍按同一次刷新保存。
async function refreshItems(silent = false) {
  const sid = activeSourceId.value
  const revision = ++homeRefreshRevision
  if (!silent && !activeShelf.value) loadingItems.value = true
  const isCurrent = () => revision === homeRefreshRevision && sid === activeSourceId.value
  let listError: unknown = null
  let shelfError: unknown = null
  let anySuccess = false

  const showReadySection = (hasContent: boolean) => {
    anySuccess = true
    if (hasContent && !activeShelf.value) loadingItems.value = false
  }

  await Promise.all([
    Backend.listItems(sid).then(list => {
      if (!isCurrent()) return
      items.value = list ?? []
      showReadySection(items.value.length > 0)
    }).catch(error => { listError = error }),
    Backend.listContinueWatching(sid, 24).then(list => {
      if (!isCurrent()) return
      continueWatching.value = list ?? []
      showReadySection(continueWatching.value.length > 0)
    }).catch(() => {}),
    Backend.listHomeShelves(sid).then(list => {
      if (!isCurrent()) return
      homeShelves.value = list ?? []
      showReadySection(homeShelves.value.length > 0)
    }).catch(error => { shelfError = error }),
    Backend.listAnimeSchedule(sid).then(list => {
      if (!isCurrent()) return
      animeSchedule.value = list ?? []
      showReadySection(animeSchedule.value.length > 0)
    }).catch(() => {}),
  ])
  if (!isCurrent()) return
  if (items.value.length === 0 && homeShelves.value.length > 0) {
    const byId = new Map<string, MediaItem>()
    for (const shelf of homeShelves.value) {
      for (const item of shelf.items || []) byId.set(mediaKey(item), item)
    }
    items.value = [...byId.values()]
  }
  const browseError = listError || shelfError
  loadError.value = browseError && items.value.length === 0 && homeShelves.value.length === 0
    ? formatLoadError(browseError)
    : ''
  if (anySuccess) writeHomeCache(sid, items.value, continueWatching.value, homeShelves.value, animeSchedule.value)
  if (!activeShelf.value) loadingItems.value = false
}

async function bootstrap() {
  // 若同步阶段已通过快照渲染出首屏，则保持静默，不再把 loadingItems 置回 true 触发骨架屏
  const hadPreloadedCache = items.value.length > 0 || homeShelves.value.length > 0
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
    if (cfg?.theme === 'system' || cfg?.theme === 'dark' || cfg?.theme === 'light') {
      setThemeMode(cfg.theme as ThemeMode)
    }
    syncUIPrefsFromSettings(cfg)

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
    }
    if (hasCache) {
      loadingItems.value = false
    }

    const refreshPromise = refreshItems(hasCache)
    if (activeTab.value === 'history') {
      await Promise.all([refreshPromise, refreshWatchHistory()])
    } else if (!hasCache) {
      await refreshPromise
    }
  } finally {
    loadingItems.value = false
  }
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
    activeDetail.value = null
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
    settingsOpen.value = false
    activeDetail.value = null
    activeShelf.value = null
    shelfItems.value = []
    shelfCache.clear()
    shelfSubTab.value = 'all'
    activeSourceId.value = sourceId
    actorFilter.value = ''
    loadError.value = ''
    if (activeTab.value === 'sources') {
      activeTab.value = 'home'
    }
    // 切换源时优先恢复该源缓存，无缓存时清空旧源内容展示骨架屏
    if (!applyHomeCache(sourceId)) {
      items.value = []
      continueWatching.value = []
      homeShelves.value = []
      animeSchedule.value = []
    }
    refreshItems()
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
  for (const list of [remoteSearchItems.value, allLocalSearchItems.value, shelfItems.value, items.value]) {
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
  const preview = candidate ?? findPreviewItem(sourceId, itemId)
  if (searchKeyword.value.trim()) {
    searchKeyword.value = ''
  }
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

async function handleOpenShelf(shelf: MediaShelf, forceRefresh = false, silent = false) {
  activeDetail.value = null
  actorFilter.value = ''
  activeShelf.value = shelf
  shelfSubTab.value = 'all'

  const cacheKey = `${shelf.sourceId}:${shelf.id}`
  if (!forceRefresh && shelfCache.has(cacheKey)) {
    shelfItems.value = shelfCache.get(cacheKey)!
    loadingItems.value = false
    return
  }

  // 首次进入该媒体库时直接展示骨架屏；静默刷新时原地无闪烁更新，不清空现有已展示作品
  if (!silent) {
    shelfItems.value = []
    loadingItems.value = true
  }
  try {
    const full = await Backend.listShelfItems(shelf.sourceId, shelf.id)
    shelfCache.set(cacheKey, full)
    if (activeShelf.value?.id === shelf.id && activeShelf.value.sourceId === shelf.sourceId) {
      shelfItems.value = full
    }
  } catch {
    if (!silent && activeShelf.value?.id === shelf.id && activeShelf.value.sourceId === shelf.sourceId) {
      shelfItems.value = shelf.items || []
    }
  } finally {
    if (!silent && activeShelf.value?.id === shelf.id && activeShelf.value.sourceId === shelf.sourceId) {
      loadingItems.value = false
    }
  }
}

function handleGoBack() {
  if (settingsOpen.value) {
    guardSettingsLeave(() => {
      settingsOpen.value = false
    })
    return
  }
  if ((activeDetail.value || (activeShelf.value && globalSearchActive.value)) && searchKeyword.value.trim()) {
    searchKeyword.value = ''
    return
  }
  if (activeDetail.value) {
    activeDetail.value = null
    if (!activeShelf.value) {
      refreshItems()
    }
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
    activeDetail.value = null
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
const playerLaunching = ref(false)
let notifyAppError: (msg: string) => void = () => {}

function isCanceledPlayError(err: unknown): boolean {
  const msg = err instanceof Error ? err.message : typeof err === 'string' ? err : ''
  return /context canceled|canceled/i.test(msg)
}

async function handleQuickPlay(sourceId: string, itemId: string, episodeId: string, download?: DownloadTask) {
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
      const ep = eps.find((e) => e.id === episodeId) ?? eps.find((e) => e.id === detail?.lastEpisodeId) ?? eps[0]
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
    activePlayer.value = null
    if (!isCanceledPlayError(err)) {
      notifyAppError(err?.message || '启动播放内核失败')
      activeDetail.value = { sourceId, itemId, preview }
    }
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
  const seq = ++playRequestSeq
  // 点击瞬间切入播放页，后台异步启动内核，消除 1-2 秒等待停顿
  playerFailure.value = null
  playerLaunching.value = true
  activePlayer.value = payload
  try {
    await Backend.playEpisode(payload.sourceId, payload.itemId, payload.episodeId, payload.presetId)
    if (seq !== playRequestSeq) return
    playerLaunching.value = false
  } catch (err: any) {
    if (seq !== playRequestSeq) return
    playerLaunching.value = false
    activePlayer.value = null
    if (!isCanceledPlayError(err)) {
      notifyAppError(err?.message || '启动播放内核失败')
    }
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
      notifyAppError(err?.message || '切换剧集失败')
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
    if (seq === playRequestSeq && playerFailure.value === failure) playerFailure.value = null
  } catch (error) {
    if (seq === playRequestSeq && playerFailure.value === failure) {
      playerFailure.value = { ...failure, message: formatLoadError(error) }
    }
  } finally {
    if (seq === playRequestSeq) playerLaunching.value = false
  }
}

function handlePlayerClosed() {
  playRequestSeq++
  playerFailure.value = null
  playerLaunching.value = false
  const closed = activePlayer.value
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
  activeDetail.value = null
  actorFilter.value = name
  activeTab.value = 'library'
  refreshItems()
}

function handleSettingsSaved(cfg: AppSettings) {
  syncUIPrefsFromSettings(cfg)
}

function revealSearchResultsIfNeeded() {
  const isNonBrowseTab = activeTab.value === 'history' || activeTab.value === 'sources'
  if (!settingsOpen.value && !activeDetail.value && !isNonBrowseTab) return

  const doReveal = () => {
    settingsOpen.value = false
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
const remoteSearchKeys = computed(() => new Set(remoteSearchItems.value.map(mediaKey)))
const visibleSearchSources = computed(() => JSON.stringify(sources.value.map(source => source.id).sort()))
const searchContext = () => [
  searchKeyword.value,
  activeSourceId.value,
  shelfSearchKey.value,
  globalSearchActive.value,
  searchVisibilityEpoch.value,
  visibleSearchSources.value,
] as const

// 输入、范围和隐私状态变化都会使旧响应失效。
let searchGeneration = 0
watch(searchContext, ([value, , shelfKey]) => {
  searchGeneration++
  remoteSearchItems.value = []
  allLocalSearchItems.value = []
  searchFailedSources.value = 0
  searchPending.value = Boolean(value.trim() && !shelfKey)
  if (!value.trim()) searchAll.value = false
}, { flush: 'sync' })

watchDebounced(searchContext, async ([value, sourceId, shelfKey, all]) => {
  const keyword = value.trim()
  if (!keyword || shelfKey) return
  const generation = searchGeneration
  const updateRemote = Backend.searchRemoteItemsWithStatus(all ? '' : sourceId, keyword).then(result => {
    if (generation !== searchGeneration) return
    remoteSearchItems.value = result.items
    searchFailedSources.value += result.failedSources
  }).catch(() => {
    if (generation === searchGeneration) searchFailedSources.value++
  })
  const updateLocal = all ? Backend.listLocalSearchItems().then(list => {
    if (generation === searchGeneration) allLocalSearchItems.value = list ?? []
  }).catch(() => {
    if (generation === searchGeneration) searchFailedSources.value++
  }) : Promise.resolve()
  await Promise.all([updateRemote, updateLocal])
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
let stopSourceLineSwitchedListener: (() => void) | null = null
let stopWindowFullscreenListener: (() => void) | null = null
const scanTasks = ref<ScanProgress[]>([])
const scanLiveRefreshAt = new Map<string, number>()
let scanLiveRefreshInFlight = false
const SCAN_LIVE_REFRESH_INTERVAL_MS = 15000

async function refreshAfterScanProgress(sourceId: string, isFinal = false) {
  clearAllHomeCache()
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
    const sid = activeSourceId.value
    const [list, shelves] = await Promise.all([
      Backend.listItems(sid),
      Backend.listHomeShelves(sid).catch(() => homeShelves.value),
    ])
    if (sid !== activeSourceId.value) return
    items.value = list
    homeShelves.value = shelves
    writeHomeCache(sid, list, continueWatching.value, shelves, animeSchedule.value)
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
  useEventListener(window, 'resize', syncWinMaximizedState)
  useEventListener(document, 'fullscreenchange', syncWinMaximizedState)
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
  void applyActivePluginTheme()
  watch(isDark, () => {
    setTimeout(syncPluginThemeTokens, 0)
  })
  if (winImmersive) {
    detectWindows10()
  }
  if (customControlsImmersive) {
    syncWinMaximizedState()
  }
  stopDeepLinkListener = events.deeplink.on((act) => {
    void handleDeepLinkAction(act)
  })
  stopScanProgressListener = events.scanProgress.on((prog) => {
    upsertScanTask(prog)
  })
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
  stopWindowFullscreenListener = events.windowFullscreen.on((full) => {
    isNativeFullscreen.value = Boolean(full)
    syncWinMaximizedState()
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
    shelfCache.clear()
    void refreshSources()
  })
  // 当前作品中断时保留播放器，允许在原进度恢复。
  stopPlaybackFailureListener = events.playbackFailure.on(failure => {
    const current = activePlayer.value
    if (current?.sourceId === failure.sourceId && current.itemId === failure.itemId) {
      playerFailure.value = failure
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
  // 消费冷启动期间到达的 anikino:// 协议唤起请求
  try {
    const pending = await Backend.consumePendingDeepLink()
    if (pending) {
      await handleDeepLinkAction(pending)
    }
  } catch {
    // 忽略非桌面预览环境错误
  }
  // 启动后延迟静默检查一次更新，仅当有新版本时才弹出自定义更新窗；同时空闲预热播放页组件包
  setTimeout(() => {
    preloadPlayerView()
    handleCheckUpdates(true)
  }, 3500)
})

onBeforeUnmount(() => {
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
  stopPlaybackProgressListener?.()
  stopPlaybackProgressListener = null
  if (stopSourceLineSwitchedListener) {
    stopSourceLineSwitchedListener()
    stopSourceLineSwitchedListener = null
  }
  if (stopDownloadListener) {
    stopDownloadListener()
    stopDownloadListener = null
  }
  if (stopWindowFullscreenListener) {
    stopWindowFullscreenListener()
    stopWindowFullscreenListener = null
  }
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
            'win10-rounded': win10Rounded,
            'is-dark': isDark,
            'is-light': !isDark,
            'player-mode': !!activePlayer,
          }"
        >
          <!-- Vue 自制透明影院播放页（覆盖在无边框 mpv 视频窗口正上方） -->
          <PlayerView
            v-if="activePlayer"
            :immersive-window="macImmersive"
            :windows-immersive="customControlsImmersive"
            :launching="playerLaunching"
            :failure="playerFailure"
            @retry="handlePlaybackRetry"
            :source-id="activePlayer.sourceId"
            :item-id="activePlayer.itemId"
            :episode-id="activePlayer.episodeId"
            :title="activePlayer.title"
            :media="activePlayer.media"
            :episodes="activePlayer.episodes"
            :initial-preset-id="activePlayer.presetId"
            @close="handlePlayerClosed"
            @switch-episode="handlePlayerSwitchEpisode"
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
            <img :src="ambientImageUrl" alt="" class="ambient-blur-img" />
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
            @sources-updated="clearAllHomeCache(); refreshPrivacyStatus(); refreshSources().then(() => refreshItems())"
          />

          <main class="app-main">
            <div v-show="!settingsOpen && !detailVisible && (!activeShelf || globalSearchActive)" class="main-tab-layer">
              <Transition name="page-fade" mode="out-in">
                <HistoryView
                  v-if="activeTab === 'history'"
                  key="tab:history"
                  :records="watchHistory"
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
                  :items="baseBrowseItems"
                  :continue-watching="continueWatching"
                  :sources="sources"
                  :aggregate-sources="!activeSourceId"
                  :shelves="homeShelves"
                  :schedule="animeSchedule"
                  :ui-prefs="uiPrefs"
                  :is-dark="isDark"
                  :loading="loadingItems"
                  :has-sources="sources.length > 0"
                  :load-error="loadError"
                  :title="mainTabTitle"
                  :keyword="searchKeyword"
                  :remote-search-keys="remoteSearchKeys"
                  :search-pending="searchPending"
                  :search-failed-sources="searchFailedSources"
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
                  @switch-tab="(tab) => (activeTab = tab)"
                  @refresh="refreshItems()"
                  @history-deleted="refreshAfterHistoryDeletion"
                />
              </Transition>
            </div>

            <!-- 独立二级媒体库覆盖层：进入媒体库时不销毁首页，进入详情页或设置页时不销毁二级媒体库 -->
            <div v-if="activeShelf" v-show="!settingsOpen && !detailVisible && !globalSearchActive" class="shelf-overlay-layer">
              <HomeView
                :key="'shelf:' + activeShelf.id"
                :visible="!settingsOpen && !detailVisible && !activePlayer && !globalSearchActive"
                :items="shelfItems"
                :continue-watching="continueWatching"
                :shelves="homeShelves"
                :schedule="animeSchedule"
                :ui-prefs="uiPrefs"
                :is-dark="isDark"
                :loading="loadingItems"
                :has-sources="sources.length > 0"
                :title="activeShelfTitle ?? activeShelf.title"
                :keyword="searchKeyword"
                :can-search-all="!searchAll && Boolean(localSearchScope)"
                mode="library"
                :shelf-sub-tab="shelfSubTab"
                :shelf-source-id="activeShelf.sourceId"
                :shelf-id="activeShelf.id"
                actor-filter=""
                @open-detail="handleOpenDetail"
                @open-batch-download="handleOpenBatchDownload"
                @open-shelf="handleOpenShelf"
                @quick-play="handleQuickPlay"
                @clear-search="handleSearchKeywordUpdate('')"
                @search-all="handleSearchScopeChange(true)"
                @add-source="handleOpenAddSource"
                @clear-actor="actorFilter = ''"
                @switch-tab="(tab) => (activeTab = tab)"
                @refresh="handleOpenShelf(activeShelf, true)"
                @history-deleted="refreshAfterHistoryDeletion"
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
                :sources="sources"
                :default-preset-id="defaultPresetId"
                :show-original-title="uiPrefs.showOriginalTitle"
                :download-tasks="downloadTasks"
                @back="handleGoBack"
                @favorite-changed="refreshItems"
                @history-deleted="refreshAfterHistoryDeletion"
                @filter-actor="handleFilterActor"
                @open-detail="handleOpenDetail"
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
        <AppConfirmModal />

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
/* 与 ani-rss-ui 一致的柔和三色环境光晕底图，用于海报墙、收藏、记录与设置页 */
.app-shell {
  position: relative;
  width: 100vw;
  height: 100vh;
  overflow: hidden;
  background-color: var(--bg-canvas);
}

.app-shell.win10-rounded {
  border-radius: 10px;
}

.app-shell.win10-rounded.is-light:not(.player-mode) {
  box-shadow: inset 0 0 0 1px rgba(15, 23, 42, 0.14);
}

.app-shell.win10-rounded.is-dark:not(.player-mode) {
  box-shadow: inset 0 0 0 1px rgba(255, 255, 255, 0.12);
}

.app-shell.player-mode {
  background-color: transparent !important;
  background-image: none !important;
}

.app-shell.is-light {
  background-image:
    radial-gradient(640px circle at 12% 8%, color-mix(in srgb, var(--accent) 11%, transparent), transparent 62%),
    radial-gradient(560px circle at 88% 12%, rgba(232, 104, 67, 0.07), transparent 60%),
    radial-gradient(720px circle at 76% 92%, rgba(56, 189, 248, 0.06), transparent 66%);
}

.app-shell.is-dark {
  background-image:
    radial-gradient(700px circle at 16% 6%, color-mix(in srgb, var(--accent) 16%, transparent), transparent 62%),
    radial-gradient(620px circle at 88% 14%, rgba(232, 104, 67, 0.1), transparent 58%),
    radial-gradient(760px circle at 72% 94%, rgba(99, 102, 241, 0.09), transparent 64%);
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
  background: rgba(6, 10, 18, 0.56);
  backdrop-filter: blur(8px);
}

.unsaved-modal-card {
  width: 400px;
  max-width: calc(100vw - 36px);
  padding: 22px 24px 20px;
  border-radius: 16px;
  background: var(--bg-surface-strong);
  border: 1px solid var(--border-strong);
  box-shadow: 0 24px 60px rgba(0, 0, 0, 0.42);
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
