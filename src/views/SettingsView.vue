<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useCopy } from '../composables/useCopy'
import { confirmAction } from '../composables/useConfirmDialog'
import {
  NButton,
  NIcon,
  NInput,
  NInputNumber,
  NModal,
  NPopover,
  NProgress,
  NSelect,
  NSlider,
  NSpace,
  NSwitch,
  useMessage,
} from 'naive-ui'
import {
  AddOutline,
  ArrowDownOutline,
  ArrowUpOutline,
  ChatbubbleEllipsesOutline,
  CheckmarkCircleOutline,
  CloudDownloadOutline,
  CloudUploadOutline,
  ColorPaletteOutline,
  CopyOutline,
  CubeOutline,
  DesktopOutline,
  FolderOpenOutline,
  GlobeOutline,
  HardwareChipOutline,
  InformationCircleOutline,
  LibraryOutline,
  CloseOutline,
  LanguageOutline,
  LockClosedOutline,
  SettingsOutline,
  LockOpenOutline,
  MoonOutline,
  OpenOutline,
  PlayCircleOutline,
  ReorderTwoOutline,
  SaveOutline,
  SparklesOutline,
  SunnyOutline,
  TrashOutline,
} from '@vicons/ionicons5'
import { useTheme, type ThemeMode } from '../composables/useTheme'
import { useAccent, ACCENT_PRESETS } from '../composables/useAccent'
import HomeShelfSortModal from '../components/settings/HomeShelfSortModal.vue'
import PinCodeInput from '../components/common/PinCodeInput.vue'
import MyMediaCoverCard from '../components/home/MyMediaCoverCard.vue'
import PlayerAssetGuideModal from '../components/settings/PlayerAssetGuideModal.vue'
import SettingsAboutPane from '../components/settings/SettingsAboutPane.vue'
import SettingsDanmakuPane from '../components/settings/SettingsDanmakuPane.vue'
import SettingsPluginsPane from '../components/settings/SettingsPluginsPane.vue'
import SettingsScraperPane from '../components/settings/SettingsScraperPane.vue'
import WebDAVSyncModal from '../components/settings/WebDAVSyncModal.vue'
import {
  App,
  type AISubtitleCapability,
  type AppSettings,
  type ImageCacheStats,
  type MediaShelf,
  type MediaSource,
  type PlayerPreset,
  type PlayerRuntimeStatus,
  type PrivacyStatus,
  type URLSchemeStatus,
} from '../mygo'

type SettingGroup = 'appearance' | 'engine' | 'playback' | 'subtitle' | 'danmaku' | 'scraper' | 'download' | 'plugins' | 'network' | 'general' | 'about'

const props = defineProps<{
  presets: PlayerPreset[]
  sources: MediaSource[]
  privacyStatus?: PrivacyStatus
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
const { isDark, themeMode, setThemeMode } = useTheme()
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
  hdrToneMapping: false,
  highQualityScale: false,
  hwdecMode: 'auto-safe',
  interpolation: false,
  iccProfileAuto: true,
  aspectMode: 'auto',
  videoBrightness: 0,
  videoContrast: 0,
  videoSaturation: 0,
  videoGamma: 0,
  libmpvPath: '',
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
  demuxerCacheMb: 256,
  cacheMode: 'memory',
  cacheReadAheadSec: 120,
  prefetchNextEpisode: true,
  multiThreadStream: false,
  multiThreadConns: 4,
  preferAudioLang: 'jpn,ja,jp',
  preferSubtitleLang: 'chs,sc,zh-hans,zho,chi,zh',
  subScale: 1.0,
  subPos: 100,
  subAssOverride: 'no',
  subUseMargins: false,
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
  keybindings: {
    togglePause: 'Space',
    seekBack: 'ArrowLeft',
    seekForward: 'ArrowRight',
    volumeUp: 'ArrowUp',
    volumeDown: 'ArrowDown',
    toggleMute: 'KeyM',
    toggleFull: 'KeyF',
    screenshot: 'KeyS',
    toggleDanmaku: 'KeyD',
    prevEpisode: 'KeyP',
    nextEpisode: 'KeyN',
    frameBack: 'Comma',
    frameForward: 'Period',
    abLoop: 'KeyL',
    toggleMini: 'KeyI',
    subDelayMinus: 'BracketLeft',
    subDelayPlus: 'BracketRight',
    audioDelayMinus: 'Minus',
    audioDelayPlus: 'Equal',
  },
  screenshotDir: '',
  screenshotFormat: 'png',
  screenshotIncludeSub: true,
  proxyEnabled: false,
  proxyUrl: '',
  proxyNoProxy: '',
  proxyForMpv: false,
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

const tmdbLangOptions = [
  { label: '简体中文 (zh-CN)', value: 'zh-CN' },
  { label: '繁體中文 (zh-TW)', value: 'zh-TW' },
  { label: '日本語 (ja-JP)', value: 'ja-JP' },
  { label: 'English (en-US)', value: 'en-US' },
]

const anime4kOptions = [
  { id: 'off', label: '关闭' },
  { id: 'fast', label: '轻量' },
  { id: 'hq', label: '高清' },
]

const hwdecOptions = [
  { id: 'auto-safe', label: '自动安全' },
  { id: 'auto-copy', label: '显存拷贝' },
  { id: 'no', label: '软解' },
]

const aspectOptions = [
  { id: 'auto', label: '原比例' },
  { id: 'fill', label: '裁剪铺满' },
  { id: 'stretch', label: '拉伸' },
]

const defaultSpeedOptions = [0.75, 1.0, 1.25, 1.5, 2.0]
const seekStepOptions = [5, 10, 15, 30]
const holdSpeedOptions = [2.0, 2.5, 3.0]

const subOverrideOptions = [
  { id: 'no', label: '保留特效' },
  { id: 'yes', label: '温和覆盖' },
  { id: 'force', label: '强制统一' },
]

const aiSubCap = ref<AISubtitleCapability | null>(null)
const testingAISub = ref(false)
const fetchingAIModels = ref(false)
const aiSubModelList = ref<string[]>([])

const aiSubModelOptions = computed(() => {
  const list = [...aiSubModelList.value]
  const cur = (settings.value.aiSubModel || '').trim()
  if (cur && !list.includes(cur)) {
    list.unshift(cur)
  }
  return list.map((m) => ({ label: m, value: m }))
})

async function handleFetchAIModels() {
  const base = (settings.value.aiSubBaseUrl || '').trim()
  if (!base) {
    message.warning('请先填写 API 地址或中转站域名')
    return
  }
  fetchingAIModels.value = true
  try {
    const models = (await App.listAISubtitleModels(base, settings.value.aiSubApiKey || '')) || []
    aiSubModelList.value = models
    if (models.length === 0) {
      message.warning('未从该接口拉取到模型，请直接手动输入模型名')
    } else {
      if (!settings.value.aiSubModel) {
        settings.value.aiSubModel = models[0]
      }
      message.success(`已获取 ${models.length} 个可用模型`)
    }
  } catch (err: any) {
    message.error(err?.message || '获取模型列表失败')
  } finally {
    fetchingAIModels.value = false
  }
}

const aiSubTargetLangOptions = [
  { label: '简体中文', value: '简体中文' },
  { label: '繁體中文', value: '繁體中文' },
  { label: 'English', value: 'English' },
  { label: '日本語', value: '日本語' },
]

const aiSubPresets = [
  { label: 'OpenAI', baseUrl: 'https://api.openai.com/v1', model: 'gpt-4o-mini' },
  { label: 'DeepSeek', baseUrl: 'https://api.deepseek.com/v1', model: 'deepseek-chat' },
  { label: '通义千问', baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1', model: 'qwen-plus' },
  { label: 'Gemini', baseUrl: 'https://generativelanguage.googleapis.com/v1beta/openai', model: 'gemini-2.5-flash' },
  { label: 'Ollama', baseUrl: 'http://127.0.0.1:11434/v1', model: 'qwen2.5:7b' },
]

function applyAISubPreset(p: { baseUrl: string; model: string }) {
  settings.value.aiSubProvider = 'openai'
  settings.value.aiSubBaseUrl = p.baseUrl
  settings.value.aiSubModel = p.model
}

async function refreshAISubCapability() {
  try {
    aiSubCap.value = await App.checkAISubtitleCapability()
  } catch {
    aiSubCap.value = null
  }
}

async function handleTestAISubtitle() {
  testingAISub.value = true
  try {
    const sample = await App.testAISubtitleConfig(
      settings.value.aiSubProvider || 'openai',
      settings.value.aiSubBaseUrl || '',
      settings.value.aiSubApiKey || '',
      settings.value.aiSubModel || '',
      settings.value.aiSubTargetLang || '简体中文',
    )
    message.success(`测试成功：${sample}`, { duration: 4000 })
  } catch (err: any) {
    message.error(err?.message || 'AI 字幕测试失败')
  } finally {
    testingAISub.value = false
  }
}

const screenshotFormatOptions = [
  { id: 'png', label: 'PNG' },
  { id: 'webp', label: 'WebP' },
  { id: 'jpg', label: 'JPG' },
]

const activeGroup = ref<SettingGroup>('appearance')
const viewportRef = ref<HTMLElement | null>(null)

watch(activeGroup, () => {
  viewportRef.value?.scrollTo({ top: 0 })
})
const settings = ref<AppSettings>({ ...DEFAULT_SETTINGS })
const status = ref<PlayerRuntimeStatus | null>(null)
const cacheStats = ref<ImageCacheStats>({ fileCount: 0, totalSize: 0 })
const appVersion = ref('0.1.0')
const saving = ref(false)
const clearingAssets = ref(false)
const showManualImportModal = ref(false)

const runtimeSummary = computed(() => {
  const st = status.value
  if (!st) return '正在检测内置播放引擎与资源状态...'
  if (st.downloading) return st.downloadStage || '正在下载播放内核与资源...'
  const readyCount = [st.libmpvReady, st.shadersReady, st.fontReady].filter(Boolean).length
  if (readyCount === 3) {
    return '播放内核、超分着色器与兜底字体已全部就绪'
  }
  if (readyCount > 0) {
    return `已就绪 ${readyCount} / 3 项资源，可一键补齐或手动导入`
  }
  return '尚未部署播放内核，点击右侧「一键下载」或「手动导入」'
})
const testingProxy = ref(false)
let pollTimer: ReturnType<typeof setInterval> | null = null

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

const themeOptions: { id: ThemeMode; label: string; desc: string; icon: any }[] = [
  { id: 'system', label: '跟随系统', desc: '自动随 macOS / Windows 浅深色切换', icon: DesktopOutline },
  { id: 'light', label: '浅色模式', desc: '通透亮白毛玻璃与柔和氛围底图', icon: SunnyOutline },
  { id: 'dark', label: '深色模式', desc: '沉浸式深炭影院视觉，暗光更护眼', icon: MoonOutline },
]

const shortcuts = [
  { keys: 'Space', desc: '暂停 / 继续播放' },
  { keys: 'f', desc: '进入 / 退出全屏播放' },
  { keys: 'Tab', desc: '片头 / 片尾阶段一键跳过' },
  { keys: 's', desc: '一键保存当前播放画面截图' },
  { keys: 'd', desc: '快速开启 / 关闭当前视频弹幕' },
  { keys: 'i', desc: '呼出实时播放统计浮层（硬解 / 编码 / 分辨率 / 帧率）' },
  { keys: 'z / x', desc: '字幕时间轴延迟微调（±0.1s）' },
  { keys: '← / →', desc: '按自定义步长快退 / 快进（长按 → 临时倍速快进）' },
  { keys: '↑ / ↓ / 滚轮', desc: '调节播放音量大小（m 键一键静音）' },
]

interface LangPreset {
  id: string
  label: string
  codes: string
  match: string[]
}

const audioLangPresets: LangPreset[] = [
  { id: 'ja', label: '日语', codes: 'jpn,ja,jp', match: ['jpn', 'ja', 'jp'] },
  { id: 'zh', label: '中文', codes: 'zho,chi,zh,cmn', match: ['zho', 'chi', 'zh', 'cmn', 'chs', 'cht'] },
  { id: 'en', label: '英语', codes: 'eng,en', match: ['eng', 'en'] },
  { id: 'ko', label: '韩语', codes: 'kor,ko', match: ['kor', 'ko'] },
  { id: 'auto', label: '默认', codes: '', match: [] },
]

const subLangPresets: LangPreset[] = [
  { id: 'chs', label: '简中', codes: 'chs,sc,zh-hans,zho,chi,zh', match: ['chs', 'sc', 'zh-hans', 'zho', 'chi', 'zh'] },
  { id: 'cht', label: '繁中', codes: 'cht,tc,zh-hant,zho,chi,zh', match: ['cht', 'tc', 'zh-hant'] },
  { id: 'ja', label: '日语', codes: 'jpn,ja,jp', match: ['jpn', 'ja', 'jp'] },
  { id: 'en', label: '英语', codes: 'eng,en', match: ['eng', 'en'] },
  { id: 'off', label: '关闭', codes: '', match: [] },
]

function detectLangPreset(raw: string, presets: LangPreset[], emptyId: string): string {
  const first = (raw || '')
    .split(',')
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean)[0]
  if (!first) return emptyId
  for (const p of presets) {
    if (p.match.includes(first)) return p.id
  }
  return presets[0].id
}

const activeAudioLang = computed(() =>
  detectLangPreset(settings.value?.preferAudioLang || '', audioLangPresets, 'auto'),
)

const activeSubLang = computed(() =>
  detectLangPreset(settings.value?.preferSubtitleLang || '', subLangPresets, 'off'),
)

function selectAudioLang(preset: LangPreset) {
  settings.value.preferAudioLang = preset.codes
}

function selectSubLang(preset: LangPreset) {
  settings.value.preferSubtitleLang = preset.codes
}

function selectTheme(next: ThemeMode) {
  setThemeMode(next)
  if (settings.value) {
    settings.value.theme = next
  }
}

function selectAccent(id: string) {
  if (settings.value) {
    settings.value.accentColor = id
  }
  setAccentColor(id, isDark.value)
}

const startTabOptions = [
  { label: '影院首页', value: 'home' },
  { label: '媒体库', value: 'library' },
  { label: '观看记录', value: 'history' },
  { label: '我的收藏', value: 'favorites' },
]

const heroIntervalOptions = [
  { label: '5 秒', value: 5 },
  { label: '8 秒', value: 8 },
  { label: '12 秒', value: 12 },
  { label: '15 秒', value: 15 },
]

const myMediaCoverStyleOptions = [
  { id: 'wall', label: '倾斜海报墙' },
  { id: 'slant', label: '经典斜墙' },
  { id: 'fan', label: '扇形层叠' },
  { id: 'strips', label: '斜切切片' },
  { id: 'coverflow', label: '3D 画廊' },
  { id: 'filmstrip', label: '电影胶片' },
  { id: 'bento', label: '杂志拼贴' },
  { id: 'polaroid', label: '拍立得' },
  { id: 'vinyl', label: '黑胶唱片' },
  { id: 'mosaic', label: '六宫格' },
  { id: 'spotlight', label: '聚光卡叠' },
  { id: 'ticket', label: '影院票根' },
  { id: 'minimal', label: '极简图文' },
]

const coverStyleModalOpen = ref(false)
const currentCoverStyleId = computed(() => settings.value?.myMediaCoverStyle || 'wall')
const currentCoverStyleLabel = computed(
  () => myMediaCoverStyleOptions.find((o) => o.id === currentCoverStyleId.value)?.label || '倾斜海报墙',
)

// 空媒体库兜底用的 6 张内置渐变艺术海报（保证未扫描前也能直观预览 12 种排版差异）
const FALLBACK_PREVIEW_POSTERS = [
  ['#4f46e5', '#06b6d4'],
  ['#ec4899', '#8b5cf6'],
  ['#f59e0b', '#ef4444'],
  ['#10b981', '#0ea5e9'],
  ['#6366f1', '#a855f7'],
  ['#14b8a6', '#2563eb'],
].map(([c1, c2], idx) => {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="300" viewBox="0 0 200 300"><defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0%" stop-color="${c1}"/><stop offset="100%" stop-color="${c2}"/></linearGradient></defs><rect width="200" height="300" fill="url(#g)"/><circle cx="${50 + idx * 18}" cy="${85 + idx * 12}" r="62" fill="rgba(255,255,255,0.16)"/><rect x="24" y="218" width="110" height="12" rx="6" fill="rgba(255,255,255,0.45)"/><rect x="24" y="240" width="72" height="8" rx="4" fill="rgba(255,255,255,0.28)"/></svg>`
  return `data:image/svg+xml;utf8,${encodeURIComponent(svg)}`
})

// 优先从当前已有媒体库中抽取真实海报用于设置页实时预览，不足 6 张用内置渐变海报补齐
const previewCoverData = computed(() => {
  const posters: string[] = []
  const seen = new Set<string>()
  let ambient = ''
  let sampleTitle = '番剧'
  let sampleCount = 24
  for (const sh of allHomeShelves.value) {
    if (sh.id.startsWith('local-dir:') && sh.title) {
      sampleTitle = sh.title
      if (sh.totalCount && sh.totalCount > 0) sampleCount = sh.totalCount
      else if (sh.items?.length) sampleCount = sh.items.length
    }
    for (const it of sh.items || []) {
      if (!ambient && (it.backdropUrl || it.posterUrl)) {
        ambient = it.backdropUrl || it.posterUrl
      }
      const p = (it.posterUrl || '').trim()
      if (!p || seen.has(p)) continue
      seen.add(p)
      posters.push(p)
      if (posters.length >= 6) break
    }
    if (posters.length >= 6) break
  }
  while (posters.length < 6) {
    posters.push(FALLBACK_PREVIEW_POSTERS[posters.length % FALLBACK_PREVIEW_POSTERS.length])
  }
  const shelf: MediaShelf = {
    id: 'local-dir:preview',
    sourceId: 'preview',
    title: sampleTitle,
    coverUrl: '',
    collection: 'tvshows',
    canScan: false,
    items: Array.from({ length: sampleCount }, (_, i) => ({
      id: String(i),
      sourceId: 'preview',
      sourceType: 'local',
      mediaType: 'series',
      title: sampleTitle,
      originalTitle: '',
      plot: '',
      rating: 0,
      year: 0,
      premiered: '',
      runtime: 0,
      genres: [],
      collection: '',
      actors: [],
      posterUrl: '',
      posterPath: '',
      backdropUrl: '',
      backdropPath: '',
      backdropUrls: [],
      logoUrl: '',
      logoPath: '',
      dirPath: '',
      totalEpisodes: 0,
      episodeCount: 0,
      unplayedCount: 0,
      played: false,
      favorite: false,
      updatedAt: 0,
      tmdbId: 0,
      scrapeStatus: '',
      metadataLocked: false,
      fingerprint: '',
      lastScrapedAt: 0,
      episodeGroupId: '',
    })),
  }
  return { shelf, posters, ambient: ambient || posters[0] }
})

const posterDensityOptions = [
  { id: 'compact', label: '紧凑' },
  { id: 'normal', label: '标准' },
  { id: 'large', label: '大海报' },
]

const defaultSortOptions = [
  { label: '最近入库', value: 'updated' },
  { label: '社区评分', value: 'rating' },
  { label: '首播年份', value: 'year' },
  { label: '标题名称', value: 'title' },
]

const urlSchemeStatus = ref<URLSchemeStatus>({ scheme: 'anikino', registered: false })
const registeringScheme = ref(false)
const testingBangumi = ref(false)
const bangumiUserLabel = ref('')
const recordingKeyAction = ref('')

const danmakuAreaOptions = [
  { id: 25, label: '1/4 屏' },
  { id: 50, label: '半屏（防挡字幕）' },
  { id: 75, label: '3/4 屏' },
  { id: 100, label: '全屏' },
]

const cacheModeOptions = [
  { id: 'memory', label: '内存缓存' },
  { id: 'disk', label: '磁盘缓存（适合 4K 原盘）' },
]

const cacheReadAheadOptions = [
  { label: '60 秒', value: 60 },
  { label: '2 分钟', value: 120 },
  { label: '5 分钟', value: 300 },
  { label: '10 分钟', value: 600 },
]

const multiThreadConnsOptions = [
  { label: '2 线程', value: 2 },
  { label: '4 线程（推荐）', value: 4 },
  { label: '6 线程', value: 6 },
  { label: '8 线程', value: 8 },
]

const keybindingItems = [
  { action: 'togglePause', label: '播放 / 暂停' },
  { action: 'seekBack', label: '快退' },
  { action: 'seekForward', label: '快进（长按倍速）' },
  { action: 'volumeUp', label: '增大音量' },
  { action: 'volumeDown', label: '减小音量' },
  { action: 'toggleMute', label: '静音切换' },
  { action: 'toggleFull', label: '全屏切换' },
  { action: 'screenshot', label: '一键截图' },
  { action: 'toggleDanmaku', label: '弹幕开关' },
  { action: 'prevEpisode', label: '上一集' },
  { action: 'nextEpisode', label: '下一集' },
  { action: 'frameBack', label: '逐帧后退' },
  { action: 'frameForward', label: '逐帧前进' },
  { action: 'abLoop', label: 'A-B 区间循环' },
  { action: 'toggleMini', label: '迷你置顶浮窗' },
  { action: 'subDelayMinus', label: '字幕延迟 -0.1s' },
  { action: 'subDelayPlus', label: '字幕延迟 +0.1s' },
  { action: 'audioDelayMinus', label: '音频延迟 -50ms' },
  { action: 'audioDelayPlus', label: '音频延迟 +50ms' },
]

function formatKeyCode(code: string): string {
  if (!code) return '未设置'
  return code
    .replace(/^Key/, '')
    .replace(/^Digit/, '')
    .replace('ArrowLeft', '←')
    .replace('ArrowRight', '→')
    .replace('ArrowUp', '↑')
    .replace('ArrowDown', '↓')
    .replace('BracketLeft', '[')
    .replace('BracketRight', ']')
    .replace('Comma', ',')
    .replace('Period', '.')
    .replace('Minus', '-')
    .replace('Equal', '=')
}

let activeKeyRecorder: ((e: KeyboardEvent) => void) | null = null

function stopRecordKey() {
  if (activeKeyRecorder) {
    window.removeEventListener('keydown', activeKeyRecorder, true)
    activeKeyRecorder = null
  }
  recordingKeyAction.value = ''
}

function startRecordKey(action: string) {
  stopRecordKey()
  recordingKeyAction.value = action
  const onKey = (e: KeyboardEvent) => {
    e.preventDefault()
    e.stopPropagation()
    stopRecordKey()
    if (e.key !== 'Escape' && e.code) {
      if (!settings.value.keybindings) {
        settings.value.keybindings = { ...DEFAULT_SETTINGS.keybindings }
      }
      settings.value.keybindings[action] = e.code
    }
  }
  activeKeyRecorder = onKey
  window.addEventListener('keydown', onKey, true)
}

function resetKeybindings() {
  settings.value.keybindings = { ...DEFAULT_SETTINGS.keybindings }
  message.info('已恢复默认快捷键，点击保存生效')
}
const savedSnapshot = ref('')
const isDirty = computed(() => Boolean(savedSnapshot.value && JSON.stringify(settings.value) !== savedSnapshot.value))

const sourceTypeLabels: Record<string, string> = {
  emby: 'Emby',
  jellyfin: 'Jellyfin',
  plex: 'Plex',
  anirss: 'ANI-RSS',
  local: '本地目录',
}

const defaultHomeSourceOptions = computed(() => [
  { label: '全部播放源（聚合首页）', value: '' },
  ...props.sources.map((s) => ({
    label: `${s.name} · ${sourceTypeLabels[s.type] || s.type}`,
    value: s.id,
  })),
])

const DEFAULT_HOME_SECTIONS = [
  { key: 'continue', title: '继续观看', desc: '最近未看完的续播横图卡片' },
  { key: 'schedule', title: '追番时间表', desc: 'ANI-RSS 按周几分组的今日更新表' },
  { key: 'mymedia', title: '我的媒体', desc: '各媒体库入口横向封面卡片' },
  { key: 'shelves', title: '媒体库海报行', desc: '按每个媒体库分排展示的横向海报墙' },
] as const

type HomeSectionKey = (typeof DEFAULT_HOME_SECTIONS)[number]['key']

const allHomeShelves = ref<MediaShelf[]>([])
const loadingHomeShelves = ref(false)
// 媒体下载路径模板与实时预览
const defaultDownloadDir = ref('')
const moviePathPreview = ref('')
const seriesPathPreview = ref('')

const movieTemplateTokens: { token: string; label: string }[] = [
  { token: '${initial}', label: '首字母' },
  { token: '${source}', label: '播放源' },
  { token: '${title}', label: '作品名' },
  { token: '${originalTitle}', label: '原名' },
  { token: '${year}', label: '年份' },
  { token: '${resolution}', label: '分辨率' },
  { token: '${videoRange}', label: 'HDR/DV' },
  { token: '${filename}', label: '原文件名' },
  { token: '${ext}', label: '扩展名' },
]

const seriesTemplateTokens: { token: string; label: string }[] = [
  { token: '${initial}', label: '首字母' },
  { token: '${source}', label: '播放源' },
  { token: '${title}', label: '作品名' },
  { token: '${originalTitle}', label: '原名' },
  { token: '${year}', label: '年份' },
  { token: '${season}', label: '季号' },
  { token: '${season00}', label: '两位季号' },
  { token: '${episode}', label: '集号' },
  { token: '${episode00}', label: '两位集号' },
  { token: '${episodeTitle}', label: '单集标题' },
  { token: '${resolution}', label: '分辨率' },
  { token: '${videoRange}', label: 'HDR/DV' },
  { token: '${filename}', label: '原文件名' },
  { token: '${ext}', label: '扩展名' },
]

async function refreshDownloadPreviews() {
  try {
    if (!defaultDownloadDir.value) {
      defaultDownloadDir.value = await App.getDefaultDownloadDir()
    }
    const [mPrev, sPrev] = await Promise.all([
      App.previewDownloadPath(settings.value.downloadDir || '', settings.value.downloadMovieTemplate || '', true),
      App.previewDownloadPath(settings.value.downloadDir || '', settings.value.downloadSeriesTemplate || '', false),
    ])
    moviePathPreview.value = mPrev
    seriesPathPreview.value = sPrev
  } catch {
    // 忽略预览失败
  }
}

watch(
  () => [settings.value.downloadDir, settings.value.downloadMovieTemplate, settings.value.downloadSeriesTemplate],
  () => {
    void refreshDownloadPreviews()
  },
  { immediate: true },
)

async function pickDownloadDir() {
  try {
    const picked = await App.pickDownloadDirectory()
    if (picked) {
      settings.value.downloadDir = picked
    }
  } catch (err: any) {
    message.error(err?.message || '选择下载目录失败')
  }
}

function appendTemplateToken(kind: 'movie' | 'series', token: string) {
  if (kind === 'movie') {
    settings.value.downloadMovieTemplate = (settings.value.downloadMovieTemplate || '') + token
  } else {
    settings.value.downloadSeriesTemplate = (settings.value.downloadSeriesTemplate || '') + token
  }
}

function resetDownloadTemplates() {
  settings.value.downloadMovieTemplate = '${initial}/${title} (${year})/${filename}'
  settings.value.downloadSeriesTemplate = '${initial}/${title} (${year})/Season ${season00}/${filename}'
}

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

const showShelfSortModal = ref(false)
const dragSectionKey = ref<HomeSectionKey | null>(null)
const dragOverSectionKey = ref<HomeSectionKey | null>(null)
const dragOverSectionPos = ref<'before' | 'after'>('before')

function shelfUniqueKey(sh: Pick<MediaShelf, 'sourceId' | 'id'>): string {
  return `${sh.sourceId}:${sh.id}`
}

const orderedHomeSections = computed(() => {
  const raw = settings.value.homeSectionOrder || []
  const seen = new Set<string>()
  const out: (typeof DEFAULT_HOME_SECTIONS)[number][] = []
  for (const k of raw) {
    const found = DEFAULT_HOME_SECTIONS.find((s) => s.key === k)
    if (found && !seen.has(found.key)) {
      seen.add(found.key)
      out.push(found)
    }
  }
  for (const s of DEFAULT_HOME_SECTIONS) {
    if (!seen.has(s.key)) out.push(s)
  }
  return out
})

function isHomeSectionEnabled(key: HomeSectionKey): boolean {
  if (key === 'continue') return Boolean(settings.value.homeShowContinue)
  if (key === 'schedule') return Boolean(settings.value.homeShowSchedule)
  if (key === 'mymedia') return Boolean(settings.value.homeShowMyMedia)
  return true
}

function toggleHomeSectionEnabled(key: HomeSectionKey, val: boolean) {
  if (key === 'continue') settings.value.homeShowContinue = val
  else if (key === 'schedule') settings.value.homeShowSchedule = val
  else if (key === 'mymedia') settings.value.homeShowMyMedia = val
}

function moveHomeSection(fromIdx: number, toIdx: number) {
  const keys = orderedHomeSections.value.map((s) => s.key)
  if (toIdx < 0 || toIdx >= keys.length || fromIdx === toIdx) return
  const [moved] = keys.splice(fromIdx, 1)
  keys.splice(toIdx, 0, moved)
  settings.value.homeSectionOrder = keys
}

function onSectionDragOver(e: DragEvent, targetKey: HomeSectionKey) {
  if (!dragSectionKey.value || dragSectionKey.value === targetKey) {
    dragOverSectionKey.value = null
    return
  }
  const el = e.currentTarget as HTMLElement | null
  if (el) {
    const rect = el.getBoundingClientRect()
    dragOverSectionPos.value = e.clientY < rect.top + rect.height / 2 ? 'before' : 'after'
  }
  dragOverSectionKey.value = targetKey
}

function onSectionDrop(targetKey: HomeSectionKey) {
  const srcKey = dragSectionKey.value
  const pos = dragOverSectionPos.value
  dragSectionKey.value = null
  dragOverSectionKey.value = null
  if (!srcKey || srcKey === targetKey) return
  const keys = orderedHomeSections.value.map((s) => s.key)
  const fromIdx = keys.indexOf(srcKey)
  if (fromIdx < 0) return
  const [moved] = keys.splice(fromIdx, 1)
  const targetIdx = keys.indexOf(targetKey)
  if (targetIdx < 0) return
  const insertIdx = pos === 'after' ? targetIdx + 1 : targetIdx
  keys.splice(insertIdx, 0, moved)
  settings.value.homeSectionOrder = keys
}

function onSectionDragEnd() {
  dragSectionKey.value = null
  dragOverSectionKey.value = null
}

function resetHomeSectionOrder() {
  settings.value.homeSectionOrder = ['continue', 'schedule', 'mymedia', 'shelves']
}

const homeShelvesSummary = computed(() => {
  const total = allHomeShelves.value.length
  if (loadingHomeShelves.value && total === 0) return '正在读取媒体库列表...'
  if (total === 0) return '添加并连接播放源后，可在此自定义首页展示的媒体库与顺序'
  const hiddenSet = new Set(settings.value.homeHiddenShelves || [])
  const visibleCount = allHomeShelves.value.filter((sh) => !hiddenSet.has(shelfUniqueKey(sh))).length
  return `共 ${total} 个媒体库，当前在首页展示 ${visibleCount} 个`
})

function openShelfSortModal() {
  showShelfSortModal.value = true
  if (allHomeShelves.value.length === 0) {
    void loadAllHomeShelves()
  }
}

async function loadAllHomeShelves() {
  loadingHomeShelves.value = true
  try {
    const shelves = await App.listHomeShelves('')
    allHomeShelves.value = shelves || []
  } catch {
    allHomeShelves.value = []
  } finally {
    loadingHomeShelves.value = false
  }
}

async function loadAll() {
  const [cfgRes, stRes, csRes, verRes, schemeRes] = await Promise.allSettled([
    App.getSettings(),
    App.getPlayerStatus(),
    App.getImageCacheStats(),
    App.getAppVersion(),
    App.getURLSchemeStatus(),
  ])
  if (cfgRes.status === 'fulfilled' && cfgRes.value) {
    const merged = { ...DEFAULT_SETTINGS, ...cfgRes.value }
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
    settings.value = merged
    savedSnapshot.value = JSON.stringify(settings.value)
  } else if (cfgRes.status === 'rejected') {
    savedSnapshot.value = JSON.stringify(settings.value)
    message.error(cfgRes.reason?.message || '读取设置失败，已展示默认配置')
  }
  void loadAllHomeShelves()
  if (stRes.status === 'fulfilled' && stRes.value) {
    status.value = stRes.value
    emit('status-updated', stRes.value)
  }
  if (csRes.status === 'fulfilled' && csRes.value) {
    cacheStats.value = csRes.value
  }
  if (verRes.status === 'fulfilled' && verRes.value) {
    appVersion.value = verRes.value
  }
  if (schemeRes.status === 'fulfilled' && schemeRes.value) {
    urlSchemeStatus.value = schemeRes.value
  }
}

async function handleRegisterScheme() {
  registeringScheme.value = true
  try {
    await App.registerURLScheme()
    urlSchemeStatus.value = await App.getURLSchemeStatus()
    message.success('已注册 anikino:// 自定义协议')
  } catch (err: any) {
    message.error(err?.message || '注册协议失败')
  } finally {
    registeringScheme.value = false
  }
}

const { copyText } = useCopy()

async function handleCopySchemeExample() {
  const ok = await copyText('anikino://play?url={url}&title={title}')
  if (ok) message.success('已复制 anikino:// 唤起模板')
  else message.error('复制失败')
}

async function handleExportBackup() {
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
      await loadAll()
      emit('settings-saved', settings.value)
      emit('sources-changed')
    }
  } catch (err: any) {
    message.error(err?.message || '导入配置失败')
  }
}

const cleaningOrphanDB = ref(false)
const showWebDAVSyncModal = ref(false)

async function handleWebDAVSynced() {
  await loadAll()
  emit('settings-saved', settings.value)
  emit('sources-changed')
}

async function handleCleanupOrphanDB() {
  if (cleaningOrphanDB.value) return
  cleaningOrphanDB.value = true
  try {
    const rep = await App.cleanupOrphanDatabase()
    if (!rep || rep.totalRemoved <= 0) {
      message.success(`数据库状态良好，未发现无效记录（耗时 ${rep?.durationMs ?? 0}ms）`)
    } else {
      const parts: string[] = []
      if (rep.watchHistoryRemoved > 0) parts.push(`观看历史 ${rep.watchHistoryRemoved}`)
      if (rep.favoritesRemoved > 0) parts.push(`收藏 ${rep.favoritesRemoved}`)
      if (rep.playedItemsRemoved > 0) parts.push(`已看标记 ${rep.playedItemsRemoved}`)
      if (rep.localItemsRemoved > 0) parts.push(`本地作品 ${rep.localItemsRemoved}`)
      if (rep.localEpisodesRemoved > 0) parts.push(`本地单集 ${rep.localEpisodesRemoved}`)
      const detail = parts.length > 0 ? `（${parts.join('、')}）` : ''
      message.success(`已清理 ${rep.totalRemoved} 条无效记录${detail}，耗时 ${rep.durationMs}ms`)
    }
  } catch (err: any) {
    message.warning(err?.message || '清理无效数据库记录失败')
  } finally {
    cleaningOrphanDB.value = false
  }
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

async function handleTestProxy() {
  const addr = (settings.value.proxyUrl || '').trim()
  if (!addr) {
    message.warning('请先填写代理服务器地址')
    return
  }
  testingProxy.value = true
  try {
    const ms = await App.testProxy(addr)
    message.success(`代理连通正常（延迟 ${ms} ms）`)
  } catch (err: any) {
    message.error(err?.message || '代理连接失败')
  } finally {
    testingProxy.value = false
  }
}

async function handleSave(): Promise<boolean> {
  if (!settings.value) return true
  saving.value = true
  try {
    await App.saveSettings(settings.value)
    savedSnapshot.value = JSON.stringify(settings.value)
    const st = await App.getPlayerStatus()
    status.value = st
    emit('settings-saved', settings.value)
    emit('status-updated', st)
    // 若用户调低了图片缓存上限，短暂延迟后刷新缓存占用统计
    setTimeout(() => {
      void App.getImageCacheStats()
        .then((stats) => {
          cacheStats.value = stats
        })
        .catch(() => {})
    }, 350)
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

defineExpose({
  isDirty,
  save: handleSave,
  discard: handleDiscard,
})

async function pickLibmpv() {
  if (!settings.value) return
  const picked = await App.pickLibmpvFile()
  if (picked) {
    settings.value.libmpvPath = picked
  }
}

async function pickScreenshotDir() {
  if (!settings.value) return
  const picked = await App.pickScreenshotDirectory()
  if (picked) {
    settings.value.screenshotDir = picked
  }
}

function resetVideoColors() {
  settings.value.videoBrightness = 0
  settings.value.videoContrast = 0
  settings.value.videoSaturation = 0
  settings.value.videoGamma = 0
}

async function startDownloadAssets() {
  try {
    await App.downloadPlayerAssets()
    if (pollTimer) clearInterval(pollTimer)
    pollTimer = setInterval(async () => {
      const st = await App.getPlayerStatus()
      status.value = st
      emit('status-updated', st)
      if (!st.downloading) {
        if (pollTimer) {
          clearInterval(pollTimer)
          pollTimer = null
        }
        if (st.downloadError) {
          message.error(st.downloadError)
        } else {
          message.success(`播放内核、超分着色器（${st.shaderCount} 个 GLSL）与兜底字体已就绪`)
        }
      }
    }, 500)
  } catch (err: any) {
    message.error(err?.message || '启动下载失败')
  }
}

async function confirmClearAssets() {
  const ok = await confirmAction({
    title: '删除内核与资源',
    content: '确定删除已下载的内置播放内核、Anime4K 超分着色器与兜底字体？删除后需重新下载才能播放。',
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

async function handleOpenRuntimeDir() {
  try {
    await App.openRuntimeDirectory()
  } catch (err: any) {
    message.error(err?.message || '打开资源目录失败')
  }
}

onMounted(() => {
  void loadAll()
  void refreshAISubCapability()
})
onBeforeUnmount(() => {
  if (pollTimer) clearInterval(pollTimer)
  stopRecordKey()
})
</script>

<template>
  <div v-if="settings" ref="viewportRef" class="settings-viewport">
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
          <NButton type="primary" block round :loading="saving" @click="handleSave">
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
        <!-- 1. 外观与通用 -->
        <section v-if="activeGroup === 'appearance'" class="setting-pane">
          <div class="pane-head">
            <h2>外观与首页</h2>
            <p>自定义明暗主题、强调色、启动页布局与海报墙展示细节</p>
          </div>

          <div class="option-grid three-col">
            <div
              v-for="opt in themeOptions"
              :key="opt.id"
              class="select-tile"
              :class="{ active: themeMode === opt.id }"
              @click="selectTheme(opt.id)"
            >
              <div class="tile-top">
                <span class="tile-icon">
                  <NIcon :size="18"><component :is="opt.icon" /></NIcon>
                </span>
                <NIcon v-if="themeMode === opt.id" class="tile-check" :size="18">
                  <CheckmarkCircleOutline />
                </NIcon>
              </div>
              <div class="tile-title">{{ opt.label }}</div>
              <div class="tile-desc">{{ opt.desc }}</div>
            </div>
          </div>

          <div class="sub-heading">强调色与氛围背景</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">主题强调色</div>
                <div class="row-sub">自定义按钮、选中态与进度条高亮色彩，点击即时生效</div>
              </div>
              <div class="accent-swatches" role="radiogroup" aria-label="主题强调色">
                <button
                  v-for="acc in ACCENT_PRESETS"
                  :key="acc.id"
                  type="button"
                  class="accent-swatch"
                  :class="{ active: (settings.accentColor || 'indigo') === acc.id }"
                  :title="acc.label"
                  :style="{ '--swatch': isDark ? acc.dark : acc.light }"
                  @click="selectAccent(acc.id)"
                >
                  <span class="swatch-dot" />
                </button>
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">动态莫奈氛围底图</div>
                <div class="row-sub">在首页与详情页底层叠加随剧照变化的柔和模糊光晕，关闭后更省电纯粹</div>
              </div>
              <NSwitch v-model:value="settings.enableMonetBg" />
            </div>
          </div>

          <div class="sub-heading-row">
            <div class="sub-heading">首页模块与排序</div>
            <NButton size="tiny" quaternary @click="resetHomeSectionOrder">恢复默认顺序</NButton>
          </div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">显示 Hero 大图轮播</div>
                <div class="row-sub">首页顶部固定全屏移轴剧照轮播区</div>
              </div>
              <NSwitch v-model:value="settings.homeShowHero" />
            </div>

            <template v-if="settings.homeShowHero">
              <div class="setting-row">
                <div class="row-text">
                  <div class="row-title">Hero 自动轮播</div>
                  <div class="row-sub">自动切换推荐剧照，鼠标悬停在剧照区域时自动暂停</div>
                </div>
                <NSpace size="small" align="center">
                  <NSelect
                    v-if="settings.heroAutoPlay"
                    v-model:value="settings.heroAutoPlaySec"
                    size="small"
                    :options="heroIntervalOptions"
                    style="width: 96px"
                  />
                  <NSwitch v-model:value="settings.heroAutoPlay" />
                </NSpace>
              </div>
            </template>

              <div
                v-for="sec in orderedHomeSections"
                :key="sec.key"
                class="setting-row sortable-row"
                :class="{
                  dragging: dragSectionKey === sec.key,
                  'drop-before': dragOverSectionKey === sec.key && dragOverSectionPos === 'before',
                  'drop-after': dragOverSectionKey === sec.key && dragOverSectionPos === 'after',
                }"
                draggable="true"
                @dragstart="dragSectionKey = sec.key"
                @dragover.prevent="(e) => onSectionDragOver(e, sec.key)"
                @drop.prevent="onSectionDrop(sec.key)"
                @dragend="onSectionDragEnd"
              >
                <div class="sortable-left">
                  <span class="drag-handle" title="拖拽调整顺序">
                    <NIcon :size="15"><ReorderTwoOutline /></NIcon>
                  </span>
                  <div class="row-text">
                    <div class="row-title">{{ sec.title }}</div>
                    <div class="row-sub">{{ sec.desc }}</div>
                  </div>
                </div>
                <div class="sortable-controls">
                  <NSwitch
                    v-if="sec.key !== 'shelves'"
                    :value="isHomeSectionEnabled(sec.key)"
                    @update:value="(v) => toggleHomeSectionEnabled(sec.key, v)"
                  />
                  <NButton
                    v-else
                    size="tiny"
                    secondary
                    @click="openShelfSortModal"
                  >
                    管理媒体库
                  </NButton>
                </div>
              </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">首页媒体库排序与展示</div>
                <div class="row-sub">{{ homeShelvesSummary }}</div>
              </div>
              <NButton size="small" secondary @click="openShelfSortModal">自定义</NButton>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">「我的媒体」封面样式</div>
                <div class="row-sub">
                  当前：{{ currentCoverStyleLabel }} · 共 {{ myMediaCoverStyleOptions.length }} 款风格（本地 / 网盘 / ANI-RSS）
                </div>
              </div>
              <div class="cover-style-inline-ctrl">
                <button
                  type="button"
                  class="cover-style-mini-trigger"
                  :title="`当前样式：${currentCoverStyleLabel}，点击更换`"
                  @click="coverStyleModalOpen = true"
                >
                  <MyMediaCoverCard
                    :shelf="previewCoverData.shelf"
                    :style-mode="currentCoverStyleId"
                    :posters="previewCoverData.posters"
                    :ambient="previewCoverData.ambient"
                  />
                </button>
                <NButton size="small" secondary @click="coverStyleModalOpen = true">更换样式</NButton>
              </div>
            </div>
          </div>

          <NModal v-model:show="coverStyleModalOpen" :mask-closable="true">
            <div class="cover-style-modal">
              <div class="cover-style-modal-head">
                <div>
                  <h3>选择「我的媒体」封面样式</h3>
                  <p>当前选中：{{ currentCoverStyleLabel }} · 实时预览本地、网盘与 ANI-RSS 媒体库卡片效果</p>
                </div>
                <NButton size="small" type="primary" @click="coverStyleModalOpen = false">完成</NButton>
              </div>
              <div class="cover-style-modal-body">
                <div class="cover-style-grid" role="radiogroup" aria-label="我的媒体封面样式">
                  <button
                    v-for="opt in myMediaCoverStyleOptions"
                    :key="opt.id"
                    type="button"
                    class="cover-style-card"
                    :class="{ active: currentCoverStyleId === opt.id }"
                    @click="settings.myMediaCoverStyle = opt.id"
                  >
                    <div class="cover-style-preview">
                      <MyMediaCoverCard
                        :shelf="previewCoverData.shelf"
                        :style-mode="opt.id"
                        :posters="previewCoverData.posters"
                        :ambient="previewCoverData.ambient"
                      />
                      <span v-if="currentCoverStyleId === opt.id" class="cover-style-check">
                        <NIcon :size="14"><CheckmarkCircleOutline /></NIcon>
                      </span>
                    </div>
                    <span class="cover-style-label">{{ opt.label }}</span>
                  </button>
                </div>
              </div>
            </div>
          </NModal>

          <div class="sub-heading">海报墙与展示细节</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">海报卡片密度</div>
                <div class="row-sub">控制媒体库、收藏与搜索结果页的默认海报网格大小</div>
              </div>
              <div class="lang-segment" role="radiogroup" aria-label="海报卡片密度">
                <button
                  v-for="opt in posterDensityOptions"
                  :key="opt.id"
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: (settings.posterDensity || 'normal') === opt.id }"
                  @click="settings.posterDensity = opt.id"
                >
                  {{ opt.label }}
                </button>
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">默认排序方式</div>
                <div class="row-sub">进入媒体库和收藏页时的默认排序规则</div>
              </div>
              <div class="row-control" style="min-width: 160px">
                <NSelect
                  v-model:value="settings.defaultSortBy"
                  size="small"
                  :options="defaultSortOptions"
                />
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">显示集数与已看角标</div>
                <div class="row-sub">在海报右上角显示剧集总数圆点或已看完对勾</div>
              </div>
              <NSwitch v-model:value="settings.showPosterBadges" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">显示社区评分角标</div>
                <div class="row-sub">在海报左下角与追番时间表中展示作品评分</div>
              </div>
              <NSwitch v-model:value="settings.showRatingBadge" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">显示日语原名 / 副标题</div>
                <div class="row-sub">在海报卡片标题下方与详情页展示作品原名，方便追番对照</div>
              </div>
              <NSwitch v-model:value="settings.showOriginalTitle" />
            </div>
          </div>
        </section>

        <!-- 2. 内核与画质 -->
        <section v-else-if="activeGroup === 'engine'" class="setting-pane">
          <div class="pane-head">
            <h2>内核与画质</h2>
            <p>管理内置播放引擎、Anime4K 超分着色器与画质解码开关</p>
          </div>

          <!-- 运行时状态卡 -->
          <div class="group-box">
            <div class="runtime-panel">
              <div class="runtime-header">
                <div class="runtime-title-wrap">
                  <div class="runtime-heading">内置播放引擎与资源</div>
                  <div class="runtime-sub" :title="status?.libmpvPath || ''">
                    {{ runtimeSummary }}
                  </div>
                </div>

                <div class="runtime-actions">
                  <button
                    type="button"
                    class="runtime-btn primary"
                    :disabled="status?.downloading"
                    @click="startDownloadAssets"
                  >
                    <NIcon :size="15"><CloudDownloadOutline /></NIcon>
                    <span>
                      {{
                        status?.downloading
                          ? '下载中...'
                          : status?.libmpvReady && status?.shadersReady && status?.fontReady
                            ? '检查 / 补齐'
                            : status?.libmpvReady || status?.shadersReady || status?.fontReady
                              ? '补齐缺失'
                              : '一键下载'
                      }}
                    </span>
                  </button>

                  <button
                    v-if="!status?.downloading"
                    type="button"
                    class="runtime-btn secondary"
                    title="自行下载离线安装包并手动导入"
                    @click="openManualImportModal"
                  >
                    <NIcon :size="15"><CloudUploadOutline /></NIcon>
                    <span>手动导入</span>
                  </button>

                  <button
                    v-if="status?.downloading"
                    type="button"
                    class="runtime-btn danger"
                    @click="App.cancelPlayerDownload()"
                  >
                    取消
                  </button>

                  <button
                    v-else-if="status?.libmpvReady || status?.shadersReady || status?.fontReady"
                    type="button"
                    class="runtime-btn danger icon-only"
                    :disabled="clearingAssets"
                    title="删除已下载的内核与资源"
                    aria-label="删除已下载的内核与资源"
                    @click="confirmClearAssets"
                  >
                    <NIcon :size="15"><TrashOutline /></NIcon>
                  </button>
                </div>
              </div>

              <div class="runtime-metrics">
                <button
                  type="button"
                  class="metric-tile"
                  :class="{ ready: status?.libmpvReady }"
                  :title="status?.libmpvPath ? `当前路径：${status.libmpvPath}（点击手动导入）` : '点击查看手动下载与导入指引'"
                  @click="openManualImportModal"
                >
                  <div class="metric-label">
                    <span class="metric-dot" />
                    <span>播放内核</span>
                  </div>
                  <div class="metric-val">
                    {{ status?.libmpvReady ? status.libmpvVersion || '已就绪' : '未安装' }}
                  </div>
                </button>

                <button
                  type="button"
                  class="metric-tile"
                  :class="{ ready: status?.shadersReady }"
                  title="点击查看 Anime4K 着色器手动下载与导入指引"
                  @click="openManualImportModal"
                >
                  <div class="metric-label">
                    <span class="metric-dot" />
                    <span>超分着色器</span>
                  </div>
                  <div class="metric-val">
                    {{ status?.shadersReady ? `${status.shaderCount} 个 GLSL` : '未安装' }}
                  </div>
                </button>

                <button
                  type="button"
                  class="metric-tile"
                  :class="{ ready: status?.fontReady }"
                  title="点击查看字幕兜底字体手动下载与导入指引"
                  @click="openManualImportModal"
                >
                  <div class="metric-label">
                    <span class="metric-dot" />
                    <span>字幕兜底字体</span>
                  </div>
                  <div class="metric-val">
                    {{ status?.fontReady ? '已安装' : '未安装' }}
                  </div>
                </button>
              </div>

              <div v-if="!status?.downloading && status?.downloadError" class="runtime-error-bar">
                <span class="runtime-error-text">{{ status.downloadError }}</span>
                <button type="button" class="runtime-error-link" @click="openManualImportModal">
                  改用手动导入
                </button>
              </div>
            </div>

            <div v-if="status?.downloading" class="dl-bar">
              <div class="dl-stage">{{ status.downloadStage }}</div>
              <NProgress type="line" :percentage="status.downloadProgress" :show-indicator="true" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">自定义动态库路径</div>
                <div class="row-sub">留空则自动使用应用内置下载的播放内核</div>
              </div>
              <div class="row-control wide">
                <NInput v-model:value="settings.libmpvPath" size="small" placeholder="使用内置内核" />
                <NButton size="small" secondary @click="pickLibmpv">浏览</NButton>
              </div>
            </div>
          </div>

          <!-- 独立画质与解码开关（可自由组合，播放中可随时热切换） -->
          <div class="sub-heading">画质增强与解码开关</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">Anime4K 动漫超分</div>
                <div class="row-sub">实时 GLSL 神经网络超分锐化线条与细节，轻量省电 / 高清更锐利</div>
              </div>
              <div class="lang-segment" role="radiogroup" aria-label="Anime4K 超分模式">
                <button
                  v-for="opt in anime4kOptions"
                  :key="opt.id"
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: (settings.anime4kMode || 'off') === opt.id }"
                  @click="settings.anime4kMode = opt.id"
                >
                  {{ opt.label }}
                </button>
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">去色带</div>
                <div class="row-sub">消除动漫暗部渐变与低码率片源的色块断层</div>
              </div>
              <NSwitch v-model:value="settings.deband" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">HDR 色调映射</div>
                <div class="row-sub">优化 HDR 与杜比视界在普通屏幕上的亮度与色彩观感</div>
              </div>
              <NSwitch v-model:value="settings.hdrToneMapping" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">高质量缩放</div>
                <div class="row-sub">使用高精度缩放算法，提升非超分场景下的画面清晰度</div>
              </div>
              <NSwitch v-model:value="settings.highQualityScale" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">补帧防抖动</div>
                <div class="row-sub">改善 24fps 横移镜头在 60/120Hz 屏幕上的画面抖动</div>
              </div>
              <NSwitch v-model:value="settings.interpolation" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">ICC 广色域自动色彩管理</div>
                <div class="row-sub">自动读取系统屏幕 ICC 配置文件，防止 P3 广色域屏幕下动漫过饱和</div>
              </div>
              <NSwitch v-model:value="settings.iccProfileAuto" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">硬件解码模式</div>
                <div class="row-sub">自动安全最省电；显存拷贝兼容更多自定义滤镜；极少数冷门片源异常时切软解</div>
              </div>
              <div class="lang-segment" role="radiogroup" aria-label="硬件解码模式">
                <button
                  v-for="opt in hwdecOptions"
                  :key="opt.id"
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: (settings.hwdecMode || 'auto-safe') === opt.id }"
                  @click="settings.hwdecMode = opt.id"
                >
                  {{ opt.label }}
                </button>
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">默认画面填充模式</div>
                <div class="row-sub">控制宽屏或 4:3 片源的窗口适配方式（播放中可随时热切）</div>
              </div>
              <div class="lang-segment" role="radiogroup" aria-label="画面填充模式">
                <button
                  v-for="opt in aspectOptions"
                  :key="opt.id"
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: (settings.aspectMode || 'auto') === opt.id }"
                  @click="settings.aspectMode = opt.id"
                >
                  {{ opt.label }}
                </button>
              </div>
            </div>
          </div>

          <div class="sub-heading-row">
            <span class="sub-heading" style="margin: 0">默认画面色彩微调</span>
            <button
              v-if="settings.videoBrightness || settings.videoContrast || settings.videoSaturation || settings.videoGamma"
              type="button"
              class="reset-link-btn"
              @click="resetVideoColors"
            >
              重置默认
            </button>
          </div>
          <div class="group-box">
            <div class="color-slider-grid">
              <div class="color-item">
                <div class="color-item-head">
                  <span>亮度</span>
                  <span class="color-val">{{ settings.videoBrightness }}</span>
                </div>
                <NSlider v-model:value="settings.videoBrightness" :min="-50" :max="50" :step="1" :tooltip="false" />
              </div>
              <div class="color-item">
                <div class="color-item-head">
                  <span>对比度</span>
                  <span class="color-val">{{ settings.videoContrast }}</span>
                </div>
                <NSlider v-model:value="settings.videoContrast" :min="-50" :max="50" :step="1" :tooltip="false" />
              </div>
              <div class="color-item">
                <div class="color-item-head">
                  <span>饱和度</span>
                  <span class="color-val">{{ settings.videoSaturation }}</span>
                </div>
                <NSlider v-model:value="settings.videoSaturation" :min="-50" :max="50" :step="1" :tooltip="false" />
              </div>
              <div class="color-item">
                <div class="color-item-head">
                  <span>伽马（Gamma）</span>
                  <span class="color-val">{{ settings.videoGamma }}</span>
                </div>
                <NSlider v-model:value="settings.videoGamma" :min="-50" :max="50" :step="1" :tooltip="false" />
              </div>
            </div>
          </div>
        </section>

        <!-- 3. 播放与操控 -->
        <section v-else-if="activeGroup === 'playback'" class="setting-pane">
          <div class="pane-head">
            <h2>播放与操控</h2>
            <p>配置音频、倍速、音轨偏好、跳过片头片尾、截图与快捷键</p>
          </div>

          <div class="sub-heading">音频、倍速与操控</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">多声道混音标准化</div>
                <div class="row-sub">5.1 / 7.1 声道下混为立体声时平衡人声音量</div>
              </div>
              <NSwitch v-model:value="settings.audioNormalize" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">音频源码直通</div>
                <div class="row-sub">将 AC3 / EAC3 / TrueHD / DTS 原始音轨直接透传至功放</div>
              </div>
              <NSwitch v-model:value="settings.audioPassthrough" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">倍速音调校正</div>
                <div class="row-sub">加速或减速播放时保持人声原始音调不变声</div>
              </div>
              <NSwitch v-model:value="settings.audioPitchCorrection" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">记住音量与静音</div>
                <div class="row-sub">下次开播自动沿用上次退出时的音量状态</div>
              </div>
              <NSwitch v-model:value="settings.rememberVolume" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">默认播放倍速</div>
                <div class="row-sub">每次开始播放新剧集时的初始速度</div>
              </div>
              <div class="lang-segment" role="radiogroup" aria-label="默认播放倍速">
                <button
                  v-for="sp in defaultSpeedOptions"
                  :key="sp"
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: Math.abs((settings.defaultSpeed || 1) - sp) < 0.05 }"
                  @click="settings.defaultSpeed = sp"
                >
                  {{ sp }}x
                </button>
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">快进 / 快退步长</div>
                <div class="row-sub">按左右方向键单次跳转的秒数</div>
              </div>
              <div class="lang-segment" role="radiogroup" aria-label="快进快退步长">
                <button
                  v-for="sec in seekStepOptions"
                  :key="sec"
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: (settings.seekStepSec || 5) === sec }"
                  @click="settings.seekStepSec = sec"
                >
                  {{ sec }}s
                </button>
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">长按 → 临时倍速</div>
                <div class="row-sub">播放中按住右方向键触发临时快进，松开自动恢复</div>
              </div>
              <div class="lang-segment" role="radiogroup" aria-label="长按临时倍速">
                <button
                  v-for="sp in holdSpeedOptions"
                  :key="sp"
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: Math.abs((settings.holdSpeed || 2) - sp) < 0.05 }"
                  @click="settings.holdSpeed = sp"
                >
                  {{ sp }}x
                </button>
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">最大音量上限（%）</div>
                <div class="row-sub">允许软件增益超过 100% 应对低音量片源</div>
              </div>
              <NInputNumber v-model:value="settings.maxVolume" size="small" :min="100" :max="200" :step="10" style="width: 118px" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">常驻显示实时网速</div>
                <div class="row-sub">缓冲阶段始终显示；开启后正常播放时也会在右上角显示网速</div>
              </div>
              <NSwitch v-model:value="settings.showPlaybackSpeed" />
            </div>
          </div>

          <div class="sub-heading">番剧偏好与音轨</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">播完自动连播</div>
                <div class="row-sub">自动衔接下一集，季末自动顺延至下一季</div>
              </div>
              <NSwitch v-model:value="settings.autoPlayNext" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">识别章节片头片尾</div>
                <div class="row-sub">自动识别视频内置的 OP / ED 章节标记</div>
              </div>
              <NSwitch v-model:value="settings.skipIntroEnabled" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">首选音轨语言</div>
                <div class="row-sub">开播时自动优先匹配对应语种音轨</div>
              </div>
              <div class="lang-segment" role="radiogroup" aria-label="首选音轨语言">
                <button
                  v-for="p in audioLangPresets"
                  :key="p.id"
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: activeAudioLang === p.id }"
                  @click="selectAudioLang(p)"
                >
                  {{ p.label }}
                </button>
              </div>
            </div>

          </div>

          <div class="sub-heading">片头 / 片尾自动跳过</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">自动跳过片头（OP）</div>
                <div class="row-sub">检测到服务端 Marker 或章节片头时自动秒跳，无需手动点击</div>
              </div>
              <NSwitch v-model:value="settings.autoSkipIntro" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">自动跳过片尾（ED）</div>
                <div class="row-sub">检测到片尾时自动跳至片尾结束 / 衔接下一集</div>
              </div>
              <NSwitch v-model:value="settings.autoSkipCredits" />
            </div>
          </div>

          <div class="sub-heading">一键截图（播放中按 s 键）</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">截图保存目录</div>
                <div class="row-sub">留空则默认保存到系统桌面</div>
              </div>
              <div class="row-control wide">
                <NInput v-model:value="settings.screenshotDir" size="small" placeholder="默认桌面" />
                <NButton size="small" secondary @click="pickScreenshotDir">浏览</NButton>
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">截图格式</div>
                <div class="row-sub">PNG 无损最清晰，WebP / JPG 体积更小</div>
              </div>
              <div class="lang-segment" role="radiogroup" aria-label="截图格式">
                <button
                  v-for="opt in screenshotFormatOptions"
                  :key="opt.id"
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: (settings.screenshotFormat || 'png') === opt.id }"
                  @click="settings.screenshotFormat = opt.id"
                >
                  {{ opt.label }}
                </button>
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">截图包含字幕与弹幕</div>
                <div class="row-sub">关闭则只截取纯净视频画面（适合截壁纸）</div>
              </div>
              <NSwitch v-model:value="settings.screenshotIncludeSub" />
            </div>
          </div>

          <div class="sub-heading" style="display: flex; justify-content: space-between; align-items: center">
            <span>播放页快捷键自定义（点击按键后按下新键录入，Esc 取消）</span>
            <NButton size="tiny" secondary @click="resetKeybindings">恢复默认</NButton>
          </div>
          <div class="group-box">
            <div v-for="kb in keybindingItems" :key="kb.action" class="setting-row compact">
              <span class="row-title">{{ kb.label }}</span>
              <button
                type="button"
                class="keycap-btn"
                :class="{ recording: recordingKeyAction === kb.action }"
                @click="startRecordKey(kb.action)"
              >
                {{
                  recordingKeyAction === kb.action
                    ? '请按键...'
                    : formatKeyCode(settings.keybindings?.[kb.action] || DEFAULT_SETTINGS.keybindings?.[kb.action] || '')
                }}
              </button>
            </div>
          </div>
        </section>

        <!-- 3B. 字幕与 AI -->
        <section v-else-if="activeGroup === 'subtitle'" class="setting-pane">
          <div class="pane-head">
            <h2>字幕与 AI</h2>
            <p>配置首选字幕、样式外观与 AI 字幕双语翻译</p>
          </div>

          <div class="sub-heading">字幕外观与匹配</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">首选字幕语言</div>
                <div class="row-sub">自动匹配内封与外挂字幕轨道，繁简均自动兼容</div>
              </div>
              <div class="lang-segment" role="radiogroup" aria-label="首选字幕语言">
                <button
                  v-for="p in subLangPresets"
                  :key="p.id"
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: activeSubLang === p.id }"
                  @click="selectSubLang(p)"
                >
                  {{ p.label }}
                </button>
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">字幕缩放与垂直位置</div>
                <div class="row-sub">调整字幕大小倍率（0.5 ~ 2.0）与距顶部百分比（100 为底部）</div>
              </div>
              <NSpace size="small">
                <NInputNumber v-model:value="settings.subScale" size="small" :min="0.5" :max="2.0" :step="0.1" style="width: 96px" />
                <NInputNumber v-model:value="settings.subPos" size="small" :min="0" :max="100" :step="5" style="width: 96px" />
              </NSpace>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">ASS 字幕样式覆盖</div>
                <div class="row-sub">保留特效适合番剧特效字幕；强制统一可解决异常字号或遮挡画面</div>
              </div>
              <div class="lang-segment" role="radiogroup" aria-label="ASS 字幕样式覆盖">
                <button
                  v-for="opt in subOverrideOptions"
                  :key="opt.id"
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: (settings.subAssOverride || 'no') === opt.id }"
                  @click="settings.subAssOverride = opt.id"
                >
                  {{ opt.label }}
                </button>
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">字幕优先置于黑边</div>
                <div class="row-sub">宽屏存在上下黑边时将字幕移入黑边，不遮挡画面</div>
              </div>
              <NSwitch v-model:value="settings.subUseMargins" />
            </div>
          </div>

          <div class="sub-heading">AI 字幕翻译</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">翻译引擎</div>
                <div class="row-sub">
                  {{
                    settings.aiSubProvider === 'apple_translate'
                      ? aiSubCap?.appleTranslateHint || '系统自带离线翻译，免 Key 且不限地区'
                      : settings.aiSubProvider === 'apple'
                        ? aiSubCap?.appleReason || '系统端侧大模型离线翻译，免 Key'
                        : '支持官方 API、自定义中转站与本机 Ollama'
                  }}
                </div>
              </div>
              <div class="lang-segment" role="radiogroup" aria-label="AI 字幕翻译引擎">
                <button
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: (settings.aiSubProvider || 'openai') === 'openai' }"
                  @click="settings.aiSubProvider = 'openai'"
                >
                  OpenAI 兼容
                </button>
                <button
                  v-if="aiSubCap?.appleSupported"
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: settings.aiSubProvider === 'apple_translate' }"
                  @click="settings.aiSubProvider = 'apple_translate'"
                >
                  Apple 离线翻译
                </button>
                <button
                  v-if="aiSubCap?.appleSupported"
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: settings.aiSubProvider === 'apple' }"
                  @click="settings.aiSubProvider = 'apple'"
                >
                  Apple 端侧模型
                </button>
              </div>
            </div>

            <template v-if="(settings.aiSubProvider || 'openai') === 'openai'">
              <div class="setting-row">
                <div class="row-text">
                  <div class="row-title">服务预设</div>
                  <div class="row-sub">一键填入常用服务地址与默认模型</div>
                </div>
                <div class="lang-segment">
                  <button
                    v-for="p in aiSubPresets"
                    :key="p.label"
                    type="button"
                    class="lang-seg-btn"
                    :class="{ active: settings.aiSubBaseUrl === p.baseUrl }"
                    @click="applyAISubPreset(p)"
                  >
                    {{ p.label }}
                  </button>
                </div>
              </div>

              <div class="setting-row">
                <div class="row-text">
                  <div class="row-title">接口地址</div>
                  <div class="row-sub">支持官方接口、自定义中转站或本机地址，仅填域名会自动补全 /v1</div>
                </div>
                <div class="row-control wide">
                  <NInput
                    v-model:value="settings.aiSubBaseUrl"
                    size="small"
                    placeholder="https://api.openai.com/v1 或中转站域名"
                  />
                </div>
              </div>

              <div class="setting-row">
                <div class="row-text">
                  <div class="row-title">API Key</div>
                  <div class="row-sub">云端与中转站必填，本机服务可留空</div>
                </div>
                <div class="row-control wide">
                  <NInput
                    v-model:value="settings.aiSubApiKey"
                    type="password"
                    show-password-on="click"
                    size="small"
                    placeholder="sk-..."
                  />
                </div>
              </div>

              <div class="setting-row">
                <div class="row-text">
                  <div class="row-title">翻译模型</div>
                  <div class="row-sub">手动输入或点击右侧拉取可用模型</div>
                </div>
                <div class="row-control wide">
                  <NSelect
                    v-if="aiSubModelList.length > 0"
                    v-model:value="settings.aiSubModel"
                    size="small"
                    filterable
                    tag
                    :options="aiSubModelOptions"
                    placeholder="选择或输入模型名"
                  />
                  <NInput
                    v-else
                    v-model:value="settings.aiSubModel"
                    size="small"
                    placeholder="gpt-4o-mini / deepseek-chat"
                  />
                  <NButton size="small" secondary :loading="fetchingAIModels" @click="handleFetchAIModels">
                    拉取模型
                  </NButton>
                </div>
              </div>
            </template>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">目标语言</div>
                <div class="row-sub">播放器内一键 AI 翻译的输出语言</div>
              </div>
              <div class="row-control" style="width: 170px">
                <NSelect
                  v-model:value="settings.aiSubTargetLang"
                  size="small"
                  :options="aiSubTargetLangOptions"
                />
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">双语对照</div>
                <div class="row-sub">译文在上、原文在下，保留原时间轴与定位</div>
              </div>
              <NSwitch v-model:value="settings.aiSubBilingual" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">连通测试</div>
                <div class="row-sub">试译一句台词，确认当前引擎可用</div>
              </div>
              <NButton size="small" secondary :loading="testingAISub" @click="handleTestAISubtitle">
                测试翻译
              </NButton>
            </div>
          </div>

        </section>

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
          @update:cache-stats="(st) => (cacheStats = st)"
        />

        <!-- 6. 媒体下载 -->
        <section v-else-if="activeGroup === 'download'" class="setting-pane">
          <div class="pane-head">
            <h2>媒体下载</h2>
            <p>配置本地保存目录、命名规则与下载行为</p>
          </div>

          <div class="sub-heading-row">
            <div class="sub-heading">保存位置与命名</div>
            <NButton size="tiny" quaternary @click="resetDownloadTemplates">恢复默认模板</NButton>
          </div>
          <div class="group-box">
            <div class="setting-row setting-row-stack">
              <div class="row-text">
                <div class="row-title">下载目录</div>
                <div class="row-sub">
                  留空默认保存至 {{ defaultDownloadDir || '~/Downloads/AniKino' }}
                </div>
              </div>
              <div class="dl-tmpl-input-row">
                <NInput
                  v-model:value="settings.downloadDir"
                  size="small"
                  clearable
                  :placeholder="defaultDownloadDir || '~/Downloads/AniKino'"
                />
                <NButton size="small" secondary @click="pickDownloadDir">
                  <template #icon><NIcon><FolderOpenOutline /></NIcon></template>
                  选择
                </NButton>
              </div>
            </div>

            <div class="setting-row setting-row-stack">
              <div class="row-text">
                <div class="row-title">电影命名模板</div>
                <div class="row-sub">支持 ${} 变量，无年份时自动省略空括号</div>
              </div>
              <div class="dl-tmpl-editor">
                <div class="dl-tmpl-input-row">
                  <NInput
                    v-model:value="settings.downloadMovieTemplate"
                    size="small"
                    placeholder="${initial}/${title} (${year})/${filename}"
                  />
                  <NPopover trigger="click" placement="bottom-end" :show-arrow="false">
                    <template #trigger>
                      <NButton size="small" secondary>插入变量</NButton>
                    </template>
                    <div class="dl-token-popover">
                      <div class="dl-token-pop-title">点击追加占位符</div>
                      <div class="dl-token-grid">
                        <button
                          v-for="tk in movieTemplateTokens"
                          :key="'m:' + tk.token"
                          type="button"
                          class="dl-token-chip"
                          @click="appendTemplateToken('movie', tk.token)"
                        >
                          <span class="dl-tk-code">{{ tk.token }}</span>
                          <span class="dl-tk-desc">{{ tk.label }}</span>
                        </button>
                      </div>
                    </div>
                  </NPopover>
                </div>
                <div v-if="moviePathPreview" class="dl-preview-line" :title="moviePathPreview">
                  示例：{{ moviePathPreview }}
                </div>
              </div>
            </div>

            <div class="setting-row setting-row-stack">
              <div class="row-text">
                <div class="row-title">剧集命名模板</div>
                <div class="row-sub">支持首字母、季集补零与画质规格等变量</div>
              </div>
              <div class="dl-tmpl-editor">
                <div class="dl-tmpl-input-row">
                  <NInput
                    v-model:value="settings.downloadSeriesTemplate"
                    size="small"
                    placeholder="${initial}/${title} (${year})/Season ${season00}/${filename}"
                  />
                  <NPopover trigger="click" placement="bottom-end" :show-arrow="false">
                    <template #trigger>
                      <NButton size="small" secondary>插入变量</NButton>
                    </template>
                    <div class="dl-token-popover">
                      <div class="dl-token-pop-title">点击追加占位符</div>
                      <div class="dl-token-grid">
                        <button
                          v-for="tk in seriesTemplateTokens"
                          :key="'s:' + tk.token"
                          type="button"
                          class="dl-token-chip"
                          @click="appendTemplateToken('series', tk.token)"
                        >
                          <span class="dl-tk-code">{{ tk.token }}</span>
                          <span class="dl-tk-desc">{{ tk.label }}</span>
                        </button>
                      </div>
                    </div>
                  </NPopover>
                </div>
                <div v-if="seriesPathPreview" class="dl-preview-line" :title="seriesPathPreview">
                  示例：{{ seriesPathPreview }}
                </div>
              </div>
            </div>
          </div>

          <div class="sub-heading">队列与文件</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">同时下载任务数</div>
                <div class="row-sub">并发下载上限（1~5）</div>
              </div>
              <NInputNumber
                v-model:value="settings.downloadMaxConcurrent"
                size="small"
                :min="1"
                :max="5"
                style="width: 110px"
              />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">下载限速（MB/s）</div>
                <div class="row-sub">设为 0 不限速</div>
              </div>
              <NInputNumber
                v-model:value="settings.downloadSpeedLimitMb"
                size="small"
                :min="0"
                :max="500"
                style="width: 110px"
              />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">断流自动重试次数</div>
                <div class="row-sub">网络波动时自动续传的次数，设为 0 不重试</div>
              </div>
              <NInputNumber
                v-model:value="settings.downloadMaxRetries"
                size="small"
                :min="0"
                :max="5"
                style="width: 110px"
              />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">已有同名文件</div>
                <div class="row-sub">自动：文件名与大小均一致则跳过，否则覆盖</div>
              </div>
              <NSelect
                v-model:value="settings.downloadConflictPolicy"
                size="small"
                style="width: 140px"
                :options="[
                  { label: '自动', value: 'auto' },
                  { label: '跳过', value: 'skip' },
                  { label: '覆盖', value: 'overwrite' },
                ]"
              />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">同时下载外挂字幕</div>
                <div class="row-sub">将匹配的外挂字幕按视频同名保存到同目录</div>
              </div>
              <NSwitch v-model:value="settings.downloadWithSubtitles" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">删除文件时清理空目录</div>
                <div class="row-sub">向上清理残留的空文件夹，保留下载根目录</div>
              </div>
              <NSwitch v-model:value="settings.downloadCleanEmptyDirs" />
            </div>
          </div>

          <div class="sub-heading">行为与通知</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">播放时暂停下载</div>
                <div class="row-sub">开始播放后暂停队列，退出播放自动恢复</div>
              </div>
              <NSwitch v-model:value="settings.downloadPauseOnPlay" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">启动时自动续传</div>
                <div class="row-sub">重新打开应用后自动继续未完成的下载</div>
              </div>
              <NSwitch v-model:value="settings.downloadAutoResume" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">下载时阻止休眠</div>
                <div class="row-sub">有进行中的下载任务时保持电脑唤醒</div>
              </div>
              <NSwitch v-model:value="settings.downloadPreventSleep" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">完成通知</div>
                <div class="row-sub">整部完成：剧集全部下完提醒一次，电影下完立即提醒</div>
              </div>
              <NSelect
                v-model:value="settings.downloadNotifyMode"
                size="small"
                style="width: 140px"
                :options="[
                  { label: '整部完成', value: 'batch' },
                  { label: '每集完成', value: 'each' },
                  { label: '关闭', value: 'off' },
                ]"
              />
            </div>
          </div>
        </section>

        <!-- 6.5 插件与商店 -->
        <SettingsPluginsPane
          v-else-if="activeGroup === 'plugins'"
          @plugins-changed="emit('sources-changed')"
        />

        <!-- 7. 网络与缓冲 -->
        <section v-else-if="activeGroup === 'network'" class="setting-pane">
          <div class="pane-head">
            <h2>网络与缓冲</h2>
            <p>配置全局网络代理、播放缓存与多线程流加速</p>
          </div>

          <div class="sub-heading">网络代理</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">全局代理</div>
                <div class="row-sub">默认作用于所有网络请求，单个播放源可单独覆盖或设为直连</div>
              </div>
              <NSwitch v-model:value="settings.proxyEnabled" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">代理地址</div>
                <div class="row-sub">支持 HTTP、HTTPS 与 SOCKS5 协议</div>
              </div>
              <div class="row-control wide" style="display: flex; gap: 8px; align-items: center">
                <NInput
                  v-model:value="settings.proxyUrl"
                  size="small"
                  placeholder="http://127.0.0.1:7890"
                  style="flex: 1"
                />
                <NButton
                  size="small"
                  secondary
                  round
                  :loading="testingProxy"
                  :disabled="!settings.proxyUrl?.trim()"
                  @click="handleTestProxy"
                >
                  测试
                </NButton>
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">播放器走代理</div>
                <div class="row-sub">将视频流一并经代理转发，局域网地址默认直连</div>
              </div>
              <NSwitch v-model:value="settings.proxyForMpv" :disabled="!settings.proxyEnabled" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">直连名单</div>
                <div class="row-sub">逗号分隔，已内置常见局域网段自动直连</div>
              </div>
              <div class="row-control wide">
                <NInput
                  v-model:value="settings.proxyNoProxy"
                  size="small"
                  placeholder=".local, my-nas.org, 100.64.0.0/10"
                />
              </div>
            </div>
          </div>

          <div class="sub-heading">缓冲与加速</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">缓存位置</div>
                <div class="row-sub">内存模式最快；磁盘模式可缓存大体积原盘，退出自动清理</div>
              </div>
              <div class="lang-segment" role="radiogroup" aria-label="播放缓存模式">
                <button
                  v-for="opt in cacheModeOptions"
                  :key="opt.id"
                  type="button"
                  class="lang-seg-btn"
                  :class="{ active: (settings.cacheMode || 'memory') === opt.id }"
                  @click="settings.cacheMode = opt.id"
                >
                  {{ opt.label }}
                </button>
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">缓冲大小（MB）与预读时长</div>
                <div class="row-sub">自动保留 1/3 用于回退，短距离回看无需重新缓冲</div>
              </div>
              <NSpace size="small" align="center">
                <NInputNumber v-model:value="settings.demuxerCacheMb" size="small" :min="64" :max="4096" :step="64" style="width: 108px" />
                <NSelect
                  v-model:value="settings.cacheReadAheadSec"
                  size="small"
                  :options="cacheReadAheadOptions"
                  style="width: 104px"
                />
              </NSpace>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">下一集预热</div>
                <div class="row-sub">提前预热下一集链接与弹幕，切集更流畅</div>
              </div>
              <NSwitch v-model:value="settings.prefetchNextEpisode" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">多线程流加速</div>
                <div class="row-sub">通过并发分片提升公网 Emby 与网盘的单连接速度</div>
              </div>
              <NSpace size="small" align="center">
                <NSelect
                  v-if="settings.multiThreadStream"
                  v-model:value="settings.multiThreadConns"
                  size="small"
                  :options="multiThreadConnsOptions"
                  style="width: 126px"
                />
                <NSwitch v-model:value="settings.multiThreadStream" />
              </NSpace>
            </div>
          </div>

        </section>

        <!-- 8. 常规与隐私 -->
        <section v-else-if="activeGroup === 'general'" class="setting-pane">
          <div class="pane-head">
            <h2>常规与隐私</h2>
            <p>配置启动窗口、系统托盘、隐私锁、数据维护与外部唤起</p>
          </div>

          <div class="sub-heading">隐私锁</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">隐私锁密码</div>
                <div class="row-sub">
                  <template v-if="privacyStatus?.lockEnabled">
                    已开启 4 位数字密码保护，重启应用后自动重新锁定
                  </template>
                  <template v-else>
                    设置 4 位数字密码后，解锁或取消隐藏播放源时均需验证
                  </template>
                </div>
              </div>
              <NSpace :size="8">
                <NButton
                  v-if="!privacyStatus?.lockEnabled"
                  size="small"
                  type="primary"
                  secondary
                  @click="openPrivacyPinModal('set')"
                >
                  设置密码
                </NButton>
                <template v-else>
                  <NButton size="small" secondary @click="openPrivacyPinModal('change')">修改密码</NButton>
                  <NButton size="small" quaternary type="error" @click="openPrivacyPinModal('remove')">移除密码</NButton>
                </template>
              </NSpace>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">隐藏播放源状态</div>
                <div class="row-sub">
                  已隐藏 {{ privacyStatus?.hiddenSourceCount || 0 }} 个播放源 ·
                  {{ privacyStatus?.unlocked ? '本次会话已解锁' : '已锁定隐藏' }}
                  · 快捷键 ⌘⇧P / Ctrl+Shift+P
                </div>
              </div>
              <NSpace :size="8">
                <NButton
                  v-if="privacyStatus?.unlocked"
                  size="small"
                  type="primary"
                  secondary
                  @click="emit('lock-privacy')"
                >
                  <template #icon>
                    <NIcon><LockClosedOutline /></NIcon>
                  </template>
                  立即锁定
                </NButton>
                <NButton
                  v-else
                  size="small"
                  secondary
                  :disabled="(privacyStatus?.hiddenSourceCount || 0) === 0"
                  @click="emit('request-unlock')"
                >
                  <template #icon>
                    <NIcon><LockOpenOutline /></NIcon>
                  </template>
                  解锁查看
                </NButton>
              </NSpace>
            </div>
          </div>

          <div class="sub-heading">启动与窗口</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">默认首页播放源</div>
                <div class="row-sub">启动应用时默认打开的播放源，删除后自动回退到全部播放源</div>
              </div>
              <div class="row-control" style="min-width: 240px">
                <NSelect
                  v-model:value="settings.defaultHomeSourceId"
                  size="small"
                  :options="defaultHomeSourceOptions"
                />
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">默认启动页面</div>
                <div class="row-sub">打开应用时默认进入的顶栏页面</div>
              </div>
              <div class="row-control" style="min-width: 180px">
                <NSelect
                  v-model:value="settings.defaultStartTab"
                  size="small"
                  :options="startTabOptions"
                />
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">记住窗口大小与位置</div>
                <div class="row-sub">退出时保存窗口尺寸与位置，下次启动自动还原</div>
              </div>
              <NSwitch v-model:value="settings.rememberWindowBounds" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">启用系统托盘</div>
                <div class="row-sub">在系统菜单栏或任务栏显示托盘图标</div>
              </div>
              <NSwitch v-model:value="settings.enableTray" />
            </div>

            <div v-if="settings.enableTray" class="setting-row">
              <div class="row-text">
                <div class="row-title">关闭窗口时最小化到托盘</div>
                <div class="row-sub">点击关闭按钮时隐藏至后台运行，可从托盘菜单彻底退出</div>
              </div>
              <NSwitch v-model:value="settings.closeToTray" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">桌面系统通知</div>
                <div class="row-sub">窗口退至后台时推送下载、刮削与同步异常提醒</div>
              </div>
              <NSwitch v-model:value="settings.enableSystemNotify" />
            </div>
          </div>

          <div class="sub-heading">数据与维护</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">本地数据目录</div>
                <div class="row-sub">存放媒体索引、加密凭据与偏好设置</div>
              </div>
              <NButton size="small" secondary @click="App.openDataDirectory()">
                <template #icon>
                  <NIcon><FolderOpenOutline /></NIcon>
                </template>
                打开目录
              </NButton>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">备份与迁移</div>
                <div class="row-sub">导出或导入播放源、画质参数与本地收藏</div>
              </div>
              <NSpace size="small" :wrap="false" style="flex-shrink: 0">
                <NButton size="small" secondary @click="handleExportBackup">导出配置</NButton>
                <NButton size="small" secondary @click="handleImportBackup">导入配置</NButton>
              </NSpace>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">云同步</div>
                <div class="row-sub">通过 WebDAV 或 iCloud Drive 同步播放源、设置、收藏与历史</div>
              </div>
              <NButton size="small" secondary @click="showWebDAVSyncModal = true">
                <template #icon>
                  <NIcon><CloudUploadOutline /></NIcon>
                </template>
                配置与同步
              </NButton>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">清理冗余数据</div>
                <div class="row-sub">清理已删除播放源残留的历史、收藏与索引记录</div>
              </div>
              <NButton
                size="small"
                secondary
                :loading="cleaningOrphanDB"
                @click="handleCleanupOrphanDB"
              >
                立即清理
              </NButton>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">日志与诊断</div>
                <div class="row-sub">查看运行日志或一键打包诊断信息</div>
              </div>
              <NSpace size="small" :wrap="false" style="flex-shrink: 0">
                <NButton size="small" secondary @click="App.openLogDirectory()">
                  <template #icon>
                    <NIcon><FolderOpenOutline /></NIcon>
                  </template>
                  打开日志
                </NButton>
                <NButton size="small" secondary @click="handleExportDiagnostics">导出诊断包</NButton>
              </NSpace>
            </div>
          </div>

          <div class="sub-heading">外部唤起</div>
          <div class="group-box">
            <div class="setting-row scheme-row">
              <div class="scheme-top">
                <div class="row-text">
                  <div class="row-title scheme-title-line">
                    <span>anikino:// 协议</span>
                    <span class="scheme-status-pill" :class="{ ok: urlSchemeStatus.registered }">
                      <span class="scheme-status-dot" />
                      {{ urlSchemeStatus.registered ? '已注册' : '未注册' }}
                    </span>
                  </div>
                  <div class="row-sub">支持从 ANI-RSS 或浏览器一键唤起播放</div>
                </div>
                <div class="scheme-actions">
                  <NButton size="small" secondary round @click="handleCopySchemeExample">
                    <template #icon>
                      <NIcon><CopyOutline /></NIcon>
                    </template>
                    复制模板
                  </NButton>
                  <NButton size="small" secondary round :loading="registeringScheme" @click="handleRegisterScheme">
                    重新注册
                  </NButton>
                </div>
              </div>

              <div class="scheme-template-bar" title="点击复制唤起模板" @click="handleCopySchemeExample">
                <span class="scheme-template-tag">模板</span>
                <code class="scheme-template-code selectable-text">anikino://play?url={url}&amp;title={title}</code>
                <NIcon :size="14" class="scheme-template-copy"><CopyOutline /></NIcon>
              </div>
            </div>
          </div>
        </section>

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
      @status-updated="handleGuideStatusUpdated"
    />

    <!-- 首页媒体库排序与展示独立弹窗 -->
    <HomeShelfSortModal
      v-model:show="showShelfSortModal"
      :shelves="allHomeShelves"
      :sources="sources"
      :loading="loadingHomeShelves"
      :shelf-order="settings.homeShelfOrder || []"
      :hidden-shelves="settings.homeHiddenShelves || []"
      :summary="homeShelvesSummary"
      @update:shelf-order="(v) => (settings.homeShelfOrder = v)"
      @update:hidden-shelves="(v) => (settings.homeHiddenShelves = v)"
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

.setting-row-stack {
  flex-direction: column;
  align-items: stretch !important;
  gap: 10px !important;
}

.dl-tmpl-editor {
  display: flex;
  flex-direction: column;
  gap: 6px;
  width: 100%;
}

.dl-tmpl-input-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.dl-token-popover {
  width: 340px;
  max-width: 82vw;
  padding: 4px 2px;
}

.dl-token-pop-title {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--text-tertiary, #94a3b8);
  margin-bottom: 8px;
}

.dl-token-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 6px;
}

.dl-token-chip {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  padding: 5px 8px;
  border-radius: 7px;
  border: none;
  background: rgba(148, 163, 184, 0.1);
  color: var(--text-primary);
  font-size: 11px;
  cursor: pointer;
  transition: background-color 0.14s ease, color 0.14s ease;
}

.dl-token-chip:hover {
  color: var(--accent, #818cf8);
  background: var(--accent-soft, rgba(99, 102, 241, 0.16));
}

.dl-tk-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-weight: 600;
}

.dl-tk-desc {
  font-size: 10.5px;
  color: var(--text-tertiary, #94a3b8);
  flex-shrink: 0;
}

.dl-preview-line {
  font-size: 11.5px;
  line-height: 1.5;
  color: var(--text-tertiary, #94a3b8);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  white-space: normal;
  word-break: break-all;
  padding: 5px 9px;
  border-radius: 7px;
  background: rgba(148, 163, 184, 0.07);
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
  transition: all 0.16s ease;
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

.settings-nav-save {
  margin-top: 14px;
  padding-top: 12px;
  border-top: 1px solid var(--border-subtle);
}

.settings-body {
  min-width: 0;
}

.setting-pane {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.pane-head h2 {
  margin: 0 0 4px;
  font-size: 20px;
  font-weight: 700;
  color: var(--ink-primary);
}

.pane-head p {
  margin: 0;
  font-size: 13px;
  color: var(--ink-muted);
}

.sub-heading {
  margin-top: 4px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-muted);
  padding-left: 4px;
}

.option-grid {
  display: grid;
  gap: 12px;
}

.option-grid.three-col {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}

.option-grid.two-col {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

.select-tile {
  padding: 16px;
  border-radius: 14px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(18px);
  cursor: pointer;
  transition: border-color 0.18s ease, background 0.18s ease, transform 0.16s ease;
}

.select-tile:hover {
  border-color: var(--border-strong);
  transform: translateY(-1px);
}

.select-tile.active {
  background: var(--accent-soft);
  border-color: var(--accent-border);
}

.tile-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
}

.tile-icon {
  width: 32px;
  height: 32px;
  border-radius: 9px;
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.select-tile.active .tile-icon {
  background: var(--accent);
  color: #ffffff;
}

.tile-check {
  color: var(--accent);
}

.tile-title {
  font-size: 14px;
  font-weight: 700;
  color: var(--ink-primary);
}

.tile-desc {
  margin-top: 4px;
  font-size: 12px;
  line-height: 1.55;
  color: var(--ink-muted);
}

.group-box {
  border-radius: 16px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(18px);
  overflow: hidden;
}

.runtime-panel {
  padding: 16px 18px;
  border-bottom: 1px solid var(--border-subtle);
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.runtime-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}

.runtime-title-wrap {
  display: flex;
  flex-direction: column;
  min-width: 0;
  flex: 1;
  overflow: hidden;
}

.runtime-status-dot {
  width: 9px;
  height: 9px;
  border-radius: 999px;
  flex-shrink: 0;
}

.runtime-status-dot.ready {
  background: var(--accent);
  box-shadow: 0 0 0 4px var(--accent-soft);
}

.runtime-status-dot.pending {
  background: #f59e0b;
  box-shadow: 0 0 0 4px rgba(245, 158, 11, 0.16);
}

.runtime-heading {
  font-size: 14px;
  font-weight: 600;
  color: var(--ink-primary);
}

.runtime-sub {
  margin-top: 3px;
  font-size: 12px;
  color: var(--ink-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 100%;
}

.runtime-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.runtime-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 32px;
  padding: 0 13px;
  border-radius: 9px;
  font-size: 12.5px;
  font-weight: 600;
  white-space: nowrap;
  flex-shrink: 0;
  cursor: pointer;
  border: 1px solid transparent;
  transition: background-color 0.16s ease, border-color 0.16s ease, color 0.16s ease, opacity 0.16s ease;
}

.runtime-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.runtime-btn.primary {
  background: var(--accent);
  color: #ffffff;
}

.runtime-btn.primary:hover:not(:disabled) {
  opacity: 0.9;
}

.runtime-btn.secondary {
  background: var(--bg-nav-hover);
  border-color: var(--border-subtle);
  color: var(--ink-primary);
}

.runtime-btn.secondary:hover:not(:disabled) {
  border-color: var(--accent-border);
  color: var(--accent);
}

.runtime-btn.danger {
  background: rgba(239, 68, 68, 0.08);
  border-color: rgba(239, 68, 68, 0.22);
  color: #f87171;
}

.runtime-btn.danger:hover:not(:disabled) {
  background: rgba(239, 68, 68, 0.16);
  border-color: rgba(239, 68, 68, 0.36);
}

.runtime-btn.icon-only {
  width: 32px;
  padding: 0;
  justify-content: center;
}

.runtime-metrics {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
}

.metric-tile {
  padding: 10px 12px;
  border-radius: 10px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  text-align: left;
  gap: 4px;
  cursor: pointer;
  transition: border-color 0.16s ease, background-color 0.16s ease;
}

.metric-tile:hover {
  border-color: var(--accent-border);
}

.metric-label {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 11.5px;
  color: var(--ink-muted);
}

.metric-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: var(--ink-muted);
  opacity: 0.45;
  flex-shrink: 0;
}

.metric-tile.ready .metric-dot {
  background: var(--accent);
  opacity: 1;
}

.metric-val {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 100%;
}

.metric-tile.ready .metric-val {
  color: var(--ink-primary);
}

.runtime-error-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 8px 12px;
  border-radius: 9px;
  background: rgba(239, 68, 68, 0.08);
  border: 1px solid rgba(239, 68, 68, 0.2);
}

.runtime-error-text {
  font-size: 12px;
  color: #f87171;
  line-height: 1.4;
  min-width: 0;
  flex: 1;
}

.runtime-error-link {
  background: none;
  border: none;
  padding: 0;
  font-size: 12px;
  font-weight: 600;
  color: var(--accent);
  cursor: pointer;
  white-space: nowrap;
  flex-shrink: 0;
}

.runtime-error-link:hover {
  text-decoration: underline;
}

.dl-bar {
  padding: 10px 18px 14px;
  border-bottom: 1px solid var(--border-subtle);
}

.dl-stage {
  font-size: 12px;
  color: var(--ink-secondary);
  margin-bottom: 6px;
}

.setting-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 14px 18px;
  border-bottom: 1px solid var(--border-subtle);
}

.setting-row:last-child {
  border-bottom: none;
}

.setting-row.compact {
  padding: 11px 18px;
}

.row-text {
  min-width: 0;
}

.row-title {
  font-size: 13.5px;
  font-weight: 500;
  color: var(--ink-primary);
}

.row-sub {
  margin-top: 2px;
  font-size: 12px;
  color: var(--ink-muted);
}

.row-control.wide {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 280px;
  flex-shrink: 0;
}

.lang-segment {
  display: inline-flex;
  align-items: center;
  padding: 3px;
  gap: 2px;
  border-radius: 10px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  flex-shrink: 0;
}

.lang-seg-btn {
  min-width: 46px;
  height: 28px;
  padding: 0 10px;
  border: none;
  border-radius: 7px;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.16s ease, color 0.16s ease;
}

.lang-seg-btn:hover:not(.active) {
  color: var(--ink-primary);
  background: rgba(128, 128, 148, 0.12);
}

.lang-seg-btn.active {
  background: var(--accent);
  color: #ffffff;
  font-weight: 600;
  box-shadow: 0 2px 8px rgba(79, 70, 229, 0.35);
}

.cover-style-inline-ctrl {
  display: inline-flex;
  align-items: center;
  gap: 12px;
  flex-shrink: 0;
}

.cover-style-mini-trigger {
  position: relative;
  width: 96px;
  aspect-ratio: 16 / 9;
  padding: 0;
  border-radius: 8px;
  overflow: hidden;
  border: 1px solid var(--border-strong);
  background: var(--bg-canvas);
  cursor: pointer;
  transition: transform 0.16s ease, border-color 0.16s ease;
}

.cover-style-mini-trigger:hover {
  transform: scale(1.04);
  border-color: var(--accent);
}

.cover-style-modal {
  width: min(820px, 92vw);
  max-height: 82vh;
  display: flex;
  flex-direction: column;
  border-radius: 16px;
  background: var(--bg-surface-strong);
  border: 1px solid var(--border-subtle);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.48);
  overflow: hidden;
}

.cover-style-modal-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 18px 22px 14px;
  border-bottom: 1px solid var(--border-subtle);
}

.cover-style-modal-head h3 {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
  color: var(--ink-primary);
}

.cover-style-modal-head p {
  margin: 4px 0 0;
  font-size: 12.5px;
  color: var(--ink-muted);
}

.cover-style-modal-body {
  padding: 18px 22px 22px;
  overflow-y: auto;
}

.cover-style-grid {
  width: 100%;
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(176px, 1fr));
  gap: 14px;
}

.cover-style-card {
  border: 1.5px solid var(--border-subtle);
  border-radius: 12px;
  padding: 6px 6px 8px;
  background: var(--bg-glass);
  cursor: pointer;
  display: flex;
  flex-direction: column;
  gap: 7px;
  text-align: left;
  transition: border-color 0.18s ease, background 0.18s ease, transform 0.18s ease;
}

.cover-style-card:hover {
  border-color: color-mix(in srgb, var(--accent) 48%, var(--border-subtle));
  background: var(--bg-glass-hover);
  transform: translateY(-2px);
}

.cover-style-card.active {
  border-color: var(--accent);
  background: color-mix(in srgb, var(--accent-soft) 55%, var(--bg-glass));
}

.cover-style-preview {
  position: relative;
  width: 100%;
  aspect-ratio: 16 / 9;
  border-radius: 8px;
  overflow: hidden;
}

.cover-style-check {
  position: absolute;
  top: 6px;
  right: 6px;
  z-index: 6;
  width: 22px;
  height: 22px;
  border-radius: 999px;
  background: var(--accent);
  color: #ffffff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 3px 10px rgba(0, 0, 0, 0.35);
}

.cover-style-label {
  padding: 0 4px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-primary);
}

.cover-style-card.active .cover-style-label {
  color: var(--accent);
}

.keycap {
  padding: 3px 9px;
  border-radius: 7px;
  font-size: 12px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-weight: 600;
  color: var(--ink-primary);
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  flex-shrink: 0;
}

.sub-heading-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin: 18px 0 8px;
}

.reset-link-btn {
  border: none;
  background: transparent;
  color: var(--accent);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  padding: 2px 6px;
  border-radius: 6px;
}

.reset-link-btn:hover {
  background: var(--accent-soft);
}

.color-slider-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px 24px;
  padding: 16px 18px;
}

.color-item {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.color-item-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 12.5px;
  color: var(--ink-secondary);
}

.color-val {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  color: var(--ink-primary);
}

.accent-swatches {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.accent-swatch {
  width: 28px;
  height: 28px;
  padding: 3px;
  border-radius: 999px;
  border: 2px solid transparent;
  background: transparent;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  transition: transform 0.15s ease, border-color 0.15s ease;
}

.accent-swatch:hover {
  transform: scale(1.08);
}

.accent-swatch.active {
  border-color: var(--swatch);
}

.accent-swatch .swatch-dot {
  width: 100%;
  height: 100%;
  border-radius: 999px;
  background: var(--swatch);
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
  background: var(--bg-surface-strong);
  border: 1px solid var(--accent-border);
  box-shadow: 0 14px 36px rgba(0, 0, 0, 0.32);
  backdrop-filter: blur(18px);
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

.dm-check-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  color: var(--ink-secondary);
  cursor: pointer;
}

.keycap-btn {
  min-width: 78px;
  padding: 4px 12px;
  border-radius: 7px;
  border: 1px solid var(--border-strong);
  background: var(--bg-surface);
  color: var(--ink-primary);
  font-size: 12px;
  font-weight: 600;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  cursor: pointer;
}

.keycap-btn:hover {
  border-color: var(--accent);
  color: var(--accent);
}

.keycap-btn.recording {
  border-color: var(--accent);
  background: var(--accent-soft);
  color: var(--accent);
}

/* URL Scheme 卡片美化：按钮单行不折行 + 底部可点击复制的协议模板条 */
.scheme-row {
  flex-direction: column;
  align-items: stretch;
  gap: 12px;
}

.scheme-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}

.scheme-title-line {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.scheme-status-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  background: rgba(148, 163, 184, 0.14);
  color: var(--ink-secondary);
}

.scheme-status-pill.ok {
  background: var(--accent-soft);
  color: var(--accent);
}

.scheme-status-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: currentColor;
}

.scheme-actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
  white-space: nowrap;
}

.scheme-template-bar {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  border-radius: 10px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease;
}

.scheme-template-bar:hover {
  border-color: var(--accent-border);
}

.scheme-template-tag {
  padding: 1px 7px;
  border-radius: 6px;
  font-size: 11px;
  font-weight: 600;
  background: var(--accent-soft);
  color: var(--accent);
  flex-shrink: 0;
}

.scheme-template-code {
  flex: 1;
  min-width: 0;
  font-size: 12px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  color: var(--ink-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.scheme-template-copy {
  color: var(--ink-muted);
  flex-shrink: 0;
}

.scheme-template-bar:hover .scheme-template-copy {
  color: var(--accent);
}

.sub-heading-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-top: 22px;
  margin-bottom: 10px;
}

.sub-heading-row .sub-heading {
  margin: 0;
}

.sortable-row {
  position: relative;
  transition: background 0.15s ease, opacity 0.15s ease, transform 0.15s ease;
}

.sortable-row.dragging {
  opacity: 0.42;
  background: var(--accent-soft);
  outline: 1.5px dashed var(--accent-border);
  outline-offset: -2px;
  border-radius: 10px;
}

.sortable-row.drop-before::before,
.sortable-row.drop-after::after {
  content: '';
  position: absolute;
  left: 12px;
  right: 12px;
  height: 2.5px;
  border-radius: 999px;
  background: var(--accent);
  box-shadow: 0 0 10px var(--accent-border);
  pointer-events: none;
  z-index: 3;
}

.sortable-row.drop-before::before {
  top: -1px;
}

.sortable-row.drop-after::after {
  bottom: -1px;
}

.sortable-row.drop-before,
.sortable-row.drop-after {
  background: var(--bg-nav-hover);
}

.sortable-row.is-hidden-item .sortable-left {
  opacity: 0.52;
}

.sortable-left {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  flex: 1;
}

.drag-handle {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: 6px;
  color: var(--ink-muted);
  cursor: grab;
  flex-shrink: 0;
  transition: color 0.15s ease, background 0.15s ease;
}

.drag-handle:hover {
  color: var(--ink-primary);
  background: var(--bg-nav-hover);
}

.drag-handle:active {
  cursor: grabbing;
}

.sortable-controls {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.sort-fixed-tag {
  font-size: 11.5px;
  color: var(--ink-muted);
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--bg-nav-hover);
  min-width: 44px;
  text-align: center;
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

:global(:root[data-appearance="dark"]) .pin-modal-mask {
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

:global(:root[data-appearance="dark"]) .pin-modal-card {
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

:global(:root[data-appearance="dark"]) .pin-modal-close {
  background: rgba(148, 163, 184, 0.08);
}

:global(:root[data-appearance="dark"]) .pin-modal-close:hover {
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

:global(:root[data-appearance="dark"]) .pin-modal-emblem-core {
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

:global(:root[data-appearance="dark"]) .pin-modal-err {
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

:global(:root[data-appearance="dark"]) .pin-modal-btn.ghost {
  background: rgba(148, 163, 184, 0.12);
  border-color: rgba(148, 163, 184, 0.1);
}

:global(:root[data-appearance="dark"]) .pin-modal-btn.ghost:hover {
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
