<script setup lang="ts">
import defaultKeybindings from '../../internal/model/default_keybindings.json'
import { groupEpisodeVersions } from '../utils/episodes'
import { defineAsyncComponent, computed, markRaw, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useDebounceFn, useEventListener, useIntervalFn, useStorage, useTimeoutFn } from '@vueuse/core'
import { NButton, NIcon, NInput, NSlider, NSwitch, useMessage } from 'naive-ui'
import {
  ArrowBackOutline,
  BookmarksOutline,
  CameraOutline,
  ChatbubbleEllipses,
  ChatbubbleEllipsesOutline,
  CheckmarkOutline,
  ChevronDownOutline,
  ContractOutline,
  ExpandOutline,
  FolderOpenOutline,
  GlobeOutline,
  InformationCircleOutline,
  LayersOutline,
  ListOutline,
  MusicalNotesOutline,
  Pause,
  Play,
  PlaySkipBackOutline,
  PlaySkipForwardOutline,
  RepeatOutline,
  SearchOutline,
  ShareSocialOutline,
  SparklesOutline,
  SpeedometerOutline,
  SwapVerticalOutline,
  SyncOutline,
  TextOutline,
  VolumeHighOutline,
  VolumeMuteOutline,
} from '@vicons/ionicons5'
import {
  App as Backend,
  events,
  type DanmakuSearchEpisode,
  type EpisodeItem,
  type MediaItem,
  type MediaSource,
  type PlayerDanmakuPayload,
  type PlayerPlaybackState,
  type PlaybackFailureNotice,
  type SourceLine,
  type SourceLineProbeResult,
  type VideoQualityOptions,
} from '../mygo'
import DanmakuCanvas from '../components/player/DanmakuCanvas.vue'
import DanmakuHeatmap from '../components/player/DanmakuHeatmap.vue'
import PlayerEpisodeDrawer from '../components/player/PlayerEpisodeDrawer.vue'
import PlayerQualityPanel from '../components/player/PlayerQualityPanel.vue'
import PlayerSubtitlePanel from '../components/player/PlayerSubtitlePanel.vue'
import PlayerTextSubtitle from '../components/player/PlayerTextSubtitle.vue'
import PlayerStatsOverlay from '../components/player/PlayerStatsOverlay.vue'
import PlayerRecoveryPanel from '../components/player/PlayerRecoveryPanel.vue'
import WinControlsCapsule from '../components/layout/WinControlsCapsule.vue'
import AppPopover from '../components/common/AppPopover.vue'
import LoadingLogo from '../components/common/LoadingLogo.vue'
import ShareLinkModal from '../components/common/ShareLinkModal.vue'
import { formatClock } from '../utils/format'
import { PLAYBACK_STATE_INTERVAL_MS } from '../utils/playbackTiming'
import { resolveHDRMode } from '../utils/playbackHDR'

const props = defineProps<{
  immersiveWindow: boolean
  windowsImmersive?: boolean
  launching?: boolean
  offlineOnly?: boolean
  failure?: PlaybackFailureNotice | null
  sourceId: string
  itemId: string
  episodeId: string
  title: string
  media?: MediaItem
  episodes: EpisodeItem[]
  initialPresetId: string
}>()

const emit = defineEmits<{
  close: []
  'switch-episode': [episodeId: string]
  retry: [local?: boolean, lineId?: string]
}>()

const message = useMessage()

const state = ref<PlayerPlaybackState>({
  engine: '',
  active: true,
  playbackReady: false,
  paused: false,
  buffering: false,
  muted: false,
  fullscreen: false,
  seekSerial: 0,
  positionSec: 0,
  durationSec: 0,
  cacheEndSec: 0,
  cacheDurationSec: 0,
  cacheSpeedBytes: 0,
  videoBitrate: 0,
  audioBitrate: 0,
  avSyncSec: 0,
  colorInfo: '',
  audioInfo: '',
  volume: 100,
  speed: 1.0,
  subDelay: 0,
  audioDelay: 0,
  abLoopA: -1,
  abLoopB: -1,
  miniMode: false,
  presetId: props.initialPresetId || 'original',
  anime4kMode: 'off',
  deband: false,
  hdrMode: 'auto',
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
  subScale: 1.0,
  subPos: 100,
  subAssOverride: 'no',
  subUseMargins: false,
  secondarySubId: 0,
  seekStepSec: 5,
  holdSpeed: 2.0,
  danmakuLoaded: false,
  danmakuVisible: false,
  danmakuCount: 0,
  danmakuStatus: 'idle',
  danmakuVersion: 0,
  title: props.title,
  sourceId: props.sourceId,
  itemId: props.itemId,
  episodeId: props.episodeId,
  videoCodec: '',
  hwdecCurrent: '',
  videoWidth: 0,
  videoHeight: 0,
  fps: 0,
  tracks: [],
  chapters: [],
  skipKind: '',
  skipLabel: '',
  skipTargetSec: 0,
})

const uiVisible = ref(true)
const skipBtnVisible = ref(false)
const hoveringSkipBtn = ref(false)
const showStats = ref(false)
const showQualityPanel = ref(false)
const showChapterPanel = ref(false)
const showSpeedPanel = ref(false)
const showAudioPanel = ref(false)
const showVersionPanel = ref(false)
const showLinePanel = ref(false)
const currentSourceObj = ref<MediaSource | null>(null)
const lineProbeMap = ref<Record<string, SourceLineProbeResult>>({})
const lineProbing = ref(false)
const lineSwitching = ref(false)
let stopLineSwitchListener: (() => void) | undefined

const availableSourceLines = computed<SourceLine[]>(() => currentSourceObj.value?.lines || [])
const activeSourceLineId = computed(() => currentSourceObj.value?.activeLineId || '')
// 恢复面板只列出可切换的线路，本地播放中断时不显示网络线路。
const recoveryBackupLines = computed(() => props.offlineOnly || state.value.offlineLocal || availableSourceLines.value.length <= 1
  ? []
  : availableSourceLines.value.filter(line => line.id !== activeSourceLineId.value))
const activeSourceLineName = computed(() => {
  const cur = availableSourceLines.value.find((l) => l.id === activeSourceLineId.value)
  return cur?.name || '线路'
})

async function refreshCurrentSourceLines() {
  const sid = (state.value.sourceId || props.sourceId || '').trim()
  if (!sid) {
    currentSourceObj.value = null
    return
  }
  try {
    const list = (await Backend.listSources()) || []
    if ((state.value.sourceId || props.sourceId || '').trim() === sid) {
      currentSourceObj.value = list.find((s) => s.id === sid) || null
    }
  } catch {
    if ((state.value.sourceId || props.sourceId || '').trim() === sid) {
      currentSourceObj.value = null
    }
  }
}

async function handleProbePlayerLines() {
  if (lineProbing.value || !currentSourceObj.value || availableSourceLines.value.length <= 1) return
  lineProbing.value = true
  try {
    const res = (await Backend.testSourceLines(currentSourceObj.value)) || []
    const nextMap: Record<string, SourceLineProbeResult> = {}
    for (const r of res) {
      nextMap[r.lineId] = r
    }
    lineProbeMap.value = nextMap
  } catch {
    // 忽略测速异常
  } finally {
    lineProbing.value = false
  }
}

async function handleSwitchPlayerLine(line: SourceLine) {
  if (lineSwitching.value || line.id === activeSourceLineId.value) return
  lineSwitching.value = true
  showLinePanel.value = false
  showToast(`正在切换线路「${line.name}」并续播...`, 2400)
  try {
    const switched = await Backend.playerSwitchSourceLine(line.id)
    if (currentSourceObj.value) {
      currentSourceObj.value = { ...currentSourceObj.value, activeLineId: switched.id, url: switched.url }
    }
    showToast(`已切换至线路「${switched.name || line.name}」`, 1800)
  } catch (err: any) {
    message.error(err?.message || '切换线路失败')
    void refreshCurrentSourceLines()
  } finally {
    lineSwitching.value = false
  }
}

function shortLineHost(raw?: string): string {
  const s = (raw || '').trim()
  if (!s) return ''
  return s.replace(/^https?:\/\//i, '').replace(/\/+$/, '')
}

async function handleAutoPickPlayerFastestLine() {
  if (lineSwitching.value || lineProbing.value || availableSourceLines.value.length <= 1) return
  if (Object.keys(lineProbeMap.value).length === 0) {
    await handleProbePlayerLines()
  }
  const best = availableSourceLines.value
    .filter((line) => lineProbeMap.value[line.id]?.ok)
    .sort((a, b) => (lineProbeMap.value[a.id]?.latencyMs ?? 999999) - (lineProbeMap.value[b.id]?.latencyMs ?? 999999))[0]
  if (!best) {
    message.warning('暂无可用线路')
    return
  }
  if (best.id === activeSourceLineId.value) {
    showLinePanel.value = false
    showToast(`当前线路「${best.name}」已是最快（${lineProbeMap.value[best.id].latencyMs}ms）`, 1800)
    return
  }
  await handleSwitchPlayerLine(best)
}

watch(
  () => props.sourceId,
  () => {
    lineProbeMap.value = {}
    void refreshCurrentSourceLines()
  },
  { immediate: true },
)

watch(
  () => props.failure,
  async (next) => {
    if (!next) return
    await refreshCurrentSourceLines()
    if (props.failure && recoveryBackupLines.value.length > 0) {
      void handleProbePlayerLines()
    }
  },
)

watch(showLinePanel, async (open) => {
  if (open) {
    // 播放源管理和后台回退都可能在面板关闭时改变线路。
    await refreshCurrentSourceLines()
    if (showLinePanel.value) void handleProbePlayerLines()
  }
})
const showSubPanel = ref(false)
const showDanmakuPanel = ref(false)
const showEpisodeDrawer = ref(false)
const alwaysOnTop = ref(false)
const danmakuOffset = ref(0)
const danmakuKeyword = ref('')
const danmakuSearching = ref(false)
const danmakuApplying = ref(false)
const danmakuApplyingKey = ref('')
const danmakuResults = ref<DanmakuSearchEpisode[]>([])
const danmakuPayload = shallowRef<PlayerDanmakuPayload | null>(null)
const danmakuHeatmapEnabled = ref(false)
const showPlaybackSpeed = ref(false)
const danmakuAreaPct = ref(50)
const danmakuAreaOptions = [
  { id: 25, label: '1/4 屏' },
  { id: 50, label: '半屏' },
  { id: 75, label: '3/4 屏' },
  { id: 100, label: '全屏' },
]
let loadedDanmakuVersion = 0
let fetchingDanmakuVersion = 0
let danmakuPayloadFetchSeq = 0

function resetDanmakuPayload() {
  danmakuPayloadFetchSeq++
  danmakuPayload.value = null
  loadedDanmakuVersion = 0
  fetchingDanmakuVersion = 0
}

async function refreshDanmakuPayload(expectedVersion?: number) {
  const seq = ++danmakuPayloadFetchSeq
  const targetVer = expectedVersion || 0
  // 无论是否传入 expectedVersion，始终覆盖当前在途版本标记，避免并发请求失败导致旧版本卡死无法重试
  fetchingDanmakuVersion = targetVer
  try {
    const payload = await Backend.playerGetDanmakuPayload()
    if (seq !== danmakuPayloadFetchSeq) return
    danmakuPayload.value = payload ? markRaw(payload) : null
    if (payload?.areaPct) {
      danmakuAreaPct.value = payload.areaPct
    }
    loadedDanmakuVersion = payload.version || targetVer || loadedDanmakuVersion
  } catch {
    // 拉取失败不更新 loadedDanmakuVersion，下次 500ms 轮询会自动重试
  } finally {
    if (seq === danmakuPayloadFetchSeq) {
      fetchingDanmakuVersion = 0
    }
  }
}

// 弹幕综合状态：区分 loading / on / off / disabled / empty 五态，方便按钮图标与面板直观反馈
const danmakuBusy = computed(
  () => danmakuApplying.value || (!state.value.danmakuLoaded && state.value.danmakuStatus === 'loading'),
)
const danmakuUiState = computed<'loading' | 'on' | 'off' | 'disabled' | 'empty'>(() => {
  if (danmakuBusy.value) return 'loading'
  if (state.value.danmakuLoaded) return state.value.danmakuVisible ? 'on' : 'off'
  if (state.value.danmakuStatus === 'disabled') return 'disabled'
  return 'empty'
})
const danmakuBtnLabel = computed(() => {
  switch (danmakuUiState.value) {
    case 'loading':
      return '加载中'
    case 'on':
      return '弹幕开'
    case 'off':
    case 'disabled':
      return '弹幕关'
    default:
      return '无弹幕'
  }
})
const danmakuMatchInfo = computed(() => state.value.danmakuMatch || danmakuPayload.value?.match || null)

function formatDanmakuMatchSummary(m?: { animeTitle?: string; episodeTitle?: string } | null): string {
  if (!m) return ''
  const anime = (m.animeTitle || '').trim()
  const ep = (m.episodeTitle || '').trim()
  if (anime && ep) return `${anime} · ${ep}`
  return anime || ep
}

const danmakuMatchSummary = computed(() => formatDanmakuMatchSummary(danmakuMatchInfo.value))

const danmakuMatchModeLabel = computed(() => {
  switch (danmakuMatchInfo.value?.matchMode) {
    case 'title':
      return '标题匹配'
    case 'file':
      return '文件特征'
    case 'derived':
      return '切集推导'
    case 'manual':
      return '手动选择'
    case 'local':
      return '本地文件'
    default:
      return ''
  }
})

const danmakuBtnTitle = computed(() => {
  if (danmakuUiState.value === 'loading') return '正在匹配并加载弹幕...'
  const matchSuffix = danmakuMatchSummary.value ? ` · ${danmakuMatchSummary.value}` : ''
  if (danmakuUiState.value === 'on') {
    return `弹幕已开启（${state.value.danmakuCount} 条${matchSuffix}） · 点击管理 (d 快速开关)`
  }
  if (danmakuUiState.value === 'off') {
    return `弹幕已关闭（已加载 ${state.value.danmakuCount} 条${matchSuffix}） · 点击管理 (d 快速开关)`
  }
  if (danmakuUiState.value === 'disabled') {
    return '已关闭自动弹幕 · 点击可手动搜索或导入本地弹幕'
  }
  if (state.value.danmakuStatus === 'empty') {
    return '未自动匹配到弹幕 · 点击手动搜索或导入本地弹幕'
  }
  return '未加载弹幕 · 点击搜索或导入本地弹幕'
})
const danmakuBadgeText = computed(() => {
  if (danmakuUiState.value === 'loading') return '正在匹配弹幕...'
  if (danmakuUiState.value === 'on') return `已加载 ${state.value.danmakuCount} 条`
  if (danmakuUiState.value === 'off') return `已关闭 · ${state.value.danmakuCount} 条`
  if (danmakuUiState.value === 'disabled') return '已关闭自动弹幕'
  if (state.value.danmakuStatus === 'empty') return '未自动匹配到弹幕'
  return '未加载弹幕'
})
const hoveringControls = ref(false)
const toastText = ref('')
const holdingSpeed = ref(false)
let speedBeforeHold = 1.0
let rightHoldTriggered = false
// 单击暂停延迟判别窗口：避免双击全屏时第一下点击先触发暂停导致冲突
const { start: scheduleSingleClickPause, stop: cancelSingleClickPause, isPending: singleClickPending } = useTimeoutFn(
  () => {
    handleTogglePause()
  },
  220,
  { immediate: false },
)

// 进度条拖拽与悬停预览状态（含缩略图抽帧预览）
const seekBarRef = ref<HTMLElement | null>(null)
const draggingSeek = ref(false)
const dragPct = ref(0)
const hoverSeek = ref(false)
const hoverPct = ref(0)
const hoverThumbUrl = ref('')
const hoverThumbFailed = ref(false)
let lastThumbBucket = -1

// 自动跳过 OP/ED 与自定义快捷键配置
const autoSkipIntro = ref(false)
const autoSkipCredits = ref(false)
let lastAutoSkippedKey = ''
const convertingSub = ref(false)
const translatingSubAI = ref(false)
const aiTranslatePct = ref(0)
// 搜索代码首次打开时才加载，来源选择在关闭后保留到本次播放结束。
const OnlineSubtitleModal = defineAsyncComponent(() => import('../components/player/OnlineSubtitleModal.vue'))
const onlineSubtitleProvider = ref('')
const showOnlineSubModal = ref(false)
const { resume: startAITranslatePoll, pause: stopAITranslatePoll } = useIntervalFn(
  async () => {
    try {
      const p = await Backend.playerGetAITranslateProgress()
      if (p && p.running) {
        aiTranslatePct.value = p.percent || 0
      }
    } catch {}
  },
  500,
  { immediate: false },
)

const currentEpisodeMeta = computed(() => {
  const epId = props.launching ? props.episodeId : state.value.episodeId || props.episodeId
  return props.episodes.find((e) => e.id === epId) ?? null
})

// 搜索使用媒体库原名，保留片名中的间隔号；外部直链使用传入的完整标题。
const mediaTitle = computed(() => (props.media?.title || props.title || '').trim())

function openOnlineSubSearch() {
  showSubPanel.value = false
  showOnlineSubModal.value = true
}

async function handleOnlineSubLoaded(fileName: string) {
  showToast(`已加载在线字幕：${fileName}`, 1800)
  await pollState()
}
const danmakuCanvasRef = ref<InstanceType<typeof DanmakuCanvas> | null>(null)
// 按实际内核控制功能入口，片源回退到 libmpv 后立即恢复对应控制项。
const systemPlayback = computed(() => state.value.engine === 'avplayer')
const volumeLimit = computed(() => systemPlayback.value ? 100 : 150)
const activeEngineLabel = computed(() => {
  if (systemPlayback.value) return 'AVPlayer'
  return state.value.engine === 'libmpv' ? 'libmpv' : ''
})
const screenshotBusy = ref(false)
const screenshotCooldown = ref(false)
const { start: startScreenshotCooldown } = useTimeoutFn(() => {
  screenshotCooldown.value = false
}, 1000, { immediate: false })
let lastNotReadyToastAt = 0

// 等当前媒体完成起播，并且存在视频轨道画面时才允许截图。
const videoReady = computed(
  () => isVideoReady.value && state.value.videoWidth > 0 && state.value.videoHeight > 0,
)
const screenshotDisabled = computed(
  () => !videoReady.value || screenshotBusy.value || screenshotCooldown.value,
)
const screenshotBtnTitle = computed(() => {
  if (!videoReady.value) return '视频加载中，暂不可截图'
  if (screenshotBusy.value) return '正在截图...'
  if (screenshotCooldown.value) return '截图过于频繁，请稍候'
  return '一键截图 (s)'
})

const defaultPlayerKeys: Record<string, string> = defaultKeybindings
const keybindings = ref<Record<string, string>>({ ...defaultKeybindings })

// 去重后的单集列表（按 season:episode 保留主版本用于选集抽屉与上下集切换）
const uniqueEpisodes = computed(() => groupEpisodeVersions(props.episodes).map(group => group.primary))

const currentEpisodeIndex = computed(() => {
  const activeId = state.value.episodeId || props.episodeId
  const exact = uniqueEpisodes.value.findIndex((e) => e.id === activeId)
  if (exact >= 0) return exact
  const matchedEp = props.episodes.find((e) => e.id === activeId)
  if (!matchedEp) return -1
  return uniqueEpisodes.value.findIndex(
    (e) => e.season === matchedEp.season && e.episode === matchedEp.episode,
  )
})

const currentEpisode = computed<EpisodeItem | null>(() => {
  if (currentEpisodeIndex.value >= 0) return uniqueEpisodes.value[currentEpisodeIndex.value] ?? null
  const activeId = state.value.episodeId || props.episodeId
  return props.episodes.find((e) => e.id === activeId) ?? null
})

// 为剧集生成标准 SxxExx 标识（电影正片与外部直链不显示）
const currentSeasonEpisodeCode = computed(() => {
  if (props.sourceId === 'direct' || props.media?.mediaType === 'movie') return ''
  const ep = currentEpisodeMeta.value ?? currentEpisode.value
  if (!ep || ep.seasonTitle === '正片') return ''
  if (typeof ep.season !== 'number' || typeof ep.episode !== 'number' || ep.season < 0 || ep.episode <= 0) {
    return ''
  }
  const sStr = String(Math.trunc(ep.season)).padStart(2, '0')
  const epInt = Math.trunc(ep.episode)
  const epFrac = Number((ep.episode - epInt).toFixed(2))
  const eStr =
    epFrac > 0
      ? `${String(epInt).padStart(2, '0')}${String(epFrac).slice(1)}`
      : String(epInt).padStart(2, '0')
  return `S${sStr}E${eStr}`
})

// 传递当前播放版本的原始元数据，搜索不依赖顶栏的展示格式。
const subtitleContext = computed(() => {
  const ep = currentEpisodeMeta.value
  return {
    title: mediaTitle.value,
    originalTitle: props.media?.originalTitle,
    mediaType: props.media?.mediaType,
    year: props.media?.year,
    season: ep?.season ?? 0,
    episode: ep?.episode ?? 0,
    fileName: props.sourceId === 'direct' ? '' : ep?.fileName,
    versionLabel: ep?.versionLabel,
  }
})

// 播放页顶栏标题：剧集自动将 SxxExx 融入标题中（如“青之箱 · S01E07 千夏学姐”）
const displayPlayerTitle = computed(() => {
  const raw = (state.value.title || props.title || '').trim()
  const code = currentSeasonEpisodeCode.value
  if (!code) return raw
  if (!raw) return code
  if (raw.toUpperCase().includes(code)) return raw
  const episodeTitle = currentEpisodeMeta.value?.episodeTitle?.trim()
  const suffix = episodeTitle && episodeTitle !== mediaTitle.value ? ' ' + episodeTitle : ''
  return `${mediaTitle.value} · ${code}${suffix}`
})

const prevEpisode = computed(() =>
  currentEpisodeIndex.value > 0 ? uniqueEpisodes.value[currentEpisodeIndex.value - 1] : null,
)
const nextEpisode = computed(() =>
  currentEpisodeIndex.value >= 0 && currentEpisodeIndex.value < uniqueEpisodes.value.length - 1
    ? uniqueEpisodes.value[currentEpisodeIndex.value + 1]
    : null,
)

const displayPositionSec = computed(() =>
  draggingSeek.value ? dragPct.value * (state.value.durationSec || 0) : state.value.positionSec,
)

const progressPct = computed(() => {
  if (draggingSeek.value) return dragPct.value * 100
  if (state.value.durationSec <= 0) return 0
  return Math.min(100, Math.max(0, (state.value.positionSec / state.value.durationSec) * 100))
})

const cachePct = computed(() => {
  if (state.value.durationSec <= 0) return 0
  return Math.min(100, Math.max(0, (state.value.cacheEndSec / state.value.durationSec) * 100))
})

const hoverActiveSec = computed(() => {
  const dur = state.value.durationSec
  if (dur <= 0) return 0
  const pct = draggingSeek.value ? dragPct.value : hoverPct.value
  return Math.max(0, Math.min(dur, pct * dur))
})

const hoverPreviewTime = computed(() => formatClock(hoverActiveSec.value))

// 悬浮或拖拽进度条时命中的章节信息（含章节名与进度条高亮区间）
const hoverChapterInfo = computed(() => {
  const dur = state.value.durationSec
  const chs = state.value.chapters || []
  if (dur <= 0 || chs.length === 0) return null
  const sec = hoverActiveSec.value
  let hitIdx = 0
  for (let i = chs.length - 1; i >= 0; i--) {
    if (sec >= chs[i].time) {
      hitIdx = i
      break
    }
  }
  const cur = chs[hitIdx]
  const nextStart = hitIdx + 1 < chs.length ? Math.min(dur, chs[hitIdx + 1].time) : dur
  const startSec = Math.max(0, Math.min(dur, cur.time))
  const startPct = (startSec / dur) * 100
  const widthPct = Math.max(0, ((nextStart - startSec) / dur) * 100)
  return {
    index: hitIdx,
    title: cur.title?.trim() || `第 ${hitIdx + 1} 章`,
    startPct,
    widthPct,
  }
})

// 当前播放时间点命中的章节下标（用于章节列表高亮）
const currentChapterIndex = computed(() => {
  const chs = state.value.chapters || []
  if (chs.length === 0) return -1
  const pos = state.value.positionSec
  for (let i = chs.length - 1; i >= 0; i--) {
    if (pos + 0.25 >= chs[i].time) {
      return i
    }
  }
  return 0
})

async function handleJumpChapter(timeSec: number, title: string, idx: number) {
  showChapterPanel.value = false
  const target = Math.max(0, timeSec)
  state.value.positionSec = target
  await Backend.playerSeek(target).catch(() => {})
  const label = title?.trim() || `第 ${idx + 1} 章`
  showToast(`跳转章节：${label} (${formatClock(target)})`, 1400)
}

// 当前播放集的多版本列表（同季同集不同清晰度/字幕组）
const currentVersions = computed<EpisodeItem[]>(() => {
  const cur = props.episodes.find((e) => e.id === props.episodeId)
  if (!cur) return []
  return props.episodes.filter((e) => e.season === cur.season && e.episode === cur.episode)
})

const versionDropdownOptions = computed(() =>
  currentVersions.value.map((ep) => ({
    label: `${ep.versionLabel || ep.extName || ep.fileName || '默认版本'}${ep.id === props.episodeId ? ' ✓' : ''}`,
    key: ep.id,
  })),
)

const qualitySummaryLabel = computed(() => {
  if (state.value.anime4kMode === 'hq') return 'Anime4K 高清'
  if (state.value.anime4kMode === 'fast') return 'Anime4K 轻量'
  if (state.value.hdrToneMapping || state.value.deband || state.value.highQualityScale) return '画质增强'
  return '原画'
})

const speedOptions = computed(() =>
  [0.5, 0.75, 1.0, 1.25, 1.5, 2.0].map((sp) => ({
    label: `${sp}x${Math.abs(state.value.speed - sp) < 0.05 ? ' ✓' : ''}`,
    key: String(sp),
  })),
)

const audioTracks = computed(() => (state.value.tracks || []).filter((t) => t.type === 'audio'))
const subTracks = computed(() => (state.value.tracks || []).filter((t) => t.type === 'sub'))

const audioOptions = computed(() =>
  audioTracks.value.length > 0
    ? audioTracks.value.map((t) => ({
        label: `${t.title || t.lang || '音轨 ' + t.id}${t.codec ? ' (' + t.codec.toUpperCase() + ')' : ''}${t.selected ? ' ✓' : ''}`,
        key: String(t.id),
      }))
    : [{ label: '暂无可选音轨', key: 'none', disabled: true }],
)

const toastDelayMs = ref(1800)
const { start: startToastHide, stop: stopToastHide } = useTimeoutFn(
  () => {
    toastText.value = ''
  },
  toastDelayMs,
  { immediate: false },
)

function showToast(msg: string, ms = 1800) {
  toastText.value = msg
  stopToastHide()
  toastDelayMs.value = ms
  startToastHide()
}

const showShareModal = ref(false)
const shareSnapshotPos = ref(0)

function handleShareCurrentTimestamp() {
  if (props.sourceId === 'direct') {
    showToast('外部直链暂不支持作品时间点分享')
    return
  }
  shareSnapshotPos.value = Math.floor(displayPositionSec.value || state.value.positionSec || 0)
  showShareModal.value = true
}

const { start: startHideUI, stop: stopHideUI } = useTimeoutFn(
  () => {
    if (!state.value.paused && !hoveringControls.value && !draggingSeek.value && !showEpisodeDrawer.value) {
      uiVisible.value = false
    }
  },
  2400,
  { immediate: false },
)

let lastWakeUIAt = 0

function wakeUI() {
  const now = performance.now()
  if (uiVisible.value && now - lastWakeUIAt < 150) return
  lastWakeUIAt = now
  uiVisible.value = true
  stopHideUI()
  startHideUI()
}

const { start: startHideSkipBtn, stop: stopHideSkipBtn } = useTimeoutFn(
  () => {
    if (!hoveringSkipBtn.value && !state.value.paused) {
      skipBtnVisible.value = false
    }
  },
  6000,
  { immediate: false },
)

watch(
  () => `${state.value.episodeId || props.episodeId}:${state.value.skipKind}`,
  () => {
    if (state.value.skipKind) {
      skipBtnVisible.value = true
      startHideSkipBtn()
    } else {
      stopHideSkipBtn()
      skipBtnVisible.value = false
    }
  },
)

function onSkipBtnEnter() {
  hoveringSkipBtn.value = true
  stopHideSkipBtn()
}

function onSkipBtnLeave() {
  hoveringSkipBtn.value = false
  if (state.value.skipKind) {
    startHideSkipBtn()
  }
}

const { start: startRightHold, stop: stopRightHold } = useTimeoutFn(
  () => {
    rightHoldTriggered = true
    speedBeforeHold = state.value.speed || 1.0
    const target = state.value.holdSpeed || 2.0
    holdingSpeed.value = true
    Backend.playerSetSpeed(target).catch(() => {})
    showToast(`临时倍速 ${target}x`, 60000)
  },
  260,
  { immediate: false },
)

let inactivePollStreak = 0
let lastDanmakuEpID = ''
let lastDanmakuStatus = ''
let pollInFlight = false
let pollRevision = 0
let playbackCommandInFlight = false
let pendingFrameStepFrom: number | null = null
const danmakuSeekRevision = ref(0)
let lastMediaSessionState: MediaSessionPlaybackState | '' = ''

async function pollState(force = false) {
  if (!force && (pollInFlight || playbackCommandInFlight)) return
  pollInFlight = true
  const revision = ++pollRevision
  try {
    const next = await Backend.getPlaybackState()
    // 命令发出前的旧快照不能覆盖随后确认的暂停状态或进度。
    if (revision !== pollRevision) return
    if (props.launching && next.episodeId && props.episodeId && next.episodeId !== props.episodeId) return
    if (!next.active) {
      // 后端尚在建立播放会话/拉流起播期间，保持加载幕布不误退播放页
      if (props.launching || props.failure) {
        inactivePollStreak = 0
        return
      }
      inactivePollStreak++
      // 连续两次轮询均为未激活才关闭播放页，防止切集/自动连播瞬时过渡态误关界面
      if (inactivePollStreak >= 2) {
        emit('close')
      }
      return
    }
    inactivePollStreak = 0

    // 同一集内追踪后台自动拉取弹幕的完成态，弹出直观轻提示；切集时立即失效在途请求并清空旧集弹幕防串集
    const curEpID = next.episodeId || props.episodeId
    const nextDmStatus = next.danmakuStatus || (next.danmakuLoaded ? 'loaded' : 'idle')
    if (curEpID && lastDanmakuEpID && curEpID !== lastDanmakuEpID) {
      resetDanmakuPayload()
      danmakuOffset.value = 0
    }
    if (curEpID && curEpID === lastDanmakuEpID && lastDanmakuStatus === 'loading' && !danmakuApplying.value) {
      if (nextDmStatus === 'loaded' && next.danmakuCount > 0) {
        const summary = formatDanmakuMatchSummary(next.danmakuMatch)
        showToast(
          summary
            ? `已加载弹幕：${summary}（${next.danmakuCount} 条）`
            : `已自动加载弹幕（${next.danmakuCount} 条）`,
          2600,
        )
      } else if (nextDmStatus === 'empty') {
        showToast('未自动匹配到弹幕，可点击弹幕按钮手动搜索', 2200)
      }
    }
    lastDanmakuEpID = curEpID
    lastDanmakuStatus = nextDmStatus

    // 按版本号按需拉取前端 Canvas 弹幕数据，避免每次 500ms 轮询重复传输全量弹幕
    if (!next.danmakuLoaded || next.danmakuCount <= 0) {
      if (danmakuPayload.value !== null || loadedDanmakuVersion !== 0 || fetchingDanmakuVersion !== 0) {
        resetDanmakuPayload()
      }
    } else if (
      next.danmakuVersion > 0 &&
      next.danmakuVersion !== loadedDanmakuVersion &&
      next.danmakuVersion !== fetchingDanmakuVersion
    ) {
      void refreshDanmakuPayload(next.danmakuVersion)
    }

    const frameStepped = pendingFrameStepFrom !== null && next.paused && next.positionSec !== pendingFrameStepFrom
    if (frameStepped || !next.paused) pendingFrameStepFrom = null
    if (next.seekSerial !== state.value.seekSerial || frameStepped) danmakuSeekRevision.value++
    state.value = next
    if ('mediaSession' in navigator) {
      const nextSessionState: MediaSessionPlaybackState = next.paused ? 'paused' : 'playing'
      if (nextSessionState !== lastMediaSessionState) {
        lastMediaSessionState = nextSessionState
        navigator.mediaSession.playbackState = nextSessionState
      }
    }
    // 自动跳过片头 / 片尾（同一集同类型仅自动触发一次）
    if (next.skipKind) {
      const skipKey = `${next.episodeId || props.episodeId}:${next.skipKind}`
      const shouldAuto =
        (next.skipKind === 'op' && autoSkipIntro.value) ||
        (next.skipKind === 'ed' && autoSkipCredits.value)
      if (shouldAuto && lastAutoSkippedKey !== skipKey) {
        lastAutoSkippedKey = skipKey
        void handleSkipOpEd()
      }
    }
  } catch {
    // 忽略单次轮询抖动
  } finally {
    if (revision === pollRevision) pollInFlight = false
  }
}

// 暂停和逐帧以 mpv 返回的状态为准，命令期间丢弃旧轮询。
async function runPlaybackStateCommand(command: () => Promise<void>, afterCommand?: () => void) {
  if (playbackCommandInFlight) return false
  playbackCommandInFlight = true
  pollRevision++
  try {
    await command()
    afterCommand?.()
    return true
  } catch {
    return false
  } finally {
    await pollState(true)
    playbackCommandInFlight = false
  }
}

async function handleAudioDelay(delta: number) {
  await Backend.playerAddAudioDelay(delta).catch(() => {})
  const next = Number(((state.value.audioDelay || 0) + delta).toFixed(3))
  state.value.audioDelay = next
  showToast(`音频延迟 ${Math.round(next * 1000)}ms`, 1200)
}

async function handleResetAudioDelay() {
  await Backend.playerResetAudioDelay().catch(() => {})
  state.value.audioDelay = 0
  showToast('音频延迟已重置', 1000)
}

async function handleToggleABLoop() {
  await Backend.playerToggleABLoop().catch(() => {})
  setTimeout(async () => {
    await pollState()
    if (state.value.abLoopA >= 0 && state.value.abLoopB >= 0) {
      showToast(`A-B 循环：${formatClock(state.value.abLoopA)} → ${formatClock(state.value.abLoopB)}`, 1600)
    } else if (state.value.abLoopA >= 0) {
      showToast(`已标记 A 点：${formatClock(state.value.abLoopA)}`, 1400)
    } else {
      showToast('已清除 A-B 循环', 1200)
    }
  }, 120)
}

async function handleFrameStep(forward: boolean) {
  const previousPosition = state.value.positionSec
  const success = await runPlaybackStateCommand(
    () => Backend.playerFrameStep(forward),
    () => {
      pendingFrameStepFrom = previousPosition
    },
  )
  if (success) showToast(forward ? '下一帧 →' : '← 上一帧', 800)
}

async function handleToggleMiniMode() {
  const mini = await Backend.playerToggleMiniMode().catch(() => false)
  state.value.miniMode = mini
  alwaysOnTop.value = mini
  showToast(mini ? '已进入迷你置顶浮窗' : '已退出迷你浮窗', 1200)
}

async function handleConvertSubToSC() {
  convertingSub.value = true
  try {
    await Backend.playerConvertSubtitleToSC()
    showToast('外挂字幕已转为简体并加载', 1600)
    await pollState()
  } catch (err: any) {
    message.warning(err?.message || '繁转简失败')
  } finally {
    convertingSub.value = false
  }
}

async function handleTranslateSubAI() {
  if (translatingSubAI.value) return
  translatingSubAI.value = true
  aiTranslatePct.value = 0
  stopAITranslatePoll()
  startAITranslatePoll()
  try {
    await Backend.playerTranslateSubtitleAI()
    aiTranslatePct.value = 100
    showToast('AI 字幕翻译完成并已加载', 1800)
    await pollState()
  } catch (err: any) {
    message.warning(err?.message || 'AI 字幕翻译失败')
  } finally {
    stopAITranslatePoll()
    translatingSubAI.value = false
  }
}

function setupMediaSession() {
  if (!('mediaSession' in navigator)) return
  try {
    const curEp = props.episodes.find((e) => e.id === (state.value.episodeId || props.episodeId))
    navigator.mediaSession.metadata = new MediaMetadata({
      title: state.value.title || props.title || 'AniKino',
      artist: 'AniKino',
      artwork: curEp?.thumbUrl ? [{ src: curEp.thumbUrl }] : [],
    })
    navigator.mediaSession.setActionHandler('play', () => {
      if (state.value.paused) void handleTogglePause()
    })
    navigator.mediaSession.setActionHandler('pause', () => {
      if (!state.value.paused) void handleTogglePause()
    })
    navigator.mediaSession.setActionHandler('previoustrack', () => {
      if (prevEpisode.value) emit('switch-episode', prevEpisode.value.id)
    })
    navigator.mediaSession.setActionHandler('nexttrack', () => {
      if (nextEpisode.value) emit('switch-episode', nextEpisode.value.id)
    })
    navigator.mediaSession.setActionHandler('seekbackward', () => {
      const step = state.value.seekStepSec || 5
      Backend.playerSeekRelative(-step).catch(() => {})
    })
    navigator.mediaSession.setActionHandler('seekforward', () => {
      const step = state.value.seekStepSec || 5
      Backend.playerSeekRelative(step).catch(() => {})
    })
  } catch {
    // 忽略不支持 MediaSession 的环境
  }
}

async function handleTogglePause() {
  wakeUI()
  await runPlaybackStateCommand(() => Backend.playerTogglePause())
}

async function handleSkipOpEd() {
  if (!state.value.skipKind) return
  const label = state.value.skipLabel || '跳过'
  const target = state.value.skipTargetSec
  if (target > 0) {
    state.value.positionSec = target
    await Backend.playerSeek(target).catch(() => {})
  } else if (state.value.durationSec > 2) {
    const endTarget = state.value.durationSec - 0.5
    state.value.positionSec = endTarget
    await Backend.playerSeek(endTarget).catch(() => {})
  }
  state.value.skipKind = ''
  showToast(`已${label}`)
}

async function applyVideoOptionPatch(
  patch: Partial<VideoQualityOptions>,
  toastMsg?: string,
) {
  const hwMode = patch.hwdecMode ?? state.value.hwdecMode ?? 'auto-safe'
  const hdrMode = resolveHDRMode(patch.hdrMode ?? state.value.hdrMode, state.value.hdrToneMapping)
  const next = {
    anime4kMode: patch.anime4kMode ?? state.value.anime4kMode ?? 'off',
    deband: patch.deband ?? state.value.deband,
    hdrMode,
    hdrToneMapping: hdrMode === 'tone-map',
    highQualityScale: patch.highQualityScale ?? state.value.highQualityScale,
    hwdecMode: hwMode,
    interpolation: patch.interpolation ?? state.value.interpolation,
    iccProfileAuto: patch.iccProfileAuto ?? state.value.iccProfileAuto,
    aspectMode: patch.aspectMode ?? state.value.aspectMode ?? 'auto',
    videoBrightness: patch.videoBrightness ?? state.value.videoBrightness ?? 0,
    videoContrast: patch.videoContrast ?? state.value.videoContrast ?? 0,
    videoSaturation: patch.videoSaturation ?? state.value.videoSaturation ?? 0,
    videoGamma: patch.videoGamma ?? state.value.videoGamma ?? 0,
  }
  Object.assign(state.value, next)
  await Backend.playerSetVideoOptions(next).catch(() => {})
  if (toastMsg) showToast(toastMsg, 1200)
}

async function applySubStylePatch(
  patch: Partial<{
    subScale: number
    subPos: number
    subAssOverride: string
    subUseMargins: boolean
  }>,
  toastMsg?: string,
) {
  const next = {
    subScale: patch.subScale ?? state.value.subScale ?? 1.0,
    subPos: patch.subPos ?? state.value.subPos ?? 100,
    subAssOverride: patch.subAssOverride ?? state.value.subAssOverride ?? 'no',
    subUseMargins: patch.subUseMargins ?? state.value.subUseMargins ?? false,
  }
  Object.assign(state.value, next)
  await Backend.playerSetSubtitleStyle(next).catch(() => {})
  if (toastMsg) showToast(toastMsg, 1200)
}

async function handleSelectSecondarySub(trackId: number) {
  try {
    await Backend.playerSetSecondarySubtitleTrack(trackId)
    state.value.secondarySubId = trackId
    showToast(trackId === 0 ? '已关闭副字幕' : '已开启双语副字幕', 1200)
  } catch (err: any) {
    showToast(err?.message || '切换副字幕失败', 1600)
  }
}

async function handleToggleAlwaysOnTop() {
  const pinned = await Backend.playerToggleAlwaysOnTop().catch(() => false)
  alwaysOnTop.value = pinned
  showToast(pinned ? '已置顶播放窗口' : '已取消窗口置顶', 1200)
}

async function handleLoadLocalSubtitle() {
  try {
    const name = await Backend.playerLoadLocalSubtitle()
    if (name) showToast(`已加载本地字幕：${name}`, 1800)
  } catch (err: any) {
    showToast(err?.message || '加载本地字幕失败', 1600)
  }
}

async function handleLoadLocalDanmaku() {
  if (danmakuApplying.value) return
  danmakuApplying.value = true
  try {
    const cnt = await Backend.playerLoadLocalDanmaku()
    if (cnt > 0) {
      state.value.danmakuLoaded = true
      state.value.danmakuVisible = true
      state.value.danmakuCount = cnt
      state.value.danmakuStatus = 'loaded'
      danmakuOffset.value = 0
      void refreshDanmakuPayload()
      showToast(`已加载本地弹幕（${cnt} 条）`, 1800)
    }
  } catch (err: any) {
    showToast(err?.message || '加载本地弹幕失败', 1600)
  } finally {
    danmakuApplying.value = false
  }
}

interface DanmakuAnimeGroup {
  key: string
  animeTitle: string
  sourceName: string
  episodes: DanmakuSearchEpisode[]
}

const expandedDanmakuGroups = ref<Record<string, boolean>>({})
const selectedDanmakuKey = ref('')
// 弹幕分集列表是否倒序展示（持久化至 localStorage，方便长篇番剧快速定位最新集）
const danmakuReverseOrder = useStorage('anikino:player-danmaku-reverse-order', false)

// 按番剧标题 + 来源分组，消除每行重复番名前缀
const danmakuGroups = computed<DanmakuAnimeGroup[]>(() => {
  const map = new Map<string, DanmakuAnimeGroup>()
  for (const ep of danmakuResults.value) {
    const title = (ep.animeTitle || '未命名番剧').trim()
    const key = `${ep.sourceUrl}|${title}`
    let grp = map.get(key)
    if (!grp) {
      grp = {
        key,
        animeTitle: title,
        sourceName: ep.sourceName || '',
        episodes: [],
      }
      map.set(key, grp)
    }
    grp.episodes.push(ep)
  }
  const groups = Array.from(map.values())
  if (danmakuReverseOrder.value) {
    for (const grp of groups) {
      grp.episodes.reverse()
    }
  }
  return groups
})

function toggleDanmakuOrder() {
  danmakuReverseOrder.value = !danmakuReverseOrder.value
}

function toggleDanmakuGroup(key: string) {
  expandedDanmakuGroups.value = {
    ...expandedDanmakuGroups.value,
    [key]: !expandedDanmakuGroups.value[key],
  }
}

async function handleSearchDanmaku() {
  const kw = (danmakuKeyword.value || mediaTitle.value).trim()
  if (!kw) return
  danmakuKeyword.value = kw
  danmakuSearching.value = true
  try {
    danmakuResults.value = await Backend.playerSearchDanmaku(kw)
    const nextExpanded: Record<string, boolean> = {}
    const groups = danmakuGroups.value
    // 结果总条数不多时全部展开；多季/多源结果较多时默认仅展开第一组，其余点击即开
    const expandAll = danmakuResults.value.length <= 24 || groups.length === 1
    groups.forEach((g, idx) => {
      nextExpanded[g.key] = expandAll || idx === 0
    })
    expandedDanmakuGroups.value = nextExpanded
    if (danmakuResults.value.length === 0) {
      showToast('未搜到匹配的弹幕番剧', 1400)
    }
  } catch (err: any) {
    showToast(err?.message || '搜索弹幕失败', 1800)
  } finally {
    danmakuSearching.value = false
  }
}

async function handlePickRemoteDanmaku(ep: DanmakuSearchEpisode) {
  if (danmakuApplying.value) return
  const key = `${ep.sourceUrl}:${ep.episodeId}`
  danmakuApplying.value = true
  danmakuApplyingKey.value = key
  try {
    const cnt = await Backend.playerApplyRemoteDanmaku(
      ep.sourceUrl,
      ep.apiKey || '',
      ep.episodeId,
      ep.sourceName || '',
      ep.animeTitle || '',
      ep.episodeTitle || '',
    )
    selectedDanmakuKey.value = key
    state.value.danmakuLoaded = cnt > 0
    state.value.danmakuVisible = cnt > 0
    state.value.danmakuCount = cnt
    state.value.danmakuStatus = cnt > 0 ? 'loaded' : 'empty'
    state.value.danmakuMatch =
      cnt > 0
        ? {
            sourceName: ep.sourceName || '',
            animeTitle: ep.animeTitle || '',
            episodeTitle: ep.episodeTitle || '',
            episodeId: ep.episodeId,
            matchMode: 'manual',
          }
        : undefined
    danmakuOffset.value = 0
    if (cnt > 0) void refreshDanmakuPayload()
    const pickedSummary = formatDanmakuMatchSummary(ep)
    showToast(
      cnt > 0
        ? pickedSummary
          ? `已切换弹幕：${pickedSummary}（${cnt} 条）`
          : `已切换弹幕（${cnt} 条）`
        : '该分集暂无弹幕',
      2000,
    )
  } catch (err: any) {
    showToast(err?.message || '加载弹幕失败', 1600)
  } finally {
    danmakuApplying.value = false
    danmakuApplyingKey.value = ''
  }
}

async function handleDanmakuOffsetChange(delta: number) {
  const next = delta === 0 ? 0 : Math.round((danmakuOffset.value + delta) * 10) / 10
  danmakuOffset.value = next
  try {
    await Backend.playerSetDanmakuOffset(next)
    void refreshDanmakuPayload()
    showToast(`弹幕偏移 ${next >= 0 ? '+' : ''}${next.toFixed(1)}s`, 1200)
  } catch (err: any) {
    showToast(err?.message || '调整弹幕偏移失败', 1500)
  }
}

function onStageWheel(e: WheelEvent) {
  if (
    showEpisodeDrawer.value ||
    showQualityPanel.value ||
    showChapterPanel.value ||
    showSpeedPanel.value ||
    showAudioPanel.value ||
    showVersionPanel.value ||
    showSubPanel.value ||
    showDanmakuPanel.value
  ) {
    return
  }
  if (Math.abs(e.deltaY) < 4) return
  const step = e.deltaY < 0 ? 5 : -5
  const nextVol = Math.min(volumeLimit.value, Math.max(0, state.value.volume + step))
  if (nextVol !== state.value.volume) {
    handleVolumeChange(nextVol)
    showToast(`音量 ${nextVol}%`, 900)
  }
}

async function handleScreenshot(fromShortcut = false) {
  if (systemPlayback.value) return
  if (!videoReady.value) {
    if (fromShortcut) {
      const now = Date.now()
      if (now - lastNotReadyToastAt > 1500) {
        lastNotReadyToastAt = now
        message.warning('视频尚未加载完成，暂不可截图')
      }
    }
    return
  }
  if (screenshotBusy.value || screenshotCooldown.value) return

  screenshotBusy.value = true
  try {
    const overlayPNG = state.value.danmakuVisible ? danmakuCanvasRef.value?.captureOverlayPNG() || '' : ''
    const savedPath = await Backend.playerScreenshotWithOverlay(overlayPNG)
    const name = savedPath.split(/[/\\]/).pop() || savedPath
    message.success(`截图已保存：${name}`, { duration: 2600 })
  } catch (err: any) {
    message.error(err?.message || '截图失败', { duration: 2400 })
  } finally {
    screenshotBusy.value = false
    screenshotCooldown.value = true
    startScreenshotCooldown()
  }
}

async function handleSelectSpeed(key: string) {
  const sp = Number(key)
  if (!Number.isFinite(sp)) return
  await Backend.playerSetSpeed(sp).catch(() => {})
  state.value.speed = sp
  showToast(`播放倍速：${sp}x`)
}

async function handleSelectAudio(key: string) {
  const id = Number(key)
  if (!Number.isFinite(id)) return
  await selectRememberedPlayerTrack('audio', id)
}

let pendingPlayerTrackChange = Promise.resolve()

// 串行应用点选，确保连续切轨时最终记住的是最后一次选择。
function selectRememberedPlayerTrack(kind: 'audio' | 'subtitle', id: number) {
  const { sourceId, itemId, episodeId } = state.value
  pendingPlayerTrackChange = pendingPlayerTrackChange.then(async () => {
    const active = state.value
    if (active.sourceId !== sourceId || active.itemId !== itemId || active.episodeId !== episodeId) return
    try {
      if (kind === 'audio') {
        await Backend.playerSetAudioTrack(id)
        showToast('已切换音轨')
      } else {
        await Backend.playerSetSubtitleTrack(id)
        showToast(id === 0 ? '已关闭字幕' : '已切换字幕')
      }
    } catch (error) {
      showToast(error instanceof Error ? error.message : '切换轨道失败')
    }
  })
  return pendingPlayerTrackChange
}

async function handleToggleDanmaku() {
  if (!state.value.danmakuLoaded) {
    showToast('当前视频暂无可用弹幕', 1400)
    return
  }
  try {
    const visible = await Backend.playerToggleDanmaku()
    state.value.danmakuVisible = visible
    showToast(
      visible
        ? `已开启弹幕${state.value.danmakuCount > 0 ? `（${state.value.danmakuCount} 条）` : ''}`
        : '已关闭弹幕',
      1200,
    )
  } catch {
    showToast('切换弹幕失败', 1200)
  }
}

async function handleSelectSub(key: string) {
  const id = Number(key)
  if (!Number.isFinite(id)) return
  await selectRememberedPlayerTrack('subtitle', id)
}

async function handleVolumeChange(val: number) {
  const volume = Math.min(volumeLimit.value, val)
  state.value.volume = volume
  await Backend.playerSetVolume(volume).catch(() => {})
}

async function handleToggleMute() {
  await Backend.playerToggleMute().catch(() => {})
  state.value.muted = !state.value.muted
  showToast(state.value.muted ? '已静音' : `音量 ${state.value.volume}%`)
}

async function handleToggleFullscreen() {
  state.value.fullscreen = !state.value.fullscreen
  await Backend.playerToggleFullscreen().catch(() => {})
}

function handleClose() {
  emit('close')
}

function handleSwitchEpisode(ep: EpisodeItem) {
  showEpisodeDrawer.value = false
  emit('switch-episode', ep.id)
}

function calcSeekPct(clientX: number): number {
  const el = seekBarRef.value
  if (!el) return 0
  const rect = el.getBoundingClientRect()
  if (rect.width <= 0) return 0
  return Math.min(1, Math.max(0, (clientX - rect.left) / rect.width))
}

function onSeekMouseDown(e: MouseEvent) {
  draggingSeek.value = true
  dragPct.value = calcSeekPct(e.clientX)
}

function onSeekDragMove(e: MouseEvent) {
  if (!draggingSeek.value) return
  dragPct.value = calcSeekPct(e.clientX)
  hoverPct.value = dragPct.value
}

async function onSeekDragUp(e: MouseEvent) {
  if (!draggingSeek.value) return
  const pct = calcSeekPct(e.clientX)
  draggingSeek.value = false
  if (state.value.durationSec > 0) {
    const targetSec = pct * state.value.durationSec
    state.value.positionSec = targetSec
    await Backend.playerSeek(targetSec).catch(() => {})
  }
}

let thumbReqSeq = 0
const fetchSeekThumbDebounced = useDebounceFn((bucket: number, seq: number) => {
  Backend.playerGetSeekThumbURL(bucket)
    .then((u) => {
      if (seq !== thumbReqSeq) return
      if (u) {
        hoverThumbFailed.value = false
        hoverThumbUrl.value = u
      }
    })
    .catch(() => {})
}, 80)

function onSeekHoverMove(e: MouseEvent) {
  hoverSeek.value = true
  hoverPct.value = calcSeekPct(e.clientX)
  const dur = state.value.durationSec
  if (dur > 0) {
    const sec = Math.floor(hoverPct.value * dur)
    const bucket = Math.floor(sec / 5) * 5
    if (bucket !== lastThumbBucket) {
      lastThumbBucket = bucket
      const seq = ++thumbReqSeq
      void fetchSeekThumbDebounced(bucket, seq)
    }
  }
}

function onStageClick() {
  if (showEpisodeDrawer.value) {
    cancelSingleClickPause()
    showEpisodeDrawer.value = false
    return
  }
  if (singleClickPending.value) {
    cancelSingleClickPause()
    handleToggleFullscreen()
  } else {
    scheduleSingleClickPause()
  }
}

function matchKey(e: KeyboardEvent, action: string): boolean {
  const code = keybindings.value[action] || defaultPlayerKeys[action]
  return Boolean(code && e.code === code)
}

function handleKeydown(e: KeyboardEvent) {
  if (e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement) return
  if (e.key === 'Escape') {
    e.preventDefault()
    if (showQualityPanel.value) {
      showQualityPanel.value = false
    } else if (showChapterPanel.value) {
      showChapterPanel.value = false
    } else if (showSpeedPanel.value) {
      showSpeedPanel.value = false
    } else if (showAudioPanel.value) {
      showAudioPanel.value = false
    } else if (showVersionPanel.value) {
      showVersionPanel.value = false
    } else if (showSubPanel.value) {
      showSubPanel.value = false
    } else if (showDanmakuPanel.value) {
      showDanmakuPanel.value = false
    } else if (showEpisodeDrawer.value) {
      showEpisodeDrawer.value = false
    } else if (state.value.miniMode) {
      void handleToggleMiniMode()
    } else {
      handleClose()
    }
    return
  }
  if (e.key === 'Tab' && state.value.skipKind) {
    e.preventDefault()
    handleSkipOpEd()
    return
  }
  if (matchKey(e, 'togglePause')) {
    e.preventDefault()
    if (!e.repeat) void handleTogglePause()
  } else if (matchKey(e, 'seekBack')) {
    e.preventDefault()
    wakeUI()
    const step = state.value.seekStepSec || 5
    state.value.positionSec = Math.max(0, state.value.positionSec - step)
    Backend.playerSeekRelative(-step).catch(() => {})
    showToast(`快退 ${step} 秒`, 1000)
  } else if (matchKey(e, 'seekForward')) {
    e.preventDefault()
    wakeUI()
    if (e.repeat) return
    rightHoldTriggered = false
    stopRightHold()
    startRightHold()
  } else if (matchKey(e, 'volumeUp')) {
    e.preventDefault()
    handleVolumeChange(Math.min(volumeLimit.value, state.value.volume + 5))
    showToast(`音量 ${state.value.volume}%`, 1000)
  } else if (matchKey(e, 'volumeDown')) {
    e.preventDefault()
    handleVolumeChange(Math.max(0, state.value.volume - 5))
    showToast(`音量 ${Math.max(0, state.value.volume)}%`, 1000)
  } else if (matchKey(e, 'toggleFull')) {
    e.preventDefault()
    handleToggleFullscreen()
  } else if (matchKey(e, 'toggleDanmaku')) {
    e.preventDefault()
    handleToggleDanmaku()
  } else if (matchKey(e, 'screenshot')) {
    e.preventDefault()
    void handleScreenshot(true)
  } else if (matchKey(e, 'toggleMute')) {
    e.preventDefault()
    handleToggleMute()
  } else if (!systemPlayback.value && matchKey(e, 'frameBack')) {
    e.preventDefault()
    void handleFrameStep(false)
  } else if (!systemPlayback.value && matchKey(e, 'frameForward')) {
    e.preventDefault()
    void handleFrameStep(true)
  } else if (!systemPlayback.value && matchKey(e, 'abLoop')) {
    e.preventDefault()
    void handleToggleABLoop()
  } else if (matchKey(e, 'toggleMini')) {
    e.preventDefault()
    void handleToggleMiniMode()
  } else if (matchKey(e, 'prevEpisode') && prevEpisode.value) {
    e.preventDefault()
    emit('switch-episode', prevEpisode.value.id)
  } else if (matchKey(e, 'nextEpisode') && nextEpisode.value) {
    e.preventDefault()
    emit('switch-episode', nextEpisode.value.id)
  } else if (!systemPlayback.value && (matchKey(e, 'subDelayMinus') || e.key === 'z' || e.key === 'Z')) {
    e.preventDefault()
    Backend.playerAddSubDelay(-0.1).catch(() => {})
    showToast(`字幕延迟 ${(state.value.subDelay - 0.1).toFixed(1)}s`, 1200)
  } else if (!systemPlayback.value && (matchKey(e, 'subDelayPlus') || e.key === 'x' || e.key === 'X')) {
    e.preventDefault()
    Backend.playerAddSubDelay(0.1).catch(() => {})
    showToast(`字幕延迟 ${(state.value.subDelay + 0.1).toFixed(1)}s`, 1200)
  } else if (!systemPlayback.value && matchKey(e, 'audioDelayMinus')) {
    e.preventDefault()
    void handleAudioDelay(-0.05)
  } else if (!systemPlayback.value && matchKey(e, 'audioDelayPlus')) {
    e.preventDefault()
    void handleAudioDelay(0.05)
  }
}

function handleKeyup(e: KeyboardEvent) {
  if (!matchKey(e, 'seekForward')) return
  stopRightHold()
  if (rightHoldTriggered) {
    rightHoldTriggered = false
    holdingSpeed.value = false
    Backend.playerSetSpeed(speedBeforeHold).catch(() => {})
    state.value.speed = speedBeforeHold
    showToast(`恢复 ${speedBeforeHold}x`, 800)
  } else {
    const step = state.value.seekStepSec || 5
    const nextPos = state.value.positionSec + step
    state.value.positionSec = state.value.durationSec > 0 ? Math.min(state.value.durationSec, nextPos) : nextPos
    Backend.playerSeekRelative(step).catch(() => {})
    showToast(`快进 ${step} 秒`, 1000)
  }
}

watch(
  () => props.launching,
  (val, oldVal) => {
    // 重试或切集时先丢掉上一条流的缓冲状态，避免旧网速出现在新连接上。
    if (val) {
      state.value.playbackReady = false
      state.value.buffering = false
      state.value.cacheDurationSec = 0
      state.value.cacheSpeedBytes = 0
      state.value.offlineLocal = false
    }
    if (oldVal && !val) {
      inactivePollStreak = 0
      void pollState(true)
    }
  },
)

watch(
  () => props.title,
  (t) => {
    if (t) state.value.title = t
  },
)

watch(
  () => props.episodeId,
  () => {
    // 手动切集时立即失效在途弹幕请求并清空旧弹幕，同时重置视频就绪态防止切集瞬间误截图
    resetDanmakuPayload()
    danmakuOffset.value = 0
    state.value.playbackReady = false
    state.value.videoWidth = 0
    state.value.videoHeight = 0
    state.value.durationSec = 0
  },
)

const showDanmakuHeatmap = computed(
  () =>
    danmakuHeatmapEnabled.value &&
    state.value.danmakuLoaded &&
    state.value.durationSec > 1 &&
    Boolean(danmakuPayload.value?.comments?.length),
)

async function handleToggleDanmakuHeatmap(val: boolean) {
  danmakuHeatmapEnabled.value = val
  try {
    const cfg = await Backend.getSettings()
    if (cfg) {
      await Backend.saveSettings({ ...cfg, danmakuHeatmap: val })
    }
  } catch {
    // 忽略持久化失败，不影响当前播放会话即时生效
  }
}

async function handleTogglePlaybackSpeed(val: boolean) {
  showPlaybackSpeed.value = val
  showToast(val ? '已开启常驻加载速度' : '已关闭常驻加载速度', 1200)
  try {
    const cfg = await Backend.getSettings()
    if (cfg) {
      await Backend.saveSettings({ ...cfg, showPlaybackSpeed: val })
    }
  } catch {
    // 忽略持久化失败，不影响当前播放会话即时生效
  }
}

async function handleSelectDanmakuArea(pct: number) {
  danmakuAreaPct.value = pct
  if (danmakuPayload.value) {
    danmakuPayload.value = markRaw({ ...danmakuPayload.value, areaPct: pct })
  }
  try {
    const cfg = await Backend.getSettings()
    if (cfg) {
      await Backend.saveSettings({ ...cfg, danmakuAreaPct: pct })
    }
  } catch {
    // 忽略持久化失败，不影响当前播放会话即时生效
  }
}

function formatNetSpeed(bytesPerSec: number): string {
  const b = Number.isFinite(bytesPerSec) && bytesPerSec > 0 ? bytesPerSec : 0
  if (b < 1024) return `${Math.round(b)} B/s`
  const kb = b / 1024
  if (kb < 1024) return `${Math.round(kb)} KB/s`
  return `${(kb / 1024).toFixed(1)} MB/s`
}

const playbackSpeedText = computed(() => formatNetSpeed(state.value.cacheSpeedBytes || 0))
// 视频和弹幕共用起播状态，切集期间立即隐藏旧弹幕，新弹幕数据仍可提前取得。
const isVideoReady = computed(() => !props.launching && state.value.playbackReady)
const waitingForLocalVideo = computed(() =>
  props.offlineOnly || state.value.offlineLocal || currentSourceObj.value?.type === 'local',
)
// 依据播放器已经报告的缓存和流量区分连接阶段与首帧缓冲。
const playbackWaitingText = computed(() => {
  if (waitingForLocalVideo.value) return '正在读取本地视频'
  if (state.value.buffering || state.value.cacheDurationSec > 0 || state.value.cacheSpeedBytes > 0) return '正在缓冲视频'
  return '正在连接播放源'
})
// 预计播完时间（按剩余时长与当前倍速动态计算）
const estimatedEndTimeText = computed(() => {
  const dur = state.value.durationSec
  if (!Number.isFinite(dur) || dur <= 0) return ''
  const remainSec = dur - displayPositionSec.value
  if (remainSec <= 15) return ''
  const spd = Math.max(0.25, state.value.speed || 1)
  const endDate = new Date(Date.now() + (remainSec / spd) * 1000)
  const hh = String(endDate.getHours()).padStart(2, '0')
  const mm = String(endDate.getMinutes()).padStart(2, '0')
  return `${hh}:${mm}`
})
const topControlsVisible = computed(
  () =>
    uiVisible.value ||
    state.value.paused ||
    showEpisodeDrawer.value ||
    showQualityPanel.value ||
    showChapterPanel.value ||
    showSpeedPanel.value ||
    showAudioPanel.value ||
    showVersionPanel.value ||
    showSubPanel.value ||
    showDanmakuPanel.value,
)

// 监听由 VueUse 随播放器销毁，拖动处理器只在进度条拖动时响应。
useEventListener(window, 'mousemove', onSeekDragMove)
useEventListener(window, 'mouseup', onSeekDragUp)
useEventListener(window, 'keydown', handleKeydown)
useEventListener(window, 'keyup', handleKeyup)
useIntervalFn(pollState, PLAYBACK_STATE_INTERVAL_MS)

onMounted(() => {
  stopLineSwitchListener = events.sourceLineSwitched.on((event) => {
    if (event.sourceId === (state.value.sourceId || props.sourceId)) {
      void refreshCurrentSourceLines()
    }
  })
  wakeUI()
  setupMediaSession()
  Backend.getSettings()
    .then((cfg) => {
      autoSkipIntro.value = Boolean(cfg.autoSkipIntro)
      autoSkipCredits.value = Boolean(cfg.autoSkipCredits)
      danmakuHeatmapEnabled.value = Boolean(cfg.danmakuHeatmap)
      showPlaybackSpeed.value = Boolean(cfg.showPlaybackSpeed)
      danmakuAreaPct.value = cfg.danmakuAreaPct || 50
      if (cfg.keybindings && Object.keys(cfg.keybindings).length > 0) {
        keybindings.value = { ...defaultKeybindings, ...cfg.keybindings }
      }
    })
    .catch(() => {})
  // 首次延迟 350ms 待视频流初始化后立即拉一次
  setTimeout(() => {
    pollState().catch(() => {
      message.warning('正在连接播放内核...')
    })
  }, 350)
})

onBeforeUnmount(() => {
  stopLineSwitchListener?.()
  if (state.value.miniMode) {
    Backend.playerToggleMiniMode().catch(() => {})
  }
  if ('mediaSession' in navigator) {
    for (const action of ['play', 'pause', 'previoustrack', 'nexttrack', 'seekbackward', 'seekforward'] as const) {
      try {
        navigator.mediaSession.setActionHandler(action, null)
      } catch {
        // 忽略不支持的 action
      }
    }
    navigator.mediaSession.playbackState = 'none'
  }
})
</script>

<template>
  <div
    class="player-overlay-stage"
    :class="{
      'hide-cursor': !failure && !uiVisible && !showEpisodeDrawer,
      'video-ready': state.videoWidth > 0 || state.durationSec > 0,
    }"
    @mousemove="wakeUI"
  >
    <PlayerRecoveryPanel
      v-if="failure"
      :failure="failure"
      :backup-lines="recoveryBackupLines"
      :probe-map="lineProbeMap"
      :probing="lineProbing"
      :retrying="launching"
      @retry="(local, lineId) => emit('retry', local, lineId)"
      @probe="handleProbePlayerLines"
      @close="handleClose"
    />

    <!-- 视频首帧未就绪前的深色防透底幕布（载入阶段始终显示实时加载速度），出画后瞬间切全透明 -->
    <div v-else-if="!isVideoReady" class="player-boot-mask">
      <LoadingLogo />
      <span role="status">{{ playbackWaitingText }}</span>
      <span v-if="!waitingForLocalVideo && !systemPlayback" class="boot-speed-pill">{{ playbackSpeedText }}</span>
    </div>

    <!-- 播放中途缓冲提示（缓冲/载入阶段始终显示实时加载速度） -->
    <Transition name="toast-fade">
      <div v-if="!failure && isVideoReady && state.buffering" class="player-buffer-pill">
        <LoadingLogo />
        <span role="status">正在缓冲</span>
        <span v-if="!systemPlayback" class="buffer-speed-val">{{ playbackSpeedText }}</span>
      </div>
    </Transition>

    <!-- 播放中常驻加载速度浮标（默认关闭，可在设置 → 播放与操控中开启） -->
    <div
      v-if="showPlaybackSpeed && isVideoReady && !state.buffering && !systemPlayback"
      class="player-speed-hud"
      :class="{ 'controls-open': topControlsVisible }"
    >
      <span class="speed-dot" :class="{ active: state.cacheSpeedBytes > 0 }" />
      <span>{{ playbackSpeedText }}</span>
    </div>

    <!-- 独立 Canvas 弹幕渲染层：与 mpv 主/副字幕彻底隔离，支持 60fps 滚动、彩色、顶部/底部、缓冲冻结与实时偏移 -->
    <DanmakuCanvas
      ref="danmakuCanvasRef"
      :visible="isVideoReady && state.danmakuLoaded && state.danmakuVisible"
      :paused="state.paused || state.buffering || Boolean(failure)"
      :position-sec="state.positionSec"
      :seek-revision="danmakuSeekRevision"
      :speed="state.speed"
      :payload="danmakuPayload"
    />

    <PlayerTextSubtitle
      v-if="systemPlayback && isVideoReady && state.subtitleRevision && !failure"
      :revision="state.subtitleRevision"
      :position-sec="state.positionSec"
      :seek-revision="state.seekSerial"
      :paused="state.paused || state.buffering"
      :speed="state.speed"
      :controls-visible="topControlsVisible"
    />

    <!-- 中央透明交互画布：直接透出底层原生 4K HDR / Anime4K 视频画面（滚轮调音量） -->
    <div class="video-hit-area" @click="onStageClick" @wheel.passive="onStageWheel" />

    <!-- 顶部毛玻璃渐隐控制栏 -->
    <header
      class="player-top-bar"
      :class="{
        visible:
          uiVisible ||
          state.paused ||
          showEpisodeDrawer ||
          showQualityPanel ||
          showChapterPanel ||
          showSpeedPanel ||
          showAudioPanel ||
          showVersionPanel ||
          showLinePanel ||
          showSubPanel ||
          showDanmakuPanel,
        'mac-safe': immersiveWindow && !state.fullscreen,
        'win-safe': windowsImmersive && !state.fullscreen,
        'is-fullscreen': state.fullscreen,
      }"
      @mouseenter="hoveringControls = true"
      @mouseleave="hoveringControls = false"
    >
      <div class="top-left">
        <button type="button" class="top-glass-btn" title="返回" @click="handleClose">
          <NIcon :size="16"><ArrowBackOutline /></NIcon>
          <span class="btn-label">返回</span>
        </button>
        <div class="player-title" :title="displayPlayerTitle">{{ displayPlayerTitle }}</div>
        <span v-if="activeEngineLabel" class="player-engine-label" title="当前播放内核">{{ activeEngineLabel }}</span>
      </div>

      <div class="top-right">
        <!-- 多线路热切按钮：播放中不断播切换线路并保留当前进度续播 -->
        <AppPopover
          v-if="availableSourceLines.length > 1"
          v-model:show="showLinePanel"
          trigger="click"
          placement="bottom-end"
          raw
          :show-arrow="false"
        >
          <template #trigger>
            <button
              type="button"
              class="top-glass-btn"
              :class="{ active: showLinePanel }"
              :disabled="lineSwitching"
              title="切换播放源线路（保留进度无缝续播）"
            >
              <NIcon :size="15"><GlobeOutline /></NIcon>
              <span class="btn-label">{{ activeSourceLineName }}</span>
            </button>
          </template>
          <div class="player-line-popover rounded-popover">
            <div class="plp-head">
              <div class="plp-title-wrap">
                <span class="plp-title">切换线路</span>
                <span class="plp-count">{{ availableSourceLines.length }} 条</span>
              </div>
              <div class="plp-head-actions">
                <button
                  type="button"
                  class="plp-pill-btn"
                  :disabled="lineProbing || lineSwitching"
                  @click="handleProbePlayerLines"
                >
                  <NIcon :size="12"><SpeedometerOutline /></NIcon>
                  <span>{{ lineProbing ? '测速中' : '测速' }}</span>
                </button>
                <button
                  type="button"
                  class="plp-pill-btn accent"
                  :disabled="lineProbing || lineSwitching"
                  title="自动切换到延迟最低的可用线路"
                  @click="handleAutoPickPlayerFastestLine"
                >
                  <span>选最快</span>
                </button>
              </div>
            </div>
            <div class="plp-sheet">
              <button
                v-for="line in availableSourceLines"
                :key="line.id"
                type="button"
                class="plp-row"
                :class="{ active: line.id === activeSourceLineId }"
                :disabled="lineSwitching"
                :title="line.url"
                @click="handleSwitchPlayerLine(line)"
              >
                <span class="plp-row-main">
                  <span class="plp-row-top">
                    <span class="plp-row-name">{{ line.name }}</span>
                    <span v-if="line.id === activeSourceLineId" class="plp-badge is-active">使用中</span>
                  </span>
                  <span v-if="line.url" class="plp-row-url">{{ shortLineHost(line.url) }}</span>
                </span>
                <span
                  v-if="lineProbeMap[line.id]"
                  class="player-line-ping"
                  :class="
                    !lineProbeMap[line.id].ok
                      ? 'is-err'
                      : lineProbeMap[line.id].latencyMs <= 120
                        ? 'is-fast'
                        : lineProbeMap[line.id].latencyMs <= 350
                          ? 'is-mid'
                          : 'is-slow'
                  "
                >
                  {{ lineProbeMap[line.id].ok ? `${lineProbeMap[line.id].latencyMs}ms` : '不可达' }}
                </span>
                <NIcon v-if="line.id === activeSourceLineId" :size="14" class="plp-check">
                  <CheckmarkOutline />
                </NIcon>
              </button>
            </div>
          </div>
        </AppPopover>
        <AppPopover
          v-if="currentVersions.length > 1"
          v-model:show="showVersionPanel"
          trigger="click"
          placement="bottom-end"
          raw
          :show-arrow="false"
        >
          <template #trigger>
            <button type="button" class="top-glass-btn" :class="{ active: showVersionPanel }" title="切换视频版本">
              <NIcon :size="15"><LayersOutline /></NIcon>
              <span class="btn-label">版本</span>
            </button>
          </template>
          <div class="quality-popover player-list-popover">
            <div class="qp-head">切换视频版本</div>
            <div class="player-list-items">
              <button
                v-for="opt in versionDropdownOptions"
                :key="opt.key"
                type="button"
                class="player-list-item"
                :class="{ active: opt.key === props.episodeId }"
                @click="emit('switch-episode', opt.key); showVersionPanel = false"
              >
                <span class="player-list-label">{{ opt.label.replace(/ ✓$/, '') }}</span>
                <span v-if="opt.key === props.episodeId" class="player-list-check">✓</span>
              </button>
            </div>
          </div>
        </AppPopover>
        <button
          type="button"
          class="top-icon-btn hide-compact"
          :class="{ active: state.abLoopA >= 0 }"
          :title="state.abLoopB >= 0 ? '清除 A-B 循环 (L)' : state.abLoopA >= 0 ? '标记 B 点 (L)' : 'A-B 区间循环 (L)'"
          @click="handleToggleABLoop"
        >
          <NIcon :size="16"><RepeatOutline /></NIcon>
        </button>
        <button
          type="button"
          class="top-icon-btn"
          :class="{ active: state.miniMode }"
          :title="state.miniMode ? '退出迷你浮窗 (I)' : '迷你置顶浮窗 (I)'"
          @click="handleToggleMiniMode"
        >
          <NIcon :size="16">
            <ExpandOutline v-if="state.miniMode" />
            <ContractOutline v-else />
          </NIcon>
        </button>
        <button
          type="button"
          class="top-icon-btn"
          :class="{ active: alwaysOnTop }"
          :title="alwaysOnTop ? '取消窗口置顶' : '窗口置顶'"
          @click="handleToggleAlwaysOnTop"
        >
          <svg
            width="16"
            height="16"
            viewBox="0 0 24 24"
            :fill="alwaysOnTop ? 'currentColor' : 'none'"
            stroke="currentColor"
            stroke-width="1.9"
            stroke-linecap="round"
            stroke-linejoin="round"
            aria-hidden="true"
          >
            <path d="M12 17v5" />
            <path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z" />
          </svg>
        </button>
        <button
          v-if="sourceId !== 'direct'"
          type="button"
          class="top-icon-btn hide-compact"
          title="分享作品或当前时间点"
          @click="handleShareCurrentTimestamp"
        >
          <NIcon :size="16"><ShareSocialOutline /></NIcon>
        </button>
        <button
          type="button"
          class="top-icon-btn hide-compact"
          :class="{ active: showStats }"
          title="实时播放统计 (i)"
          @click="showStats = !showStats"
        >
          <NIcon :size="16"><InformationCircleOutline /></NIcon>
        </button>
        <button
          v-if="uniqueEpisodes.length > 1"
          type="button"
          class="top-glass-btn"
          :class="{ active: showEpisodeDrawer }"
          title="选集"
          @click="showEpisodeDrawer = !showEpisodeDrawer"
        >
          <NIcon :size="16"><ListOutline /></NIcon>
          <span class="btn-label">选集</span>
        </button>

        <WinControlsCapsule v-if="windowsImmersive && !state.fullscreen" player-mode />
      </div>
    </header>

    <!-- 实时播放技术统计浮层 (i 键) -->
    <PlayerStatsOverlay
      v-if="showStats"
      :system-playback="systemPlayback"
      :video-width="state.videoWidth"
      :video-height="state.videoHeight"
      :video-codec="state.videoCodec"
      :hwdec-current="state.hwdecCurrent"
      :fps="state.fps"
      :color-info="state.colorInfo"
      :hdr-edr="state.hdrEDR"
      :audio-info="state.audioInfo"
      :video-bitrate="state.videoBitrate"
      :audio-bitrate="state.audioBitrate"
      :cache-duration-sec="state.cacheDurationSec"
      :cache-speed-bytes="state.cacheSpeedBytes"
      :av-sync-sec="state.avSyncSec"
      :quality-summary="qualitySummaryLabel"
      :sub-delay="state.subDelay"
      :offline-local="Boolean(state.offlineLocal)"
    />

    <!-- 顶部居中 Toast 提示胶囊 -->
    <div v-if="toastText" class="player-toast">{{ toastText }}</div>

    <!-- 右下角「跳过片头 / 跳过片尾」独立悬浮胶囊按钮（出现 6 秒无操作自动渐隐，移动鼠标或暂停时重新浮现） -->
    <button
      v-if="state.skipKind"
      type="button"
      class="skip-floating-btn"
      :class="{
        visible: skipBtnVisible || uiVisible || state.paused || hoveringSkipBtn,
        raised: uiVisible || state.paused,
      }"
      @mouseenter="onSkipBtnEnter"
      @mouseleave="onSkipBtnLeave"
      @click.stop="handleSkipOpEd"
    >
      <span>{{ state.skipLabel }}</span>
      <span class="skip-arrow">→</span>
    </button>

    <!-- 底部毛玻璃现代影院控制栏 -->
    <footer
      class="player-bottom-bar"
      :class="{
        visible:
          uiVisible ||
          state.paused ||
          showEpisodeDrawer ||
          showQualityPanel ||
          showChapterPanel ||
          showSpeedPanel ||
          showAudioPanel ||
          showVersionPanel ||
          showLinePanel ||
          showSubPanel ||
          showDanmakuPanel,
      }"
      @mouseenter="hoveringControls = true"
      @mouseleave="hoveringControls = false"
    >
      <!-- 全宽可拖拽进度条 -->
      <div
        ref="seekBarRef"
        class="seek-bar-wrap"
        @mousedown="onSeekMouseDown"
        @mousemove="onSeekHoverMove"
        @mouseleave="hoverSeek = false"
      >
        <div
          v-if="(hoverSeek || draggingSeek) && state.durationSec > 0"
          class="seek-preview-tip"
          :class="{
            'has-thumb': Boolean(hoverThumbUrl && !hoverThumbFailed),
            'with-heatmap': showDanmakuHeatmap,
          }"
          :style="{ left: `${Math.min(92, Math.max(8, (draggingSeek ? dragPct : hoverPct) * 100))}%` }"
        >
          <img
            v-if="hoverThumbUrl && !hoverThumbFailed"
            :src="hoverThumbUrl"
            alt=""
            class="seek-preview-thumb"
            @error="hoverThumbFailed = true"
          />
          <span v-if="hoverChapterInfo" class="seek-preview-chapter">{{ hoverChapterInfo.title }}</span>
          <span class="seek-preview-label">{{ hoverPreviewTime }}</span>
        </div>

        <DanmakuHeatmap
          v-if="showDanmakuHeatmap"
          :payload="danmakuPayload"
          :duration-sec="state.durationSec"
          :progress-pct="progressPct"
          :expanded="hoverSeek || draggingSeek"
        />

        <div class="seek-track" :class="{ expanded: hoverSeek || draggingSeek }">
          <div class="seek-cache" :style="{ width: `${cachePct}%` }" />
          <div
            v-if="(hoverSeek || draggingSeek) && hoverChapterInfo"
            class="seek-chapter-highlight"
            :style="{
              left: `${hoverChapterInfo.startPct}%`,
              width: `${hoverChapterInfo.widthPct}%`,
            }"
          />
          <div class="seek-fill" :style="{ width: `${progressPct}%` }" />
          <span
            v-for="(ch, idx) in state.chapters.slice(1)"
            :key="idx"
            class="seek-chapter-dot"
            :style="{ left: state.durationSec > 0 ? `${(ch.time / state.durationSec) * 100}%` : '0%' }"
            :title="ch.title"
          />
          <div class="seek-thumb" :style="{ left: `${progressPct}%` }" />
        </div>
      </div>

      <!-- 控制按钮主行 -->
      <div class="controls-row">
        <div class="controls-left">
          <button
            v-if="prevEpisode"
            type="button"
            class="ctrl-icon-btn"
            title="上一集"
            @click="handleSwitchEpisode(prevEpisode)"
          >
            <NIcon :size="17"><PlaySkipBackOutline /></NIcon>
          </button>

          <button
            type="button"
            class="ctrl-play-btn"
            :title="state.paused ? '播放 (Space)' : '暂停 (Space)'"
            @click="handleTogglePause"
          >
            <NIcon :size="19">
              <Play v-if="state.paused" />
              <Pause v-else />
            </NIcon>
          </button>

          <button
            v-if="nextEpisode"
            type="button"
            class="ctrl-icon-btn"
            title="下一集"
            @click="handleSwitchEpisode(nextEpisode)"
          >
            <NIcon :size="17"><PlaySkipForwardOutline /></NIcon>
          </button>

          <div class="volume-group">
            <button type="button" class="ctrl-icon-btn" title="静音" @click="handleToggleMute">
              <NIcon :size="17">
                <VolumeMuteOutline v-if="state.muted || state.volume === 0" />
                <VolumeHighOutline v-else />
              </NIcon>
            </button>
            <div class="volume-slider-box">
              <NSlider
                :value="state.muted ? 0 : state.volume"
                :min="0"
                :max="volumeLimit"
                :step="5"
                :tooltip="false"
                @update:value="handleVolumeChange"
              />
            </div>
          </div>

          <div class="time-display">
            <span>{{ formatClock(displayPositionSec) }}</span>
            <span class="time-sep">/</span>
            <span class="time-total">{{ formatClock(state.durationSec) }}</span>
            <span v-if="estimatedEndTimeText" class="time-end-eta hide-compact">
              · 预计 {{ estimatedEndTimeText }} 播完
            </span>
          </div>
        </div>

        <div class="controls-right">
          <AppPopover
            v-if="!systemPlayback"
            v-model:show="showQualityPanel"
            trigger="click"
            placement="top-end"
            raw
            :show-arrow="false"
          >
            <template #trigger>
              <button type="button" class="ctrl-pill-btn accent" :title="`画质与超分：${qualitySummaryLabel}`">
                <NIcon :size="14"><SparklesOutline /></NIcon>
                <span class="btn-label">{{ qualitySummaryLabel }}</span>
              </button>
            </template>

            <PlayerQualityPanel
              :state="state"
              :show-playback-speed="showPlaybackSpeed"
              @apply-patch="applyVideoOptionPatch"
              @toggle-playback-speed="handleTogglePlaybackSpeed"
            />
          </AppPopover>

          <AppPopover
            v-model:show="showSpeedPanel"
            trigger="click"
            placement="top"
            raw
            :show-arrow="false"
          >
            <template #trigger>
              <button
                type="button"
                class="ctrl-pill-btn speed-pill"
                :class="{ active: showSpeedPanel || Math.abs(state.speed - 1) >= 0.05 }"
                :title="`倍速：${state.speed}x`"
              >
                <NIcon :size="14" class="speed-icon"><SpeedometerOutline /></NIcon>
                <span>{{ state.speed }}x</span>
              </button>
            </template>
            <div class="quality-popover player-list-popover speed-popover">
              <div class="qp-head">播放倍速</div>
              <div class="player-list-items">
                <button
                  v-for="opt in speedOptions"
                  :key="opt.key"
                  type="button"
                  class="player-list-item"
                  :class="{ active: Math.abs(state.speed - Number(opt.key)) < 0.05 }"
                  @click="handleSelectSpeed(opt.key); showSpeedPanel = false"
                >
                  <span class="player-list-label">{{ opt.key }}x</span>
                  <span v-if="Math.abs(state.speed - Number(opt.key)) < 0.05" class="player-list-check">✓</span>
                </button>
              </div>
            </div>
          </AppPopover>

          <AppPopover
            v-if="state.chapters.length > 0"
            v-model:show="showChapterPanel"
            trigger="click"
            placement="top-end"
            raw
            :show-arrow="false"
          >
            <template #trigger>
              <button type="button" class="ctrl-pill-btn" :title="`章节列表（共 ${state.chapters.length} 章）`">
                <NIcon :size="14"><BookmarksOutline /></NIcon>
                <span class="btn-label">章节</span>
              </button>
            </template>

            <div class="quality-popover chapter-popover">
              <div class="chapter-head">
                <span class="qp-head" style="border: none; padding: 0">章节</span>
                <span class="chapter-count">共 {{ state.chapters.length }} 章</span>
              </div>
              <div class="chapter-list">
                <button
                  v-for="(ch, idx) in state.chapters"
                  :key="idx + ':' + ch.time"
                  type="button"
                  class="chapter-item-btn"
                  :class="{ active: idx === currentChapterIndex }"
                  :title="ch.title || `第 ${idx + 1} 章`"
                  @click="handleJumpChapter(ch.time, ch.title, idx)"
                >
                  <span class="chapter-idx">{{ String(idx + 1).padStart(2, '0') }}</span>
                  <span class="chapter-title">{{ ch.title || `第 ${idx + 1} 章` }}</span>
                  <span class="chapter-time">{{ formatClock(ch.time) }}</span>
                </button>
              </div>
            </div>
          </AppPopover>

          <AppPopover
            v-if="!systemPlayback"
            v-model:show="showAudioPanel"
            trigger="click"
            placement="top-end"
            raw
            :show-arrow="false"
          >
            <template #trigger>
              <button type="button" class="ctrl-pill-btn" :class="{ active: showAudioPanel }" title="音轨切换">
                <NIcon :size="14"><MusicalNotesOutline /></NIcon>
                <span class="btn-label">音轨</span>
              </button>
            </template>
            <div class="quality-popover player-list-popover audio-popover">
              <div class="qp-head">音轨选择</div>
              <div class="player-list-items">
                <button
                  v-for="opt in audioOptions"
                  :key="opt.key"
                  type="button"
                  class="player-list-item"
                  :class="{ active: opt.label.endsWith(' ✓') }"
                  :disabled="'disabled' in opt && Boolean(opt.disabled)"
                  @click="!('disabled' in opt && opt.disabled) && (handleSelectAudio(opt.key), (showAudioPanel = false))"
                >
                  <span class="player-list-label">{{ opt.label.replace(/ ✓$/, '') }}</span>
                  <span v-if="opt.label.endsWith(' ✓')" class="player-list-check">✓</span>
                </button>
              </div>
            </div>
          </AppPopover>

          <AppPopover
            v-model:show="showSubPanel"
            trigger="click"
            placement="top-end"
            raw
            :show-arrow="false"
          >
            <template #trigger>
              <button type="button" class="ctrl-pill-btn" :title="systemPlayback ? '字幕' : '字幕与音频延迟'">
                <NIcon :size="14"><TextOutline /></NIcon>
                <span class="btn-label">字幕</span>
              </button>
            </template>

            <PlayerSubtitlePanel
              :state="state"
              :system-playback="systemPlayback"
              :sub-tracks="subTracks"
              :converting-sub="convertingSub"
              :translating-sub-a-i="translatingSubAI"
              :ai-translate-pct="aiTranslatePct"
              @select-sub="handleSelectSub"
              @select-secondary-sub="handleSelectSecondarySub"
              @apply-style="applySubStylePatch"
              @audio-delay="handleAudioDelay"
              @reset-audio-delay="handleResetAudioDelay"
              @convert-sc="handleConvertSubToSC"
              @translate-ai="handleTranslateSubAI"
              @open-online-search="openOnlineSubSearch"
              @load-local="handleLoadLocalSubtitle"
            />
          </AppPopover>

          <AppPopover
            v-model:show="showDanmakuPanel"
            trigger="click"
            placement="top-end"
            raw
            :show-arrow="false"
          >
            <template #trigger>
              <button
                type="button"
                class="ctrl-pill-btn dm-trigger-btn"
                :class="{
                  accent: danmakuUiState === 'on',
                  'dm-loading': danmakuUiState === 'loading',
                  'dm-empty': danmakuUiState === 'empty',
                  'dm-missed': danmakuUiState === 'empty' && state.danmakuStatus === 'empty',
                }"
                :title="danmakuBtnTitle"
              >
                <span class="dm-icon-wrap">
                  <NIcon v-if="danmakuUiState === 'loading'" :size="14" class="dm-spin">
                    <SyncOutline />
                  </NIcon>
                  <NIcon v-else-if="danmakuUiState === 'on'" :size="14">
                    <ChatbubbleEllipses />
                  </NIcon>
                  <NIcon v-else-if="danmakuUiState === 'off' || danmakuUiState === 'disabled'" :size="14">
                    <ChatbubbleEllipsesOutline />
                  </NIcon>
                  <!-- 未加载到弹幕：带斜杠的气泡图标，与已加载态形成一眼可辨的差异 -->
                  <svg
                    v-else
                    class="dm-slash-svg"
                    width="15"
                    height="15"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="1.9"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    aria-hidden="true"
                  >
                    <path d="M21 11.5a8.38 8.38 0 0 1-.9 3.8 8.5 8.5 0 0 1-7.6 4.7 8.38 8.38 0 0 1-3.8-.9L3 21l1.9-5.7a8.38 8.38 0 0 1-.9-3.8 8.5 8.5 0 0 1 4.7-7.6 8.38 8.38 0 0 1 3.8-.9h.5a8.48 8.48 0 0 1 8 8v.5z" opacity="0.72" />
                    <line x1="3.5" y1="3.5" x2="20.5" y2="20.5" />
                  </svg>
                  <span v-if="danmakuUiState === 'empty' && state.danmakuStatus === 'empty'" class="dm-miss-dot" />
                </span>
                <span class="btn-label">{{ danmakuBtnLabel }}</span>
              </button>
            </template>

            <div class="quality-popover sub-popover danmaku-popover">
              <div class="qp-row">
                <div class="dm-head-info">
                  <span class="qp-head" style="border: none; padding: 0">弹幕</span>
                  <span class="dm-status-badge" :class="`state-${danmakuUiState}`">
                    <NIcon v-if="danmakuUiState === 'loading'" :size="11" class="dm-spin">
                      <SyncOutline />
                    </NIcon>
                    <span v-else class="dm-status-dot" />
                    <span>{{ danmakuBadgeText }}</span>
                  </span>
                </div>
                <NSwitch
                  size="small"
                  :loading="danmakuBusy"
                  :disabled="!state.danmakuLoaded || danmakuBusy"
                  :value="state.danmakuVisible"
                  @update:value="handleToggleDanmaku"
                />
              </div>

              <!-- 当前匹配到的弹幕来源与分集信息，便于一眼核对是否配错 -->
              <div
                v-if="state.danmakuLoaded && danmakuMatchInfo"
                class="dm-match-card"
                :title="[danmakuMatchSummary, danmakuMatchInfo.sourceName, danmakuMatchInfo.episodeId ? `#${danmakuMatchInfo.episodeId}` : ''].filter(Boolean).join(' · ')"
              >
                <div class="dm-match-title">
                  {{ danmakuMatchSummary || '已加载弹幕' }}
                </div>
                <div class="dm-match-meta">
                  <span v-if="danmakuMatchInfo.sourceName" class="dm-match-tag is-source">
                    {{ danmakuMatchInfo.sourceName }}
                  </span>
                  <span v-if="danmakuMatchModeLabel" class="dm-match-tag">
                    {{ danmakuMatchModeLabel }}
                  </span>
                  <span v-if="danmakuMatchInfo.episodeId" class="dm-match-id">
                    #{{ danmakuMatchInfo.episodeId }}
                  </span>
                </div>
              </div>

              <div class="qp-row">
                <span class="qp-label">时间偏移 {{ danmakuOffset >= 0 ? '+' : '' }}{{ danmakuOffset.toFixed(1) }}s</span>
                <div class="qp-mini-group">
                  <button type="button" class="qp-mini-btn" @click="handleDanmakuOffsetChange(-0.5)">-0.5s</button>
                  <button type="button" class="qp-mini-btn" @click="handleDanmakuOffsetChange(0)">归零</button>
                  <button type="button" class="qp-mini-btn" @click="handleDanmakuOffsetChange(0.5)">+0.5s</button>
                </div>
              </div>

              <div class="qp-row col">
                <span class="qp-label">显示区域</span>
                <div class="qp-segment cols-4">
                  <button
                    v-for="opt in danmakuAreaOptions"
                    :key="opt.id"
                    type="button"
                    class="qp-seg-btn"
                    :class="{ active: danmakuAreaPct === opt.id }"
                    @click="handleSelectDanmakuArea(opt.id)"
                  >
                    {{ opt.label }}
                  </button>
                </div>
              </div>

              <div class="qp-row">
                <span class="qp-label">弹幕热力图</span>
                <NSwitch
                  size="small"
                  :value="danmakuHeatmapEnabled"
                  @update:value="handleToggleDanmakuHeatmap"
                />
              </div>

              <div class="qp-divider" />

              <div class="qp-search-row">
                <NInput
                  v-model:value="danmakuKeyword"
                  size="tiny"
                  placeholder="搜番名手动换弹幕"
                  @keyup.enter="handleSearchDanmaku"
                />
                <NButton size="tiny" type="primary" :loading="danmakuSearching" @click="handleSearchDanmaku">
                  <template #icon><NIcon :size="13"><SearchOutline /></NIcon></template>
                </NButton>
              </div>

              <div v-if="danmakuGroups.length > 0" class="dm-group-list">
                <div v-for="grp in danmakuGroups" :key="grp.key" class="dm-group">
                  <div
                    role="button"
                    tabindex="0"
                    class="dm-group-head"
                    :class="{ expanded: !!expandedDanmakuGroups[grp.key] }"
                    @click="toggleDanmakuGroup(grp.key)"
                    @keydown.enter.prevent="toggleDanmakuGroup(grp.key)"
                    @keydown.space.prevent="toggleDanmakuGroup(grp.key)"
                  >
                    <div class="dm-group-title-wrap">
                      <span class="dm-group-title">{{ grp.animeTitle }}</span>
                      <span class="dm-group-meta">
                        <span v-if="grp.sourceName" class="dm-source-badge">{{ grp.sourceName }}</span>
                        <span class="dm-count-text">{{ grp.episodes.length }} 集</span>
                      </span>
                    </div>
                    <div class="dm-group-actions">
                      <button
                        v-if="grp.episodes.length > 1"
                        type="button"
                        class="dm-sort-btn"
                        :class="{ active: danmakuReverseOrder }"
                        :title="danmakuReverseOrder ? '当前倒序，点击切换为正序' : '切换为倒序'"
                        @click.stop="toggleDanmakuOrder"
                      >
                        <NIcon :size="12"><SwapVerticalOutline /></NIcon>
                        <span>{{ danmakuReverseOrder ? '倒序' : '正序' }}</span>
                      </button>
                      <NIcon :size="14" class="dm-group-chevron"><ChevronDownOutline /></NIcon>
                    </div>
                  </div>

                  <div v-if="expandedDanmakuGroups[grp.key]" class="dm-group-eps">
                    <button
                      v-for="ep in grp.episodes"
                      :key="ep.sourceUrl + ':' + ep.episodeId"
                      type="button"
                      class="dm-ep-btn"
                      :class="{
                        active: selectedDanmakuKey === ep.sourceUrl + ':' + ep.episodeId,
                        loading: danmakuApplyingKey === ep.sourceUrl + ':' + ep.episodeId,
                      }"
                      :disabled="danmakuApplying"
                      :title="`${ep.animeTitle} · ${ep.episodeTitle}`"
                      @click="handlePickRemoteDanmaku(ep)"
                    >
                      {{
                        danmakuApplyingKey === ep.sourceUrl + ':' + ep.episodeId
                          ? '加载中...'
                          : ep.episodeTitle || `第 ${ep.episodeId} 集`
                      }}
                    </button>
                  </div>
                </div>
              </div>

              <div class="qp-divider" />
              <button type="button" class="qp-action-btn" @click="handleLoadLocalDanmaku">
                <NIcon :size="14"><FolderOpenOutline /></NIcon>
                <span>加载本地弹幕（.xml）</span>
              </button>
            </div>
          </AppPopover>

          <button
            v-if="!systemPlayback"
            type="button"
            class="ctrl-icon-btn"
            :disabled="screenshotDisabled"
            :title="screenshotBtnTitle"
            @click="handleScreenshot(false)"
          >
            <NIcon :size="16"><CameraOutline /></NIcon>
          </button>

          <button
            type="button"
            class="ctrl-icon-btn"
            :title="state.fullscreen ? '退出全屏 (f)' : '全屏 (f)'"
            @click="handleToggleFullscreen"
          >
            <NIcon :size="17">
              <ContractOutline v-if="state.fullscreen" />
              <ExpandOutline v-else />
            </NIcon>
          </button>
        </div>
      </div>
    </footer>

    <!-- 右侧毛玻璃选集抽屉 -->
    <OnlineSubtitleModal
      v-if="showOnlineSubModal"
      v-model:provider="onlineSubtitleProvider"
      v-model:show="showOnlineSubModal"
      :context="subtitleContext"
      :tmdb-id="media?.tmdbId"
      @loaded="handleOnlineSubLoaded"
    />

    <ShareLinkModal
      v-model:show="showShareModal"
      :item="media"
      :source-id="sourceId"
      :item-id="itemId"
      :title="mediaTitle"
      :season="(currentEpisodeMeta ?? currentEpisode)?.season"
      :episode="(currentEpisodeMeta ?? currentEpisode)?.episode"
      :episode-title="(currentEpisodeMeta ?? currentEpisode)?.episodeTitle"
      :pos="shareSnapshotPos"
    />

    <PlayerEpisodeDrawer
      v-model:show="showEpisodeDrawer"
      :episodes="uniqueEpisodes"
      :current-episode="currentEpisode"
      @select="handleSwitchEpisode"
    />
  </div>
</template>

<style scoped>
.player-overlay-stage {
  position: fixed;
  inset: 0;
  z-index: 100;
  background: transparent;
  overflow: hidden;
  user-select: none;
  -webkit-user-select: none;
}

.player-overlay-stage.hide-cursor {
  cursor: none;
}

.player-boot-mask {
  --loading-logo-ink: #eef2f9;
  position: absolute;
  inset: 0;
  z-index: 2;
  background: #0b0e14;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 12px;
  color: rgba(226, 232, 240, 0.82);
  font-size: 13px;
  pointer-events: none;
}

.boot-speed-pill {
  padding: 4px 12px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.08);
  border: 1px solid rgba(255, 255, 255, 0.14);
  color: rgba(255, 255, 255, 0.9);
  font-size: 12.5px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.player-buffer-pill {
  /* 缓冲时保留紧凑布局和实时速度，描边在深色浮层上使用浅色。 */
  --loading-logo-size: 34px;
  --loading-logo-ink: #eef2f9;
  position: fixed;
  top: 50%;
  left: 50%;
  transform: translate(-50%, -50%);
  z-index: 16;
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 8px 16px;
  border-radius: 999px;
  background: rgba(12, 16, 24, 0.78);
  border: 1px solid rgba(255, 255, 255, 0.14);
  color: rgba(255, 255, 255, 0.94);
  font-size: 13px;
  font-weight: 500;
  pointer-events: none;
}

.player-buffer-pill.toast-fade-leave-active {
  --loading-logo-play-state: paused;
}

.buffer-speed-val {
  color: #a5b4fc;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.player-speed-hud {
  position: fixed;
  top: 16px;
  right: 20px;
  z-index: 14;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  border-radius: 999px;
  background: rgba(12, 16, 24, 0.56);
  border: 1px solid rgba(255, 255, 255, 0.12);
  color: rgba(255, 255, 255, 0.88);
  font-size: 12px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  pointer-events: none;
  transition: transform 0.2s ease, opacity 0.2s ease;
}

.player-speed-hud.controls-open {
  transform: translateY(52px);
}

.player-speed-hud .speed-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: rgba(148, 163, 184, 0.7);
}

.player-speed-hud .speed-dot.active {
  background: #34d399;
}

.video-hit-area {
  position: absolute;
  inset: 0;
  z-index: 1;
}

/* 顶部沉浸控制栏 */
.player-top-bar {
  position: absolute;
  top: 0;
  left: 0;
  right: 0;
  z-index: 10;
  height: 76px;
  padding: 12px 24px 16px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  background: linear-gradient(180deg, rgba(10, 13, 20, 0.72) 0%, rgba(10, 13, 20, 0) 100%);
  opacity: 0;
  pointer-events: none;
  transition: opacity 0.22s ease;
  --app-region: no-drag;
  -webkit-app-region: no-drag;
}

.player-top-bar.mac-safe {
  padding-left: 92px;
}

.player-top-bar.visible {
  opacity: 1;
  pointer-events: auto;
}

/* 顶栏可见且非全屏时，标题文字也可拖动。旁边的返回按钮仍是独立的点击区域。 */
.player-top-bar.visible:not(.is-fullscreen),
.player-top-bar.visible:not(.is-fullscreen) .player-title {
  --app-region: drag;
  -webkit-app-region: drag;
}

.player-top-bar.is-fullscreen {
  --app-region: no-drag;
  -webkit-app-region: no-drag;
}

.top-left,
.top-right {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  --app-region: no-drag;
}

.top-glass-btn {
  height: 34px;
  padding: 0 13px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.16);
  background: rgba(15, 20, 30, 0.56);
  backdrop-filter: blur(18px);
  color: #f8fafc;
  font-size: 12.5px;
  font-weight: 600;
  white-space: nowrap;
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  cursor: pointer;
  transition: background 0.15s ease, border-color 0.15s ease;
}

.top-glass-btn:hover,
.top-glass-btn.active {
  background: rgba(255, 255, 255, 0.18);
  border-color: rgba(255, 255, 255, 0.3);
}

.top-icon-btn {
  width: 34px;
  height: 34px;
  flex-shrink: 0;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.16);
  background: rgba(15, 20, 30, 0.56);
  backdrop-filter: blur(18px);
  color: #f8fafc;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.top-icon-btn:hover,
.top-icon-btn.active {
  background: rgba(129, 140, 248, 0.34);
  border-color: rgba(129, 140, 248, 0.6);
}

.player-title {
  font-size: 14.5px;
  font-weight: 600;
  color: #ffffff;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.player-engine-label {
  flex-shrink: 0;
  color: rgba(255, 255, 255, 0.72);
  font-size: 11px;
}

/* 居中 Toast */
.player-toast {
  position: absolute;
  top: 76px;
  left: 50%;
  transform: translateX(-50%);
  z-index: 15;
  padding: 7px 16px;
  border-radius: 999px;
  background: rgba(15, 20, 30, 0.82);
  backdrop-filter: blur(18px);
  border: 1px solid rgba(255, 255, 255, 0.16);
  color: #ffffff;
  font-size: 13px;
  font-weight: 600;
  pointer-events: none;
}

/* 右下角跳过片头/片尾悬浮按钮 */
.skip-floating-btn {
  position: absolute;
  right: 28px;
  bottom: 34px;
  z-index: 16;
  height: 40px;
  padding: 0 18px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.32);
  background: rgba(15, 20, 30, 0.78);
  backdrop-filter: blur(20px);
  color: #ffffff;
  font-size: 13.5px;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  gap: 8px;
  cursor: pointer;
  box-shadow: 0 10px 28px rgba(0, 0, 0, 0.35);
  opacity: 0;
  pointer-events: none;
  transform: translateY(6px);
  transition: opacity 0.25s ease, bottom 0.22s ease, background 0.15s ease, color 0.15s ease, transform 0.22s ease;
}

.skip-floating-btn.visible {
  opacity: 1;
  pointer-events: auto;
  transform: translateY(0);
}

.skip-floating-btn.raised {
  bottom: 118px;
}

.skip-floating-btn.visible:hover {
  background: #ffffff;
  color: #0f172a;
  transform: translateY(-1px);
}

.skip-arrow {
  font-size: 15px;
}

/* 底部控制栏 */
.player-bottom-bar {
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0;
  z-index: 10;
  padding: 26px 26px 18px;
  background: linear-gradient(180deg, rgba(10, 13, 20, 0) 0%, rgba(10, 13, 20, 0.82) 100%);
  opacity: 0;
  pointer-events: none;
  transition: opacity 0.22s ease;
}

.player-bottom-bar.visible {
  opacity: 1;
  pointer-events: auto;
}

.seek-bar-wrap {
  position: relative;
  padding: 10px 0 12px;
  cursor: pointer;
}

.seek-preview-tip {
  position: absolute;
  bottom: 28px;
  transform: translateX(-50%);
  padding: 4px 10px;
  border-radius: 8px;
  background: rgba(15, 20, 30, 0.88);
  border: 1px solid rgba(255, 255, 255, 0.16);
  color: #ffffff;
  font-size: 12px;
  font-weight: 600;
  white-space: nowrap;
  pointer-events: none;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 5px;
}

.seek-preview-tip.has-thumb {
  padding: 5px 5px 6px;
  border-radius: 10px;
  box-shadow: 0 12px 28px rgba(0, 0, 0, 0.52);
}

.seek-preview-tip.with-heatmap {
  bottom: 58px;
}

.seek-preview-thumb {
  width: 176px;
  aspect-ratio: 16 / 9;
  object-fit: cover;
  border-radius: 6px;
  display: block;
  background: #000;
}

.seek-preview-chapter {
  max-width: 210px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 11.5px;
  font-weight: 600;
  color: #c7d2fe;
  line-height: 1.25;
}

.seek-preview-label {
  line-height: 1.2;
  font-variant-numeric: tabular-nums;
}

.seek-chapter-highlight {
  position: absolute;
  top: 0;
  bottom: 0;
  border-radius: 999px;
  background: rgba(165, 180, 252, 0.42);
  pointer-events: none;
  transition: left 0.12s ease, width 0.12s ease;
}

.seek-track {
  position: relative;
  height: 4px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.22);
  transition: height 0.14s ease;
}

.seek-track.expanded {
  height: 6px;
}

.seek-cache {
  position: absolute;
  left: 0;
  top: 0;
  bottom: 0;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.34);
}

.seek-fill {
  position: absolute;
  left: 0;
  top: 0;
  bottom: 0;
  border-radius: 999px;
  background: #818cf8;
}

.seek-chapter-dot {
  position: absolute;
  top: 50%;
  width: 3px;
  height: 8px;
  border-radius: 999px;
  transform: translate(-50%, -50%);
  background: rgba(255, 255, 255, 0.78);
}

.seek-thumb {
  position: absolute;
  top: 50%;
  width: 14px;
  height: 14px;
  border-radius: 999px;
  background: #ffffff;
  transform: translate(-50%, -50%) scale(0);
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.45);
  transition: transform 0.14s ease;
}

.seek-track.expanded .seek-thumb {
  transform: translate(-50%, -50%) scale(1);
}

.controls-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
}

.controls-left,
.controls-right {
  display: flex;
  align-items: center;
  gap: 8px;
}

.ctrl-play-btn {
  width: 38px;
  height: 38px;
  flex-shrink: 0;
  border-radius: 999px;
  border: none;
  background: #ffffff;
  color: #0f172a;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: transform 0.14s ease;
}

.ctrl-play-btn:hover {
  transform: scale(1.06);
}

.ctrl-icon-btn {
  width: 34px;
  height: 34px;
  flex-shrink: 0;
  border-radius: 999px;
  border: none;
  background: transparent;
  color: rgba(248, 250, 252, 0.9);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background 0.14s ease;
}

.ctrl-icon-btn:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.14);
}

.ctrl-icon-btn:disabled {
  opacity: 0.36;
  cursor: not-allowed;
}

.volume-group {
  display: flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.volume-slider-box {
  width: 78px;
  padding-right: 6px;
}

.time-display {
  margin-left: 6px;
  font-size: 12.5px;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  flex-shrink: 0;
  color: #f1f5f9;
  display: inline-flex;
  align-items: center;
  gap: 5px;
}

.time-sep,
.time-total {
  color: rgba(226, 232, 240, 0.65);
}

.time-end-eta {
  margin-left: 4px;
  font-size: 11.5px;
  color: rgba(226, 232, 240, 0.52);
  white-space: nowrap;
}

.ctrl-pill-btn {
  height: 30px;
  padding: 0 11px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.16);
  background: rgba(15, 20, 30, 0.56);
  backdrop-filter: blur(14px);
  color: #f8fafc;
  font-size: 12px;
  font-weight: 500;
  white-space: nowrap;
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  cursor: pointer;
  transition: background 0.14s ease, border-color 0.14s ease;
}

/* 窄窗口自适应：自动折叠按钮文字仅显示图标，彻底杜绝按钮文字换行与挤压 */
@media (max-width: 1020px) {
  .btn-label,
  .speed-icon {
    display: none;
  }

  .top-glass-btn {
    width: 34px;
    padding: 0;
    justify-content: center;
  }

  .ctrl-pill-btn:not(.speed-pill) {
    width: 32px;
    padding: 0;
  }

  .ctrl-pill-btn.speed-pill {
    padding: 0 9px;
  }

  .volume-slider-box {
    width: 56px;
  }

  .controls-row {
    gap: 8px;
  }

  .controls-left,
  .controls-right {
    gap: 5px;
  }
}

/* 超窄 / 迷你浮窗自适应：进一步隐藏次要项，保留核心播放控制 */
@media (max-width: 680px) {
  .volume-slider-box,
  .time-sep,
  .time-total,
  .hide-compact {
    display: none;
  }

  .player-top-bar {
    padding: 10px 14px 12px;
    gap: 8px;
  }

  .player-top-bar.mac-safe {
    padding-left: 84px;
  }

  .player-bottom-bar {
    padding: 14px 14px 12px;
  }
}

.ctrl-pill-btn:hover {
  background: rgba(255, 255, 255, 0.18);
  border-color: rgba(255, 255, 255, 0.3);
}

.ctrl-pill-btn.accent {
  background: rgba(129, 140, 248, 0.26);
  border-color: rgba(129, 140, 248, 0.5);
  color: #e0e7ff;
  font-weight: 600;
}

.dm-icon-wrap {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.dm-slash-svg {
  display: block;
}

.dm-miss-dot {
  position: absolute;
  top: -2px;
  right: -3px;
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #f59e0b;
  box-shadow: 0 0 0 1.5px rgba(15, 20, 30, 0.85);
}

.ctrl-pill-btn.dm-empty {
  color: rgba(226, 232, 240, 0.54);
  border-color: rgba(255, 255, 255, 0.1);
  border-style: dashed;
  background: rgba(15, 20, 30, 0.42);
}

.ctrl-pill-btn.dm-empty:hover {
  color: rgba(248, 250, 252, 0.9);
  border-style: solid;
}

.ctrl-pill-btn.dm-loading {
  border-color: rgba(129, 140, 248, 0.42);
  color: #c7d2fe;
}

@keyframes dm-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

.dm-spin {
  animation: dm-spin 1s linear infinite;
}

.dm-head-info {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.dm-status-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 500;
  line-height: 1.3;
  background: rgba(255, 255, 255, 0.08);
  color: rgba(226, 232, 240, 0.78);
}

.dm-status-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: currentColor;
  flex-shrink: 0;
}

.dm-status-badge.state-on {
  background: rgba(129, 140, 248, 0.22);
  color: #c7d2fe;
}

.dm-status-badge.state-loading {
  background: rgba(129, 140, 248, 0.18);
  color: #a5b4fc;
}

.dm-status-badge.state-off,
.dm-status-badge.state-disabled {
  background: rgba(148, 163, 184, 0.16);
  color: rgba(226, 232, 240, 0.76);
}

.dm-status-badge.state-empty {
  background: rgba(245, 158, 11, 0.14);
  color: #fcd34d;
}

.quality-popover {
  width: 248px;
  padding: 12px 14px;
  border-radius: 14px;
  background: rgba(15, 19, 30, 0.92);
  border: 1px solid rgba(255, 255, 255, 0.12);
  backdrop-filter: blur(22px);
  -webkit-backdrop-filter: blur(22px);
  box-shadow: 0 16px 40px rgba(0, 0, 0, 0.45);
  color: #f1f5f9;
  display: flex;
  flex-direction: column;
  gap: 11px;
}

.player-list-popover {
  width: 210px;
  padding: 10px;
  gap: 8px;
}

.speed-popover {
  width: 142px;
}

.audio-popover {
  width: 256px;
}

.player-list-items {
  display: flex;
  flex-direction: column;
  gap: 3px;
  max-height: 240px;
  overflow-y: auto;
}

.player-list-item {
  width: 100%;
  min-height: 32px;
  padding: 6px 10px;
  border: none;
  border-radius: 8px;
  background: transparent;
  color: #e2e8f0;
  font-size: 12.5px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  text-align: left;
  cursor: pointer;
  transition: background 0.15s ease, color 0.15s ease;
}

.player-list-item:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.09);
  color: #ffffff;
}

.player-list-item.active {
  background: rgba(129, 140, 248, 0.22);
  color: #c7d2fe;
  font-weight: 600;
}

.player-list-item:disabled {
  color: #64748b;
  cursor: not-allowed;
}

.player-list-label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.player-list-check {
  flex-shrink: 0;
  color: #a5b4fc;
  font-size: 12px;
  font-weight: 700;
}

.player-line-popover {
  --popover-border: 1px solid rgba(255, 255, 255, 0.13);
  --popover-background: rgba(15, 20, 30, 0.9);
  --popover-backdrop-filter: blur(26px) saturate(160%);
  position: relative;
  width: 288px;
  padding: 12px;
  box-shadow: 0 20px 48px rgba(0, 0, 0, 0.5);
  color: #f1f5f9;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.plp-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 0 2px;
}

.plp-title-wrap {
  display: inline-flex;
  align-items: baseline;
  gap: 6px;
}

.plp-title {
  font-size: 12.5px;
  font-weight: 700;
  color: #f8fafc;
}

.plp-count {
  font-size: 11px;
  color: rgba(148, 163, 184, 0.85);
  font-variant-numeric: tabular-nums;
}

.plp-head-actions {
  display: inline-flex;
  align-items: center;
  gap: 5px;
}

.plp-pill-btn {
  height: 24px;
  padding: 0 8px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: rgba(255, 255, 255, 0.06);
  color: rgba(226, 232, 240, 0.9);
  font-size: 11px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  cursor: pointer;
  transition: background-color 0.14s ease, border-color 0.14s ease, color 0.14s ease;
}

.plp-pill-btn:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.12);
  color: #ffffff;
}

.plp-pill-btn.accent {
  border-color: color-mix(in srgb, var(--accent, #818cf8) 45%, transparent);
  background: color-mix(in srgb, var(--accent, #818cf8) 18%, transparent);
  color: #c7d2fe;
}

.plp-pill-btn.accent:hover:not(:disabled) {
  background: color-mix(in srgb, var(--accent, #818cf8) 30%, transparent);
  color: #ffffff;
}

.plp-pill-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.plp-sheet {
  border-radius: 12px;
  border: 1px solid rgba(255, 255, 255, 0.09);
  background: rgba(255, 255, 255, 0.035);
  overflow: hidden;
  max-height: 260px;
  overflow-y: auto;
}

.plp-row {
  position: relative;
  width: 100%;
  padding: 9px 11px 9px 13px;
  border: none;
  background: transparent;
  color: #e2e8f0;
  display: flex;
  align-items: center;
  gap: 8px;
  text-align: left;
  cursor: pointer;
  transition: background-color 0.14s ease;
}

.plp-row + .plp-row {
  border-top: 1px solid rgba(255, 255, 255, 0.06);
}

.plp-row:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.07);
}

.plp-row.active {
  background: linear-gradient(90deg, color-mix(in srgb, var(--accent, #818cf8) 20%, transparent), transparent 85%);
}

.plp-row.active::before {
  content: '';
  position: absolute;
  left: 0;
  top: 7px;
  bottom: 7px;
  width: 3px;
  border-radius: 0 3px 3px 0;
  background: var(--accent, #818cf8);
}

.plp-row:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.plp-row-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.plp-row-top {
  display: flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
}

.plp-row-name {
  font-size: 12.5px;
  font-weight: 600;
  color: #f8fafc;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.plp-badge {
  flex-shrink: 0;
  padding: 1px 6px;
  border-radius: 999px;
  font-size: 10px;
  font-weight: 600;
}

.plp-badge.is-active {
  color: #c7d2fe;
  background: color-mix(in srgb, var(--accent, #818cf8) 26%, transparent);
}


.plp-row-url {
  font-size: 11px;
  color: rgba(148, 163, 184, 0.8);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.plp-check {
  flex-shrink: 0;
  color: var(--accent, #a5b4fc);
}

.player-line-ping {
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 10.5px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  flex-shrink: 0;
}

.player-line-ping.is-fast {
  color: #34d399;
  background: rgba(16, 185, 129, 0.16);
}

.player-line-ping.is-mid {
  color: #facc15;
  background: rgba(250, 204, 21, 0.14);
}

.player-line-ping.is-slow,
.player-line-ping.is-err {
  color: #f87171;
  background: rgba(248, 113, 113, 0.14);
}

.qp-head {
  font-size: 12.5px;
  font-weight: 700;
  color: #e2e8f0;
  padding-bottom: 6px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.08);
}

.qp-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.qp-row.col {
  flex-direction: column;
  align-items: stretch;
  gap: 7px;
}

.qp-label {
  font-size: 12.5px;
  color: #cbd5e1;
}

.qp-segment {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 3px;
  padding: 3px;
  border-radius: 9px;
  background: rgba(255, 255, 255, 0.07);
  border: 1px solid rgba(255, 255, 255, 0.08);
}

.qp-segment.cols-4 {
  grid-template-columns: repeat(4, minmax(0, 1fr));
}

.qp-seg-btn {
  height: 26px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: #cbd5e1;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.qp-seg-btn:hover:not(.active) {
  background: rgba(255, 255, 255, 0.08);
  color: #ffffff;
}

.qp-seg-btn.active {
  background: #4f46e5;
  color: #ffffff;
  font-weight: 600;
}

.quality-popover {
  max-height: min(74vh, calc(100vh - 130px));
  overflow-y: auto;
  overscroll-behavior: contain;
}

/* 禁止列弹性容器在小窗受限时压扁字幕列表/选项行，统一由外层面板平滑滚动 */
.quality-popover > *,
.qp-track-list > * {
  flex-shrink: 0;
}

.sub-popover {
  width: 268px;
}

.danmaku-popover {
  width: min(380px, calc(100vw - 36px));
}

.dm-match-card {
  display: flex;
  flex-direction: column;
  gap: 5px;
  padding: 8px 10px;
  border-radius: 9px;
  background: rgba(255, 255, 255, 0.05);
  border: 1px solid rgba(255, 255, 255, 0.08);
}

.dm-match-title {
  font-size: 12px;
  font-weight: 600;
  line-height: 1.4;
  color: #f8fafc;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  word-break: break-word;
}

.dm-match-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
  font-size: 10.5px;
  color: #94a3b8;
}

.dm-match-tag {
  display: inline-flex;
  align-items: center;
  height: 17px;
  padding: 0 6px;
  border-radius: 4px;
  background: rgba(255, 255, 255, 0.08);
  color: #cbd5e1;
  font-weight: 500;
}

.dm-match-tag.is-source {
  background: rgba(99, 102, 241, 0.24);
  color: #c7d2fe;
}

.dm-match-id {
  font-variant-numeric: tabular-nums;
  color: #94a3b8;
  margin-left: auto;
}

.chapter-popover {
  width: min(320px, calc(100vw - 36px));
}

.chapter-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding-bottom: 6px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.08);
}

.chapter-count {
  font-size: 11px;
  color: #94a3b8;
}

.chapter-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
  max-height: 280px;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.chapter-item-btn {
  display: flex;
  align-items: baseline;
  gap: 8px;
  width: 100%;
  box-sizing: border-box;
  padding: 7px 8px;
  border: none;
  border-radius: 7px;
  background: transparent;
  color: #cbd5e1;
  font-size: 12px;
  line-height: 1.4;
  text-align: left;
  cursor: pointer;
  transition: background-color 0.14s ease, color 0.14s ease;
}

.chapter-item-btn:hover {
  background: rgba(255, 255, 255, 0.08);
  color: #ffffff;
}

.chapter-item-btn.active {
  background: rgba(79, 70, 229, 0.35);
  color: #ffffff;
  font-weight: 600;
}

.chapter-idx {
  min-width: 20px;
  flex-shrink: 0;
  font-size: 11px;
  color: #94a3b8;
  font-variant-numeric: tabular-nums;
}

.chapter-item-btn.active .chapter-idx {
  color: #c7d2fe;
}

.chapter-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.chapter-time {
  flex-shrink: 0;
  font-size: 11px;
  color: #94a3b8;
  font-variant-numeric: tabular-nums;
}

.chapter-item-btn.active .chapter-time {
  color: #e0e7ff;
}

/* 弹幕搜索按番剧分组列表（块级流，避免 Windows WebView2 压扁行高） */
.dm-group-list {
  display: block;
  max-height: 280px;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.dm-group {
  display: block;
  border-radius: 10px;
  background: rgba(255, 255, 255, 0.04);
  border: 1px solid rgba(255, 255, 255, 0.07);
  overflow: hidden;
}

.dm-group + .dm-group {
  margin-top: 8px;
}

.dm-group-head {
  width: 100%;
  box-sizing: border-box;
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
  padding: 8px 10px;
  border: none;
  background: transparent;
  color: #f1f5f9;
  text-align: left;
  cursor: pointer;
  transition: background-color 0.15s ease;
}

.dm-group-head:hover {
  background: rgba(255, 255, 255, 0.05);
}

.dm-group-title-wrap {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.dm-group-title {
  font-size: 12.5px;
  font-weight: 600;
  line-height: 1.4;
  color: #f8fafc;
  white-space: normal;
  word-break: break-word;
}

.dm-group-meta {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 11px;
  color: #94a3b8;
}

.dm-source-badge {
  display: inline-block;
  padding: 1px 6px;
  border-radius: 999px;
  background: rgba(129, 140, 248, 0.16);
  color: #c7d2fe;
  font-size: 10.5px;
  line-height: 1.4;
}

.dm-count-text {
  color: #94a3b8;
}

.dm-group-actions {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
  margin-top: 1px;
}

.dm-sort-btn {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  padding: 2px 7px;
  border-radius: 6px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: rgba(255, 255, 255, 0.05);
  color: #cbd5e1;
  font-size: 11px;
  line-height: 1.4;
  white-space: nowrap;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease, color 0.15s ease;
}

.dm-sort-btn:hover {
  background: rgba(255, 255, 255, 0.12);
  border-color: rgba(255, 255, 255, 0.22);
  color: #ffffff;
}

.dm-sort-btn.active {
  background: rgba(129, 140, 248, 0.22);
  border-color: rgba(129, 140, 248, 0.45);
  color: #c7d2fe;
}

.dm-group-chevron {
  flex-shrink: 0;
  color: #94a3b8;
  transform: rotate(-90deg);
  transition: transform 0.16s ease, color 0.16s ease;
}

.dm-group-head.expanded .dm-group-chevron {
  transform: rotate(0deg);
  color: #e2e8f0;
}

.dm-group-eps {
  display: block;
  padding: 4px 6px 6px;
  border-top: 1px solid rgba(255, 255, 255, 0.06);
}

.dm-ep-btn {
  display: block;
  width: 100%;
  box-sizing: border-box;
  padding: 6px 8px;
  border: none;
  border-radius: 7px;
  background: transparent;
  color: #cbd5e1;
  font-size: 12px;
  line-height: 1.4;
  text-align: left;
  white-space: normal;
  word-break: break-word;
  cursor: pointer;
  transition: background-color 0.14s ease, color 0.14s ease;
}

.dm-ep-btn + .dm-ep-btn {
  margin-top: 2px;
}

.dm-ep-btn:hover {
  background: rgba(255, 255, 255, 0.08);
  color: #ffffff;
}

.dm-ep-btn.active {
  background: rgba(79, 70, 229, 0.35);
  color: #ffffff;
  font-weight: 600;
}

.dm-ep-btn.loading {
  background: rgba(129, 140, 248, 0.22);
  color: #c7d2fe;
}

.dm-ep-btn:disabled {
  opacity: 0.65;
  cursor: wait;
}

.qp-divider {
  height: 1px;
  background: rgba(255, 255, 255, 0.08);
  margin: 2px 0;
}

.qp-reset-btn {
  border: none;
  background: transparent;
  color: #818cf8;
  font-size: 11.5px;
  font-weight: 600;
  cursor: pointer;
  padding: 2px 6px;
  border-radius: 5px;
}

.qp-reset-btn:hover {
  background: rgba(129, 140, 248, 0.16);
}

.qp-slider-row {
  display: grid;
  grid-template-columns: 64px 1fr;
  align-items: center;
  gap: 8px;
  font-size: 11.5px;
  color: #cbd5e1;
}

/* 使用标准块级流代替列弹性布局，彻底避免 Windows WebView2 在 max-height 下压扁按钮行 */
.qp-track-list {
  display: block;
  max-height: 120px;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.qp-track-btn {
  display: block;
  width: 100%;
  min-height: 28px;
  line-height: 18px;
  box-sizing: border-box;
  text-align: left;
  padding: 5px 8px;
  border: none;
  border-radius: 7px;
  background: transparent;
  color: #cbd5e1;
  font-size: 12px;
  cursor: pointer;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.qp-track-btn + .qp-track-btn {
  margin-top: 3px;
}

.qp-track-btn:hover {
  background: rgba(255, 255, 255, 0.08);
  color: #ffffff;
}

.qp-track-btn.active {
  background: rgba(79, 70, 229, 0.35);
  color: #ffffff;
  font-weight: 600;
}

.qp-action-btn {
  width: 100%;
  height: 30px;
  border-radius: 8px;
  border: 1px dashed rgba(255, 255, 255, 0.2);
  background: rgba(255, 255, 255, 0.05);
  color: #e2e8f0;
  font-size: 12px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  cursor: pointer;
}

.qp-action-btn:hover {
  background: rgba(79, 70, 229, 0.25);
  border-color: rgba(129, 140, 248, 0.5);
  color: #ffffff;
}

.qp-mini-group {
  display: inline-flex;
  gap: 4px;
}

.qp-mini-btn {
  height: 22px;
  padding: 0 7px;
  border-radius: 5px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: rgba(255, 255, 255, 0.07);
  color: #e2e8f0;
  font-size: 11px;
  cursor: pointer;
}

.qp-mini-btn:hover {
  background: rgba(79, 70, 229, 0.35);
}

.qp-search-row {
  display: flex;
  align-items: center;
  gap: 6px;
}
</style>
