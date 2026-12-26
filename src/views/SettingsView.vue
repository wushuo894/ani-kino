<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useCopy } from '../composables/useCopy'
import {
  NButton,
  NIcon,
  NInput,
  NInputNumber,
  NModal,
  NProgress,
  NSelect,
  NSlider,
  NSpace,
  NSwitch,
  useDialog,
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
  DesktopOutline,
  FolderOpenOutline,
  GlobeOutline,
  HardwareChipOutline,
  InformationCircleOutline,
  LibraryOutline,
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
import MyMediaCoverCard from '../components/MyMediaCoverCard.vue'
import WebDAVSyncModal from '../components/WebDAVSyncModal.vue'
import {
  App,
  type AppSettings,
  type DanmakuAPISource,
  type ImageCacheStats,
  type MediaShelf,
  type MediaSource,
  type PlayerAssetGuide,
  type PlayerPreset,
  type PlayerRuntimeStatus,
  type URLSchemeStatus,
} from '../mygo'
import { formatFileSize } from '../utils/externalPlayer'
import SourceTypeIcon from '../components/SourceTypeIcon.vue'

type SettingGroup = 'appearance' | 'engine' | 'playback' | 'danmaku' | 'scraper' | 'system' | 'about'

const props = defineProps<{
  presets: PlayerPreset[]
  sources: MediaSource[]
}>()

const emit = defineEmits<{
  'settings-saved': [cfg: AppSettings]
  'status-updated': [status: PlayerRuntimeStatus]
  'check-updates': []
  'open-sources': []
  'sources-changed': []
}>()

const message = useMessage()
const dialog = useDialog()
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
  qualityPreset: 'anime4k',
  anime4kMode: 'fast',
  deband: true,
  hdrToneMapping: true,
  highQualityScale: true,
  hardwareDecode: true,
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
  subUseMargins: true,
  autoPlayNext: true,
  skipIntroEnabled: true,
  autoSkipIntro: false,
  autoSkipCredits: false,
  danmakuEnabled: true,
  danmakuApiEnabled: false,
  danmakuApiTimeoutSec: 15,
  danmakuApiSources: [],
  danmakuApiUrl: '',
  danmakuApiKey: '',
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
  downloadProxy: '',
  proxyEnabled: false,
  proxyUrl: '',
  proxyNoProxy: '',
  proxyForMpv: false,
  enableLocalScrape: true,
  tmdbApiKey: '',
  tmdbLanguage: 'zh-CN',
  scrapeThreads: 4,
  scrapeSkipExisting: true,
  scrapeWriteNfo: false,
  scrapeDownloadImages: false,
  scrapeMaxBackdrops: 3,
  imageCacheMaxMb: 2048,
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
const clearingCache = ref(false)
const clearingAssets = ref(false)
const showManualImportModal = ref(false)
const assetGuide = ref<PlayerAssetGuide | null>(null)
const importingKind = ref<'' | 'libmpv' | 'shaders' | 'font'>('')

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
const testingDanmakuId = ref('')
const testingProxy = ref(false)
let pollTimer: ReturnType<typeof setInterval> | null = null

const navGroups: { id: SettingGroup; label: string; icon: any }[] = [
  { id: 'appearance', label: '外观与通用', icon: ColorPaletteOutline },
  { id: 'engine', label: '内核与画质', icon: HardwareChipOutline },
  { id: 'playback', label: '播放与操控', icon: PlayCircleOutline },
  { id: 'danmaku', label: '弹幕与追番', icon: ChatbubbleEllipsesOutline },
  { id: 'scraper', label: '刮削与媒体', icon: LibraryOutline },
  { id: 'system', label: '网络与系统', icon: GlobeOutline },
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

function startRecordKey(action: string) {
  recordingKeyAction.value = action
  const onKey = (e: KeyboardEvent) => {
    e.preventDefault()
    e.stopPropagation()
    window.removeEventListener('keydown', onKey, true)
    if (e.key !== 'Escape' && e.code) {
      if (!settings.value.keybindings) {
        settings.value.keybindings = { ...DEFAULT_SETTINGS.keybindings }
      }
      settings.value.keybindings[action] = e.code
    }
    recordingKeyAction.value = ''
  }
  window.addEventListener('keydown', onKey, true)
}

function resetKeybindings() {
  settings.value.keybindings = { ...DEFAULT_SETTINGS.keybindings }
  message.info('已恢复默认快捷键，点击保存生效')
}

async function handleTestBangumi() {
  if (!settings.value.bangumiToken?.trim()) {
    message.warning('请先输入 Bangumi Personal Access Token')
    return
  }
  testingBangumi.value = true
  try {
    const user = await App.testBangumiToken(settings.value.bangumiToken)
    bangumiUserLabel.value = user ? `${user.nickname || user.username} (@${user.username})` : ''
    message.success(`Bangumi 连接成功：${bangumiUserLabel.value}`)
  } catch (err: any) {
    bangumiUserLabel.value = ''
    message.error(err?.message || 'Bangumi Token 验证失败')
  } finally {
    testingBangumi.value = false
  }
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
const showShelfSortModal = ref(false)
const shelfFilterSourceId = ref('')
const shelfSearchQuery = ref('')
const dragSectionKey = ref<HomeSectionKey | null>(null)
const dragOverSectionKey = ref<HomeSectionKey | null>(null)
const dragOverSectionPos = ref<'before' | 'after'>('before')

const dragShelfKey = ref<string | null>(null)
const dragOverShelfKey = ref<string | null>(null)
const dragOverShelfPos = ref<'before' | 'after'>('before')

function shelfUniqueKey(sh: Pick<MediaShelf, 'sourceId' | 'id'>): string {
  return `${sh.sourceId}:${sh.id}`
}

function sourceNameById(sourceId: string): string {
  return props.sources.find((s) => s.id === sourceId)?.name || sourceId
}

function sourceTypeById(sourceId: string): string {
  return props.sources.find((s) => s.id === sourceId)?.type || 'local'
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

const orderedHomeShelves = computed<MediaShelf[]>(() => {
  const orderList = settings.value.homeShelfOrder || []
  const orderIdx = new Map<string, number>()
  orderList.forEach((k, idx) => orderIdx.set(k, idx))
  return allHomeShelves.value
    .map((sh, origIdx) => ({ sh, origIdx, key: shelfUniqueKey(sh) }))
    .sort((a, b) => {
      const ia = orderIdx.has(a.key) ? (orderIdx.get(a.key) as number) : Number.MAX_SAFE_INTEGER
      const ib = orderIdx.has(b.key) ? (orderIdx.get(b.key) as number) : Number.MAX_SAFE_INTEGER
      if (ia !== ib) return ia - ib
      return a.origIdx - b.origIdx
    })
    .map((e) => e.sh)
})

const shelfSourceFilterOptions = computed(() => {
  const counts = new Map<string, number>()
  for (const sh of allHomeShelves.value) {
    counts.set(sh.sourceId, (counts.get(sh.sourceId) || 0) + 1)
  }
  const opts: { label: string; value: string }[] = [
    { label: `全部播放源（${allHomeShelves.value.length}）`, value: '' },
  ]
  for (const [sid, cnt] of counts.entries()) {
    opts.push({ label: `${sourceNameById(sid)}（${cnt}）`, value: sid })
  }
  return opts
})

const filteredOrderedHomeShelves = computed<MediaShelf[]>(() => {
  const sid = shelfFilterSourceId.value
  const kw = shelfSearchQuery.value.trim().toLowerCase()
  return orderedHomeShelves.value.filter((sh) => {
    if (sid && sh.sourceId !== sid) return false
    if (kw) {
      const titleHit = (sh.title || '').toLowerCase().includes(kw)
      const srcHit = sourceNameById(sh.sourceId).toLowerCase().includes(kw)
      if (!titleHit && !srcHit) return false
    }
    return true
  })
})

const homeShelvesSummary = computed(() => {
  const total = allHomeShelves.value.length
  if (loadingHomeShelves.value && total === 0) return '正在读取媒体库列表...'
  if (total === 0) return '添加并连接播放源后，可在此自定义首页展示的媒体库与顺序'
  const hiddenSet = new Set(settings.value.homeHiddenShelves || [])
  const visibleCount = allHomeShelves.value.filter((sh) => !hiddenSet.has(shelfUniqueKey(sh))).length
  return `共 ${total} 个媒体库，当前在首页展示 ${visibleCount} 个`
})

function openShelfSortModal() {
  shelfFilterSourceId.value = ''
  shelfSearchQuery.value = ''
  showShelfSortModal.value = true
  if (allHomeShelves.value.length === 0) {
    void loadAllHomeShelves()
  }
}

function setFilteredShelvesVisible(visible: boolean) {
  const cur = new Set(settings.value.homeHiddenShelves || [])
  for (const sh of filteredOrderedHomeShelves.value) {
    const key = shelfUniqueKey(sh)
    if (visible) cur.delete(key)
    else cur.add(key)
  }
  settings.value.homeHiddenShelves = Array.from(cur)
}

function isShelfVisibleOnHome(sh: MediaShelf): boolean {
  const key = shelfUniqueKey(sh)
  return !(settings.value.homeHiddenShelves || []).includes(key)
}

function toggleShelfVisibleOnHome(sh: MediaShelf, visible: boolean) {
  const key = shelfUniqueKey(sh)
  const cur = new Set(settings.value.homeHiddenShelves || [])
  if (visible) {
    cur.delete(key)
  } else {
    cur.add(key)
  }
  settings.value.homeHiddenShelves = Array.from(cur)
}

function onShelfDragOver(e: DragEvent, targetSh: MediaShelf) {
  const targetKey = shelfUniqueKey(targetSh)
  if (!dragShelfKey.value || dragShelfKey.value === targetKey) {
    dragOverShelfKey.value = null
    return
  }
  const el = e.currentTarget as HTMLElement | null
  if (el) {
    const rect = el.getBoundingClientRect()
    dragOverShelfPos.value = e.clientY < rect.top + rect.height / 2 ? 'before' : 'after'
  }
  dragOverShelfKey.value = targetKey
}

function onShelfDrop(targetSh: MediaShelf) {
  const srcKey = dragShelfKey.value
  const targetKey = shelfUniqueKey(targetSh)
  const pos = dragOverShelfPos.value
  dragShelfKey.value = null
  dragOverShelfKey.value = null
  if (!srcKey || srcKey === targetKey) return
  const keys = orderedHomeShelves.value.map((sh) => shelfUniqueKey(sh))
  const fromIdx = keys.indexOf(srcKey)
  if (fromIdx < 0) return
  const [moved] = keys.splice(fromIdx, 1)
  const targetIdx = keys.indexOf(targetKey)
  if (targetIdx < 0) return
  const insertIdx = pos === 'after' ? targetIdx + 1 : targetIdx
  keys.splice(insertIdx, 0, moved)
  settings.value.homeShelfOrder = keys
}

function onShelfDragEnd() {
  dragShelfKey.value = null
  dragOverShelfKey.value = null
}

function resetHomeShelvesConfig() {
  settings.value.homeShelfOrder = []
  settings.value.homeHiddenShelves = []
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

async function handleCopyAppInfo() {
  const lines = [
    `AniKino v${appVersion.value}`,
    `播放内核：${status.value?.libmpvReady ? status.value.libmpvVersion || 'libmpv 已就绪' : '未下载'}`,
    `超分着色器：${status.value?.shadersReady ? `${status.value.shaderCount} 个 GLSL` : '未安装'}`,
    `字幕字体：${status.value?.fontReady ? '思源黑体已就绪' : '未下载'}`,
  ]
  const ok = await copyText(lines.join('\n'))
  if (ok) message.success('已复制版本与环境信息')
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

function confirmClearCache() {
  dialog.warning({
    title: '清理本地缓存',
    content: `确定清理全部 ${cacheStats.value.fileCount} 个本地缓存文件（含海报、剧照、进度条缩略图与繁转简字幕）？清理后浏览时将按需重新生成。`,
    positiveText: '清理',
    negativeText: '取消',
    onPositiveClick: () => handleClearCache(),
  })
}

async function handleClearCache() {
  clearingCache.value = true
  try {
    await App.clearImageCache()
    cacheStats.value = await App.getImageCacheStats()
    message.success('已清理本地图片缓存')
  } catch (err: any) {
    message.error(err?.message || '清理缓存失败')
  } finally {
    clearingCache.value = false
  }
}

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

function addDanmakuSource() {
  if (!Array.isArray(settings.value.danmakuApiSources)) {
    settings.value.danmakuApiSources = []
  }
  const idx = settings.value.danmakuApiSources.length + 1
  settings.value.danmakuApiSources.push({
    id: `dm-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
    name: `弹幕源 ${idx}`,
    url: '',
    apiKey: '',
    enabled: true,
  })
}

function moveDanmakuSource(index: number, delta: number) {
  const list = settings.value.danmakuApiSources
  if (!list) return
  const target = index + delta
  if (target < 0 || target >= list.length) return
  const [item] = list.splice(index, 1)
  list.splice(target, 0, item)
}

function confirmRemoveDanmakuSource(index: number) {
  const src = settings.value.danmakuApiSources?.[index]
  if (!src) return
  dialog.warning({
    title: '删除弹幕源',
    content: `确定删除在线弹幕源「${src.name || src.url || '未命名'}」？`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () => {
      settings.value.danmakuApiSources?.splice(index, 1)
    },
  })
}

async function handleTestDanmakuSource(src: DanmakuAPISource) {
  if (!src.url?.trim()) {
    message.warning('请先填写弹幕 API 地址')
    return
  }
  testingDanmakuId.value = src.id
  try {
    await App.testDanmakuAPI(src.url.trim(), src.apiKey || '')
    message.success(`「${src.name || '弹幕源'}」连接正常`)
  } catch (err) {
    message.error(String(err))
  } finally {
    if (testingDanmakuId.value === src.id) {
      testingDanmakuId.value = ''
    }
  }
}

function confirmClearAssets() {
  dialog.warning({
    title: '删除内核与资源',
    content: '确定删除已下载的内置播放内核、Anime4K 超分着色器与兜底字体？删除后需重新下载才能播放。',
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () => handleClearAssets(),
  })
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

async function openManualImportModal() {
  showManualImportModal.value = true
  try {
    assetGuide.value = await App.getPlayerAssetGuide()
  } catch (err: any) {
    message.error(err?.message || '获取手动下载指引失败')
  }
}

async function copyGuideText(text: string, label: string) {
  if (!text) return
  const ok = await copyText(text)
  if (ok) {
    message.success(`已复制${label}`)
  } else {
    message.error(`复制${label}失败`)
  }
}

async function openGuideUrl(url: string) {
  if (!url) return
  try {
    await App.openExternalURL(url)
  } catch (err: any) {
    message.error(err?.message || '打开链接失败')
  }
}

async function refreshPlayerStatus() {
  const st = await App.getPlayerStatus()
  status.value = st
  emit('status-updated', st)
}

async function handleImportLibmpv() {
  importingKind.value = 'libmpv'
  try {
    const importedPath = await App.importPlayerLibmpv()
    if (!importedPath) return
    await refreshPlayerStatus()
    message.success('播放内核导入成功，已就绪')
  } catch (err: any) {
    message.error(err?.message || '导入播放内核失败')
  } finally {
    importingKind.value = ''
  }
}

async function handleImportShaders() {
  importingKind.value = 'shaders'
  try {
    const count = await App.importPlayerShaders()
    if (!count) return
    await refreshPlayerStatus()
    message.success(`已成功导入 ${count} 个 Anime4K 超分着色器`)
  } catch (err: any) {
    message.error(err?.message || '导入超分着色器失败')
  } finally {
    importingKind.value = ''
  }
}

async function handleImportFont() {
  importingKind.value = 'font'
  try {
    const fontName = await App.importPlayerFont()
    if (!fontName) return
    await refreshPlayerStatus()
    message.success(`兜底字幕字体导入成功（${fontName}）`)
  } catch (err: any) {
    message.error(err?.message || '导入兜底字体失败')
  } finally {
    importingKind.value = ''
  }
}

async function handleOpenRuntimeDir() {
  try {
    await App.openRuntimeDirectory()
  } catch (err: any) {
    message.error(err?.message || '打开资源目录失败')
  }
}

onMounted(loadAll)
onBeforeUnmount(() => {
  if (pollTimer) clearInterval(pollTimer)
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
            <h2>外观与通用</h2>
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

          <div class="sub-heading">启动与窗口</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">默认首页播放源</div>
                <div class="row-sub">启动应用时默认进入的播放源首页；若该播放源被删除，将自动回退到全部播放源</div>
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
                <div class="row-sub">打开 AniKino 时默认显示的顶栏标签页</div>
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
                <div class="row-title">记住上次窗口大小与位置</div>
                <div class="row-sub">关闭退出时保存当前窗口几何尺寸，下次启动自动还原</div>
              </div>
              <NSwitch v-model:value="settings.rememberWindowBounds" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">启用系统托盘</div>
                <div class="row-sub">在系统菜单栏/任务栏托盘显示 AniKino 图标，保存后立即生效</div>
              </div>
              <NSwitch v-model:value="settings.enableTray" />
            </div>

            <div v-if="settings.enableTray" class="setting-row">
              <div class="row-text">
                <div class="row-title">关闭窗口时最小化到托盘</div>
                <div class="row-sub">点击关闭按钮时隐藏主窗口并在后台继续运行（刮削不中断），可从托盘菜单彻底退出</div>
              </div>
              <NSwitch v-model:value="settings.closeToTray" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">启用桌面系统通知</div>
                <div class="row-sub">仅在窗口退至后台或托盘时，推送扫描刮削完成、播放组件下载完成及自动云同步异常提醒</div>
              </div>
              <NSwitch v-model:value="settings.enableSystemNotify" />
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

            <div class="setting-row cover-style-row">
              <div class="row-text">
                <div class="row-title">「我的媒体」封面样式</div>
                <div class="row-sub">实时预览并选择本地、网盘（OpenList / WebDAV / SMB / NFS）与 ANI-RSS 媒体库卡片的视觉风格</div>
              </div>
              <div class="cover-style-grid" role="radiogroup" aria-label="我的媒体封面样式">
                <button
                  v-for="opt in myMediaCoverStyleOptions"
                  :key="opt.id"
                  type="button"
                  class="cover-style-card"
                  :class="{ active: (settings.myMediaCoverStyle || 'wall') === opt.id }"
                  @click="settings.myMediaCoverStyle = opt.id"
                >
                  <div class="cover-style-preview">
                    <MyMediaCoverCard
                      :shelf="previewCoverData.shelf"
                      :style-mode="opt.id"
                      :posters="previewCoverData.posters"
                      :ambient="previewCoverData.ambient"
                    />
                    <span
                      v-if="(settings.myMediaCoverStyle || 'wall') === opt.id"
                      class="cover-style-check"
                    >
                      <NIcon :size="14"><CheckmarkCircleOutline /></NIcon>
                    </span>
                  </div>
                  <span class="cover-style-label">{{ opt.label }}</span>
                </button>
              </div>
            </div>
          </div>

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
                <div class="row-title">去色带（Deband）</div>
                <div class="row-sub">消除动漫暗部渐变与低码率片源的色块断层</div>
              </div>
              <NSwitch v-model:value="settings.deband" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">HDR 动态色调映射</div>
                <div class="row-sub">启用峰值亮度计算与 Spline / Hybrid 色调映射，优化 HDR 与杜比视界观感</div>
              </div>
              <NSwitch v-model:value="settings.hdrToneMapping" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">高质量缩放</div>
                <div class="row-sub">使用 ewa_lanczossharp / mitchell 缩放算法，提升非超分场景清晰度</div>
              </div>
              <NSwitch v-model:value="settings.highQualityScale" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">补帧平滑 / 防抖动（Interpolation）</div>
                <div class="row-sub">开启显示同步与时间插值，显著改善 24fps 横移镜头在 60/120Hz 屏上的抖动</div>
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
                  :class="{ active: (settings.hwdecMode || (settings.hardwareDecode ? 'auto-safe' : 'no')) === opt.id }"
                  @click="settings.hwdecMode = opt.id; settings.hardwareDecode = opt.id !== 'no'"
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
            <p>配置音频直通、倍速操控、音轨与字幕外观、跳过片头片尾、一键截图与快捷键</p>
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
                <div class="row-title">音频源码直通（Passthrough）</div>
                <div class="row-sub">将 AC3 / EAC3 / TrueHD / DTS 原始音轨透传至功放</div>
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
                <div class="row-title">记忆上次音量与静音状态</div>
                <div class="row-sub">自动保存退出前的音量，下次开播沿用</div>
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
          </div>

          <div class="sub-heading">番剧偏好与字幕外观</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">单集播完自动连播下一集</div>
                <div class="row-sub">自动衔接下一集并在季末顺延至下一季</div>
              </div>
              <NSwitch v-model:value="settings.autoPlayNext" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">自动跳过 OP / ED</div>
                <div class="row-sub">识别 MKV 章节名称（OP / Opening / 片头 / ED / 片尾）</div>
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
                <div class="row-title">字幕优先显示在黑边区域</div>
                <div class="row-sub">宽屏电影存在上下黑边时将字幕排布到黑边内，不遮挡正片</div>
              </div>
              <NSwitch v-model:value="settings.subUseMargins" />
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

        <!-- 4. 弹幕与追番 -->
        <section v-else-if="activeGroup === 'danmaku'" class="setting-pane">
          <div class="pane-head">
            <h2>弹幕与追番</h2>
            <p>配置本地与在线弹幕外观、多弹幕源匹配及 Bangumi 自动点格子同步</p>
          </div>

          <div class="sub-heading">弹幕与在线弹幕 API</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">启用弹幕叠加</div>
                <div class="row-sub">以独立副字幕轨渲染弹幕，不干扰主字幕显示，播放中可随时开关</div>
              </div>
              <NSwitch v-model:value="settings.danmakuEnabled" />
            </div>

            <template v-if="settings.danmakuEnabled">
              <div class="setting-row">
                <div class="row-text">
                  <div class="row-title">启用在线弹幕 API</div>
                  <div class="row-sub">无本地 .xml 弹幕时自动通过弹弹Play 兼容接口按剧集匹配并加载在线弹幕</div>
                </div>
                <NSwitch v-model:value="settings.danmakuApiEnabled" />
              </div>

              <template v-if="settings.danmakuApiEnabled">
                <div class="setting-row">
                  <div class="row-text">
                    <div class="row-title">API 请求超时</div>
                    <div class="row-sub">在线弹幕匹配、搜索、拉取与连通性测试的单次请求超时时间（默认 15 秒）</div>
                  </div>
                  <div class="slider-ctl">
                    <NInputNumber
                      v-model:value="settings.danmakuApiTimeoutSec"
                      size="small"
                      :min="3"
                      :max="60"
                      :step="1"
                      style="width: 112px"
                    >
                      <template #suffix>秒</template>
                    </NInputNumber>
                  </div>
                </div>

                <div class="dm-sources-section">
                  <div class="dm-sources-head">
                    <span class="dm-sources-tip">按列表顺序依次匹配，首个命中即加载（兼容弹弹Play v2 / 自建 danmaku-api）</span>
                    <NButton size="small" secondary @click="addDanmakuSource">
                      <template #icon>
                        <NIcon><AddOutline /></NIcon>
                      </template>
                      添加弹幕源
                    </NButton>
                  </div>

                  <div v-if="!settings.danmakuApiSources?.length" class="dm-empty">
                    尚未添加在线弹幕源，点击右上角「添加弹幕源」配置多个接口地址。
                  </div>

                  <div v-else class="dm-source-list">
                    <div
                      v-for="(src, idx) in settings.danmakuApiSources"
                      :key="src.id"
                      class="dm-source-card"
                      :class="{ disabled: !src.enabled }"
                    >
                      <div class="dm-card-top">
                        <div class="dm-card-left">
                          <NSwitch v-model:value="src.enabled" size="small" />
                          <NInput
                            v-model:value="src.name"
                            size="small"
                            placeholder="源名称"
                            style="width: 140px"
                          />
                        </div>
                        <div class="dm-card-actions">
                          <NButton
                            size="tiny"
                            secondary
                            :loading="testingDanmakuId === src.id"
                            @click="handleTestDanmakuSource(src)"
                          >
                            测试
                          </NButton>
                          <button
                            type="button"
                            class="dm-icon-btn"
                            title="上移优先级"
                            :disabled="idx === 0"
                            @click="moveDanmakuSource(idx, -1)"
                          >
                            <NIcon :size="13"><ArrowUpOutline /></NIcon>
                          </button>
                          <button
                            type="button"
                            class="dm-icon-btn"
                            title="下移优先级"
                            :disabled="idx === settings.danmakuApiSources.length - 1"
                            @click="moveDanmakuSource(idx, 1)"
                          >
                            <NIcon :size="13"><ArrowDownOutline /></NIcon>
                          </button>
                          <button
                            type="button"
                            class="dm-icon-btn danger"
                            title="删除此弹幕源"
                            @click="confirmRemoveDanmakuSource(idx)"
                          >
                            <NIcon :size="13"><TrashOutline /></NIcon>
                          </button>
                        </div>
                      </div>

                      <div class="dm-card-fields">
                        <NInput
                          v-model:value="src.url"
                          size="small"
                          placeholder="API 地址，如 https://danmaku.example.com"
                        />
                        <NInput
                          v-model:value="src.apiKey"
                          type="password"
                          show-password-on="click"
                          size="small"
                          placeholder="API 密钥 / Token（可选）"
                          style="width: 210px; flex-shrink: 0"
                        />
                      </div>
                    </div>
                  </div>
                </div>
              </template>

              <div class="setting-row">
                <div class="row-text">
                  <div class="row-title">弹幕不透明度（%）与字号</div>
                  <div class="row-sub">控制弹幕透光率与 1080P 基准字号大小</div>
                </div>
                <NSpace size="small">
                  <NInputNumber v-model:value="settings.danmakuOpacity" size="small" :min="20" :max="100" :step="10" style="width: 96px" />
                  <NInputNumber v-model:value="settings.danmakuFontSize" size="small" :min="24" :max="60" :step="2" style="width: 96px" />
                </NSpace>
              </div>

              <div class="setting-row">
                <div class="row-text">
                  <div class="row-title">弹幕显示区域</div>
                  <div class="row-sub">限制弹幕占用屏幕高度，推荐「半屏」避免遮挡底部字幕</div>
                </div>
                <div class="lang-segment" role="radiogroup" aria-label="弹幕显示区域">
                  <button
                    v-for="opt in danmakuAreaOptions"
                    :key="opt.id"
                    type="button"
                    class="lang-seg-btn"
                    :class="{ active: (settings.danmakuAreaPct || 50) === opt.id }"
                    @click="settings.danmakuAreaPct = opt.id"
                  >
                    {{ opt.label }}
                  </button>
                </div>
              </div>

              <div class="setting-row">
                <div class="row-text">
                  <div class="row-title">弹幕滚动速度（倍率）</div>
                  <div class="row-sub">范围 0.5x ~ 2.0x，默认 1.0x</div>
                </div>
                <NInputNumber v-model:value="settings.danmakuSpeed" size="small" :min="0.5" :max="2.0" :step="0.1" style="width: 110px" />
              </div>

              <div class="setting-row">
                <div class="row-text">
                  <div class="row-title">分类屏蔽弹幕</div>
                  <div class="row-sub">独立隐藏顶部、底部或滚动弹幕</div>
                </div>
                <NSpace size="medium" align="center">
                  <label class="dm-check-label">
                    <NSwitch v-model:value="settings.danmakuBlockTop" size="small" />
                    <span>屏蔽顶部</span>
                  </label>
                  <label class="dm-check-label">
                    <NSwitch v-model:value="settings.danmakuBlockBottom" size="small" />
                    <span>屏蔽底部</span>
                  </label>
                  <label class="dm-check-label">
                    <NSwitch v-model:value="settings.danmakuBlockScroll" size="small" />
                    <span>屏蔽滚动</span>
                  </label>
                </NSpace>
              </div>

              <div class="setting-row" style="align-items: flex-start">
                <div class="row-text">
                  <div class="row-title">弹幕屏蔽词 / 正则过滤</div>
                  <div class="row-sub">每行一个屏蔽词；用 /pattern/ 包裹可启用正则表达式匹配</div>
                </div>
                <div class="row-control wide">
                  <NInput
                    v-model:value="settings.danmakuBlockKeywords"
                    type="textarea"
                    :autosize="{ minRows: 2, maxRows: 4 }"
                    size="small"
                    placeholder="例如：剧透&#10;/^打卡|第一$/"
                  />
                </div>
              </div>
            </template>
          </div>

          <div class="sub-heading">Bangumi 追番同步</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">
                  Bangumi Personal Access Token
                  <span v-if="bangumiUserLabel" class="about-version-pill" style="margin-left: 8px">
                    {{ bangumiUserLabel }}
                  </span>
                </div>
                <div class="row-sub">在 next.bgm.tv/demo/access-token 生成，用于播完自动点格子与详情页手动同步</div>
              </div>
              <div class="row-control wide">
                <NInput
                  v-model:value="settings.bangumiToken"
                  type="password"
                  show-password-on="click"
                  size="small"
                  placeholder="粘贴 Bangumi Access Token"
                />
                <NButton size="small" secondary :loading="testingBangumi" @click="handleTestBangumi">
                  测试
                </NButton>
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">播完自动同步 Bangumi 进度</div>
                <div class="row-sub">单集自然播完或播放进度达到 85% 时自动在 Bangumi 标记该集为「看过」</div>
              </div>
              <NSwitch v-model:value="settings.bangumiAutoSync" />
            </div>
          </div>
        </section>

        <!-- 5. 刮削与媒体 -->
        <section v-else-if="activeGroup === 'scraper'" class="setting-pane">
          <div class="pane-head">
            <h2>刮削与媒体</h2>
            <p>TMDB 在线刮削凭据、默认语言与封面图片缓存管理</p>
          </div>

          <div class="sub-heading">TMDB 在线刮削</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">TMDB API Key</div>
                <div class="row-sub">支持 TMDB v3 API Key 或 v4 Read Access Token，自动复用程序全局代理设置</div>
              </div>
              <div class="row-control wide">
                <NInput
                  v-model:value="settings.tmdbApiKey"
                  type="password"
                  show-password-on="click"
                  size="small"
                  placeholder="填写 TMDB API Key 或 Bearer Token"
                />
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">默认刮削语言</div>
                <div class="row-sub">作为各本地与远程播放源的默认 TMDB 刮削语言，可在单个播放源配置中单独覆盖</div>
              </div>
              <div class="row-control" style="width: 190px">
                <NSelect v-model:value="settings.tmdbLanguage" size="small" :options="tmdbLangOptions" />
              </div>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">播放源独立刮削策略</div>
                <div class="row-sub">单源自动刮削开关、并发线程、请求间隔、增量扫描、NFO / 图像落盘与背景图数量均按播放源独立配置</div>
              </div>
              <NButton size="small" secondary @click="emit('open-sources')">前往管理</NButton>
            </div>
          </div>

          <div class="sub-heading">媒体图片缓存</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">本地图片与缩略图缓存</div>
                <div class="row-sub">
                  当前已缓存 {{ cacheStats.fileCount }} 个文件，共占用 {{ formatFileSize(cacheStats.totalSize) || '0 B' }}（含远端海报/剧照、TMDB 图与进度条缩略图）
                </div>
              </div>
              <NButton size="small" secondary :loading="clearingCache" @click="confirmClearCache">
                <template #icon>
                  <NIcon><TrashOutline /></NIcon>
                </template>
                清理缓存
              </NButton>
            </div>
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">缓存容量上限</div>
                <div class="row-sub">超出上限时后台自动按最久未访问顺序清理至 85% 水位，避免磁盘无限增长</div>
              </div>
              <div class="lang-segment" role="radiogroup" aria-label="缓存容量上限">
                <button
                  v-for="opt in [
                    { label: '512 MB', value: 512 },
                    { label: '1 GB', value: 1024 },
                    { label: '2 GB', value: 2048 },
                    { label: '4 GB', value: 4096 },
                    { label: '8 GB', value: 8192 },
                    { label: '不限制', value: 0 },
                  ]"
                  :key="opt.value"
                  type="button"
                  class="lang-seg-btn"
                  :class="{
                    active:
                      ([0, 512, 1024, 2048, 4096, 8192].includes(settings.imageCacheMaxMb)
                        ? settings.imageCacheMaxMb
                        : 2048) === opt.value,
                  }"
                  @click="settings.imageCacheMaxMb = opt.value"
                >
                  {{ opt.label }}
                </button>
              </div>
            </div>
          </div>
        </section>

        <!-- 6. 网络与系统 -->
        <section v-else-if="activeGroup === 'system'" class="setting-pane">
          <div class="pane-head">
            <h2>网络与系统</h2>
            <p>程序全局代理、预缓存与多线程流加速、外部协议唤起及数据备份</p>
          </div>

          <div class="sub-heading">程序网络代理</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">启用程序全局代理</div>
                <div class="row-sub">
                  默认作用于所有网络请求与未单独配置的播放源（封面、TMDB、弹幕、Bangumi、更新等）；单个播放源可在其高级网络选项中单独覆盖或设为强制直连
                </div>
              </div>
              <NSwitch v-model:value="settings.proxyEnabled" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">代理服务器地址</div>
                <div class="row-sub">支持 HTTP / HTTPS / SOCKS5 协议（例如 http://127.0.0.1:7890 或 socks5://127.0.0.1:7891）</div>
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
                <div class="row-title">视频播放（libmpv）使用代理</div>
                <div class="row-sub">HTTP/HTTPS 代理直接透传给 mpv；SOCKS5 自动经内置本地代理转发（局域网地址默认直连）</div>
              </div>
              <NSwitch v-model:value="settings.proxyForMpv" :disabled="!settings.proxyEnabled" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">不走代理列表（No Proxy）</div>
                <div class="row-sub">逗号分隔，已内置 localhost / 127.x / 192.168.x / 10.x / 172.16-31.x 自动直连</div>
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

          <div class="sub-heading">预缓存与网络加速</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">播放缓存模式</div>
                <div class="row-sub">内存模式读写最快；磁盘模式将大缓冲落盘并在退出后自动清理，适合 4K Remux 蓝光原盘</div>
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
                <div class="row-title">双向缓冲上限（MB）与前向预读时长</div>
                <div class="row-sub">自动分配 1/3 作为后向回退缓存，按左方向键回看零重新拉流</div>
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
                <div class="row-title">下一集静默预热</div>
                <div class="row-sub">当前集稳定播放后在后台提前预热下一集直链、首分片与在线弹幕，切集更流畅</div>
              </div>
              <NSwitch v-model:value="settings.prefetchNextEpisode" />
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">多线程分片预读代理（HTTP Range）</div>
                <div class="row-sub">专治公网 Emby / 网盘 .strm 单连接限速，本地并发预读 2MB 分片并滑窗缓存</div>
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

          <div class="sub-heading">数据、备份与日志</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">本地配置与数据目录</div>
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
                <div class="row-title">配置备份与迁移</div>
                <div class="row-sub">一键导出或导入全部播放源、画质参数与本地收藏（JSON）</div>
              </div>
              <NSpace size="small" :wrap="false" style="flex-shrink: 0">
                <NButton size="small" secondary @click="handleExportBackup">导出配置</NButton>
                <NButton size="small" secondary @click="handleImportBackup">导入配置</NButton>
              </NSpace>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">云同步（WebDAV / iCloud Drive）</div>
                <div class="row-sub">通过 WebDAV 或 iCloud Drive 手动/自动同步非本地播放源、设置、收藏与观看历史（ZIP 归档、可选加密与历史快照）</div>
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
                <div class="row-title">数据库无效记录清理</div>
                <div class="row-sub">手动扫描并清理已删除播放源残留的孤儿观看历史、收藏与索引记录（扫描或播放中将自动阻止）</div>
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
                <div class="row-title">应用与内核日志目录</div>
                <div class="row-sub">用于排查解码、HDR 色彩或网络异常，支持一键打包诊断信息</div>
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

          <div class="sub-heading">外部协议唤起（URL Scheme）</div>
          <div class="group-box">
            <div class="setting-row scheme-row">
              <div class="scheme-top">
                <div class="row-text">
                  <div class="row-title scheme-title-line">
                    <span>anikino:// 协议关联</span>
                    <span class="scheme-status-pill" :class="{ ok: urlSchemeStatus.registered }">
                      <span class="scheme-status-dot" />
                      {{ urlSchemeStatus.registered ? '已注册' : '未注册' }}
                    </span>
                  </div>
                  <div class="row-sub">
                    支持从 ANI-RSS、浏览器或外置链接一键唤起 AniKino 播放（支持 play 直链与 open 订阅）
                  </div>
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

        <!-- 5. 关于 -->
        <section v-else class="setting-pane">
          <div class="about-hero">
            <div class="about-app-icon">
              <img src="/favicon.svg" alt="AniKino" draggable="false" />
            </div>
            <div class="about-title-row">
              <h2>AniKino</h2>
              <span class="about-version-pill">v{{ appVersion }}</span>
            </div>
            <p class="about-tagline">多源影院级桌面媒体库与播放器</p>
          </div>

          <div class="afdian-card">
            <div class="afdian-copy">
              <div class="afdian-title">支持 AniKino 持续维护</div>
              <div class="afdian-desc">
                如果 AniKino 为你的追番与观影体验带来了便利，欢迎通过爱发电请作者喝杯咖啡。
              </div>
            </div>
            <button
              type="button"
              class="afdian-cta"
              title="前往爱发电支持"
              @click="App.openExternalURL('https://ifdian.net/a/wushuo894')"
            >
              <img src="/support_aifadian.svg" alt="在爱发电支持我" draggable="false" />
            </button>
          </div>

          <div class="sub-heading">运行环境</div>
          <div class="group-box">
            <div class="setting-row compact">
              <span class="row-title">项目地址</span>
              <button
                type="button"
                class="about-link-btn"
                @click="App.openExternalURL('https://github.com/wushuo894/ani-kino')"
              >
                https://github.com/wushuo894/ani-kino
              </button>
            </div>
            <div class="setting-row compact">
              <span class="row-title">应用版本</span>
              <span class="about-val">v{{ appVersion }}</span>
            </div>
            <div class="setting-row compact">
              <span class="row-title">内置播放内核</span>
              <span class="about-val">
                {{ status?.libmpvReady ? status.libmpvVersion || 'libmpv 已就绪' : '未下载' }}
              </span>
            </div>
            <div class="setting-row compact">
              <span class="row-title">超分着色器</span>
              <span class="about-val">
                {{ status?.shadersReady ? `Anime4K · ${status.shaderCount} 个 GLSL` : '未安装' }}
              </span>
            </div>
            <div class="setting-row compact">
              <span class="row-title">支持播放源</span>
              <span class="about-val">Emby · Jellyfin · Plex · 本地刮削目录</span>
            </div>
          </div>

          <div class="sub-heading">更新与诊断</div>
          <div class="group-box">
            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">检查新版本</div>
                <div class="row-sub">通过 MyGo 自动更新检查最新发行版本</div>
              </div>
              <NButton size="small" secondary @click="handleCheckUpdates">检查更新</NButton>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">核心开源技术</div>
                <div class="row-sub">libmpv · Anime4K · MyGo · Vue 3 · Naive UI</div>
              </div>
              <NSpace size="small">
                <NButton size="small" secondary @click="handleCopyAppInfo">
                  <template #icon>
                    <NIcon><CopyOutline /></NIcon>
                  </template>
                  复制环境信息
                </NButton>
                <NButton size="small" secondary @click="handleExportDiagnostics">导出诊断包</NButton>
              </NSpace>
            </div>

            <div class="setting-row">
              <div class="row-text">
                <div class="row-title">本地配置与日志目录</div>
                <div class="row-sub">快速定位应用数据、凭据与运行日志</div>
              </div>
              <NSpace size="small">
                <NButton size="small" secondary @click="App.openDataDirectory()">数据目录</NButton>
                <NButton size="small" secondary @click="App.openLogDirectory()">日志目录</NButton>
              </NSpace>
            </div>
          </div>
        </section>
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
    <NModal
      v-model:show="showManualImportModal"
      :mask-closable="true"
      :animated="false"
      transform-origin="center"
    >
      <div class="manual-import-modal">
        <div class="manual-import-head">
          <div class="manual-import-title">
            <span>手动下载与导入资源</span>
            <span v-if="assetGuide?.platformLabel" class="manual-platform-pill">
              {{ assetGuide.platformLabel }}
            </span>
          </div>
          <div class="manual-import-sub">
            网络受限时可先用浏览器自行下载资源包，再点击对应项目的导入按钮完成离线部署
          </div>
        </div>

        <div v-if="assetGuide" class="manual-import-list">
          <!-- 1. 播放内核 -->
          <div class="manual-item-card">
            <div class="manual-item-head">
              <div class="manual-item-title-row">
                <span class="manual-item-index">1</span>
                <span class="manual-item-name">播放内核（libmpv）</span>
                <span class="scheme-status-pill" :class="{ ok: status?.libmpvReady }">
                  <span class="scheme-status-dot" />
                  {{ status?.libmpvReady ? status.libmpvVersion || '已就绪' : '未安装' }}
                </span>
              </div>
              <div class="manual-item-actions">
                <NButton
                  size="small"
                  secondary
                  title="打开官方下载页"
                  @click="openGuideUrl(assetGuide.libmpvPageUrl)"
                >
                  <template #icon><NIcon><OpenOutline /></NIcon></template>
                  下载页
                </NButton>
                <NButton
                  size="small"
                  secondary
                  title="复制下载页链接"
                  @click="copyGuideText(assetGuide.libmpvPageUrl, '下载页链接')"
                >
                  <template #icon><NIcon><CopyOutline /></NIcon></template>
                </NButton>
                <NButton
                  size="small"
                  type="primary"
                  :loading="importingKind === 'libmpv'"
                  :disabled="importingKind !== '' && importingKind !== 'libmpv'"
                  @click="handleImportLibmpv"
                >
                  <template #icon><NIcon><CloudUploadOutline /></NIcon></template>
                  导入内核
                </NButton>
              </div>
            </div>

            <div
              v-if="assetGuide.os === 'linux' && assetGuide.libmpvLinuxCmd"
              class="manual-hint-bar"
              title="点击复制安装命令"
              @click="copyGuideText(assetGuide.libmpvLinuxCmd, '安装命令')"
            >
              <span class="scheme-template-tag">终端命令</span>
              <span class="scheme-template-code">{{ assetGuide.libmpvLinuxCmd }}</span>
              <NIcon :size="14" class="scheme-template-copy"><CopyOutline /></NIcon>
            </div>
            <div
              v-else
              class="manual-hint-bar"
              title="点击复制推荐文件名"
              @click="copyGuideText(assetGuide.libmpvFileHint, '文件名特征')"
            >
              <span class="scheme-template-tag">推荐文件</span>
              <span class="scheme-template-code">{{ assetGuide.libmpvFileHint }}</span>
              <NIcon :size="14" class="scheme-template-copy"><CopyOutline /></NIcon>
            </div>
            <div class="manual-item-desc">{{ assetGuide.libmpvAcceptHint }}</div>
          </div>

          <!-- 2. Anime4K 超分着色器 -->
          <div class="manual-item-card">
            <div class="manual-item-head">
              <div class="manual-item-title-row">
                <span class="manual-item-index">2</span>
                <span class="manual-item-name">Anime4K 超分着色器</span>
                <span class="scheme-status-pill" :class="{ ok: status?.shadersReady }">
                  <span class="scheme-status-dot" />
                  {{ status?.shadersReady ? `${status.shaderCount} 个 GLSL` : '未安装' }}
                </span>
              </div>
              <div class="manual-item-actions">
                <NButton
                  size="small"
                  secondary
                  title="浏览器直接下载"
                  @click="openGuideUrl(assetGuide.shaderDownloadUrl)"
                >
                  <template #icon><NIcon><OpenOutline /></NIcon></template>
                  下载
                </NButton>
                <NButton
                  size="small"
                  secondary
                  title="复制官方直链"
                  @click="copyGuideText(assetGuide.shaderDownloadUrl, '着色器下载链接')"
                >
                  <template #icon><NIcon><CopyOutline /></NIcon></template>
                </NButton>
                <NButton
                  size="small"
                  type="primary"
                  :loading="importingKind === 'shaders'"
                  :disabled="importingKind !== '' && importingKind !== 'shaders'"
                  @click="handleImportShaders"
                >
                  <template #icon><NIcon><CloudUploadOutline /></NIcon></template>
                  导入着色器
                </NButton>
              </div>
            </div>

            <div
              class="manual-hint-bar"
              title="点击复制直链地址"
              @click="copyGuideText(assetGuide.shaderDownloadUrl, '着色器下载链接')"
            >
              <span class="scheme-template-tag">官方直链</span>
              <span class="scheme-template-code">{{ assetGuide.shaderFileHint }}</span>
              <NIcon :size="14" class="scheme-template-copy"><CopyOutline /></NIcon>
            </div>
            <div class="manual-item-desc">{{ assetGuide.shaderAcceptHint }}</div>
          </div>

          <!-- 3. 字幕兜底字体 -->
          <div class="manual-item-card">
            <div class="manual-item-head">
              <div class="manual-item-title-row">
                <span class="manual-item-index">3</span>
                <span class="manual-item-name">字幕兜底字体（思源黑体）</span>
                <span class="scheme-status-pill" :class="{ ok: status?.fontReady }">
                  <span class="scheme-status-dot" />
                  {{ status?.fontReady ? '已安装' : '未安装' }}
                </span>
              </div>
              <div class="manual-item-actions">
                <NButton
                  size="small"
                  secondary
                  title="浏览器直接下载"
                  @click="openGuideUrl(assetGuide.fontDownloadUrl)"
                >
                  <template #icon><NIcon><OpenOutline /></NIcon></template>
                  下载
                </NButton>
                <NButton
                  size="small"
                  secondary
                  title="复制字体直链"
                  @click="copyGuideText(assetGuide.fontDownloadUrl, '字体下载链接')"
                >
                  <template #icon><NIcon><CopyOutline /></NIcon></template>
                </NButton>
                <NButton
                  size="small"
                  type="primary"
                  :loading="importingKind === 'font'"
                  :disabled="importingKind !== '' && importingKind !== 'font'"
                  @click="handleImportFont"
                >
                  <template #icon><NIcon><CloudUploadOutline /></NIcon></template>
                  导入字体
                </NButton>
              </div>
            </div>

            <div
              class="manual-hint-bar"
              title="点击复制字体下载链接"
              @click="copyGuideText(assetGuide.fontDownloadUrl, '字体下载链接')"
            >
              <span class="scheme-template-tag">官方直链</span>
              <span class="scheme-template-code">{{ assetGuide.fontFileHint }}</span>
              <NIcon :size="14" class="scheme-template-copy"><CopyOutline /></NIcon>
            </div>
            <div class="manual-item-desc">{{ assetGuide.fontAcceptHint }}</div>
          </div>
        </div>

        <div class="manual-import-foot">
          <NButton size="small" secondary @click="handleOpenRuntimeDir">
            <template #icon><NIcon><FolderOpenOutline /></NIcon></template>
            打开资源目录
          </NButton>
          <NButton size="small" secondary @click="showManualImportModal = false">
            完成
          </NButton>
        </div>
      </div>
    </NModal>
    <!-- 首页媒体库排序与展示独立弹窗 -->
    <NModal v-model:show="showShelfSortModal" :auto-focus="false" transform-origin="center">
      <div class="shelf-sort-modal" role="dialog" aria-modal="true" aria-label="首页媒体库排序与展示">
        <div class="shelf-modal-head">
          <div>
            <h3>首页媒体库排序与展示</h3>
            <p>拖拽调整各媒体库在首页的展示顺序，关闭开关可将其从首页隐藏</p>
          </div>
          <NButton size="small" quaternary @click="resetHomeShelvesConfig">重置默认</NButton>
        </div>

        <div v-if="orderedHomeShelves.length > 0" class="shelf-modal-toolbar">
          <NSelect
            v-if="shelfSourceFilterOptions.length > 2"
            v-model:value="shelfFilterSourceId"
            size="small"
            :options="shelfSourceFilterOptions"
            style="width: 190px; flex-shrink: 0"
          />
          <NInput
            v-model:value="shelfSearchQuery"
            size="small"
            clearable
            placeholder="搜索媒体库或播放源名称..."
            style="flex: 1"
          />
          <div class="shelf-batch-btns">
            <NButton size="tiny" secondary @click="setFilteredShelvesVisible(true)">全显</NButton>
            <NButton size="tiny" quaternary @click="setFilteredShelvesVisible(false)">全隐</NButton>
          </div>
        </div>

        <div class="shelf-modal-list">
          <div v-if="loadingHomeShelves && orderedHomeShelves.length === 0" class="shelf-modal-empty">
            正在读取全部播放源的媒体库列表...
          </div>
          <div v-else-if="filteredOrderedHomeShelves.length === 0" class="shelf-modal-empty">
            {{ orderedHomeShelves.length === 0 ? '暂无可配置的媒体库，请先添加并连接播放源' : '未匹配到符合条件的媒体库' }}
          </div>
          <div
            v-for="sh in filteredOrderedHomeShelves"
            :key="shelfUniqueKey(sh)"
            class="shelf-modal-row"
            :class="{
              dragging: dragShelfKey === shelfUniqueKey(sh),
              'is-hidden-item': !isShelfVisibleOnHome(sh),
              'drop-before': dragOverShelfKey === shelfUniqueKey(sh) && dragOverShelfPos === 'before',
              'drop-after': dragOverShelfKey === shelfUniqueKey(sh) && dragOverShelfPos === 'after',
            }"
            draggable="true"
            @dragstart="dragShelfKey = shelfUniqueKey(sh)"
            @dragover.prevent="(e) => onShelfDragOver(e, sh)"
            @drop.prevent="onShelfDrop(sh)"
            @dragend="onShelfDragEnd"
          >
            <div class="sortable-left">
              <span class="drag-handle" title="拖拽调整媒体库顺序">
                <NIcon :size="15"><ReorderTwoOutline /></NIcon>
              </span>
              <SourceTypeIcon :type="sourceTypeById(sh.sourceId)" :size="28" :radius="8" />
              <div class="row-text">
                <div class="row-title">{{ sh.title }}</div>
                <div class="row-sub">{{ sourceNameById(sh.sourceId) }}</div>
              </div>
            </div>
            <NSwitch
              :value="isShelfVisibleOnHome(sh)"
              @update:value="(v) => toggleShelfVisibleOnHome(sh, v)"
            />
          </div>
        </div>

        <div class="shelf-modal-foot">
          <span class="shelf-modal-stat">{{ homeShelvesSummary }}</span>
          <NButton type="primary" size="small" @click="showShelfSortModal = false">完成</NButton>
        </div>
      </div>
    </NModal>

    <WebDAVSyncModal
      v-model:show="showWebDAVSyncModal"
      @synced="handleWebDAVSynced"
    />
  </div>
</template>

<style scoped>
.settings-viewport {
  height: 100%;
  overflow-y: auto;
  scrollbar-gutter: stable;
  /* 顶部留白下沉到 .settings-container，避免 WebKit 下滚动容器 padding-top 与 sticky top 叠加导致菜单栏跳动 */
  padding: 0 36px 96px;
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

.cover-style-row {
  flex-direction: column;
  align-items: flex-start;
  gap: 12px;
}

.cover-style-grid {
  width: 100%;
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(170px, 1fr));
  gap: 12px;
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

.about-hero {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  padding: 28px 20px 24px;
  margin-bottom: 18px;
  border-radius: 16px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
}

.about-app-icon {
  width: 76px;
  height: 76px;
  border-radius: 20px;
  background: linear-gradient(180deg, #6366f1 0%, #4338ca 100%);
  display: flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 10px 26px rgba(79, 70, 229, 0.32);
  margin-bottom: 14px;
}

.about-app-icon img {
  width: 60px;
  height: 60px;
  display: block;
}

.about-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.about-title-row h2 {
  margin: 0;
  font-size: 20px;
  font-weight: 700;
  color: var(--ink-primary);
}

.about-version-pill {
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 600;
  color: var(--accent);
  background: var(--accent-soft);
  border: 1px solid var(--accent-border);
}

.about-tagline {
  margin: 6px 0 0;
  font-size: 13px;
  color: var(--ink-muted);
}

.about-val {
  font-size: 12.5px;
  color: var(--ink-secondary);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.about-link-btn {
  border: none;
  background: transparent;
  padding: 0;
  font-size: 12.5px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  color: var(--accent);
  cursor: pointer;
}

.about-link-btn:hover {
  text-decoration: underline;
}

.afdian-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 18px;
  padding: 16px 20px;
  margin-bottom: 18px;
  border-radius: 16px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
}

.afdian-copy {
  min-width: 0;
  flex: 1;
}

.afdian-title {
  font-size: 14.5px;
  font-weight: 700;
  color: var(--ink-primary);
}

.afdian-desc {
  margin-top: 4px;
  font-size: 12.5px;
  color: var(--ink-muted);
  line-height: 1.55;
}

.afdian-cta {
  border: none;
  background: transparent;
  padding: 0;
  flex-shrink: 0;
  cursor: pointer;
  border-radius: 10px;
  overflow: hidden;
  transition: transform 0.16s ease, opacity 0.16s ease;
}

.afdian-cta:hover {
  transform: translateY(-1px);
  opacity: 0.92;
}

.afdian-cta img {
  display: block;
  height: 44px;
  width: auto;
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

.dm-sources-section {
  padding: 14px 18px;
  border-bottom: 1px solid var(--border-subtle);
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.dm-sources-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.dm-sources-tip {
  font-size: 12px;
  color: var(--ink-muted);
}

.dm-empty {
  padding: 16px;
  border-radius: 10px;
  background: var(--bg-nav-hover);
  border: 1px dashed var(--border-subtle);
  text-align: center;
  font-size: 12.5px;
  color: var(--ink-muted);
}

.dm-source-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.dm-source-card {
  padding: 12px 14px;
  border-radius: 11px;
  background: var(--bg-nav-hover);
  border: 1px solid var(--border-subtle);
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.dm-source-card.disabled {
  opacity: 0.62;
}

.dm-card-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.dm-card-left {
  display: flex;
  align-items: center;
  gap: 10px;
}

.dm-card-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}

.dm-icon-btn {
  width: 26px;
  height: 26px;
  border-radius: 7px;
  border: 1px solid var(--border-subtle);
  background: transparent;
  color: var(--ink-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.dm-icon-btn:hover:not(:disabled) {
  color: var(--ink-primary);
  background: rgba(128, 128, 148, 0.14);
}

.dm-icon-btn:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}

.dm-icon-btn.danger:hover:not(:disabled) {
  color: #f87171;
  border-color: rgba(239, 68, 68, 0.35);
  background: rgba(239, 68, 68, 0.1);
}

.dm-card-fields {
  display: flex;
  align-items: center;
  gap: 8px;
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

.manual-import-modal {
  width: min(680px, calc(100vw - 48px));
  max-height: calc(100vh - 80px);
  border-radius: 18px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface-strong);
  backdrop-filter: blur(28px);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.5);
  display: flex;
  flex-direction: column;
  overflow: hidden;
  user-select: none;
}

.manual-import-head {
  flex-shrink: 0;
  padding: 18px 22px 14px;
  border-bottom: 1px solid var(--border-subtle);
}

.manual-import-title {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  font-size: 16px;
  font-weight: 700;
  color: var(--ink-primary);
}

.manual-platform-pill {
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  background: var(--accent-soft);
  color: var(--accent);
}

.manual-import-sub {
  margin-top: 4px;
  font-size: 12px;
  line-height: 1.5;
  color: var(--ink-muted);
}

.manual-import-list {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 14px 22px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.manual-import-list::-webkit-scrollbar {
  display: none;
}

.manual-item-card {
  padding: 12px 14px;
  border-radius: 12px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.manual-item-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.manual-item-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  flex-wrap: wrap;
}

.manual-item-index {
  width: 20px;
  height: 20px;
  border-radius: 999px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 11px;
  font-weight: 700;
  background: var(--accent-soft);
  color: var(--accent);
  flex-shrink: 0;
}

.manual-item-name {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ink-primary);
}

.manual-item-desc {
  font-size: 11.5px;
  line-height: 1.4;
  color: var(--ink-muted);
}

.manual-hint-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 10px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  cursor: pointer;
  transition: border-color 0.15s ease;
}

.manual-hint-bar:hover {
  border-color: var(--accent-border);
}

.manual-hint-bar:hover .scheme-template-copy {
  color: var(--accent);
}

.manual-item-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.manual-import-foot {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 22px;
  border-top: 1px solid var(--border-subtle);
  background: var(--bg-surface);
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

.shelf-sort-modal {
  width: min(560px, calc(100vw - 48px));
  max-height: min(640px, calc(100vh - 80px));
  display: flex;
  flex-direction: column;
  border-radius: 20px;
  overflow: hidden;
  background: var(--bg-surface-strong);
  border: 1px solid var(--border-subtle);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.36);
  backdrop-filter: blur(28px) saturate(160%);
  -webkit-backdrop-filter: blur(28px) saturate(160%);
}

.shelf-modal-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  padding: 20px 22px 14px;
  border-bottom: 1px solid var(--border-subtle);
}

.shelf-modal-head h3 {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
  color: var(--ink-primary);
}

.shelf-modal-head p {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--ink-muted);
}

.shelf-modal-toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 12px 22px;
  border-bottom: 1px solid var(--border-subtle);
}

.shelf-batch-btns {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.shelf-modal-list {
  flex: 1;
  min-height: 180px;
  overflow-y: auto;
  padding: 8px 14px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.shelf-modal-row {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 10px;
  border-radius: 12px;
  transition: background 0.15s ease, opacity 0.15s ease;
}

.shelf-modal-row:hover {
  background: var(--bg-nav-hover);
}

.shelf-modal-row.dragging {
  opacity: 0.42;
  background: var(--accent-soft);
  outline: 1.5px dashed var(--accent-border);
  outline-offset: -2px;
}

.shelf-modal-row.is-hidden-item .sortable-left {
  opacity: 0.5;
}

.shelf-modal-empty {
  padding: 40px 16px;
  text-align: center;
  font-size: 13px;
  color: var(--ink-muted);
}

.shelf-modal-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 22px;
  border-top: 1px solid var(--border-subtle);
  background: var(--bg-surface);
}

.shelf-modal-stat {
  font-size: 12px;
  color: var(--ink-muted);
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
.sortable-row.drop-after::after,
.shelf-modal-row.drop-before::before,
.shelf-modal-row.drop-after::after {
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

.sortable-row.drop-before::before,
.shelf-modal-row.drop-before::before {
  top: -1px;
}

.sortable-row.drop-after::after,
.shelf-modal-row.drop-after::after {
  bottom: -1px;
}

.sortable-row.drop-before,
.sortable-row.drop-after,
.shelf-modal-row.drop-before,
.shelf-modal-row.drop-after {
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
</style>
