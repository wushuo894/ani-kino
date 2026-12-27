<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useEventListener, watchDebounced } from '@vueuse/core'
import { createDiscreteApi, dateZhCN, NConfigProvider, NDialogProvider, NMessageProvider, zhCN, type GlobalThemeOverrides } from 'naive-ui'
import { isMyGo, runtime } from 'mygo-runtime'
import TopNavBar, { type NavTab, type ShelfSubTab } from './components/layout/TopNavBar.vue'
import AppConfirmModal from './components/common/AppConfirmModal.vue'
import { confirmAction } from './composables/useConfirmDialog'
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
import {
  App as Backend,
  events,
  type AppSettings,
  type AppUpdateStatus,
  type ContinueWatchingItem,
  type DeepLinkAction,
  type DownloadTask,
  type EpisodeItem,
  type MediaItem,
  type MediaShelf,
  type MediaSource,
  type PlayerPreset,
  type PlayerRuntimeStatus,
  type PrivacyStatus,
  type ScanProgress,
  type ScheduleDay,
} from './mygo'

const { isDark, naiveTheme, setThemeMode } = useTheme()
const { accentId, currentAccent, setAccentColor } = useAccent()
const { ambientImageUrl } = useMonetColor()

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
const presets = ref<PlayerPreset[]>([])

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
  currentVersion: '0.1.0',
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

const canGoBack = computed(() => settingsOpen.value || !!activeDetail.value || !!activeShelf.value)
const backLabel = computed(() => {
  if (settingsOpen.value) {
    if (activeDetail.value) return '返回剧集'
    if (activeShelf.value) return `返回 ${activeShelf.value.title}`
    return '返回'
  }
  if (activeDetail.value && searchKeyword.value.trim()) return '返回剧集'
  if (activeDetail.value) return activeShelf.value ? `返回 ${activeShelf.value.title}` : '返回'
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

async function handlePlayDownloadedLocal(task: DownloadTask) {
  if (!task?.savePath) return
  downloadModalShow.value = false
  const title =
    task.mediaType !== 'movie' && task.episodeTitle && task.episodeTitle !== task.title
      ? `${task.title} · ${task.episodeTitle}`
      : task.title || '本地已下载视频'
  await handleDeepLinkAction({
    rawUrl: task.savePath,
    action: 'play',
    source: '',
    itemId: '',
    episode: 0,
    url: task.savePath,
    title,
    subUrl: '',
    startSec: 0,
    autoplay: true,
  })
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

async function refreshWatchHistory() {
  const sid = activeSourceId.value
  try {
    const list = await Backend.listWatchHistory(sid, 50)
    if (sid !== activeSourceId.value) return
    watchHistory.value = list
  } catch {
    if (sid === activeSourceId.value) {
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

async function refreshItems(silent = false) {
  const sid = activeSourceId.value
  if (!silent) {
    loadingItems.value = true
  }
  try {
    let firstErr: unknown = null
    const captureErr = (e: unknown) => {
      if (!firstErr && e) firstErr = e
    }
    const [listRes, cw, shelves, schedule] = await Promise.all([
      Backend.listItems(sid).catch((e) => {
        captureErr(e)
        return null
      }),
      Backend.listContinueWatching(sid, 24).catch(() => []),
      Backend.listHomeShelves(sid).catch((e) => {
        captureErr(e)
        return []
      }),
      Backend.listAnimeSchedule(sid).catch(() => []),
    ])
    if (sid !== activeSourceId.value) return

    // 若 listItems 超时/失败，从已成功返回的货架中去重聚合兜底作品列表，避免单个接口抖动拖垮整个首页
    let list: MediaItem[] = Array.isArray(listRes) ? listRes : []
    if (list.length === 0 && shelves.length > 0) {
      const seen = new Set<string>()
      const fallback: MediaItem[] = []
      for (const sh of shelves) {
        for (const it of sh.items || []) {
          const key = `${it.sourceId}:${it.id}`
          if (!seen.has(key)) {
            seen.add(key)
            fallback.push(it)
          }
        }
      }
      list = fallback
    }

    const hasFreshData = list.length > 0 || shelves.length > 0 || cw.length > 0 || schedule.length > 0
    if (hasFreshData) {
      loadError.value = ''
      items.value = list
      continueWatching.value = cw
      homeShelves.value = shelves
      animeSchedule.value = schedule
      writeHomeCache(sid, list, cw, shelves, schedule)
    } else if (firstErr) {
      // 保留已有缓存不清空；若当前无缓存则透传错误信息，避免误落入「添加播放源」空态页
      loadError.value = formatLoadError(firstErr)
    } else if (items.value.length === 0 && homeShelves.value.length === 0) {
      loadError.value = ''
      items.value = list
      continueWatching.value = cw
      homeShelves.value = shelves
      animeSchedule.value = schedule
    }
  } catch (e) {
    if (sid === activeSourceId.value) {
      loadError.value = formatLoadError(e)
    }
  } finally {
    if (!silent && sid === activeSourceId.value) {
      loadingItems.value = false
    }
  }
}

async function bootstrap() {
  // 若同步阶段已通过快照渲染出首屏，则保持静默，不再把 loadingItems 置回 true 触发骨架屏
  const hadPreloadedCache = items.value.length > 0 || homeShelves.value.length > 0
  if (!hadPreloadedCache) {
    loadingItems.value = true
  }
  try {
    // 播放器状态探测（含系统硬件命令探测与动态库扫描）与预设列表放到后台异步拉取，不阻塞首屏缓存渲染
    void Backend.getPlayerPresets()
      .then((presetList) => {
        presets.value = presetList
      })
      .catch(() => {})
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
    }
    refreshItems()
    if (activeTab.value === 'history') {
      refreshWatchHistory()
    }
  })
}

function findPreviewItem(itemId: string): MediaItem | undefined {
  const fromRemote = remoteSearchItems.value.find((i) => i.id === itemId)
  if (fromRemote) return fromRemote
  const fromShelf = shelfItems.value.find((i) => i.id === itemId)
  if (fromShelf) return fromShelf
  const fromItems = items.value.find((i) => i.id === itemId)
  if (fromItems) return fromItems
  for (const sh of homeShelves.value) {
    const found = sh.items.find((i) => i.id === itemId)
    if (found) return found
  }
  return (
    continueWatching.value.find((c) => c.item.id === itemId)?.item ||
    watchHistory.value.find((c) => c.item.id === itemId)?.item
  )
}

function handleOpenDetail(sourceId: string, itemId: string) {
  if (searchKeyword.value.trim()) {
    searchKeyword.value = ''
  }
  preloadPlayerView()
  activeDetail.value = { sourceId, itemId, preview: findPreviewItem(itemId) }
}

function handleOpenBatchDownload(sourceId: string, itemId: string) {
  const preview = findPreviewItem(itemId)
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
  if (activeDetail.value && searchKeyword.value.trim()) {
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

async function handleQuickPlay(sourceId: string, itemId: string, episodeId: string) {
  const seq = ++playRequestSeq
  const presetId = defaultPresetId.value
  const preview = findPreviewItem(itemId)
  const cwHit =
    continueWatching.value.find((c) => c.item.sourceId === sourceId && c.item.id === itemId) ||
    watchHistory.value.find((c) => c.item.sourceId === sourceId && c.item.id === itemId)
  const baseTitle = preview?.title || cwHit?.item.title || 'AniKino'
  const initEpTitle = cwHit?.episodeTitle || ''
  const initFullTitle =
    initEpTitle && initEpTitle !== baseTitle ? `${baseTitle} · ${initEpTitle}` : baseTitle

  // 立即进入播放页展示载入幕布，后台并行起播与补全剧集列表（后端 singleflight 合并为单次详情请求）
  playerLaunching.value = true
  activePlayer.value = {
    sourceId,
    itemId,
    episodeId,
    title: initFullTitle,
    media: cwHit?.item ?? preview,
    episodes: [],
    presetId,
  }

  const detailPromise = Backend.getPlayDetail(sourceId, itemId)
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
    await Backend.playEpisode(sourceId, itemId, episodeId, presetId)
    if (seq !== playRequestSeq) return
    playerLaunching.value = false
    void detailPromise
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
    await Backend.playEpisode(cur.sourceId, cur.itemId, nextEpId, cur.presetId)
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

function handlePlayerClosed() {
  playRequestSeq++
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

function mergeWithRemoteSearch(base: MediaItem[]): MediaItem[] {
  const kw = searchKeyword.value.trim()
  if (!kw || remoteSearchItems.value.length === 0) return base
  const seen = new Set(base.map((i) => `${i.sourceId}:${i.id}`))
  const extra = remoteSearchItems.value.filter((i) => !seen.has(`${i.sourceId}:${i.id}`))
  return extra.length > 0 ? [...base, ...extra] : base
}

function revealSearchResultsIfNeeded() {
  const isNonBrowseTab = activeTab.value === 'history' || activeTab.value === 'sources'
  if (!settingsOpen.value && !activeDetail.value && !isNonBrowseTab) return

  const doReveal = () => {
    settingsOpen.value = false
    if (!activeShelf.value && isNonBrowseTab) {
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

const baseBrowseItems = computed<MediaItem[]>(() => mergeWithRemoteSearch(items.value))
const shelfBrowseItems = computed<MediaItem[]>(() => mergeWithRemoteSearch(shelfItems.value))

// 切源与输入变化均使旧结果失效，包含 A → B → A 的快速切换。
let searchGeneration = 0
watch([searchKeyword, activeSourceId], () => {
  searchGeneration++
  remoteSearchItems.value = []
}, { flush: 'sync' })

watchDebounced(
  [searchKeyword, activeSourceId],
  async ([val, sourceId]) => {
    const kw = val.trim()
    if (!kw) return
    const generation = searchGeneration
    try {
      const found = await Backend.searchRemoteItems(sourceId, kw)
      if (generation === searchGeneration) remoteSearchItems.value = found || []
    } catch {
      // 请求失败时仍可使用内存中的本地搜索结果。
    }
  },
  { debounce: 320 },
)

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

async function handleDeepLinkAction(act: DeepLinkAction | null) {
  if (!act) return

  // 1. 直链播放：anikino://play?url=...
  if (act.action === 'play' && act.url) {
    try {
      const presetId = act.preset || defaultPresetId.value || 'anime4k'
      await Backend.playDirectURL(act.url, act.title || '', act.subUrl || '', act.startSec || 0, presetId)
      const displayTitle = act.title || '外部直链播放'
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
            streamUrl: act.url,
            versionLabel: '',
            danmakuPath: '',
            subtitles: [],
            played: false,
            positionSec: act.startSec || 0,
            durationSec: 0,
            lastModify: 0,
          },
        ],
        presetId,
      }
    } catch {
      notifyAppError('直链播放启动失败')
    }
    return
  }

  // 2. 全库搜索：anikino://search?q=...
  if (act.action === 'search' && act.query) {
    activePlayer.value = null
    settingsOpen.value = false
    activeDetail.value = null
    activeShelf.value = null
    handleSearchKeywordUpdate(act.query)
    return
  }

  // 3. 页面直达：anikino://go/<tab>
  if (act.action === 'go' && act.target) {
    const target = act.target
    if (target === 'downloads') {
      downloadModalShow.value = true
      return
    }
    if (target === 'settings' || target === 'plugins') {
      activePlayer.value = null
      settingsOpen.value = true
      if (target === 'plugins') {
        await nextTick()
        settingsViewRef.value?.selectGroup('plugins')
      }
      return
    }
    if (
      target === 'home' ||
      target === 'library' ||
      target === 'favorites' ||
      target === 'history' ||
      target === 'sources'
    ) {
      activePlayer.value = null
      handleSelectTab(target)
    }
    return
  }

  // 4. 一键安装插件（必须弹出二次确认框）：anikino://plugin/install?id=... 或 ?url=...
  if (act.action === 'plugin_install') {
    const isStore = Boolean(act.pluginId)
    const targetLabel = isStore ? `官方插件商店：${act.pluginId}` : `外部链接：${act.pluginUrl}`
    const ok = await confirmAction({
      title: isStore ? '确认安装插件' : '确认从外部链接安装插件',
      content: isStore
        ? `外部链接请求安装以下插件，确认后将从官方插件商店下载并安装：\n${targetLabel}`
        : `外部链接请求从第三方地址下载并安装插件包，请仅安装来源可信的插件：\n${targetLabel}`,
      tone: isStore ? 'info' : 'warning',
      confirmText: '确认安装',
      cancelText: '取消',
    })
    if (!ok) return
    try {
      notifyAppInfo?.('正在下载并安装插件...')
      const installed = isStore
        ? await Backend.installPluginFromStore(act.pluginId!)
        : await Backend.installPluginFromURL(act.pluginUrl!)
      await refreshSources()
      void applyActivePluginTheme()
      notifyAppInfo?.(`插件「${installed.manifest?.name || installed.manifest?.id || act.pluginId || '已安装'}」安装成功`)
    } catch (err: any) {
      notifyAppError(err?.message || '安装插件失败')
    }
    return
  }

  // 5. 预填添加播放源（仅打开弹窗预填，绝不静默写入）：anikino://source/add?type=...&name=...&url=...
  if (act.action === 'source_add') {
    activePlayer.value = null
    handleOpenAddSource({
      type: act.sourceType || undefined,
      name: act.sourceName || undefined,
      url: act.sourceUrl || undefined,
      username: act.username || undefined,
    })
    notifyAppInfo?.('已为您预填播放源信息，请核对并补全凭据后保存')
    return
  }

  // 6. 播放遥控：anikino://control/<cmd>
  if (act.action === 'control' && act.command) {
    const cmd = act.command
    try {
      switch (cmd) {
        case 'toggle':
          await Backend.playerTogglePause()
          break
        case 'play':
          await Backend.playerSetPaused(false)
          break
        case 'pause':
          await Backend.playerSetPaused(true)
          break
        case 'mute':
          await Backend.playerToggleMute()
          break
        case 'stop':
          Backend.stopPlayback()
          handlePlayerClosed()
          break
        case 'seek':
          if (act.hasDelta) {
            await Backend.playerSeekRelative(act.delta || 0)
          } else if (act.hasValue) {
            await Backend.playerSeek(act.value || 0)
          }
          break
        case 'volume': {
          if (act.hasDelta) {
            const st = await Backend.getPlaybackState()
            const nextVol = Math.max(0, Math.min(150, Math.round((st.volume || 100) + (act.delta || 0))))
            await Backend.playerSetVolume(nextVol)
          } else if (act.hasValue) {
            const nextVol = Math.max(0, Math.min(150, Math.round(act.value || 0)))
            await Backend.playerSetVolume(nextVol)
          }
          break
        }
        case 'next':
        case 'prev': {
          const cur = activePlayer.value
          if (!cur || !cur.episodes || cur.episodes.length <= 1) break
          const idx = cur.episodes.findIndex((e) => e.id === cur.episodeId)
          if (idx < 0) break
          const targetIdx = cmd === 'next' ? idx + 1 : idx - 1
          if (targetIdx >= 0 && targetIdx < cur.episodes.length) {
            await handlePlayerSwitchEpisode(cur.episodes[targetIdx].id)
          }
          break
        }
      }
    } catch (err: any) {
      notifyAppError(err?.message || '播放控制执行失败')
    }
    return
  }

  // 7. 打开作品 / 定位剧集与时间点：anikino://open?...
  if (act.action === 'open') {
    if (sources.value.length === 0) {
      try {
        sources.value = await Backend.listSources()
      } catch {
        // 忽略
      }
    }

    let resolvedSourceId = ''
    let resolvedItemId = act.itemId || ''
    let resolvedPreview: MediaItem | undefined

    // 优先通过 tmdbId / bangumiId 跨源定位作品
    if (!resolvedItemId && ((act.tmdbId || 0) > 0 || (act.bangumiId || 0) > 0)) {
      try {
        const matched = await Backend.resolveMediaByExternalID(
          act.tmdbId || 0,
          act.bangumiId || 0,
          act.mediaType || '',
        )
        if (matched) {
          resolvedSourceId = matched.sourceId
          resolvedItemId = matched.id
          resolvedPreview = matched
        }
      } catch (err: any) {
        notifyAppError(err?.message || '媒体库中未找到匹配的作品')
        return
      }
    } else {
      const targetSrc =
        sources.value.find((s) => s.id === act.source) ??
        sources.value.find((s) => s.type.toLowerCase() === (act.source || '').toLowerCase()) ??
        sources.value[0]
      if (!targetSrc) return
      resolvedSourceId = targetSrc.id
    }

    if (!resolvedSourceId) return
    settingsOpen.value = false
    activeSourceId.value = resolvedSourceId
    if (!resolvedItemId) {
      activeDetail.value = null
      activeTab.value = 'home'
      refreshItems()
      return
    }

    const wantPlay = Boolean(act.autoplay || (act.episode || 0) > 0 || (act.startSec || 0) > 0)
    if (wantPlay) {
      try {
        const detail = await Backend.getPlayDetail(resolvedSourceId, resolvedItemId)
        if (detail.episodes && detail.episodes.length > 0) {
          let targetEp = detail.episodes[0]
          const wantEp = act.episode || 0
          const hasSeason = (act.season || 0) > 0 || /\bseason=0\b/i.test(act.rawUrl || '')
          if (wantEp > 0) {
            if (hasSeason) {
              targetEp =
                detail.episodes.find(
                  (e) => e.season === (act.season || 0) && Math.abs(e.episode - wantEp) < 0.01,
                ) ??
                detail.episodes.find((e) => Math.abs(e.episode - wantEp) < 0.01) ??
                targetEp
            } else {
              targetEp = detail.episodes.find((e) => Math.abs(e.episode - wantEp) < 0.01) ?? targetEp
            }
          } else if (hasSeason) {
            targetEp = detail.episodes.find((e) => e.season === (act.season || 0)) ?? targetEp
          } else if (detail.lastEpisodeId) {
            targetEp = detail.episodes.find((e) => e.id === detail.lastEpisodeId) ?? targetEp
          }

          const presetId = act.preset || defaultPresetId.value || 'anime4k'
          const startPos = act.startSec || 0
          if (startPos > 0) {
            await Backend.playEpisodeAt(resolvedSourceId, resolvedItemId, targetEp.id, presetId, startPos)
          } else {
            await Backend.playEpisode(resolvedSourceId, resolvedItemId, targetEp.id, presetId)
          }
          const fullTitle =
            targetEp.episodeTitle && targetEp.episodeTitle !== detail.item.title
              ? `${detail.item.title} · ${targetEp.episodeTitle}`
              : detail.item.title
          activeDetail.value = { sourceId: resolvedSourceId, itemId: resolvedItemId, preview: detail.item }
          activePlayer.value = {
            sourceId: resolvedSourceId,
            itemId: resolvedItemId,
            episodeId: targetEp.id,
            title: fullTitle,
            media: detail.item,
            episodes: detail.episodes,
            presetId,
          }
          return
        }
      } catch {
        // 拉取失败则回退到详情页展示
      }
    }

    activePlayer.value = null
    activeDetail.value = {
      sourceId: resolvedSourceId,
      itemId: resolvedItemId,
      preview: resolvedPreview,
    }
  }
}

let stopDeepLinkListener: (() => void) | null = null
let stopScanProgressListener: (() => void) | null = null
let stopWebDAVSyncListener: (() => void) | null = null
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
  const { message: appMessage } = createDiscreteApi(['message'], {
    configProviderProps: computed(() => ({
      theme: naiveTheme.value,
      themeOverrides: naiveThemeOverrides.value,
      locale: zhCN,
      dateLocale: dateZhCN,
    })),
    messageProviderProps: {
      containerStyle: { top: '66px' },
    },
  })
  notifyAppError = (msg: string) => {
    appMessage.error(msg)
  }
  notifyAppInfo = (msg: string) => {
    appMessage.info(msg)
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
  stopWebDAVSyncListener = events.webdavSync.on((res) => {
    if (res?.action === 'auto-error' || res?.error) {
      appMessage.warning(`自动云同步失败：${res.error || '请检查云同步配置'}`, { duration: 5000 })
      return
    }
    if (res?.summary) {
      appMessage.info(`云同步已更新：${res.summary}`, { duration: 4000 })
    }
    void Backend.getSettings()
      .then((cfg) => {
        if (cfg) handleSettingsSaved(cfg)
      })
      .catch(() => {})
    void refreshSources()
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
    <NMessageProvider :container-style="{ top: '66px' }">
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
            :source-id="activePlayer.sourceId"
            :item-id="activePlayer.itemId"
            :episode-id="activePlayer.episodeId"
            :title="activePlayer.title"
            :media="activePlayer.media"
            :episodes="activePlayer.episodes"
            :presets="presets"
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
            :shelf-title="activeShelf?.title"
            :shelf-sub-tab="shelfSubTab"
            :can-go-back="canGoBack"
            :back-label="backLabel"
            :sources="sources"
            :search-keyword="searchKeyword"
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
            @submit-search="handleSearchSubmit"
            @back-detail="handleGoBack"
            @refresh="handleTopRefresh"
            @cancel-scan="handleCancelScan"
            @clear-finished-scans="handleClearFinishedScans"
            @lock-privacy="handleLockPrivacy"
            @open-downloads="downloadModalShow = true"
          />

          <main class="app-main">
            <div v-show="!settingsOpen && !detailVisible && !activeShelf" class="main-tab-layer">
              <Transition name="page-fade" mode="out-in">
                <HistoryView
                  v-if="activeTab === 'history'"
                  key="tab:history"
                  :records="watchHistory"
                  :active-source-id="activeSourceId"
                  :sources="sources"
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
                  :visible="!detailVisible && !activeShelf && !activePlayer"
                  :items="baseBrowseItems"
                  :continue-watching="continueWatching"
                  :shelves="homeShelves"
                  :schedule="animeSchedule"
                  :ui-prefs="uiPrefs"
                  :is-dark="isDark"
                  :loading="loadingItems"
                  :has-sources="sources.length > 0"
                  :load-error="loadError"
                  :title="mainTabTitle"
                  :keyword="searchKeyword"
                  :mode="activeTab === 'favorites' ? 'favorites' : activeTab === 'library' ? 'library' : 'home'"
                  shelf-sub-tab="all"
                  :actor-filter="actorFilter"
                  @open-detail="handleOpenDetail"
                  @open-batch-download="handleOpenBatchDownload"
                  @open-shelf="handleOpenShelf"
                  @quick-play="handleQuickPlay"
                  @add-source="handleOpenAddSource"
                  @clear-actor="actorFilter = ''"
                  @switch-tab="(tab) => (activeTab = tab)"
                  @refresh="refreshItems()"
                />
              </Transition>
            </div>

            <!-- 独立二级媒体库覆盖层：进入媒体库时不销毁首页，进入详情页或设置页时不销毁二级媒体库 -->
            <div v-if="activeShelf" v-show="!settingsOpen && !detailVisible" class="shelf-overlay-layer">
              <HomeView
                :key="'shelf:' + activeShelf.id"
                :visible="!settingsOpen && !detailVisible && !activePlayer"
                :items="shelfBrowseItems"
                :continue-watching="continueWatching"
                :shelves="homeShelves"
                :schedule="animeSchedule"
                :ui-prefs="uiPrefs"
                :is-dark="isDark"
                :loading="loadingItems"
                :has-sources="sources.length > 0"
                :title="activeShelf.title"
                :keyword="searchKeyword"
                mode="library"
                :shelf-sub-tab="shelfSubTab"
                :shelf-source-id="activeShelf.sourceId"
                :shelf-id="activeShelf.id"
                actor-filter=""
                @open-detail="handleOpenDetail"
                @open-batch-download="handleOpenBatchDownload"
                @open-shelf="handleOpenShelf"
                @quick-play="handleQuickPlay"
                @add-source="handleOpenAddSource"
                @clear-actor="actorFilter = ''"
                @switch-tab="(tab) => (activeTab = tab)"
                @refresh="handleOpenShelf(activeShelf, true)"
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
                :presets="presets"
                :default-preset-id="defaultPresetId"
                :show-original-title="uiPrefs.showOriginalTitle"
                :download-tasks="downloadTasks"
                @back="handleGoBack"
                @favorite-changed="refreshItems"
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
                  :presets="presets"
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
