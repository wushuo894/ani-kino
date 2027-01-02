<script setup lang="ts">
import defaultKeybindings from '../../internal/model/default_keybindings.json'
import { version as bundledAppVersion } from '../../mygo.json'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useIntervalFn } from '@vueuse/core'
import { confirmAction } from '../composables/useConfirmDialog'
import { NButton, NIcon, useMessage } from 'naive-ui'
import {
  ChatbubbleEllipsesOutline,
  CloseOutline,
  CloudDownloadOutline,
  ColorPaletteOutline,
  CubeOutline,
  GlobeOutline,
  HardwareChipOutline,
  InformationCircleOutline,
  LanguageOutline,
  LibraryOutline,
  LockClosedOutline,
  PlayCircleOutline,
  SaveOutline,
  SettingsOutline,
} from '@vicons/ionicons5'
import { useTheme, type ThemeMode } from '../composables/useTheme'
import { useAccent } from '../composables/useAccent'
import HomeShelfSortModal from '../components/settings/HomeShelfSortModal.vue'
import PinCodeInput from '../components/common/PinCodeInput.vue'
import PageLoadingLogo from '../components/common/PageLoadingLogo.vue'
import PlayerAssetGuideModal from '../components/settings/PlayerAssetGuideModal.vue'
import SettingsAboutPane from '../components/settings/SettingsAboutPane.vue'
import SettingsAppearancePane from '../components/settings/SettingsAppearancePane.vue'
import SettingsDanmakuPane from '../components/settings/SettingsDanmakuPane.vue'
import SettingsDownloadPane from '../components/settings/SettingsDownloadPane.vue'
import SettingsEnginePane from '../components/settings/SettingsEnginePane.vue'
import SettingsGeneralPane from '../components/settings/SettingsGeneralPane.vue'
import SettingsNetworkPane from '../components/settings/SettingsNetworkPane.vue'
import SettingsPlaybackPane from '../components/settings/SettingsPlaybackPane.vue'
import SettingsPluginsPane from '../components/settings/SettingsPluginsPane.vue'
import SettingsScraperPane from '../components/settings/SettingsScraperPane.vue'
import SettingsSubtitlePane from '../components/settings/SettingsSubtitlePane.vue'
import WebDAVSyncModal from '../components/settings/WebDAVSyncModal.vue'
import { mergeHomeShelves, readHomeShelfCatalog, writeHomeShelfCatalog } from '../utils/homeShelves'
import {
  App,
  events,
  type AppSettings,
  type ImageCacheStats,
  type MediaShelf,
  type MediaSource,
  type PlayerRuntimeStatus,
  type PrivacyStatus,
} from '../mygo'

type SettingGroup = 'appearance' | 'engine' | 'playback' | 'subtitle' | 'danmaku' | 'scraper' | 'download' | 'plugins' | 'network' | 'general' | 'about'

const props = defineProps<{
  sources: MediaSource[]
  privacyStatus?: PrivacyStatus
  openPluginUpdates?: boolean
  readCachedHomeShelves: (sourceId: string) => MediaShelf[]
}>()

const emit = defineEmits<{
  'settings-saved': [cfg: AppSettings]
  'status-updated': [status: PlayerRuntimeStatus]
  'check-updates': []
  'open-sources': []
  'sources-changed': []
  'privacy-changed': [status: PrivacyStatus]
  'request-unlock': []
  'lock-privacy': []
}>()

const message = useMessage()
const { isDark, setThemeMode } = useTheme()
const { setAccentColor } = useAccent()

const DEFAULT_SETTINGS: AppSettings = {
  theme: 'system',
  accentColor: 'indigo',
  enableMonetBg: true,
  defaultHomeSourceId: '',
  defaultStartTab: 'home',
  homeShowHero: true,
  homeShowContinue: true,
  homeShowSchedule: true,
  homeShowMyMedia: true,
  myMediaCoverStyle: 'wall',
  homeSectionOrder: ['continue', 'schedule', 'mymedia', 'shelves'],
  homeShelfOrder: [],
  homeHiddenShelves: [],
  homeHiddenMediaShelves: [],
  historyHiddenShelves: [],
  continueHiddenShelves: [],
  searchHiddenShelves: [],
  relatedHiddenShelves: [],
  heroExcludedShelves: [],
  heroAutoPlay: true,
  heroAutoPlaySec: 8,
  posterDensity: 'normal',
  defaultSortBy: 'updated',
  showPosterBadges: true,
  showRatingBadge: true,
  showOriginalTitle: false,
  rememberWindowBounds: true,
  enableTray: false,
  closeToTray: true,
  enableSystemNotify: true,
  windowWidth: 1280,
  windowHeight: 820,
  windowX: -1,
  windowY: -1,
  anime4kMode: 'off',
  deband: false,
  hdrMode: 'auto',
  hdrTargetPeak: 0,
  highQualityScale: false,
  hwdecMode: 'auto-safe',
  interpolation: false,
  iccProfileAuto: true,
  aspectMode: 'auto',
  videoBrightness: 0,
  videoContrast: 0,
  videoSaturation: 0,
  videoGamma: 0,
  playbackEngine: 'libmpv',
  libmpvPath: '',
  avDolbyVisionMode: 'auto',
  avMetalFXUpscale: false,
  avAllowAirPlay: true,
  avMultiAudioMode: 'auto',
  avSurroundMode: 'spatial',
  avFlacMode: 'alac',
  avForwardBufferSec: 0,
  avLiveCacheLimitMb: 1536,
  audioNormalize: true,
  audioPassthrough: false,
  audioPitchCorrection: true,
  maxVolume: 150,
  rememberVolume: true,
  lastVolume: 100,
  lastMuted: false,
  defaultSpeed: 1.0,
  seekStepSec: 5,
  holdSpeed: 2.0,
  showPlaybackSpeed: false,
  showPlayerChapters: true,
  showSeekPreview: true,
  demuxerCacheMb: 256,
  cacheMode: 'memory',
  cacheReadAheadSec: 120,
  prefetchNextEpisode: false,
  multiThreadStream: false,
  multiThreadConns: 4,
  embyMaxBitrateMbps: 0,
  preferAudioLang: 'jpn,ja,jp',
  preferSubtitleLang: 'chs,sc,zh-hans,zho,chi,zh',
  subScale: 1.0,
  subPos: 100,
  subAssOverride: 'no',
  subUseMargins: false,
  subAvoidControls: false,
  aiSubProvider: 'openai',
  aiSubBaseUrl: 'https://api.deepseek.com/v1',
  aiSubApiKey: '',
  aiSubModel: 'deepseek-chat',
  aiSubTargetLang: '简体中文',
  aiSubBilingual: true,
  autoPlayNext: true,
  skipIntroEnabled: true,
  autoSkipIntro: false,
  autoSkipCredits: false,
  danmakuEnabled: true,
  danmakuRenderer: 'auto',
  danmakuHeatmap: false,
  danmakuDisabledShelves: [],
  danmakuApiEnabled: false,
  danmakuApiTimeoutSec: 15,
  danmakuApiSources: [],
  danmakuOpacity: 80,
  danmakuFontSize: 38,
  danmakuAreaPct: 50,
  danmakuSpeed: 1.0,
  danmakuBlockTop: false,
  danmakuBlockBottom: false,
  danmakuBlockScroll: false,
  danmakuBlockKeywords: '',
  bangumiToken: '',
  bangumiAutoSync: false,
  keybindings: { ...defaultKeybindings },
  screenshotDir: '',
  screenshotFormat: 'png',
  screenshotIncludeSub: true,
  proxyEnabled: false,
  proxyUrl: '',
  proxyNoProxy: '',
  proxyAllowLan: false,
  proxyBypassPlayer: false,
  enableLocalScrape: true,
  scraperPriority: [],
  tmdbApiKey: '',
  tmdbLanguage: 'zh-CN',
  scrapeThreads: 4,
  scrapeSkipExisting: true,
  scrapeWriteNfo: false,
  scrapeDownloadImages: false,
  scrapeMaxBackdrops: 3,
  imageCacheMaxMb: 2048,
  downloadDir: '',
  downloadMovieTemplate: '${initial}/${title} (${year})/${filename}',
  downloadSeriesTemplate: '${initial}/${title} (${year})/Season ${season00}/${filename}',
  downloadMaxConcurrent: 2,
  downloadSpeedLimitMb: 0,
  downloadWithSubtitles: true,
  downloadPauseOnPlay: true,
  downloadNotifyMode: 'batch',
  downloadAutoResume: true,
  downloadPreventSleep: true,
  downloadConflictPolicy: 'auto',
  downloadMaxRetries: 3,
  downloadCleanEmptyDirs: true,
}

const activeGroup = ref<SettingGroup>(props.openPluginUpdates ? 'plugins' : 'appearance')
const viewportRef = ref<HTMLElement | null>(null)

watch(activeGroup, () => {
  viewportRef.value?.scrollTo({ top: 0 })
})
const settings = ref<AppSettings>({ ...DEFAULT_SETTINGS })
const status = ref<PlayerRuntimeStatus | null>(null)
const cacheStats = ref<ImageCacheStats>()
let cacheStatsRequest = 0
let settingsRequest = 0
let playerStatusRequest = 0
const appVersion = ref(bundledAppVersion)
const saving = ref(false)
const clearingAssets = ref(false)
const showManualImportModal = ref(false)
const { resume: startAssetPoll, pause: stopAssetPoll } = useIntervalFn(
  async () => {
    const st = await App.getPlayerStatus()
    status.value = st
    emit('status-updated', st)
    if (!st.downloading) {
      stopAssetPoll()
      if (st.downloadError) {
        message.error(st.downloadError)
      } else if (isAVPlayerEngine.value) {
        message.success('AVPlayer 辅助组件（FFmpeg / libass / 兜底字体）已就绪')
      } else {
        message.success(`播放内核、超分着色器（${st.shaderCount} 个 GLSL）与兜底字体已就绪`)
      }
    }
  },
  500,
  { immediate: false },
)

const navGroups: { id: SettingGroup; label: string; icon: any }[] = [
  { id: 'appearance', label: '外观与首页', icon: ColorPaletteOutline },
  { id: 'engine', label: '内核与画质', icon: HardwareChipOutline },
  { id: 'playback', label: '播放与操控', icon: PlayCircleOutline },
  { id: 'subtitle', label: '字幕与 AI', icon: LanguageOutline },
  { id: 'danmaku', label: '弹幕与追番', icon: ChatbubbleEllipsesOutline },
  { id: 'scraper', label: '刮削与媒体', icon: LibraryOutline },
  { id: 'download', label: '媒体下载', icon: CloudDownloadOutline },
  { id: 'plugins', label: '插件与商店', icon: CubeOutline },
  { id: 'network', label: '网络与缓冲', icon: GlobeOutline },
  { id: 'general', label: '常规与隐私', icon: SettingsOutline },
  { id: 'about', label: '关于', icon: InformationCircleOutline },
]

const savedSnapshot = ref('')
const isDirty = computed(() => Boolean(savedSnapshot.value && JSON.stringify(settings.value) !== savedSnapshot.value))

const allHomeShelves = ref<MediaShelf[]>([])
const loadingHomeShelves = ref(false)
const shelfSources = computed(() => props.sources.filter(source => !source.hidden || props.privacyStatus?.unlocked))
const shelfSnapshots = new Map<string, MediaShelf[]>()
let shelfRequest = 0
// 媒体下载路径模板与实时预览
// 隐私锁 PIN 码管理弹窗状态
const showPrivacyPinModal = ref(false)
const privacyPinMode = ref<'set' | 'change' | 'remove'>('set')
const privacyOldPin = ref('')
const privacyNewPin = ref('')
const privacyConfirmPin = ref('')
const privacyPinSaving = ref(false)
const privacyPinError = ref('')
const privacyOldPinRef = ref<InstanceType<typeof PinCodeInput> | null>(null)
const privacyNewPinRef = ref<InstanceType<typeof PinCodeInput> | null>(null)
const privacyConfirmPinRef = ref<InstanceType<typeof PinCodeInput> | null>(null)

function openPrivacyPinModal(mode: 'set' | 'change' | 'remove') {
  privacyPinMode.value = mode
  privacyOldPin.value = ''
  privacyNewPin.value = ''
  privacyConfirmPin.value = ''
  privacyPinError.value = ''
  showPrivacyPinModal.value = true
  void nextTick(() => {
    window.setTimeout(() => {
      if (!showPrivacyPinModal.value) return
      if (mode === 'set') {
        privacyNewPinRef.value?.focus()
      } else {
        privacyOldPinRef.value?.focus()
      }
    }, 60)
  })
}

function handleOldPinComplete() {
  if (privacyPinMode.value === 'remove') {
    void submitPrivacyPinModal()
  } else {
    privacyNewPinRef.value?.focus()
  }
}

function handleNewPinComplete() {
  privacyConfirmPinRef.value?.focus()
}

async function submitPrivacyPinModal() {
  if (privacyPinSaving.value) return
  privacyPinError.value = ''
  const oldP = privacyOldPin.value.trim()
  const newP = privacyNewPin.value.trim()
  const confirmP = privacyConfirmPin.value.trim()

  if (privacyPinMode.value !== 'set' && !oldP) {
    privacyPinError.value = '请输入当前隐私锁密码'
    return
  }
  if (privacyPinMode.value !== 'remove') {
    if (!/^\d{4}$/.test(newP)) {
      privacyPinError.value = '隐私锁密码需为 4 位纯数字'
      return
    }
    if (newP !== confirmP) {
      privacyPinError.value = '两次输入的新密码不一致'
      return
    }
  }

  privacyPinSaving.value = true
  try {
    const status = await App.setPrivacyPin(oldP, privacyPinMode.value === 'remove' ? '' : newP)
    emit('privacy-changed', status)
    showPrivacyPinModal.value = false
    if (privacyPinMode.value === 'remove') {
      message.success('已关闭隐私锁密码保护')
    } else if (privacyPinMode.value === 'change') {
      message.success('隐私锁密码已修改')
    } else {
      message.success('隐私锁密码已开启，重启应用后将自动重新锁定')
    }
  } catch (err: any) {
    privacyPinError.value = err?.message || '保存失败'
  } finally {
    privacyPinSaving.value = false
  }
}

const showShelfModal = ref(false)
const shelfModalMode = ref<'sort' | 'visibility'>('sort')
const shelfVisibilitySummary = computed(() => {
  const total = allHomeShelves.value.length
  if (loadingHomeShelves.value && total === 0) return '正在读取媒体库列表...'
  return '按展示位置设置媒体库显隐'
})

// 两个入口共享媒体库列表，各自编辑对应的设置。
function openShelfModal(mode: 'sort' | 'visibility') {
  shelfModalMode.value = mode
  showShelfModal.value = true
}

// 旧版首页缓存可提供目录和预览图，新目录快照则优先决定哪些媒体库仍存在。
function cachedShelvesForSource(sourceId: string): MediaShelf[] {
  const previous = shelfSnapshots.get(sourceId)
  if (previous) return previous
  const catalog = readHomeShelfCatalog(sourceId)
  const homeShelves = props.readCachedHomeShelves(sourceId)
  if (!catalog) return homeShelves
  const homeById = new Map(homeShelves.map(shelf => [shelf.id, shelf]))
  return catalog.map(shelf => {
    const homeShelf = homeById.get(shelf.id)
    return homeShelf ? { ...homeShelf, ...shelf, coverUrl: homeShelf.coverUrl, items: homeShelf.items } : shelf
  })
}

// 先用本地快照填充设置页，再按来源合并实时结果；失败项保留上次数据。
async function loadAllHomeShelves() {
  const request = ++shelfRequest
  const sources = shelfSources.value
  const visibleIds = new Set(sources.map(source => source.id))
  for (const id of shelfSnapshots.keys()) {
    if (!visibleIds.has(id)) shelfSnapshots.delete(id)
  }
  allHomeShelves.value = sources.flatMap(source => cachedShelvesForSource(source.id))
  if (sources.length === 0 || (!showShelfModal.value && activeGroup.value !== 'danmaku')) {
    loadingHomeShelves.value = false
    return
  }

  loadingHomeShelves.value = true
  try {
    const results = await App.listHomeShelvesBySource('')
    if (request !== shelfRequest) return
    const visibleResults = results.filter(result => visibleIds.has(result.sourceId))
    for (const result of visibleResults) {
      if (!result.unavailable) shelfSnapshots.set(result.sourceId, result.shelves ?? [])
    }
    allHomeShelves.value = mergeHomeShelves(visibleResults, allHomeShelves.value, cachedShelvesForSource)
    writeHomeShelfCatalog(visibleResults, sources)
  } catch {
    // 整次查询失败也保留已显示的快照。
  } finally {
    if (request === shelfRequest) loadingHomeShelves.value = false
  }
}

watch(
  [
    () => JSON.stringify(shelfSources.value.map(source => [source.id, Boolean(source.hidden)])),
    () => showShelfModal.value || activeGroup.value === 'danmaku',
  ],
  () => { void loadAllHomeShelves() },
  { immediate: true },
)
// 播放器状态独立更新，读取失败时保留上一次状态。
async function refreshPlayerStatus() {
  const request = ++playerStatusRequest
  const result = await App.getPlayerStatus().catch(() => undefined)
  if (request !== playerStatusRequest || !result) return
  status.value = result
  emit('status-updated', result)
}

// 缓存统计会遍历文件，进入对应分组后再后台读取。
async function refreshCacheStats() {
  const request = ++cacheStatsRequest
  const result = await App.getImageCacheStats().catch(() => undefined)
  if (request === cacheStatsRequest && result) cacheStats.value = result
}

// 清理缓存后的统计优先于仍在运行的旧查询。
function applyCacheStats(stats: ImageCacheStats) {
  cacheStatsRequest++
  cacheStats.value = stats
}

watch(activeGroup, (group) => {
  if (group === 'scraper') void refreshCacheStats()
})

// 配置一到就显示表单，忽略旧请求以及云同步期间开始的本地编辑。
async function loadSettings(keepEdits = false) {
  const request = ++settingsRequest
  void refreshPlayerStatus()
  try {
    const cfg = await App.getSettings()
    if (request !== settingsRequest || (keepEdits && (isDirty.value || saving.value))) return
    const merged = { ...DEFAULT_SETTINGS, ...cfg }
    // 若已保存的默认首页源已被删除，界面自动回退为全部播放源
    if (merged.defaultHomeSourceId && !props.sources.some((s) => s.id === merged.defaultHomeSourceId)) {
      merged.defaultHomeSourceId = ''
    }
    if (!Array.isArray(merged.homeSectionOrder) || merged.homeSectionOrder.length === 0) {
      merged.homeSectionOrder = [...DEFAULT_SETTINGS.homeSectionOrder]
    }
    if (!Array.isArray(merged.homeShelfOrder)) {
      merged.homeShelfOrder = []
    }
    if (!Array.isArray(merged.homeHiddenShelves)) {
      merged.homeHiddenShelves = []
    }
    if (!Array.isArray(merged.homeHiddenMediaShelves)) {
      merged.homeHiddenMediaShelves = []
    }
    if (!Array.isArray(merged.historyHiddenShelves)) {
      merged.historyHiddenShelves = []
    }
    if (!Array.isArray(merged.continueHiddenShelves)) {
      merged.continueHiddenShelves = []
    }
    if (!Array.isArray(merged.searchHiddenShelves)) {
      merged.searchHiddenShelves = []
    }
    if (!Array.isArray(merged.relatedHiddenShelves)) {
      merged.relatedHiddenShelves = []
    }
    if (!Array.isArray(merged.heroExcludedShelves)) {
      merged.heroExcludedShelves = []
    }
    settings.value = merged
    savedSnapshot.value = JSON.stringify(settings.value)
  } catch (err) {
    if (request !== settingsRequest || (keepEdits && (isDirty.value || saving.value))) return
    if (!savedSnapshot.value) savedSnapshot.value = JSON.stringify(settings.value)
    message.error(err instanceof Error ? err.message : '读取设置失败')
  }
}

async function handleExportBackup() {
  if (isDirty.value) {
    const ok = await handleSave()
    if (!ok) return
  }
  try {
    const saved = await App.exportConfigBackup()
    if (saved) message.success(`已导出配置备份：${saved.split(/[/\\]/).pop()}`)
  } catch (err: any) {
    message.error(err?.message || '导出配置失败')
  }
}

async function handleImportBackup() {
  try {
    // 取消选择时摘要为空，部分成功时保留具体警告并刷新已恢复的内容。
    const { summary, partial } = await App.importConfigBackup()
    if (summary) {
      if (partial) message.warning(summary, { duration: 8000 })
      else message.success(summary)
      await loadSettings()
      emit('settings-saved', settings.value)
      emit('sources-changed')
    }
  } catch (err: any) {
    message.error(err?.message || '导入配置失败')
  }
}

const showWebDAVSyncModal = ref(false)

async function openWebDAVSyncModal() {
  if (isDirty.value) {
    const ok = await handleSave()
    if (!ok) return
  }
  showWebDAVSyncModal.value = true
}

async function handleShelfModalDone() {
  showShelfModal.value = false
  if (isDirty.value) {
    await handleSave()
  }
}

async function handleWebDAVSynced() {
  await loadSettings()
  emit('settings-saved', settings.value)
  emit('sources-changed')
}

async function handleExportDiagnostics() {
  try {
    const saved = await App.exportDiagnosticsZip()
    if (saved) message.success(`已导出诊断包：${saved.split(/[/\\]/).pop()}`)
  } catch (err: any) {
    message.error(err?.message || '导出诊断包失败')
  }
}

function handleCheckUpdates() {
  emit('check-updates')
}

async function handleSave(): Promise<boolean> {
  if (!savedSnapshot.value) return false
  saving.value = true
  try {
    const sent = JSON.stringify(settings.value)
    const base = JSON.parse(savedSnapshot.value || sent) as AppSettings
    const submitted = JSON.parse(sent) as AppSettings
    const saved = await App.saveSettingsEdit(submitted, base)
    // 保留保存期间的新编辑，并把后端合并的主题、代理值更新到未继续编辑的组。
    const current = settings.value
    if (JSON.stringify(current) === sent) {
      settings.value = saved
    } else {
      if (current.theme === submitted.theme && current.accentColor === submitted.accentColor) {
        Object.assign(current, { theme: saved.theme, accentColor: saved.accentColor })
      }
      if (current.proxyEnabled === submitted.proxyEnabled && current.proxyUrl === submitted.proxyUrl
        && current.proxyNoProxy === submitted.proxyNoProxy && current.proxyAllowLan === submitted.proxyAllowLan) {
        Object.assign(current, {
          proxyEnabled: saved.proxyEnabled,
          proxyUrl: saved.proxyUrl,
          proxyNoProxy: saved.proxyNoProxy,
          proxyAllowLan: saved.proxyAllowLan,
        })
      }
    }
    savedSnapshot.value = JSON.stringify(saved)
    emit('settings-saved', saved)
    void refreshPlayerStatus()
    // 仅在统计可见时重查，给缓存清理留出时间。
    if (activeGroup.value === 'scraper') {
      setTimeout(() => {
        if (viewportRef.value && activeGroup.value === 'scraper') void refreshCacheStats()
      }, 350)
    }
    message.success('设置已保存')
    return true
  } catch (err: any) {
    message.error(err?.message || '保存设置失败')
    return false
  } finally {
    saving.value = false
  }
}

function handleDiscard() {
  if (!savedSnapshot.value) return
  try {
    const prev = JSON.parse(savedSnapshot.value) as AppSettings
    settings.value = { ...DEFAULT_SETTINGS, ...prev }
    if (prev.theme === 'system' || prev.theme === 'dark' || prev.theme === 'light') {
      setThemeMode(prev.theme as ThemeMode)
    }
    setAccentColor(prev.accentColor || 'indigo', isDark.value)
    message.info('已放弃未保存的更改')
  } catch {
    // 忽略解析异常
  }
}

const openPluginUpdatesOnly = ref(Boolean(props.openPluginUpdates))
const isAVPlayerEngine = computed(
  () => Boolean(status.value?.avPlayerAvailable && settings.value?.playbackEngine === 'avplayer'),
)

// 离开插件页后恢复常规插件入口。
watch(activeGroup, group => {
  if (group !== 'plugins') openPluginUpdatesOnly.value = false
})

defineExpose({
  isDirty,
  save: handleSave,
  discard: handleDiscard,
  selectGroup: (group: SettingGroup) => {
    openPluginUpdatesOnly.value = false
    activeGroup.value = group
  },
})

async function startDownloadAssets() {
  try {
    await App.downloadPlayerAssets()
    stopAssetPoll()
    startAssetPoll()
  } catch (err: any) {
    message.error(err?.message || '启动下载失败')
  }
}

async function startDownloadAVAssets() {
  try {
    await App.downloadPlayerAVAssets()
    stopAssetPoll()
    startAssetPoll()
  } catch (err: any) {
    message.error(err?.message || '启动下载失败')
  }
}

async function startDownloadAVLibass() {
  try {
    await App.downloadPlayerAVLibass()
    stopAssetPoll()
    startAssetPoll()
  } catch (err: any) {
    message.error(err?.message || '启动下载失败')
  }
}

async function confirmClearAssets() {
  const ok = await confirmAction({
    title: '删除内核与资源',
    content: '确定删除已下载的 libmpv 内核、内置 FFmpeg、Anime4K 超分着色器与兜底字体？系统通过 Homebrew 安装的 FFmpeg 不受影响。',
    tone: 'danger',
    confirmText: '删除',
  })
  if (ok) {
    await handleClearAssets()
  }
}

async function handleClearAssets() {
  clearingAssets.value = true
  try {
    await App.clearPlayerAssets()
    const st = await App.getPlayerStatus()
    status.value = st
    emit('status-updated', st)
    message.success('已删除内置播放内核、超分着色器与兜底字体')
  } catch (err: any) {
    message.error(err?.message || '删除内核与资源失败')
  } finally {
    clearingAssets.value = false
  }
}

function openManualImportModal() {
  showManualImportModal.value = true
}

function handleGuideStatusUpdated(st: PlayerRuntimeStatus) {
  status.value = st
  emit('status-updated', st)
}

let stopWebDAVSyncListener: (() => void) | null = null

onMounted(() => {
  void loadSettings()
  void App.getAppVersion().then(version => { if (version) appVersion.value = version }).catch(() => {})
  // 后台自动云同步拉取完成后，若当前页面没有未保存的本地编辑，则刷新设置副本以免旧值回写远端。
  stopWebDAVSyncListener = events.webdavSync.on((res) => {
    if (res?.action === 'auto-pull' || res?.action === 'pull' || res?.action === 'restore') {
      if (!isDirty.value && !saving.value) {
        void loadSettings(true)
      }
    }
  })
})

onBeforeUnmount(() => {
  settingsRequest++
  playerStatusRequest++
  cacheStatsRequest++
  shelfRequest++
  stopWebDAVSyncListener?.()
  stopWebDAVSyncListener = null
})
</script>

<template>
  <div ref="viewportRef" class="settings-viewport">
    <div class="settings-container">
      <!-- 左侧轻量分组导航 -->
      <aside class="settings-nav">
        <div class="settings-nav-title">偏好设置</div>
        <button
          v-for="g in navGroups"
          :key="g.id"
          type="button"
          class="settings-nav-item"
          :class="{ active: activeGroup === g.id }"
          @click="activeGroup = g.id"
        >
          <NIcon :size="16"><component :is="g.icon" /></NIcon>
          <span>{{ g.label }}</span>
        </button>

        <div class="settings-nav-save">
          <NButton type="primary" block round :disabled="!savedSnapshot" :loading="saving" @click="handleSave">
            <template #icon>
              <NIcon><SaveOutline /></NIcon>
            </template>
            {{ isDirty ? '保存更改' : '保存设置' }}
            <span v-if="isDirty" class="dirty-dot" />
          </NButton>
          <div v-if="isDirty" class="nav-dirty-hint">有未保存的更改</div>
        </div>
      </aside>

      <!-- 右侧分组设置内容区 -->
      <div class="settings-body">
        <PageLoadingLogo v-if="!savedSnapshot" show label="正在读取设置" compact />

        <!-- 1. 外观与首页 -->
        <SettingsAppearancePane
          v-else-if="activeGroup === 'appearance'"
          :settings="settings"
          :all-home-shelves="allHomeShelves"
          :shelf-visibility-summary="shelfVisibilitySummary"
          @open-shelf-sort="openShelfModal('sort')"
          @open-shelf-visibility="openShelfModal('visibility')"
        />

        <!-- 2. 内核与画质 -->
        <SettingsEnginePane
          v-else-if="activeGroup === 'engine'"
          :settings="settings"
          :status="status"
          :clearing-assets="clearingAssets"
          @start-download="startDownloadAssets"
          @start-download-av="startDownloadAVAssets"
          @start-download-av-libass="startDownloadAVLibass"
          @open-manual-import="openManualImportModal"
          @confirm-clear-assets="confirmClearAssets"
        />

        <!-- 3. 播放与操控 -->
        <SettingsPlaybackPane
          v-else-if="activeGroup === 'playback'"
          :settings="settings"
          :default-keybindings="DEFAULT_SETTINGS.keybindings || {}"
          :is-av-player="isAVPlayerEngine"
        />

        <!-- 3B. 字幕与 AI -->
        <SettingsSubtitlePane
          v-else-if="activeGroup === 'subtitle'"
          :settings="settings"
          :is-av-player="isAVPlayerEngine"
        />

        <!-- 4. 弹幕与追番 -->
        <SettingsDanmakuPane
          v-else-if="activeGroup === 'danmaku'"
          :settings="settings"
          :shelves="allHomeShelves"
          :sources="sources"
          :loading-shelves="loadingHomeShelves"
        />

        <!-- 5. 刮削与媒体 -->
        <SettingsScraperPane
          v-else-if="activeGroup === 'scraper'"
          :settings="settings"
          :cache-stats="cacheStats"
          @open-sources="emit('open-sources')"
          @open-plugins="activeGroup = 'plugins'"
          @update:cache-stats="applyCacheStats"
        />

        <!-- 6. 媒体下载 -->
        <SettingsDownloadPane
          v-else-if="activeGroup === 'download'"
          :settings="settings"
        />

        <!-- 6.5 插件与商店 -->
        <SettingsPluginsPane
          v-else-if="activeGroup === 'plugins'"
          :open-updates-only="openPluginUpdatesOnly"
          @plugins-changed="emit('sources-changed')"
        />

        <!-- 7. 网络与缓冲 -->
        <SettingsNetworkPane
          v-else-if="activeGroup === 'network'"
          :settings="settings"
          :is-av-player="isAVPlayerEngine"
        />

        <!-- 8. 常规与隐私 -->
        <SettingsGeneralPane
          v-else-if="activeGroup === 'general'"
          :settings="settings"
          :sources="sources"
          :privacy-status="privacyStatus"
          @open-pin-modal="openPrivacyPinModal"
          @open-webdav-modal="openWebDAVSyncModal"
          @lock-privacy="emit('lock-privacy')"
          @request-unlock="emit('request-unlock')"
          @export-backup="handleExportBackup"
          @import-backup="handleImportBackup"
          @export-diagnostics="handleExportDiagnostics"
        />

        <!-- 7. 关于 -->
        <SettingsAboutPane
          v-else
          :app-version="appVersion"
          :status="status"
          @check-updates="handleCheckUpdates"
          @export-diagnostics="handleExportDiagnostics"
        />
      </div>
    </div>

    <!-- 底部未保存更改悬浮提示条 -->
    <div v-if="isDirty" class="unsaved-bar" role="status" aria-live="polite">
      <div class="unsaved-bar-text">
        <span class="unsaved-bar-dot" />
        <span>检测到未保存的设置更改</span>
      </div>
      <div class="unsaved-bar-actions">
        <NButton size="small" secondary round :disabled="saving" @click="handleDiscard">
          放弃更改
        </NButton>
        <NButton size="small" type="primary" round :loading="saving" @click="handleSave">
          <template #icon>
            <NIcon><SaveOutline /></NIcon>
          </template>
          保存设置
        </NButton>
      </div>
    </div>

    <!-- 手动下载与导入播放资源指引弹窗 -->
    <PlayerAssetGuideModal
      v-model:show="showManualImportModal"
      :status="status"
      :is-av-player="isAVPlayerEngine"
      @status-updated="handleGuideStatusUpdated"
    />

    <!-- 首页媒体库排序和隐藏管理复用列表、搜索与来源筛选。 -->
    <HomeShelfSortModal
      v-model:show="showShelfModal"
      :mode="shelfModalMode"
      :shelves="allHomeShelves"
      :sources="sources"
      :loading="loadingHomeShelves"
      :shelf-order="settings.homeShelfOrder || []"
      :hidden-shelves="settings"
      @update:shelf-order="(v) => (settings.homeShelfOrder = v)"
      @update:hidden-shelves="(key, value) => (settings[key] = value)"
      @done="handleShelfModalDone"
    />

    <WebDAVSyncModal
      v-model:show="showWebDAVSyncModal"
      @synced="handleWebDAVSynced"
    />

    <!-- 隐私锁密码设置 / 修改 / 移除弹窗（统一无预设毛玻璃风格 + 固定 4 位数字密码格） -->
    <Teleport to="body">
      <Transition name="pin-modal-fade">
        <div
          v-if="showPrivacyPinModal"
          class="pin-modal-mask"
          @mousedown.self="showPrivacyPinModal = false"
        >
          <div class="pin-modal-card" role="dialog" aria-modal="true">
            <button
              type="button"
              class="pin-modal-close"
              aria-label="关闭"
              @click="showPrivacyPinModal = false"
            >
              <NIcon :size="15"><CloseOutline /></NIcon>
            </button>

            <div class="pin-modal-emblem" :class="{ 'is-danger': privacyPinMode === 'remove' }">
              <div class="pin-modal-emblem-ring" />
              <div class="pin-modal-emblem-core">
                <NIcon :size="22"><LockClosedOutline /></NIcon>
              </div>
            </div>

            <h3 class="pin-modal-title">
              {{
                privacyPinMode === 'set'
                  ? '设置隐私锁密码'
                  : privacyPinMode === 'change'
                    ? '修改隐私锁密码'
                    : '移除隐私锁密码'
              }}
            </h3>
            <p class="pin-modal-sub">
              {{
                privacyPinMode === 'set'
                  ? '请设置 4 位纯数字密码，重启应用后将自动重新锁定'
                  : privacyPinMode === 'change'
                    ? '输入满 4 位自动跳转下一行，确认后立即生效'
                    : '输入当前 4 位数字密码以关闭隐私锁密码保护'
              }}
            </p>

            <div class="pin-modal-fields">
              <div v-if="privacyPinMode !== 'set'" class="pin-modal-field">
                <div class="pin-modal-label">当前 4 位数字密码</div>
                <PinCodeInput
                  ref="privacyOldPinRef"
                  v-model="privacyOldPin"
                  :disabled="privacyPinSaving"
                  @complete="handleOldPinComplete"
                />
              </div>
              <template v-if="privacyPinMode !== 'remove'">
                <div class="pin-modal-field">
                  <div class="pin-modal-label">新密码（4 位数字）</div>
                  <PinCodeInput
                    ref="privacyNewPinRef"
                    v-model="privacyNewPin"
                    :disabled="privacyPinSaving"
                    @complete="handleNewPinComplete"
                  />
                </div>
                <div class="pin-modal-field">
                  <div class="pin-modal-label">确认新密码</div>
                  <PinCodeInput
                    ref="privacyConfirmPinRef"
                    v-model="privacyConfirmPin"
                    :disabled="privacyPinSaving"
                    @complete="submitPrivacyPinModal"
                  />
                </div>
              </template>
              <p v-if="privacyPinError" class="pin-modal-err">{{ privacyPinError }}</p>
            </div>

            <div class="pin-modal-actions">
              <button
                type="button"
                class="pin-modal-btn ghost"
                @click="showPrivacyPinModal = false"
              >
                取消
              </button>
              <button
                type="button"
                class="pin-modal-btn"
                :class="privacyPinMode === 'remove' ? 'danger' : 'primary'"
                :disabled="privacyPinSaving"
                @click="submitPrivacyPinModal"
              >
                {{
                  privacyPinSaving
                    ? '处理中...'
                    : privacyPinMode === 'remove'
                      ? '确认移除'
                      : '保存密码'
                }}
              </button>
            </div>
          </div>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>

<style scoped>
.settings-viewport {
  height: 100%;
  overflow-y: auto;
  scrollbar-gutter: stable;
  /* 顶部留白下沉到 .settings-container，避免 WebKit 下滚动容器 padding-top 与 sticky top 叠加导致菜单栏跳动 */
  padding: 0 36px 96px;
  /* 设置页卡片使用更通透的主题变量，柔和透出底层莫奈环境光 */
  --bg-surface: var(--bg-settings-surface);
}

.settings-container {
  max-width: 960px;
  margin: 0 auto;
  padding-top: 76px;
  display: grid;
  grid-template-columns: 196px minmax(0, 1fr);
  gap: 28px;
  align-items: start;
}

@media (max-width: 860px) {
  .settings-viewport {
    padding: 0 20px 96px;
  }
  .settings-container {
    grid-template-columns: 164px minmax(0, 1fr);
    gap: 18px;
  }
}

.settings-nav {
  position: sticky;
  top: 76px;
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 14px 10px;
  border-radius: 16px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(18px);
}

.settings-nav-title {
  padding: 2px 10px 10px;
  font-size: 12px;
  font-weight: 700;
  letter-spacing: 0.04em;
  color: var(--ink-muted);
}

.settings-nav-item {
  position: relative;
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 9px 12px;
  border-radius: 10px;
  border: none;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 13.5px;
  font-weight: 500;
  cursor: pointer;
  text-align: left;
  transition: background-color 0.16s ease, color 0.16s ease;
}

.settings-nav-item:hover {
  color: var(--ink-primary);
  background: var(--bg-nav-hover);
}

.settings-nav-item.active {
  color: var(--accent);
  background: var(--accent-soft);
  font-weight: 600;
}

.settings-nav-item.active::before {
  content: '';
  position: absolute;
  left: 3px;
  top: 8px;
  bottom: 8px;
  width: 3px;
  border-radius: 999px;
  background: var(--accent);
}

.settings-nav-save {
  margin-top: 14px;
  padding-top: 12px;
  border-top: 1px solid var(--border-subtle);
}

.settings-body {
  position: relative;
  min-width: 0;
}

.setting-pane {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.dirty-dot {
  display: inline-block;
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #fde047;
  margin-left: 6px;
}

.nav-dirty-hint {
  margin-top: 8px;
  text-align: center;
  font-size: 11.5px;
  color: var(--accent);
  font-weight: 500;
}

.unsaved-bar {
  position: fixed;
  left: 50%;
  bottom: 24px;
  transform: translateX(-50%);
  z-index: 40;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 20px;
  padding: 10px 14px 10px 18px;
  border-radius: 999px;
  background: var(--bg-modal-surface);
  border: 1px solid var(--accent-border);
  box-shadow: 0 12px 32px rgba(15, 23, 42, 0.14);
  backdrop-filter: blur(22px) saturate(160%);
  -webkit-backdrop-filter: blur(22px) saturate(160%);
}

:root[data-appearance="dark"] .unsaved-bar {
  box-shadow: 0 14px 36px rgba(0, 0, 0, 0.42);
}

.unsaved-bar-text {
  display: inline-flex;
  align-items: center;
  gap: 9px;
  font-size: 13px;
  font-weight: 500;
  color: var(--ink-primary);
  white-space: nowrap;
}

.unsaved-bar-dot {
  width: 8px;
  height: 8px;
  border-radius: 999px;
  background: var(--accent);
}

.unsaved-bar-actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

/* 隐私锁密码设置/修改/移除统一毛玻璃弹窗（无窗口高光，深浅色自适应） */
.pin-modal-mask {
  position: fixed;
  inset: 0;
  z-index: 3300;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
  background: rgba(15, 23, 42, 0.34);
  backdrop-filter: blur(12px);
  -webkit-backdrop-filter: blur(12px);
}

:root[data-appearance="dark"] .pin-modal-mask {
  background: rgba(5, 8, 16, 0.62);
}

.pin-modal-card {
  position: relative;
  width: 380px;
  max-width: 92vw;
  padding: 28px 26px 24px;
  border-radius: 24px;
  text-align: center;
  color: var(--ink-primary);
  background: var(--bg-modal-surface, rgba(255, 255, 255, 0.92));
  border: 1px solid var(--border-subtle, rgba(15, 23, 42, 0.08));
  backdrop-filter: blur(30px) saturate(180%);
  -webkit-backdrop-filter: blur(30px) saturate(180%);
  box-shadow:
    0 24px 64px rgba(15, 23, 42, 0.16),
    0 4px 16px rgba(15, 23, 42, 0.06);
}

:root[data-appearance="dark"] .pin-modal-card {
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow:
    0 32px 80px rgba(0, 0, 0, 0.52),
    0 2px 10px rgba(0, 0, 0, 0.22);
}

.pin-modal-close {
  position: absolute;
  top: 14px;
  right: 14px;
  width: 28px;
  height: 28px;
  border-radius: 999px;
  border: none;
  background: rgba(15, 23, 42, 0.05);
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background-color 0.16s ease, color 0.16s ease;
}

.pin-modal-close:hover {
  background: rgba(15, 23, 42, 0.1);
  color: var(--ink-primary);
}

:root[data-appearance="dark"] .pin-modal-close {
  background: rgba(148, 163, 184, 0.08);
}

:root[data-appearance="dark"] .pin-modal-close:hover {
  background: rgba(148, 163, 184, 0.18);
}

.pin-modal-emblem {
  position: relative;
  width: 58px;
  height: 58px;
  margin: 0 auto 14px;
  display: flex;
  align-items: center;
  justify-content: center;
}

.pin-modal-emblem-ring {
  position: absolute;
  inset: 0;
  border-radius: 999px;
  border: 1px solid var(--accent-border, rgba(79, 70, 229, 0.28));
  background: radial-gradient(circle at 50% 35%, var(--accent-soft, rgba(79, 70, 229, 0.14)), transparent 72%);
}

.pin-modal-emblem-core {
  position: relative;
  width: 44px;
  height: 44px;
  border-radius: 999px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--accent, #4f46e5);
  background: linear-gradient(
    145deg,
    color-mix(in srgb, var(--accent) 18%, #ffffff),
    color-mix(in srgb, var(--accent) 8%, #ffffff)
  );
  box-shadow: 0 6px 16px rgba(79, 70, 229, 0.14);
}

:root[data-appearance="dark"] .pin-modal-emblem-core {
  color: var(--accent, #a5b4fc);
  background: linear-gradient(145deg, var(--accent-soft, rgba(129, 140, 248, 0.28)), rgba(99, 102, 241, 0.08));
}

.pin-modal-emblem.is-danger .pin-modal-emblem-ring {
  border-color: rgba(239, 68, 68, 0.3);
  background: radial-gradient(circle at 50% 35%, rgba(239, 68, 68, 0.14), transparent 72%);
}

.pin-modal-emblem.is-danger .pin-modal-emblem-core {
  color: #ef4444;
  background: rgba(239, 68, 68, 0.12);
  box-shadow: 0 6px 16px rgba(239, 68, 68, 0.14);
}

.pin-modal-title {
  margin: 0;
  font-size: 17px;
  font-weight: 700;
  letter-spacing: -0.015em;
  color: var(--ink-primary);
}

.pin-modal-sub {
  margin: 7px 0 20px;
  font-size: 12.5px;
  line-height: 1.6;
  color: var(--ink-muted);
}

.pin-modal-fields {
  display: flex;
  flex-direction: column;
  gap: 14px;
  align-items: center;
}

.pin-modal-field {
  width: 100%;
  text-align: center;
}

.pin-modal-label {
  font-size: 12px;
  font-weight: 500;
  color: var(--ink-secondary);
  margin-bottom: 8px;
}

.pin-modal-err {
  margin: 2px 0 0;
  font-size: 12px;
  font-weight: 500;
  color: #ef4444;
}

:root[data-appearance="dark"] .pin-modal-err {
  color: #f87171;
}

.pin-modal-actions {
  margin-top: 22px;
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}

.pin-modal-btn {
  height: 38px;
  border-radius: 11px;
  border: none;
  font-size: 13px;
  font-weight: 600;
  font-family: inherit;
  cursor: pointer;
  transition: background-color 0.16s ease, filter 0.16s ease, transform 0.14s ease;
}

.pin-modal-btn:active {
  transform: scale(0.975);
}

.pin-modal-btn:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.pin-modal-btn.ghost {
  background: rgba(15, 23, 42, 0.055);
  color: var(--ink-secondary);
  border: 1px solid var(--border-subtle);
}

.pin-modal-btn.ghost:hover {
  background: rgba(15, 23, 42, 0.1);
  color: var(--ink-primary);
}

:root[data-appearance="dark"] .pin-modal-btn.ghost {
  background: rgba(148, 163, 184, 0.12);
  border-color: rgba(148, 163, 184, 0.1);
}

:root[data-appearance="dark"] .pin-modal-btn.ghost:hover {
  background: rgba(148, 163, 184, 0.2);
}

.pin-modal-btn.primary {
  background: linear-gradient(135deg, var(--accent, #4f46e5), #6366f1);
  color: #ffffff;
  box-shadow: 0 6px 16px rgba(79, 70, 229, 0.26);
}

.pin-modal-btn.primary:hover {
  filter: brightness(1.06);
}

.pin-modal-btn.danger {
  background: linear-gradient(135deg, #ef4444, #dc2626);
  color: #ffffff;
  box-shadow: 0 6px 16px rgba(239, 68, 68, 0.28);
}

.pin-modal-btn.danger:hover {
  filter: brightness(1.06);
}

.pin-modal-fade-enter-active,
.pin-modal-fade-leave-active {
  transition: opacity 0.18s ease;
}

.pin-modal-fade-enter-active .pin-modal-card,
.pin-modal-fade-leave-active .pin-modal-card {
  transition: transform 0.2s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease;
}

.pin-modal-fade-enter-from,
.pin-modal-fade-leave-to {
  opacity: 0;
}

.pin-modal-fade-enter-from .pin-modal-card,
.pin-modal-fade-leave-to .pin-modal-card {
  opacity: 0;
  transform: scale(0.95) translateY(8px);
}
</style>
