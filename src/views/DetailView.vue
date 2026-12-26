<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useStorage } from '@vueuse/core'
import { useCopy } from '../composables/useCopy'
import { NDropdown, NIcon, NModal, NPopover, NSkeleton, NSwitch, useMessage } from 'naive-ui'
import {
  CheckmarkCircle,
  CheckmarkCircleOutline,
  CheckmarkOutline,
  ChevronDownCircleOutline,
  ChevronDownOutline,
  CloseCircleOutline,
  CloudDownloadOutline,
  CopyOutline,
  DocumentTextOutline,
  EllipsisHorizontal,
  GlobeOutline,
  GridOutline,
  Heart,
  HeartOutline,
  LayersOutline,
  ListOutline,
  LockClosed,
  LockOpenOutline,
  OpenOutline,
  OptionsOutline,
  Play,
  PlayOutline,
  RefreshOutline,
  SearchOutline,
  SparklesOutline,
  Star,
  SyncOutline,
  TrashOutline,
} from '@vicons/ionicons5'
import ContextMenu, { type ContextMenuItem } from '../components/ContextMenu.vue'
import DeleteMetadataModal from '../components/DeleteMetadataModal.vue'
import HorizontalShelf from '../components/HorizontalShelf.vue'
import { App, type EpisodeItem, type MediaItem, type PlayDetail, type PlayerPreset, type RelatedMedia, type TMDBEpisodeGroup, type TMDBSearchResult } from '../mygo'
import { applyMonetFromUrl } from '../composables/useMonetColor'
import { EXTERNAL_PLAYERS, formatDateCN, formatFileSize } from '../utils/externalPlayer'

const props = defineProps<{
  sourceId: string
  itemId: string
  previewItem?: MediaItem
  presets: PlayerPreset[]
  defaultPresetId: string
  showOriginalTitle?: boolean
}>()

const emit = defineEmits<{
  back: []
  'favorite-changed': []
  'filter-actor': [actorName: string]
  'open-detail': [sourceId: string, itemId: string]
  'play-started': [
    payload: {
      sourceId: string
      itemId: string
      episodeId: string
      title: string
      episodes: EpisodeItem[]
      presetId: string
    },
  ]
}>()

const message = useMessage()
const { copyText } = useCopy()
const loading = ref(true)
const detail = ref<PlayDetail | null>(null)
const detailPageRef = ref<HTMLElement | null>(null)
const episodesSectionRef = ref<HTMLElement | null>(null)
let autoScrolledItemKey = ''
let savedDetailScrollTop = 0
const selectedEpisodeId = ref('')
const activeSeason = ref<number>(1)
const viewMode = useStorage<'row' | 'grid'>('anikino:detail-episode-view-mode', 'row')
// 剧集卡片可见字段偏好（默认隐藏与封面右上角角标重复的「未看/已看」文字胶囊）
const epCardFields = useStorage(
  'anikino:detail-episode-card-fields',
  {
    showOverview: true,
    showStatusPill: false,
    showAired: true,
    showFileName: true,
    showFileSize: true,
  },
  undefined,
  { mergeDefaults: true },
)
const showPlotModal = ref(false)
const mediaInfoExpanded = ref(false)
const currentPresetId = ref(props.defaultPresetId || 'anime4k')
const launching = ref(false)

// 所属系列与相关推荐（异步加载，不阻塞首屏）
const relatedMedia = ref<RelatedMedia | null>(null)

// 本地媒体手动重新识别（TMDB + 剧集组）弹窗状态
const showIdentifyModal = ref(false)
const identifyQuery = ref('')
const identifyYear = ref('')
const identifyType = ref<'movie' | 'series'>('series')
const identifyWriteNFO = ref(false)
const identifySearching = ref(false)
const identifyApplying = ref(false)
const identifyResults = ref<TMDBSearchResult[]>([])
const pickedCandidate = ref<TMDBSearchResult | null>(null)
const episodeGroupsLoading = ref(false)
const episodeGroupOptions = ref<TMDBEpisodeGroup[]>([])
const selectedEpisodeGroupId = ref('')

function openIdentifyModal() {
  if (!item.value) return
  identifyQuery.value = item.value.title || ''
  identifyYear.value = item.value.year ? String(item.value.year) : ''
  identifyType.value = item.value.mediaType === 'movie' ? 'movie' : 'series'
  identifyResults.value = []
  pickedCandidate.value = null
  episodeGroupOptions.value = []
  selectedEpisodeGroupId.value = ''
  showIdentifyModal.value = true
  void handleSearchIdentify()
}

async function handleSearchIdentify() {
  const q = identifyQuery.value.trim()
  if (!q) return
  pickedCandidate.value = null
  episodeGroupOptions.value = []
  selectedEpisodeGroupId.value = ''
  // 若用户直接输入纯数字，按 TMDB ID 走剧集组检测或直接应用
  if (/^\d{2,9}$/.test(q)) {
    const id = Number(q)
    await handlePickCandidate({
      tmdbId: id,
      mediaType: identifyType.value,
      title: `TMDB #${id}`,
      originalTitle: '',
      year: 0,
      premiered: '',
      overview: '',
      rating: 0,
      posterUrl: '',
    })
    return
  }
  identifySearching.value = true
  try {
    const yr = parseInt(identifyYear.value.trim(), 10) || 0
    identifyResults.value = await App.searchTMDB(q, identifyType.value, yr)
    if (identifyResults.value.length === 0) {
      message.warning('未在 TMDB 搜到匹配条目，可尝试去掉年份或切换电影/剧集类型')
    }
  } catch (err: any) {
    message.error(err?.message || 'TMDB 搜索失败')
  } finally {
    identifySearching.value = false
  }
}

async function handlePickCandidate(cand: TMDBSearchResult) {
  if (identifyApplying.value) return
  if (cand.mediaType === 'series') {
    pickedCandidate.value = cand
    selectedEpisodeGroupId.value = ''
    episodeGroupsLoading.value = true
    try {
      const groups = await App.listTMDBEpisodeGroups(cand.tmdbId)
      episodeGroupOptions.value = groups || []
      // 若该剧集没有可用剧集组，直接应用默认播出季，省去多余点击
      if (episodeGroupOptions.value.length === 0) {
        await handleApplyIdentify(cand.tmdbId, cand.mediaType, '')
      }
    } catch {
      await handleApplyIdentify(cand.tmdbId, cand.mediaType, '')
    } finally {
      episodeGroupsLoading.value = false
    }
    return
  }
  await handleApplyIdentify(cand.tmdbId, cand.mediaType, '')
}

async function handleApplyIdentify(tmdbId: number, mediaType: string, episodeGroupId = '') {
  if (!item.value || identifyApplying.value) return
  identifyApplying.value = true
  try {
    const updated = await App.manualScrapeLocalItem(
      props.sourceId,
      props.itemId,
      tmdbId,
      mediaType,
      episodeGroupId,
      identifyWriteNFO.value,
    )
    if (updated) {
      detail.value = updated
      applyMonetFromUrl(updated.item.backdropUrl || updated.item.posterUrl)
    }
    showIdentifyModal.value = false
    message.success(episodeGroupId ? '已按所选剧集组更新元数据并锁定' : '已更新元数据并自动锁定（后续扫描不会覆盖）')
    emit('favorite-changed')
    void loadRelated(loadSeq)
  } catch (err: any) {
    message.error(err?.message || '重新识别失败')
  } finally {
    identifyApplying.value = false
  }
}

// 维护剧集组弹窗状态（仅本地剧集使用）
const showEpisodeGroupModal = ref(false)
const egLoading = ref(false)
const egApplying = ref(false)
const egOptions = ref<TMDBEpisodeGroup[]>([])
const egSelectedId = ref('')
const egWriteNFO = ref(false)

async function openEpisodeGroupModal() {
  const cur = item.value
  if (!cur) return
  if (!cur.tmdbId || cur.tmdbId <= 0) {
    message.info('当前作品尚未绑定 TMDB ID，请先通过「手动重新识别」绑定')
    openIdentifyModal()
    return
  }
  egSelectedId.value = (cur.episodeGroupId || '').trim()
  egOptions.value = []
  showEpisodeGroupModal.value = true
  egLoading.value = true
  try {
    const [groups, sources] = await Promise.all([
      App.listTMDBEpisodeGroups(cur.tmdbId),
      App.listSources().catch(() => []),
    ])
    egOptions.value = groups || []
    const matchedSrc = sources.find((s) => s.id === cur.sourceId)
    egWriteNFO.value = Boolean(matchedSrc?.scrapeWriteNfo)
  } catch (err: any) {
    message.error(err?.message || '获取 TMDB 剧集组列表失败')
  } finally {
    egLoading.value = false
  }
}

async function handleApplyEpisodeGroup() {
  const cur = item.value
  if (!cur || !cur.tmdbId || egApplying.value) return
  const targetGroupId = egSelectedId.value.trim()
  egApplying.value = true
  try {
    const updated = await App.manualScrapeLocalItem(
      props.sourceId,
      props.itemId,
      cur.tmdbId,
      'series',
      targetGroupId,
      egWriteNFO.value,
    )
    if (updated) {
      detail.value = updated
      applyMonetFromUrl(updated.item.backdropUrl || updated.item.posterUrl)
    }
    showEpisodeGroupModal.value = false
    message.success(
      targetGroupId
        ? '已切换剧集组并更新分季元数据（后续强制重刮将自动保留）'
        : '已恢复为 TMDB 默认播出季并更新分季元数据',
    )
    emit('favorite-changed')
  } catch (err: any) {
    message.error(err?.message || '应用剧集组失败')
  } finally {
    egApplying.value = false
  }
}

// 清除单个本地作品磁盘元数据弹窗状态
const showDeleteMetaModal = ref(false)
const deletingLocalMeta = ref(false)

async function handleConfirmDeleteLocalMeta(payload: { deleteNfo: boolean; deleteImages: boolean }) {
  if (!item.value || deletingLocalMeta.value) return
  deletingLocalMeta.value = true
  try {
    const msg = await App.deleteLocalItemMetadata(
      props.sourceId,
      props.itemId,
      payload.deleteNfo,
      payload.deleteImages,
    )
    showDeleteMetaModal.value = false
    message.success(msg || '已清除本地元数据')
    emit('favorite-changed')
    await loadDetail({ preserveState: true })
  } catch (err: any) {
    message.error(err?.message || '清除本地元数据失败')
  } finally {
    deletingLocalMeta.value = false
  }
}

// 单集卡片右键菜单状态
const epMenuShow = ref(false)
const epMenuX = ref(0)
const epMenuY = ref(0)
const epMenuTarget = ref<EpisodeItem | null>(null)

function formatClock(sec: number): string {
  const s = Math.max(0, Math.floor(sec))
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const r = s % 60
  const pad = (n: number) => String(n).padStart(2, '0')
  return h > 0 ? `${h}:${pad(m)}:${pad(r)}` : `${pad(m)}:${pad(r)}`
}

// 格式化字幕芯片文案，避免标题已含格式后缀时重复拼出 "(ASS) (ASS)"
function formatSubtitleChip(sub: { title?: string; language?: string; format?: string }): string {
  const base = (sub.title || sub.language || '未知').trim()
  const fmt = (sub.format || '').trim().toUpperCase()
  if (!fmt) return base
  if (base.toUpperCase().includes(fmt)) return base
  return `${base} · ${fmt}`
}

let loadSeq = 0

async function loadRelated(seq: number) {
  try {
    const rel = await App.getRelatedItems(props.sourceId, props.itemId)
    if (seq === loadSeq) {
      relatedMedia.value = rel
    }
  } catch {
    if (seq === loadSeq) {
      relatedMedia.value = null
    }
  }
}

function onDetailScroll() {
  if (detailPageRef.value) {
    savedDetailScrollTop = detailPageRef.value.scrollTop
  }
}

function alignInitialPeek(force = false) {
  const itemKey = `${props.sourceId}:${props.itemId}`
  if (!force && autoScrolledItemKey === itemKey) return
  const pageEl = detailPageRef.value
  const epEl = episodesSectionRef.value
  if (!pageEl || !epEl) return
  const pageRect = pageEl.getBoundingClientRect()
  const epRect = epEl.getBoundingClientRect()
  // 无动画直接定位，使底部刚好露出约 140px（剧集页露季栏与剧集封面，电影页露演职员与详情区），同时保留向上滚回欣赏全屏背景图的余量
  const peekHeight = 140
  const delta = epRect.top - (pageRect.bottom - peekHeight)
  if (delta > 0) {
    pageEl.scrollTop = pageEl.scrollTop + delta
    savedDetailScrollTop = pageEl.scrollTop
    autoScrolledItemKey = itemKey
  }
}

interface LoadDetailOptions {
  /** 保留当前已选集/季、展开状态与滚动位置（用于从播放页返回或手动刷新详情） */
  preserveState?: boolean
  /** 优先聚焦到指定剧集 ID（如播放页内切集后返回） */
  focusEpisodeId?: string
}

async function loadDetail(options: LoadDetailOptions = {}) {
  const preserveState = Boolean(options?.preserveState)
  const focusEpisodeId = options?.focusEpisodeId?.trim() || ''
  const seq = ++loadSeq
  loading.value = true
  if (!preserveState) {
    mediaInfoExpanded.value = false
    relatedMedia.value = null
  } else if (detailPageRef.value && savedDetailScrollTop > 0) {
    // 从播放页 v-show 恢复显示时，部分 WebView 会重置 scrollTop，这里立即还原
    detailPageRef.value.scrollTop = savedDetailScrollTop
  }
  try {
    const res = await App.getPlayDetail(props.sourceId, props.itemId)
    if (seq !== loadSeq) return
    detail.value = res
    if (preserveState) {
      const targetEp =
        (focusEpisodeId ? res.episodes.find((ep) => ep.id === focusEpisodeId) : null) ??
        (selectedEpisodeId.value ? res.episodes.find((ep) => ep.id === selectedEpisodeId.value) : null) ??
        res.episodes.find((ep) => ep.season === activeSeason.value) ??
        res.episodes.find((ep) => ep.id === res.lastEpisodeId) ??
        res.episodes.find((ep) => ep.season > 0) ??
        res.episodes[0] ??
        null
      if (targetEp) {
        selectedEpisodeId.value = targetEp.id
        activeSeason.value = targetEp.season
      }
      if (!relatedMedia.value) {
        void loadRelated(seq)
      }
      if (savedDetailScrollTop > 0) {
        await nextTick()
        if (seq === loadSeq && detailPageRef.value) {
          detailPageRef.value.scrollTop = savedDetailScrollTop
        }
      }
    } else {
      const preferred =
        res.episodes.find((ep) => ep.id === res.lastEpisodeId) ??
        res.episodes.find((ep) => ep.season > 0) ??
        res.episodes[0] ??
        null
      selectedEpisodeId.value = preferred?.id ?? ''
      activeSeason.value = preferred?.season ?? 1
      void loadRelated(seq)
      // 若进入时缺少 previewItem 导致首帧未能定位，此处再做一次无动画兜底定位
      if (autoScrolledItemKey !== `${props.sourceId}:${props.itemId}`) {
        await nextTick()
        if (seq === loadSeq) {
          alignInitialPeek()
        }
      }
    }
  } catch (err: any) {
    message.error(err?.message || '加载剧场详情失败')
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

watch(
  () => [props.sourceId, props.itemId],
  async () => {
    autoScrolledItemKey = ''
    savedDetailScrollTop = 0
    if (detailPageRef.value) detailPageRef.value.scrollTop = 0
    await nextTick()
    alignInitialPeek()
    void loadDetail()
  },
)
watch(
  () => props.defaultPresetId,
  (val) => {
    if (val) currentPresetId.value = val
  },
)
onMounted(() => {
  // 同步于首帧绘制前完成定位，避免先闪出顶部位置再跳到目标位置
  alignInitialPeek()
  void loadDetail()
})
defineExpose({ reload: loadDetail })

const item = computed(() => detail.value?.item ?? props.previewItem ?? null)
const backdropLowRes = ref(false)
const refreshingAniRSS = ref(false)
const syncingBangumi = ref(false)

async function handleRefreshAniRSS() {
  if (!item.value || item.value.sourceType !== 'anirss') return
  refreshingAniRSS.value = true
  try {
    await App.refreshAniRSSItem(item.value.sourceId, item.value.id)
    message.success('已触发 ANI-RSS 刷新该订阅的 RSS')
    setTimeout(() => {
      void loadDetail({ preserveState: true })
    }, 1800)
  } catch (err: any) {
    message.error(err?.message || '刷新 ANI-RSS 订阅失败')
  } finally {
    refreshingAniRSS.value = false
  }
}

async function handleManualSyncBangumi() {
  if (!item.value) return
  syncingBangumi.value = true
  try {
    const targetEp =
      episodes.value.find((e) => e.id === detail.value?.lastEpisodeId) ??
      episodes.value[episodes.value.length - 1]
    const epNum = targetEp?.episode || 1
    const msg = await App.syncBangumiEpisode(item.value.title, item.value.originalTitle || '', epNum)
    message.success(msg || '已同步至 Bangumi')
  } catch (err: any) {
    message.error(err?.message || '同步 Bangumi 失败，请先在设置中配置 Bangumi Token')
  } finally {
    syncingBangumi.value = false
  }
}

const showMoreMenu = ref(false)
const showVersionMenu = ref(false)

function openTMDBPage() {
  if (!item.value) return
  if (item.value.tmdbId && item.value.tmdbId > 0) {
    const kind = item.value.mediaType === 'movie' ? 'movie' : 'tv'
    App.openExternalURL(`https://www.themoviedb.org/${kind}/${item.value.tmdbId}`)
    return
  }
  App.openExternalURL(`https://www.themoviedb.org/search?query=${encodeURIComponent(item.value.title)}`)
}

function openBangumiSearch() {
  if (!item.value) return
  App.openExternalURL(`https://bgm.tv/subject_search/${encodeURIComponent(item.value.title)}?cat=2`)
}

async function handleToggleMetadataLock() {
  if (!item.value || item.value.sourceType !== 'local') return
  const next = !item.value.metadataLocked
  try {
    await App.setLocalMetadataLocked(item.value.sourceId, item.value.id, next)
    if (detail.value?.item) {
      detail.value.item.metadataLocked = next
    }
    message.success(next ? '已锁定元数据，自动扫描不会覆盖此作品' : '已解除元数据锁定')
  } catch (err: any) {
    message.error(err?.message || '切换元数据锁定状态失败')
  }
}

function handleMoreActionSelect(key: string) {
  showMoreMenu.value = false
  if (key === 'sync-bangumi') {
    void handleManualSyncBangumi()
  } else if (key === 'refresh-anirss') {
    void handleRefreshAniRSS()
  } else if (key === 'identify-tmdb') {
    openIdentifyModal()
  } else if (key === 'episode-group') {
    void openEpisodeGroupModal()
  } else if (key === 'toggle-lock') {
    void handleToggleMetadataLock()
  } else if (key === 'delete-local-meta') {
    showDeleteMetaModal.value = true
  } else if (key === 'tmdb') {
    openTMDBPage()
  } else if (key === 'bangumi') {
    openBangumiSearch()
  }
}

const backdropList = computed<string[]>(() => {
  const val = item.value
  if (!val) return []
  const seen = new Set<string>()
  const out: string[] = []
  const push = (u?: string) => {
    const s = (u || '').trim()
    if (!s || seen.has(s)) return
    seen.add(s)
    out.push(s)
  }
  if (Array.isArray(val.backdropUrls)) {
    for (const u of val.backdropUrls) push(u)
  }
  if (out.length === 0) {
    push(val.backdropUrl || val.posterUrl)
  }
  return out
})

// 双层交叉淡入淡出背景槽位（每 15 秒后台预加载下一张后平滑切换，零闪烁）
const backdropSlots = ref<[string, string]>(['', ''])
const activeBackdropSlot = ref<0 | 1>(0)
let backdropIndex = 0
let backdropTimer: ReturnType<typeof setInterval> | null = null
let backdropSwitchSeq = 0

function stopBackdropCarousel() {
  if (backdropTimer) {
    clearInterval(backdropTimer)
    backdropTimer = null
  }
  backdropSwitchSeq++
}

function advanceBackdrop() {
  const list = backdropList.value
  if (list.length <= 1) return
  const nextIdx = (backdropIndex + 1) % list.length
  const nextSrc = list[nextIdx]
  if (!nextSrc || nextSrc === backdropSlots.value[activeBackdropSlot.value]) return

  const seq = ++backdropSwitchSeq
  const preloader = new Image()
  preloader.onload = () => {
    if (seq !== backdropSwitchSeq) return
    const nextSlot: 0 | 1 = activeBackdropSlot.value === 0 ? 1 : 0
    const nextSlots: [string, string] = [...backdropSlots.value] as [string, string]
    nextSlots[nextSlot] = nextSrc
    backdropSlots.value = nextSlots
    backdropIndex = nextIdx
    // 下一帧切换活动层触发 CSS opacity 交叉淡入淡出
    requestAnimationFrame(() => {
      if (seq !== backdropSwitchSeq) return
      activeBackdropSlot.value = nextSlot
      applyMonetFromUrl(nextSrc)
    })
  }
  preloader.onerror = () => {
    if (seq !== backdropSwitchSeq) return
    backdropIndex = nextIdx
  }
  preloader.src = nextSrc
}

function startBackdropCarousel() {
  stopBackdropCarousel()
  if (backdropList.value.length <= 1) return
  backdropTimer = setInterval(advanceBackdrop, 15000)
}

watch(
  backdropList,
  (list) => {
    stopBackdropCarousel()
    if (list.length === 0) {
      backdropSlots.value = ['', '']
      activeBackdropSlot.value = 0
      backdropIndex = 0
      return
    }
    const curActiveSrc = backdropSlots.value[activeBackdropSlot.value]
    // 若当前已在展示列表中的某张图（如 previewItem 切到完整 detail），保持当前图无缝衔接并仅启动轮播
    const existingIdx = curActiveSrc ? list.indexOf(curActiveSrc) : -1
    if (existingIdx >= 0) {
      backdropIndex = existingIdx
    } else {
      backdropIndex = 0
      const nextSlots: [string, string] = [...backdropSlots.value] as [string, string]
      nextSlots[activeBackdropSlot.value] = list[0]
      backdropSlots.value = nextSlots
    }
    startBackdropCarousel()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  stopBackdropCarousel()
})

watch(
  item,
  (val) => {
    backdropLowRes.value = Boolean(val && !val.backdropUrl)
    if (val) applyMonetFromUrl(val.backdropUrl || val.posterUrl)
  },
  { immediate: true },
)

function handleDetailBackdropLoad(e: Event, slotIdx: number) {
  if (slotIdx !== activeBackdropSlot.value) return
  const img = e.target as HTMLImageElement | null
  if (!img || !img.naturalWidth || !img.naturalHeight) return
  // 仅竖版海报或极低清缩略图才启用放大模糊，避免预览横图(如 800px)切详情原图时发生 scale 闪烁
  backdropLowRes.value = img.naturalWidth < img.naturalHeight || img.naturalWidth < 480
}
const episodes = computed(() => detail.value?.episodes ?? [])

// 按 (season, episode) 聚合多版本文件，避免同一集在剧集墙重复出现多张卡片
interface EpisodeGroup {
  key: string
  primary: EpisodeItem
  versions: EpisodeItem[]
}

const episodeGroups = computed<EpisodeGroup[]>(() => {
  const map = new Map<string, EpisodeGroup>()
  for (const ep of episodes.value) {
    const key = `${ep.season}:${ep.episode}`
    const existing = map.get(key)
    if (existing) {
      existing.versions.push(ep)
    } else {
      map.set(key, { key, primary: ep, versions: [ep] })
    }
  }
  return Array.from(map.values())
})

interface SeasonOption {
  season: number
  title: string
  count: number
}

// 按季分组：正片各季升序，特别篇（Season 0）排在最后
const seasons = computed<SeasonOption[]>(() => {
  const map = new Map<number, SeasonOption>()
  for (const grp of episodeGroups.value) {
    const s = grp.primary.season
    const existing = map.get(s)
    if (existing) {
      existing.count++
    } else {
      map.set(s, {
        season: s,
        title: grp.primary.seasonTitle || (s === 0 ? '特别篇' : `第 ${s} 季`),
        count: 1,
      })
    }
  }
  return Array.from(map.values()).sort((a, b) => {
    if (a.season === 0) return 1
    if (b.season === 0) return -1
    return a.season - b.season
  })
})

const currentSeasonOption = computed(
  () => seasons.value.find((s) => s.season === activeSeason.value) ?? seasons.value[0] ?? null,
)

const seasonDropdownOptions = computed(() =>
  seasons.value.map((s) => ({
    label: `${s.title}（${s.count} 集）${s.season === activeSeason.value ? ' ✓' : ''}`,
    key: s.season,
  })),
)

const visibleEpisodeGroups = computed(() => {
  if (seasons.value.length <= 1) return episodeGroups.value
  return episodeGroups.value.filter((g) => g.primary.season === activeSeason.value)
})

function getEpisodeProgressPct(ep: EpisodeItem): number {
  if (ep.played) return 100
  if (ep.positionSec <= 5 || ep.durationSec <= 0) return 0
  return Math.min(99, Math.max(1, Math.round((ep.positionSec / ep.durationSec) * 100)))
}

function getEpisodeStatus(ep: EpisodeItem): 'played' | 'watching' | 'unwatched' {
  if (ep.played) return 'played'
  if (ep.positionSec > 5) return 'watching'
  return 'unwatched'
}

function formatEpisodeStatusText(ep: EpisodeItem): string {
  const st = getEpisodeStatus(ep)
  if (st === 'played') return '已看'
  if (st === 'watching') {
    if (ep.durationSec > 0) {
      const pct = getEpisodeProgressPct(ep)
      return `看到 ${formatClock(ep.positionSec)} / ${formatClock(ep.durationSec)} · ${pct}%`
    }
    return `看到 ${formatClock(ep.positionSec)}`
  }
  return '未看'
}

const visiblePlayedCount = computed(
  () => visibleEpisodeGroups.value.filter((g) => g.primary.played).length,
)

const totalPlayedCount = computed(
  () => episodeGroups.value.filter((g) => g.primary.played).length,
)

function handleSelectSeason(seasonNum: number) {
  activeSeason.value = seasonNum
  const firstInSeason = episodeGroups.value.find((g) => g.primary.season === seasonNum)
  if (firstInSeason) {
    selectedEpisodeId.value = firstInSeason.primary.id
  }
}

const selectedEpisode = computed<EpisodeItem | null>(
  () => episodes.value.find((ep) => ep.id === selectedEpisodeId.value) ?? episodes.value[0] ?? null,
)

const selectedGroupVersions = computed<EpisodeItem[]>(() => {
  if (!selectedEpisode.value) return []
  const key = `${selectedEpisode.value.season}:${selectedEpisode.value.episode}`
  return episodeGroups.value.find((g) => g.key === key)?.versions ?? [selectedEpisode.value]
})

const versionDropdownOptions = computed(() =>
  selectedGroupVersions.value.map((ver) => ({
    label: `${ver.versionLabel || ver.extName || '默认版本'}${ver.fileSize ? ' · ' + formatFileSize(ver.fileSize) : ''}${ver.id === selectedEpisode.value?.id ? ' ✓' : ''}`,
    key: ver.id,
  })),
)

const displayEpisodeTotal = computed(() => {
  if (!item.value) return 0
  return Math.max(item.value.totalEpisodes || 0, episodeGroups.value.length)
})

const metaSummary = computed(() => {
  if (!item.value) return ''
  const parts: string[] = []
  if (item.value.premiered) parts.push(formatDateCN(item.value.premiered))
  else if (item.value.year) parts.push(`${item.value.year}年`)
  if (item.value.runtime > 0) parts.push(`${item.value.runtime}分钟`)
  if (item.value.mediaType !== 'movie' && displayEpisodeTotal.value > 0) {
    parts.push(`${displayEpisodeTotal.value}集`)
  }
  return parts.join(' · ')
})

const presetOptions = computed(() =>
  props.presets.map((p) => ({
    label: `${p.name}${p.id === currentPresetId.value ? ' ✓' : ''}`,
    key: p.id,
  })),
)

const currentPresetName = computed(
  () => props.presets.find((p) => p.id === currentPresetId.value)?.name ?? '动漫超分',
)

const plotParagraphs = computed(() =>
  (item.value?.plot || '')
    .split(/\n+/)
    .map((s) => s.trim())
    .filter(Boolean),
)

const selectedResumeSec = computed(() => {
  const ep = selectedEpisode.value
  if (!ep) return 0
  if (ep.positionSec > 5 && !ep.played) return ep.positionSec
  if (detail.value?.lastEpisodeId === ep.id && detail.value.lastPosition > 5 && !ep.played) {
    return detail.value.lastPosition
  }
  return 0
})

const playButtonLabel = computed(() => {
  if (!item.value || !selectedEpisode.value) {
    return loading.value ? '加载中...' : '暂无可播放内容'
  }
  const resume = selectedResumeSec.value
  if (item.value.mediaType === 'movie') {
    return resume > 5 ? `继续播放（${formatClock(resume)}）` : '播放'
  }
  return resume > 5
    ? `继续播放 · 第 ${selectedEpisode.value.episode} 集（${formatClock(resume)}）`
    : `播放 · 第 ${selectedEpisode.value.episode} 集`
})

async function handlePlayEpisode(ep: EpisodeItem) {
  if (!item.value || launching.value) return
  selectedEpisodeId.value = ep.id
  launching.value = true
  try {
    await App.playEpisode(item.value.sourceId, item.value.id, ep.id, currentPresetId.value)
    const fullTitle =
      ep.episodeTitle && ep.episodeTitle !== item.value.title
        ? `${item.value.title} · ${ep.episodeTitle}`
        : item.value.title
    emit('play-started', {
      sourceId: item.value.sourceId,
      itemId: item.value.id,
      episodeId: ep.id,
      title: fullTitle,
      episodes: detail.value?.episodes ?? [],
      presetId: currentPresetId.value,
    })
  } catch (err: any) {
    message.error(err?.message || '启动播放内核失败')
  } finally {
    launching.value = false
  }
}

async function handlePlaySelected() {
  if (!selectedEpisode.value) return
  await handlePlayEpisode(selectedEpisode.value)
}

async function handleToggleFavorite() {
  if (!item.value) return
  try {
    const fav = await App.toggleFavorite(item.value.sourceId, item.value.id)
    item.value.favorite = fav
    emit('favorite-changed')
    message.success(fav ? '已加入收藏' : '已取消收藏')
  } catch (err: any) {
    message.error(err?.message || '切换收藏失败')
  }
}

async function handleToggleItemPlayed() {
  if (!item.value) return
  const next = !item.value.played
  try {
    await App.setPlayed(item.value.sourceId, item.value.id, '', next)
    item.value.played = next
    if (detail.value) {
      for (const ep of detail.value.episodes) {
        ep.played = next
        if (!next) ep.positionSec = 0
      }
    }
    emit('favorite-changed')
    message.success(next ? '已标记为已看' : '已标记为未看')
  } catch (err: any) {
    message.error(err?.message || '更新观看状态失败')
  }
}

async function handleToggleEpisodePlayed(ep: EpisodeItem, played: boolean) {
  if (!item.value) return
  try {
    await App.setPlayed(item.value.sourceId, item.value.id, ep.id, played)
    if (detail.value) {
      for (const e of detail.value.episodes) {
        if (e.season === ep.season && e.episode === ep.episode) {
          e.played = played
          if (!played) e.positionSec = 0
        }
      }
      detail.value.item.played = detail.value.episodes.length > 0 && detail.value.episodes.every((e) => e.played)
    }
    emit('favorite-changed')
    message.success(played ? `第 ${ep.episode} 集已标记为已看` : `第 ${ep.episode} 集已标记为未看`)
  } catch (err: any) {
    message.error(err?.message || '更新单集观看状态失败')
  }
}

const epMenuItems = computed<ContextMenuItem[]>(() => {
  const ep = epMenuTarget.value
  if (!ep) return []
  return [
    {
      key: 'play',
      label: getEpisodeStatus(ep) === 'watching' ? `继续播放（${formatClock(ep.positionSec)}）` : '立即播放此集',
      icon: PlayOutline,
    },
    { key: 'd1', type: 'divider' },
    {
      key: 'toggle-played',
      label: ep.played ? '标记为未看' : '标记为已看',
      icon: ep.played ? CloseCircleOutline : CheckmarkCircleOutline,
      iconColor: ep.played ? undefined : '#818cf8',
    },
    { key: 'd2', type: 'divider' },
    { key: 'copy-title', label: '复制集标题', icon: CopyOutline },
    ...(ep.filePath ? [{ key: 'copy-path', label: '复制文件路径', icon: DocumentTextOutline }] : []),
  ]
})

const epMenuTitle = computed(() => {
  const ep = epMenuTarget.value
  if (!ep) return ''
  return `EP ${ep.episode} · ${ep.episodeTitle}`
})

const epMenuSubtitle = computed(() => {
  const ep = epMenuTarget.value
  return ep ? formatEpisodeStatusText(ep) : ''
})

function openEpisodeMenu(e: MouseEvent, ep: EpisodeItem) {
  epMenuShow.value = false
  epMenuTarget.value = ep
  nextTick(() => {
    epMenuX.value = e.clientX
    epMenuY.value = e.clientY
    epMenuShow.value = true
  })
}

function handleEpisodeMenuSelect(key: string) {
  epMenuShow.value = false
  const ep = epMenuTarget.value
  if (!ep) return
  if (key === 'play') handlePlayEpisode(ep)
  else if (key === 'toggle-played') handleToggleEpisodePlayed(ep, !ep.played)
  else if (key === 'copy-title') handleCopy(ep.episodeTitle, '集标题')
  else if (key === 'copy-path') handleCopy(ep.filePath, '文件路径')
}

async function handleCopy(text: string, label: string) {
  if (!text) return
  const ok = await copyText(text)
  if (ok) {
    message.success(`已复制${label}`)
  } else {
    message.error(`复制${label}失败`)
  }
}

async function openExternal(playerUrl: string) {
  try {
    await App.openExternalURL(playerUrl)
  } catch (err: any) {
    message.error(err?.message || '唤起外部播放器失败')
  }
}
</script>

<template>
  <div ref="detailPageRef" class="detail-page" @scroll.passive="onDetailScroll">
    <!-- 1:1 骨架屏（仅在无预览数据时展示，有首页预热剧照时首帧直接呈现无闪烁） -->
    <div v-if="loading && !item" class="detail-skeleton">
      <div class="sk-hero">
        <div class="sk-left">
          <NSkeleton height="78px" width="220px" :sharp="false" />
          <div class="sk-btns">
            <NSkeleton circle size="medium" />
            <NSkeleton circle size="medium" />
            <NSkeleton circle size="medium" />
          </div>
          <NSkeleton height="46px" width="260px" :sharp="false" />
        </div>
        <div class="sk-right">
          <NSkeleton text :repeat="3" />
        </div>
      </div>
    </div>

    <template v-else-if="item">
      <!-- 全屏固定剧照背景（支持多背景图每 15 秒双层交叉淡入淡出切换） -->
      <div v-if="backdropSlots[0] || backdropSlots[1]" class="cinema-fixed-bg" aria-hidden="true">
        <img
          v-if="backdropSlots[0]"
          class="cinema-backdrop"
          :class="{ 'is-active': activeBackdropSlot === 0, 'is-ambient': backdropLowRes }"
          :src="backdropSlots[0]"
          :alt="item.title"
          @load="handleDetailBackdropLoad($event, 0)"
        />
        <img
          v-if="backdropSlots[1]"
          class="cinema-backdrop"
          :class="{ 'is-active': activeBackdropSlot === 1, 'is-ambient': backdropLowRes }"
          :src="backdropSlots[1]"
          :alt="item.title"
          @load="handleDetailBackdropLoad($event, 1)"
        />
        <div class="cinema-scrim" />
      </div>

      <!-- 上方留白区：首屏清晰呈现固定背景剧照主体 -->
      <div class="cinema-top-spacer" aria-hidden="true" />

      <!-- 随页面一起滚动上升的连续内容幕布：从 Hero 信息区顶部开始渐进毛玻璃模糊 + 暗度渐变，与下方剧集/演职员零接缝 -->
      <div class="cinema-scroll-sheet">
        <div class="sheet-blur-veil" aria-hidden="true" />

        <!-- 底部双栏 Hero 内容区 -->
        <section class="cinema-hero">
          <div class="hero-bottom-grid">
          <!-- 左下栏：居中 ClearLogo + 3 工具按钮 + 全宽主播放按钮 -->
          <div class="hero-left-col">
            <div class="logo-box">
              <img v-if="item.logoUrl" class="clear-logo" :src="item.logoUrl" :alt="item.title" />
              <h1 v-else class="fallback-title">{{ item.title }}</h1>
              <div
                v-if="showOriginalTitle && item.originalTitle && item.originalTitle !== item.title"
                class="detail-original-title"
              >
                {{ item.originalTitle }}
              </div>
            </div>

            <div class="tool-row">
              <button
                type="button"
                class="tool-circle"
                :class="{ active: item.played }"
                :title="item.played ? '标记为未看' : '标记为已看'"
                @click="handleToggleItemPlayed"
              >
                <NIcon :size="18">
                  <CheckmarkCircle v-if="item.played" color="#818cf8" />
                  <CheckmarkCircleOutline v-else />
                </NIcon>
              </button>

              <button
                type="button"
                class="tool-circle"
                :class="{ active: item.favorite }"
                :title="item.favorite ? '取消收藏' : '加入收藏'"
                @click="handleToggleFavorite"
              >
                <NIcon :size="18">
                  <Heart v-if="item.favorite" color="#fb7185" />
                  <HeartOutline v-else />
                </NIcon>
              </button>

              <button
                type="button"
                class="tool-circle"
                :class="{ loading }"
                :disabled="loading"
                :title="loading ? '正在刷新...' : '刷新详情'"
                @click="loadDetail({ preserveState: true })"
              >
                <NIcon :size="18" :class="{ 'spin-icon': loading }"><RefreshOutline /></NIcon>
              </button>

              <NPopover
                v-model:show="showMoreMenu"
                trigger="click"
                placement="bottom-end"
                raw
                :show-arrow="false"
              >
                <template #trigger>
                  <button
                    type="button"
                    class="tool-circle"
                    :class="{ active: showMoreMenu }"
                    title="更多操作"
                  >
                    <NIcon :size="18"><EllipsisHorizontal /></NIcon>
                  </button>
                </template>
                <div class="detail-more-menu" role="menu">
                  <button
                    type="button"
                    class="more-menu-item"
                    :disabled="syncingBangumi"
                    @click="handleMoreActionSelect('sync-bangumi')"
                  >
                    <NIcon :size="15" class="more-menu-icon" :class="{ 'spin-icon': syncingBangumi }">
                      <SyncOutline />
                    </NIcon>
                    <span class="more-menu-label">
                      {{ syncingBangumi ? '正在同步 Bangumi...' : '同步进度到 Bangumi' }}
                    </span>
                  </button>

                  <button
                    v-if="item.sourceType === 'anirss'"
                    type="button"
                    class="more-menu-item"
                    :disabled="refreshingAniRSS"
                    @click="handleMoreActionSelect('refresh-anirss')"
                  >
                    <NIcon :size="15" class="more-menu-icon" :class="{ 'spin-icon': refreshingAniRSS }">
                      <CloudDownloadOutline />
                    </NIcon>
                    <span class="more-menu-label">
                      {{ refreshingAniRSS ? '正在刷新 ANI-RSS...' : '刷新 ANI-RSS 订阅' }}
                    </span>
                  </button>

                  <template
                    v-if="
                      item.sourceType === 'local' ||
                      item.sourceType === 'webdav' ||
                      item.sourceType === 'openlist' ||
                      item.sourceType === 'smb' ||
                      item.sourceType === 'nfs'
                    "
                  >
                    <button
                      type="button"
                      class="more-menu-item"
                      @click="handleMoreActionSelect('identify-tmdb')"
                    >
                      <NIcon :size="15" class="more-menu-icon"><SearchOutline /></NIcon>
                      <span class="more-menu-label">手动重新识别</span>
                      <span class="more-menu-meta">TMDB</span>
                    </button>

                    <button
                      v-if="item.mediaType === 'series'"
                      type="button"
                      class="more-menu-item"
                      @click="handleMoreActionSelect('episode-group')"
                    >
                      <NIcon :size="15" class="more-menu-icon"><LayersOutline /></NIcon>
                      <span class="more-menu-label">维护剧集组</span>
                      <span
                        v-if="item.episodeGroupId"
                        class="more-menu-meta is-accent"
                        :title="`当前剧集组：${item.episodeGroupId}`"
                      >
                        已绑定
                      </span>
                      <span v-else-if="item.tmdbId" class="more-menu-meta">默认</span>
                    </button>

                    <button
                      type="button"
                      class="more-menu-item"
                      @click="handleMoreActionSelect('toggle-lock')"
                    >
                      <NIcon
                        :size="15"
                        class="more-menu-icon"
                        :color="item.metadataLocked ? '#fbbf24' : undefined"
                      >
                        <LockClosed v-if="item.metadataLocked" />
                        <LockOpenOutline v-else />
                      </NIcon>
                      <span class="more-menu-label">
                        {{ item.metadataLocked ? '解除元数据锁定' : '锁定元数据' }}
                      </span>
                    </button>

                    <button
                      v-if="item.sourceType === 'local'"
                      type="button"
                      class="more-menu-item is-danger"
                      @click="handleMoreActionSelect('delete-local-meta')"
                    >
                      <NIcon :size="15" class="more-menu-icon"><TrashOutline /></NIcon>
                      <span class="more-menu-label">清除本地元数据...</span>
                    </button>
                  </template>

                  <div class="more-menu-divider" />

                  <button
                    type="button"
                    class="more-menu-item"
                    @click="handleMoreActionSelect('tmdb')"
                  >
                    <NIcon :size="15" class="more-menu-icon"><OpenOutline /></NIcon>
                    <span class="more-menu-label">前往 TMDB</span>
                    <span v-if="item.tmdbId" class="more-menu-meta">#{{ item.tmdbId }}</span>
                  </button>

                  <button
                    type="button"
                    class="more-menu-item"
                    @click="handleMoreActionSelect('bangumi')"
                  >
                    <NIcon :size="15" class="more-menu-icon"><GlobeOutline /></NIcon>
                    <span class="more-menu-label">前往 Bangumi</span>
                  </button>
                </div>
              </NPopover>
            </div>

            <button
              type="button"
              class="primary-play-btn"
              :disabled="!selectedEpisode || launching"
              @click="handlePlaySelected"
            >
              <NIcon :size="18"><Play /></NIcon>
              <span>{{ playButtonLabel }}</span>
            </button>

            <!-- 多版本快捷切换胶囊（定制毛玻璃浮层） -->
            <NPopover
              v-if="selectedGroupVersions.length > 1 && selectedEpisode"
              v-model:show="showVersionMenu"
              trigger="click"
              placement="bottom"
              raw
              :show-arrow="false"
            >
              <template #trigger>
                <button
                  type="button"
                  class="hero-version-pill"
                  :class="{ open: showVersionMenu }"
                >
                  <span class="hero-version-text">
                    版本：{{ selectedEpisode.versionLabel || selectedEpisode.extName || '默认版本' }}
                  </span>
                  <NIcon :size="13" class="hero-version-chevron"><ChevronDownOutline /></NIcon>
                </button>
              </template>
              <div class="detail-more-menu version-glass-menu" role="menu">
                <div class="version-menu-head">切换视频版本（{{ selectedGroupVersions.length }}）</div>
                <button
                  v-for="ver in selectedGroupVersions"
                  :key="ver.id"
                  type="button"
                  class="more-menu-item"
                  :class="{ 'is-selected': ver.id === selectedEpisode.id }"
                  @click="selectedEpisodeId = ver.id; showVersionMenu = false"
                >
                  <NIcon
                    :size="14"
                    class="more-menu-icon"
                    :color="ver.id === selectedEpisode.id ? '#818cf8' : 'transparent'"
                  >
                    <CheckmarkOutline />
                  </NIcon>
                  <span class="more-menu-label" :title="ver.fileName || ver.versionLabel">
                    {{ ver.versionLabel || ver.extName || '默认版本' }}
                  </span>
                  <span v-if="ver.fileSize" class="more-menu-meta">{{ formatFileSize(ver.fileSize) }}</span>
                </button>
              </div>
            </NPopover>
          </div>

          <!-- 右下栏：季标/类型 + 「标题」简介（点击弹窗）+ 评分与元信息 -->
          <div class="hero-right-col">
            <div class="genre-line">
              <span v-if="selectedEpisode?.seasonTitle" class="season-pill">
                {{ selectedEpisode.seasonTitle }}
              </span>
              <span
                v-if="
                  (item.sourceType === 'local' ||
                    item.sourceType === 'webdav' ||
                    item.sourceType === 'openlist' ||
                    item.sourceType === 'smb' ||
                    item.sourceType === 'nfs') &&
                  item.metadataLocked
                "
                class="locked-meta-pill"
                title="已锁定元数据，自动扫描不会覆盖此作品"
              >
                <NIcon :size="11"><LockClosed /></NIcon>
                已锁定
              </span>
              <span v-if="item.collection" class="collection-pill" :title="`所属系列：${item.collection}`">
                系列 · {{ item.collection }}
              </span>
              <span v-if="item.genres.length" class="genre-text">
                {{ item.genres.join(' · ') }}
              </span>
            </div>

            <p class="plot-preview" title="点击查看完整剧情简介" @click="showPlotModal = true">
              <span class="plot-title-prefix">「{{ item.title }}」</span>
              {{ item.plot || '暂无剧情简介' }}
            </p>

            <div class="rating-meta-line">
              <span v-if="item.rating > 0" class="score-chip">
                <NIcon :size="14" color="#fbbf24"><Star /></NIcon>
                {{ item.rating.toFixed(1) }}
              </span>
              <span v-if="metaSummary" class="meta-text">{{ metaSummary }}</span>
            </div>
          </div>
        </div>
      </section>

      <!-- 剧集墙区域（电影页面不显示剧集列表，仅保留下方媒体信息与演职员） -->
      <section ref="episodesSectionRef" class="episodes-section">
        <template v-if="item.mediaType !== 'movie'">
          <div class="episodes-head">
            <div class="episodes-head-left">
              <NDropdown
                v-if="seasons.length > 1"
                trigger="click"
                placement="bottom-start"
                :options="seasonDropdownOptions"
                @select="(key: number) => handleSelectSeason(key)"
              >
                <button type="button" class="season-dropdown-btn">
                  <span>{{ currentSeasonOption?.title }}</span>
                  <NIcon :size="13"><ChevronDownOutline /></NIcon>
                </button>
              </NDropdown>
              <span v-else-if="seasons.length === 1" class="season-dropdown-btn static">
                <span>{{ currentSeasonOption?.title || '第 1 季' }}</span>
              </span>
              <span class="ep-total-text">
                {{
                  loading && episodeGroups.length === 0
                    ? '正在加载剧集...'
                    : seasons.length > 1
                      ? `本季已看 ${visiblePlayedCount} / ${visibleEpisodeGroups.length} 集 · 总计 ${totalPlayedCount} / ${episodeGroups.length} 集`
                      : `已看 ${totalPlayedCount} / ${episodeGroups.length} 集`
                }}
              </span>
            </div>
            <div class="ep-toolbar-actions">
              <NPopover trigger="click" placement="bottom-end" :show-arrow="false">
                <template #trigger>
                  <button
                    type="button"
                    class="ep-fields-btn"
                    title="自定义剧集卡片显示项"
                  >
                    <NIcon :size="15"><OptionsOutline /></NIcon>
                  </button>
                </template>
                <div class="ep-fields-popover">
                  <div class="ep-fields-title">卡片显示项</div>
                  <label class="ep-fields-row">
                    <span>简介</span>
                    <NSwitch v-model:value="epCardFields.showOverview" size="small" />
                  </label>
                  <label class="ep-fields-row">
                    <span>状态标签（未看/已看）</span>
                    <NSwitch v-model:value="epCardFields.showStatusPill" size="small" />
                  </label>
                  <label class="ep-fields-row">
                    <span>播出日期</span>
                    <NSwitch v-model:value="epCardFields.showAired" size="small" />
                  </label>
                  <label class="ep-fields-row">
                    <span>文件名</span>
                    <NSwitch v-model:value="epCardFields.showFileName" size="small" />
                  </label>
                  <label class="ep-fields-row">
                    <span>视频体积</span>
                    <NSwitch v-model:value="epCardFields.showFileSize" size="small" />
                  </label>
                </div>
              </NPopover>
              <div class="view-toggle">
                <button
                  type="button"
                  class="toggle-btn"
                  :class="{ active: viewMode === 'row' }"
                  title="横向滚动"
                  @click="viewMode = 'row'"
                >
                  <NIcon :size="15"><ListOutline /></NIcon>
                </button>
                <button
                  type="button"
                  class="toggle-btn"
                  :class="{ active: viewMode === 'grid' }"
                  title="网格平铺"
                  @click="viewMode = 'grid'"
                >
                  <NIcon :size="15"><GridOutline /></NIcon>
                </button>
              </div>
            </div>
          </div>

          <div v-if="loading && visibleEpisodeGroups.length === 0" class="ep-skeleton-row" aria-hidden="true">
            <div v-for="n in 5" :key="n" class="ep-skeleton-card">
              <div class="ep-skeleton-thumb" />
              <div class="ep-skeleton-body">
                <div class="ep-skeleton-line lg" />
                <div class="ep-skeleton-line sm" />
              </div>
            </div>
          </div>

          <component
            v-else
            :is="viewMode === 'row' ? HorizontalShelf : 'div'"
            :item-count="visibleEpisodeGroups.length"
            :class="viewMode === 'grid' ? ['episodes-list', 'grid'] : undefined"
          >
            <article
              v-for="grp in visibleEpisodeGroups"
              :key="grp.key"
              class="ep-card"
              :class="{
                selected: grp.versions.some((v) => v.id === selectedEpisode?.id),
                'is-played': grp.primary.played,
                'is-watching': getEpisodeStatus(grp.primary) === 'watching',
              }"
              @click="selectedEpisodeId = grp.primary.id"
              @dblclick="handlePlayEpisode(grp.primary)"
              @contextmenu.prevent="openEpisodeMenu($event, grp.primary)"
            >
              <div class="ep-thumb">
                <img
                  v-if="grp.primary.thumbUrl || item.backdropUrl || item.posterUrl"
                  :src="grp.primary.thumbUrl || item.backdropUrl || item.posterUrl"
                  :alt="grp.primary.episodeTitle"
                  loading="lazy"
                />
                <button
                  type="button"
                  class="ep-played-toggle"
                  :class="getEpisodeStatus(grp.primary)"
                  :title="grp.primary.played ? '已看（点击标记为未看）' : '点击标记为已看'"
                  @click.stop="handleToggleEpisodePlayed(grp.primary, !grp.primary.played)"
                >
                  <NIcon v-if="grp.primary.played" :size="11"><CheckmarkOutline /></NIcon>
                  <span v-else-if="getEpisodeStatus(grp.primary) === 'watching'">
                    {{ getEpisodeProgressPct(grp.primary) > 0 ? `${getEpisodeProgressPct(grp.primary)}%` : formatClock(grp.primary.positionSec) }}
                  </span>
                  <span v-else class="ep-unwatched-dot" />
                </button>
                <span class="ep-num-tag">EP {{ grp.primary.episode }}</span>
                <span v-if="grp.versions.length > 1" class="ep-sub-tag">
                  {{ grp.versions.length }} 版本
                </span>
                <span v-else-if="grp.primary.subtitles.length" class="ep-sub-tag">
                  {{ grp.primary.subtitles.length }} 字幕
                </span>
                <div
                  v-if="getEpisodeStatus(grp.primary) === 'watching' && grp.primary.durationSec > 0"
                  class="ep-progress-track"
                >
                  <div
                    class="ep-progress-fill"
                    :style="{ width: `${getEpisodeProgressPct(grp.primary)}%` }"
                  />
                </div>
              </div>
              <div class="ep-body">
                <div class="ep-title" :title="grp.primary.episodeTitle">{{ grp.primary.episodeTitle }}</div>
                <p
                  v-if="epCardFields.showOverview && grp.primary.overview"
                  class="ep-overview"
                  :title="grp.primary.overview"
                >
                  {{ grp.primary.overview }}
                </p>
                <div v-if="epCardFields.showStatusPill" class="ep-status-row">
                  <span class="ep-status-pill" :class="getEpisodeStatus(grp.primary)">
                    {{ formatEpisodeStatusText(grp.primary) }}
                  </span>
                </div>
                <div
                  v-if="epCardFields.showFileName && grp.primary.versionLabel"
                  class="ep-filename"
                  :title="grp.primary.versionLabel"
                >
                  {{ grp.primary.versionLabel }}
                </div>
                <div
                  v-if="(epCardFields.showAired && grp.primary.aired) || (epCardFields.showFileSize && grp.primary.fileSize)"
                  class="ep-date-size-row"
                >
                  <span v-if="epCardFields.showAired && grp.primary.aired" class="ep-aired">
                    {{ grp.primary.aired }}
                  </span>
                  <span v-if="epCardFields.showFileSize && grp.primary.fileSize" class="ep-size">
                    {{ formatFileSize(grp.primary.fileSize) }}
                  </span>
                </div>
              </div>
            </article>
          </component>
        </template>

        <!-- 演职员 / 声优表 -->
        <div v-if="item.actors && item.actors.length > 0" class="actors-section">
          <HorizontalShelf :item-count="item.actors.length">
            <div
              v-for="actor in item.actors"
              :key="actor.name"
              class="actor-card"
              @click="emit('filter-actor', actor.name)"
            >
              <div class="actor-avatar">
                <img v-if="actor.thumb" :src="actor.thumb" :alt="actor.name" loading="lazy" />
                <span v-else>{{ actor.name.slice(0, 1) }}</span>
              </div>
              <div class="actor-name" :title="actor.name">{{ actor.name }}</div>
              <div v-if="actor.role" class="actor-role" :title="actor.role">{{ actor.role }}</div>
            </div>
          </HorizontalShelf>
        </div>

        <!-- 所属系列 / 合集作品 -->
        <div
          v-if="relatedMedia && relatedMedia.collectionItems.length > 0"
          class="related-section"
        >
          <div class="related-head">
            <span class="related-title">所属系列 · {{ relatedMedia.collectionName }}</span>
            <span class="related-count">{{ relatedMedia.collectionItems.length }} 部相关</span>
          </div>
          <HorizontalShelf :item-count="relatedMedia.collectionItems.length">
            <article
              v-for="rel in relatedMedia.collectionItems"
              :key="'col:' + rel.sourceId + ':' + rel.id"
              class="related-card"
              @click="emit('open-detail', rel.sourceId, rel.id)"
            >
              <div class="related-poster">
                <img v-if="rel.posterUrl" :src="rel.posterUrl" :alt="rel.title" loading="lazy" />
                <div v-else class="related-poster-empty">{{ rel.title.slice(0, 2) }}</div>
                <span v-if="rel.rating > 0" class="related-rating">★ {{ rel.rating.toFixed(1) }}</span>
              </div>
              <div class="related-card-title" :title="rel.title">{{ rel.title }}</div>
              <div v-if="rel.year" class="related-card-year">{{ rel.year }}</div>
            </article>
          </HorizontalShelf>
        </div>

        <!-- 相关与推荐作品 -->
        <div
          v-if="relatedMedia && relatedMedia.similarItems.length > 0"
          class="related-section"
        >
          <div class="related-head">
            <span class="related-title">相关与推荐</span>
            <span class="related-count">{{ relatedMedia.similarItems.length }} 部</span>
          </div>
          <HorizontalShelf :item-count="relatedMedia.similarItems.length">
            <article
              v-for="rel in relatedMedia.similarItems"
              :key="'sim:' + rel.sourceId + ':' + rel.id"
              class="related-card"
              @click="emit('open-detail', rel.sourceId, rel.id)"
            >
              <div class="related-poster">
                <img v-if="rel.posterUrl" :src="rel.posterUrl" :alt="rel.title" loading="lazy" />
                <div v-else class="related-poster-empty">{{ rel.title.slice(0, 2) }}</div>
                <span v-if="rel.rating > 0" class="related-rating">★ {{ rel.rating.toFixed(1) }}</span>
              </div>
              <div class="related-card-title" :title="rel.title">{{ rel.title }}</div>
              <div v-if="rel.year" class="related-card-year">{{ rel.year }}</div>
            </article>
          </HorizontalShelf>
        </div>

        <!-- 媒体信息折叠开关（位于页面最底部，默认折叠，居中展示） -->
        <div v-if="selectedEpisode" class="media-info-wrap">
          <div class="media-info-toggle-row">
            <button
              type="button"
              class="media-info-toggle"
              :class="{ expanded: mediaInfoExpanded }"
              @click="mediaInfoExpanded = !mediaInfoExpanded"
            >
              <NIcon class="media-toggle-icon" :size="18"><ChevronDownCircleOutline /></NIcon>
              <span>{{ mediaInfoExpanded ? '收起媒体信息' : '展开媒体信息' }}</span>
            </button>
          </div>

          <!-- 展开后的暗色毛玻璃「媒体信息」规格卡 + 多版本切换 + 外部播放器栏 -->
          <div v-if="mediaInfoExpanded" class="media-info-card">
            <div class="media-info-head">
              <div class="media-info-title">
                {{
                  item.mediaType === 'movie'
                    ? `媒体信息 · ${item.title}`
                    : `媒体信息 · 第 ${selectedEpisode.episode} 集（${selectedEpisode.episodeTitle}）`
                }}
              </div>
              <div class="media-info-actions">
                <button
                  type="button"
                  class="ghost-btn"
                  @click="handleCopy(selectedEpisode.filePath, '本地路径')"
                >
                  <NIcon :size="13"><CopyOutline /></NIcon>
                  <span>复制路径</span>
                </button>
                <button
                  type="button"
                  class="ghost-btn"
                  @click="handleCopy(selectedEpisode.streamUrl, '播放链接')"
                >
                  <NIcon :size="13"><CopyOutline /></NIcon>
                  <span>复制直链</span>
                </button>
              </div>
            </div>

            <div v-if="selectedEpisode.filePath" class="media-info-path selectable-text">
              {{ selectedEpisode.filePath }}
            </div>

            <!-- 多版本切换条（同集存在多个视频文件时展示） -->
            <div v-if="selectedGroupVersions.length > 1" class="version-bar">
              <span class="external-label">版本切换</span>
              <button
                v-for="ver in selectedGroupVersions"
                :key="ver.id"
                type="button"
                class="ext-pill"
                :class="{ active: ver.id === selectedEpisode.id }"
                @click="selectedEpisodeId = ver.id"
              >
                {{ ver.versionLabel || ver.extName }} · {{ formatFileSize(ver.fileSize) }}
              </button>
            </div>

            <div class="media-info-tags">
              <span v-if="selectedEpisode.versionLabel" class="mi-chip accent">
                {{ selectedEpisode.versionLabel }}
              </span>
              <span v-if="selectedEpisode.extName" class="mi-chip">
                <span class="mi-k">容器</span>
                <span class="mi-v">{{ selectedEpisode.extName }}</span>
              </span>
              <span v-if="selectedEpisode.fileSize" class="mi-chip">
                <span class="mi-k">大小</span>
                <span class="mi-v">{{ formatFileSize(selectedEpisode.fileSize) }}</span>
              </span>
              <span v-if="selectedEpisode.runtime" class="mi-chip">
                <span class="mi-k">时长</span>
                <span class="mi-v">{{ selectedEpisode.runtime }}</span>
              </span>
              <span v-if="selectedEpisode.danmakuPath" class="mi-chip ok">
                <span class="mi-v">已匹配本地 XML 弹幕</span>
              </span>
              <span
                v-for="(sub, idx) in selectedEpisode.subtitles"
                :key="`${sub.filePath || sub.url || sub.title}-${idx}`"
                class="mi-chip"
                :class="{ sub: !!(sub.filePath || sub.url) }"
              >
                <span class="mi-k">{{ sub.filePath || sub.url ? '外挂字幕' : '内封字幕' }}</span>
                <span class="mi-v">{{ formatSubtitleChip(sub) }}</span>
              </span>
            </div>

            <div class="external-bar">
              <span class="external-label">外部播放器</span>
              <button
                v-for="p in EXTERNAL_PLAYERS"
                :key="p.id"
                type="button"
                class="ext-pill"
                @click="openExternal(p.buildUrl(selectedEpisode.streamUrl, selectedEpisode.episodeTitle))"
              >
                {{ p.name }}
              </button>
            </div>
          </div>
        </div>
      </section>
      </div>

      <!-- 剧情简介弹窗 -->
      <NModal v-model:show="showPlotModal" preset="card" :title="item.title" style="width: min(620px, 90vw)">
        <div class="plot-modal-body">
          <img
            v-if="item.posterUrl"
            class="plot-modal-poster"
            :src="item.posterUrl"
            :alt="item.title"
          />
          <div class="plot-modal-text selectable-text">
            <p v-for="(para, idx) in plotParagraphs" :key="idx">{{ para }}</p>
            <p v-if="plotParagraphs.length === 0">暂无剧情简介</p>
          </div>
        </div>
      </NModal>

      <!-- 手动重新识别（TMDB）弹窗（无动画居中毛玻璃风格） -->
      <div
        v-if="showIdentifyModal"
        class="identify-modal-mask"
        @mousedown.self="showIdentifyModal = false"
      >
        <div class="identify-modal-card" role="dialog" aria-modal="true">
          <div class="identify-modal-head">
            <div>
              <h3 class="identify-modal-title">手动重新识别（TMDB）</h3>
              <p class="identify-modal-sub">支持输入片名搜索，或直接输入纯数字 TMDB ID 精准匹配；识别后自动锁定元数据</p>
            </div>
            <button type="button" class="identify-close-btn" @click="showIdentifyModal = false">×</button>
          </div>

          <div class="identify-search-bar">
            <div class="identify-type-seg">
              <button
                type="button"
                class="identify-seg-btn"
                :class="{ active: identifyType === 'series' }"
                @click="identifyType = 'series'"
              >
                剧集
              </button>
              <button
                type="button"
                class="identify-seg-btn"
                :class="{ active: identifyType === 'movie' }"
                @click="identifyType = 'movie'"
              >
                电影
              </button>
            </div>
            <input
              v-model="identifyQuery"
              type="text"
              class="identify-input"
              placeholder="输入片名或 TMDB ID（如 19995）"
              @keyup.enter="handleSearchIdentify"
            />
            <input
              v-model="identifyYear"
              type="text"
              class="identify-input year"
              placeholder="年份"
              @keyup.enter="handleSearchIdentify"
            />
            <button
              type="button"
              class="identify-submit-btn"
              :disabled="identifySearching || identifyApplying"
              @click="handleSearchIdentify"
            >
              {{ identifySearching ? '搜索中...' : /^\d{2,9}$/.test(identifyQuery.trim()) ? '按 ID 应用' : '搜索' }}
            </button>
          </div>

          <label class="identify-nfo-opt">
            <input v-model="identifyWriteNFO" type="checkbox" />
            <span>同时在本地作品目录写入 movie.nfo / tvshow.nfo</span>
          </label>

          <div v-if="pickedCandidate && episodeGroupOptions.length > 0" class="identify-group-step">
            <div class="identify-group-banner">
              <div>
                <div class="identify-group-title">已选择：{{ pickedCandidate.title }}（TMDB {{ pickedCandidate.tmdbId }}）</div>
                <div class="identify-group-sub">该剧集包含多个 TMDB 剧集组，请选择与你本地目录分季一致的顺序</div>
              </div>
              <button
                type="button"
                class="identify-back-link"
                @click="pickedCandidate = null; episodeGroupOptions = []"
              >
                返回重选
              </button>
            </div>

            <div class="identify-results">
              <button
                type="button"
                class="identify-item"
                :class="{ selected: selectedEpisodeGroupId === '' }"
                @click="selectedEpisodeGroupId = ''"
              >
                <div class="identify-meta">
                  <div class="identify-item-title">
                    <span>默认播出季（Aired Order）</span>
                    <span class="identify-id-tag">默认</span>
                  </div>
                  <div class="identify-overview">按 TMDB 默认 TV 首播季号与集号匹配</div>
                </div>
              </button>

              <button
                v-for="grp in episodeGroupOptions"
                :key="grp.id"
                type="button"
                class="identify-item"
                :class="{ selected: selectedEpisodeGroupId === grp.id }"
                @click="selectedEpisodeGroupId = grp.id"
              >
                <div class="identify-meta">
                  <div class="identify-item-title">
                    <span>{{ grp.name }}</span>
                    <span class="identify-year-tag">{{ grp.typeLabel }}</span>
                    <span class="identify-id-tag">{{ grp.groupCount }} 组 · {{ grp.episodeCount }} 集</span>
                  </div>
                  <div class="identify-overview">{{ grp.description || '按该剧集组分季与组内顺序回填单集元数据' }}</div>
                </div>
              </button>
            </div>

            <div class="identify-group-actions">
              <button
                type="button"
                class="identify-submit-btn"
                :disabled="identifyApplying"
                @click="handleApplyIdentify(pickedCandidate.tmdbId, pickedCandidate.mediaType, selectedEpisodeGroupId)"
              >
                {{ identifyApplying ? '正在应用...' : '确认应用该剧集组' }}
              </button>
            </div>
          </div>

          <div v-else class="identify-results">
            <div v-if="identifySearching || episodeGroupsLoading" class="identify-empty">
              {{ episodeGroupsLoading ? '正在检查可用剧集组...' : '正在查询 TMDB...' }}
            </div>
            <div v-else-if="identifyResults.length === 0" class="identify-empty">暂无候选结果，请输入片名或 TMDB ID 后点击搜索</div>
            <button
              v-for="cand in identifyResults"
              :key="cand.mediaType + ':' + cand.tmdbId"
              type="button"
              class="identify-item"
              :disabled="identifyApplying"
              @click="handlePickCandidate(cand)"
            >
              <img v-if="cand.posterUrl" :src="cand.posterUrl" :alt="cand.title" class="identify-poster" />
              <div v-else class="identify-poster placeholder">无图</div>
              <div class="identify-meta">
                <div class="identify-item-title">
                  <span>{{ cand.title }}</span>
                  <span v-if="cand.year" class="identify-year-tag">{{ cand.year }}</span>
                  <span class="identify-id-tag">TMDB {{ cand.tmdbId }}</span>
                </div>
                <div v-if="cand.originalTitle && cand.originalTitle !== cand.title" class="identify-orig">
                  {{ cand.originalTitle }}
                </div>
                <div class="identify-overview">{{ cand.overview || '暂无简介' }}</div>
              </div>
            </button>
          </div>
        </div>
      </div>

      <!-- 维护剧集组弹窗（仅本地剧集） -->
      <div
        v-if="showEpisodeGroupModal && item"
        class="identify-modal-mask"
        @click.self="!egApplying && (showEpisodeGroupModal = false)"
      >
        <div class="identify-modal-card">
          <div class="identify-modal-head">
            <div>
              <h3 class="identify-modal-title">维护剧集组</h3>
              <p class="identify-modal-sub">
                {{ item.title }}（TMDB #{{ item.tmdbId }}）· 绑定后写入 &lt;tmdbegid&gt;，强制重刮不会覆盖
              </p>
            </div>
            <button
              type="button"
              class="identify-close-btn"
              :disabled="egApplying"
              @click="showEpisodeGroupModal = false"
            >
              ×
            </button>
          </div>

          <div class="eg-custom-row">
            <input
              v-model="egSelectedId"
              type="text"
              class="identify-input"
              placeholder="可选：直接粘贴 TMDB 剧集组 ID（留空表示恢复默认播出季）"
              :disabled="egApplying"
            />
            <button
              v-if="egSelectedId.trim()"
              type="button"
              class="eg-clear-btn"
              :disabled="egApplying"
              @click="egSelectedId = ''"
            >
              清空
            </button>
          </div>

          <label class="identify-nfo-opt">
            <input v-model="egWriteNFO" type="checkbox" :disabled="egApplying" />
            <span>同步写入本地 .nfo（更新 tvshow.nfo 的 &lt;tmdbegid&gt;、season.nfo 与单集 .nfo）</span>
          </label>

          <div class="identify-results">
            <div v-if="egLoading" class="identify-empty">正在从 TMDB 获取可用剧集组...</div>
            <template v-else>
              <button
                type="button"
                class="identify-item"
                :class="{ selected: egSelectedId.trim() === '' }"
                :disabled="egApplying"
                @click="egSelectedId = ''"
              >
                <div class="identify-meta">
                  <div class="identify-item-title">
                    <span>默认播出季（Aired Order）</span>
                    <span class="identify-id-tag">默认</span>
                    <span v-if="!item.episodeGroupId" class="identify-year-tag">当前</span>
                  </div>
                  <div class="identify-overview">按 TMDB 默认 TV 首播季号与集号匹配</div>
                </div>
              </button>

              <button
                v-for="grp in egOptions"
                :key="grp.id"
                type="button"
                class="identify-item"
                :class="{ selected: egSelectedId.trim() === grp.id }"
                :disabled="egApplying"
                @click="egSelectedId = grp.id"
              >
                <div class="identify-meta">
                  <div class="identify-item-title">
                    <span>{{ grp.name }}</span>
                    <span class="identify-year-tag">{{ grp.typeLabel }}</span>
                    <span class="identify-id-tag">{{ grp.groupCount }} 组 · {{ grp.episodeCount }} 集</span>
                    <span v-if="item.episodeGroupId === grp.id" class="identify-year-tag">当前</span>
                  </div>
                  <div class="identify-overview">
                    {{ grp.description || '按该剧集组分季与组内顺序回填单集元数据' }}
                  </div>
                </div>
              </button>

              <div v-if="egOptions.length === 0" class="identify-empty">
                TMDB 暂未收录该剧集的公开剧集组，你也可以在上方手动输入剧集组 ID
              </div>
            </template>
          </div>

          <div class="eg-modal-footer">
            <button
              type="button"
              class="eg-cancel-btn"
              :disabled="egApplying"
              @click="showEpisodeGroupModal = false"
            >
              取消
            </button>
            <button
              type="button"
              class="identify-submit-btn"
              :disabled="egApplying || egLoading"
              @click="handleApplyEpisodeGroup"
            >
              {{ egApplying ? '正在应用...' : '确定' }}
            </button>
          </div>
        </div>
      </div>

      <!-- 清除本地元数据确认弹窗 -->
      <DeleteMetadataModal
        v-model:show="showDeleteMetaModal"
        :title="`清除本地元数据 · ${item?.title || ''}`"
        :submitting="deletingLocalMeta"
        @confirm="handleConfirmDeleteLocalMeta"
      />

      <!-- 单集毛玻璃右键菜单 -->
      <ContextMenu
        v-model:show="epMenuShow"
        :x="epMenuX"
        :y="epMenuY"
        :title="epMenuTitle"
        :subtitle="epMenuSubtitle"
        :items="epMenuItems"
        @select="handleEpisodeMenuSelect"
      />
    </template>
  </div>
</template>

<style scoped>
.detail-page {
  /* 详情单页固定全屏剧照为深色剧场氛围，确保浅色/深色模式下前景文字与卡片均清晰高对比 */
  --ink-primary: #f1f5f9;
  --ink-secondary: #cbd5e1;
  --ink-muted: #94a3b8;
  --bg-surface: rgba(15, 20, 30, 0.56);
  --border-subtle: rgba(255, 255, 255, 0.1);
  --border-strong: rgba(255, 255, 255, 0.2);
  position: relative;
  width: 100%;
  height: 100%;
  overflow-y: auto;
  overflow-x: hidden;
  overscroll-behavior-y: none;
  scrollbar-width: none;
}

.detail-page::-webkit-scrollbar {
  display: none;
  width: 0;
  height: 0;
}

.detail-topbar {
  position: fixed;
  top: 0;
  left: var(--active-sidebar-width);
  right: 0;
  z-index: 35;
  padding: calc(14px + var(--desktop-titlebar-height) * 0.2) 32px 0;
  pointer-events: none;
  transition: left 0.24s cubic-bezier(0.22, 1, 0.36, 1);
}

.back-pill {
  pointer-events: auto;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 7px 15px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.16);
  background: rgba(15, 23, 42, 0.5);
  backdrop-filter: blur(14px);
  color: #f8fafc;
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.18s ease;
}

.back-pill:hover {
  background: rgba(15, 23, 42, 0.72);
}

.detail-skeleton {
  padding: 120px 42px 36px;
}

.sk-hero {
  display: grid;
  grid-template-columns: 280px 1fr;
  gap: 36px;
  align-items: end;
}

.sk-left {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 16px;
}

.sk-btns {
  display: flex;
  gap: 12px;
}

.cinema-fixed-bg {
  position: fixed;
  inset: 0;
  z-index: 0;
  pointer-events: none;
  overflow: hidden;
}

.cinema-top-spacer {
  position: relative;
  z-index: 1;
  height: max(320px, calc(100vh - 260px));
  pointer-events: none;
}

.cinema-scroll-sheet {
  position: relative;
  z-index: 2;
  min-height: 52vh;
}

.sheet-blur-veil {
  position: absolute;
  top: -64px;
  left: 0;
  right: 0;
  bottom: 0;
  z-index: 0;
  pointer-events: none;
  backdrop-filter: blur(18px) saturate(145%);
  -webkit-backdrop-filter: blur(18px) saturate(145%);
  background: linear-gradient(
    180deg,
    rgba(11, 14, 20, 0) 0px,
    rgba(11, 14, 20, 0.18) 120px,
    rgba(11, 14, 20, 0.44) 260px,
    rgba(11, 14, 20, 0.58) 380px,
    rgba(11, 14, 20, 0.64) 100%
  );
  mask-image: linear-gradient(
    180deg,
    transparent 0px,
    rgba(0, 0, 0, 0.35) 100px,
    rgba(0, 0, 0, 0.82) 220px,
    #000 320px,
    #000 100%
  );
  -webkit-mask-image: linear-gradient(
    180deg,
    transparent 0px,
    rgba(0, 0, 0, 0.35) 100px,
    rgba(0, 0, 0, 0.82) 220px,
    #000 320px,
    #000 100%
  );
}

.cinema-hero {
  position: relative;
  z-index: 2;
  padding-top: 28px;
}

.cinema-backdrop {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center 20%;
  opacity: 0;
  transition: opacity 1.2s ease, filter 0.35s ease, transform 0.35s ease;
}

.cinema-backdrop.is-active {
  opacity: 1;
}

.cinema-backdrop.is-ambient {
  filter: blur(36px) saturate(1.22);
  transform: scale(1.14);
}

.cinema-backdrop.is-active.is-ambient {
  opacity: 0.78;
}

.detail-original-title {
  margin-top: 6px;
  font-size: 13px;
  color: var(--ink-secondary);
  opacity: 0.84;
  text-align: center;
  letter-spacing: 0.01em;
}

.cinema-scrim {
  position: absolute;
  inset: 0;
  /* 固定层仅保留顶部顶栏防刺眼微暗，主渐进模糊遮罩由随滚动上升的 sheet-blur-veil 承担 */
  background: linear-gradient(
    180deg,
    rgba(11, 14, 20, 0.22) 0%,
    rgba(11, 14, 20, 0.02) 24%,
    rgba(11, 14, 20, 0.04) 100%
  );
}

.hero-bottom-grid {
  position: relative;
  z-index: 3;
  width: 100%;
  padding: 0 42px 38px;
  display: grid;
  grid-template-columns: 276px minmax(0, 1fr);
  gap: 36px;
  align-items: end;
}

.hero-left-col {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 14px;
}

.logo-box {
  width: 100%;
  display: flex;
  justify-content: center;
  align-items: center;
  min-height: 64px;
}

.clear-logo {
  max-width: 256px;
  max-height: 92px;
  object-fit: contain;
  filter: drop-shadow(0 6px 20px rgba(0, 0, 0, 0.55));
}

.fallback-title {
  margin: 0;
  text-align: center;
  font-size: 24px;
  font-weight: 800;
  color: #ffffff;
  text-shadow: 0 4px 18px rgba(0, 0, 0, 0.55);
}

.tool-row {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 2px;
}

.tool-circle {
  width: 42px;
  height: 42px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.22);
  background: rgba(255, 255, 255, 0.14);
  backdrop-filter: blur(12px);
  color: #ffffff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: all 0.18s ease;
}

.tool-circle:hover {
  background: rgba(255, 255, 255, 0.24);
  transform: translateY(-1px);
}

.tool-circle.loading {
  background: rgba(255, 255, 255, 0.2);
}

.spin-icon {
  animation: detail-spin 0.85s linear infinite;
}

@keyframes detail-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

.primary-play-btn {
  width: 100%;
  height: 46px;
  border-radius: 13px;
  border: none;
  background: #ffffff;
  color: #0f172a;
  font-size: 14.5px;
  font-weight: 700;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  cursor: pointer;
  box-shadow: 0 12px 30px rgba(0, 0, 0, 0.32);
  transition: all 0.18s ease;
}

.primary-play-btn:hover:not(:disabled) {
  transform: translateY(-1px);
  box-shadow: 0 16px 36px rgba(0, 0, 0, 0.4);
}

.primary-play-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.preset-hint {
  font-size: 11.5px;
  color: rgba(226, 232, 240, 0.78);
}

.hero-version-pill {
  width: 100%;
  height: 34px;
  padding: 0 12px;
  border-radius: 10px;
  border: 1px solid rgba(255, 255, 255, 0.2);
  background: rgba(15, 20, 30, 0.46);
  backdrop-filter: blur(12px);
  color: #f1f5f9;
  font-size: 12px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  cursor: pointer;
  transition: background 0.16s ease, border-color 0.16s ease;
}

.hero-version-pill:hover {
  background: rgba(15, 20, 30, 0.68);
  border-color: rgba(255, 255, 255, 0.34);
}

.hero-version-text {
  flex: 1;
  min-width: 0;
  text-align: left;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.hero-right-col {
  color: #f8fafc;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.genre-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  font-size: 13px;
}

.season-pill {
  padding: 2px 9px;
  border-radius: 6px;
  border: 1px solid rgba(255, 255, 255, 0.26);
  background: rgba(15, 23, 42, 0.45);
  font-size: 12px;
  font-weight: 600;
}

.locked-meta-pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: 6px;
  border: 1px solid rgba(251, 191, 36, 0.36);
  background: rgba(251, 191, 36, 0.14);
  color: #fde68a;
  font-size: 11.5px;
  font-weight: 600;
}

.detail-more-menu {
  min-width: 212px;
  padding: 6px;
  border-radius: 14px;
  background: rgba(15, 20, 32, 0.78);
  backdrop-filter: blur(26px) saturate(150%);
  -webkit-backdrop-filter: blur(26px) saturate(150%);
  border: 1px solid rgba(255, 255, 255, 0.14);
  box-shadow: 0 18px 44px rgba(0, 0, 0, 0.52), inset 0 1px 0 rgba(255, 255, 255, 0.08);
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.more-menu-item {
  width: 100%;
  height: 34px;
  padding: 0 10px;
  border: none;
  border-radius: 9px;
  background: transparent;
  color: rgba(241, 245, 249, 0.92);
  font-size: 13px;
  font-weight: 500;
  display: flex;
  align-items: center;
  gap: 9px;
  cursor: pointer;
  text-align: left;
  transition: background 0.14s ease, color 0.14s ease;
}

.more-menu-item:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.11);
  color: #ffffff;
}

.more-menu-item:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.more-menu-icon {
  color: rgba(203, 213, 225, 0.84);
  flex-shrink: 0;
}

.more-menu-item:hover:not(:disabled) .more-menu-icon {
  color: #ffffff;
}

.more-menu-label {
  flex: 1;
  min-width: 0;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.more-menu-meta {
  font-size: 11px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  color: rgba(148, 163, 184, 0.85);
  background: rgba(255, 255, 255, 0.07);
  padding: 1px 6px;
  border-radius: 5px;
  flex-shrink: 0;
}

.more-menu-divider {
  height: 1px;
  margin: 4px 6px;
  background: rgba(255, 255, 255, 0.09);
}

.version-glass-menu {
  min-width: 240px;
  max-width: 320px;
}

.version-menu-head {
  padding: 5px 10px 6px;
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.02em;
  color: rgba(148, 163, 184, 0.85);
}

.more-menu-item.is-selected {
  background: rgba(129, 140, 248, 0.16);
  color: #ffffff;
}

.hero-version-chevron {
  transition: transform 0.18s ease;
}

.hero-version-pill.open .hero-version-chevron {
  transform: rotate(180deg);
}

.genre-text {
  color: rgba(241, 245, 249, 0.9);
}

.plot-preview {
  margin: 0;
  font-size: 14px;
  line-height: 1.72;
  color: rgba(241, 245, 249, 0.92);
  display: -webkit-box;
  -webkit-line-clamp: 3;
  -webkit-box-orient: vertical;
  overflow: hidden;
  cursor: pointer;
}

.plot-title-prefix {
  font-weight: 700;
  color: #ffffff;
}

.rating-meta-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 14px;
  font-size: 13px;
  color: rgba(226, 232, 240, 0.86);
}

.score-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-weight: 700;
  color: #fbbf24;
}

.episodes-section {
  position: relative;
  z-index: 2;
  padding: 18px 42px 52px;
}

.episodes-head {
  position: relative;
  z-index: 2;
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 14px;
}

.episodes-head-left {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
}

.season-dropdown-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 30px;
  padding: 0 12px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.18);
  background: rgba(15, 20, 30, 0.56);
  backdrop-filter: blur(12px);
  color: #f8fafc;
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.16s ease;
}

.season-dropdown-btn:hover {
  background: rgba(15, 20, 30, 0.76);
  border-color: rgba(255, 255, 255, 0.3);
}

.season-dropdown-btn.static {
  cursor: default;
}

.season-dropdown-btn.static:hover {
  background: rgba(15, 20, 30, 0.56);
  border-color: rgba(255, 255, 255, 0.18);
}

.episodes-head h3 {
  margin: 0;
  font-size: 17px;
  font-weight: 700;
}

.ep-total-text {
  font-size: 12.5px;
  color: var(--ink-muted);
}

.ep-toolbar-actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.ep-fields-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  border-radius: 9px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--ink-muted);
  cursor: pointer;
  transition: color 0.15s ease, background-color 0.15s ease, border-color 0.15s ease;
}

.ep-fields-btn:hover {
  color: var(--ink-primary);
  border-color: var(--border-strong, var(--border-subtle));
}

.ep-fields-popover {
  min-width: 196px;
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 2px;
}

.ep-fields-title {
  font-size: 12px;
  font-weight: 600;
  color: var(--ink-primary);
  padding-bottom: 4px;
  border-bottom: 1px solid var(--border-subtle);
}

.ep-fields-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  font-size: 12px;
  color: var(--ink-secondary);
  cursor: pointer;
}

.view-toggle {
  display: inline-flex;
  gap: 4px;
  padding: 3px;
  border-radius: 9px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
}

.toggle-btn {
  width: 28px;
  height: 26px;
  border-radius: 6px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.toggle-btn.active {
  background: var(--accent-soft);
  color: var(--accent);
}

.episodes-list.row {
  display: flex;
  gap: 14px;
  overflow-x: auto;
  padding-top: 8px;
  padding-bottom: 12px;
  margin-top: -8px;
}

.episodes-list.grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
  gap: 16px;
}

.ep-card {
  flex: 0 0 228px;
  border-radius: 13px;
  overflow: hidden;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  cursor: pointer;
  transition: all 0.18s ease;
}

.ep-card:hover {
  border-color: var(--border-strong);
  transform: translateY(-2px);
}

.ep-card.selected {
  border-color: var(--accent);
  box-shadow: 0 0 0 2px var(--accent-soft);
}

.ep-thumb {
  position: relative;
  aspect-ratio: 16 / 9;
  background: rgba(15, 23, 42, 0.5);
  overflow: hidden;
}

.ep-thumb img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.ep-num-tag,
.ep-sub-tag {
  position: absolute;
  bottom: 7px;
  padding: 2px 7px;
  border-radius: 6px;
  font-size: 11px;
  font-weight: 600;
  color: #fff;
  background: rgba(15, 23, 42, 0.72);
  backdrop-filter: blur(8px);
}

.ep-num-tag {
  left: 7px;
}

.ep-sub-tag {
  right: 7px;
  color: #93c5fd;
}

.ep-played-toggle {
  position: absolute;
  top: 7px;
  right: 7px;
  min-width: 22px;
  height: 22px;
  padding: 0 6px;
  border-radius: 999px;
  border: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 10.5px;
  font-weight: 700;
  cursor: pointer;
  transition: transform 0.16s ease, opacity 0.16s ease, background 0.16s ease;
}

.ep-played-toggle:hover {
  transform: scale(1.08);
}

.ep-played-toggle.played {
  width: 22px;
  padding: 0;
  background: rgba(255, 255, 255, 0.94);
  color: #111827;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.35);
}

.ep-played-toggle.watching {
  background: rgba(79, 70, 229, 0.9);
  color: #ffffff;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.35);
}

.ep-played-toggle.unwatched {
  width: 22px;
  padding: 0;
  background: rgba(15, 23, 42, 0.56);
  backdrop-filter: blur(8px);
  border: 1px solid rgba(255, 255, 255, 0.28);
  opacity: 0.72;
}

.ep-card:hover .ep-played-toggle.unwatched {
  opacity: 1;
}

.ep-unwatched-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.82);
}

.ep-card.is-played .ep-thumb img {
  filter: brightness(0.8) saturate(0.84);
  transition: filter 0.2s ease;
}

.ep-card.is-played:hover .ep-thumb img,
.ep-card.is-played.selected .ep-thumb img {
  filter: brightness(1) saturate(1);
}

.ep-progress-track {
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0;
  height: 4px;
  background: rgba(15, 23, 42, 0.65);
}

.ep-progress-fill {
  height: 100%;
  background: var(--accent);
}

.ep-status-row {
  margin-top: 5px;
  display: flex;
  align-items: center;
}

.ep-status-pill {
  display: inline-flex;
  align-items: center;
  padding: 1px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  line-height: 1.5;
}

.ep-status-pill.played {
  background: rgba(255, 255, 255, 0.14);
  color: #e2e8f0;
}

.ep-status-pill.watching {
  background: rgba(129, 140, 248, 0.22);
  color: #c7d2fe;
}

.ep-status-pill.unwatched {
  background: rgba(148, 163, 184, 0.14);
  color: var(--ink-muted);
}

.ep-body {
  padding: 10px 12px 12px;
}

.ep-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ep-overview {
  margin: 5px 0 0;
  font-size: 11.5px;
  line-height: 1.5;
  color: var(--ink-secondary);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.ep-date-size-row {
  margin-top: 6px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 11.5px;
  color: var(--ink-muted);
}

.ep-aired {
  white-space: nowrap;
}

.ep-size {
  margin-left: auto;
  flex-shrink: 0;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

.ep-filename {
  margin-top: 4px;
  font-size: 11px;
  line-height: 1.4;
  color: var(--ink-muted);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  word-break: break-all;
}

.ep-skeleton-row {
  display: flex;
  gap: 14px;
  overflow: hidden;
  padding-bottom: 6px;
}

.ep-skeleton-card {
  flex: 0 0 248px;
  border-radius: 14px;
  overflow: hidden;
  background: rgba(255, 255, 255, 0.05);
  border: 1px solid rgba(255, 255, 255, 0.08);
}

.ep-skeleton-thumb {
  aspect-ratio: 16 / 9;
  background: rgba(255, 255, 255, 0.07);
}

.ep-skeleton-body {
  padding: 12px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.ep-skeleton-line {
  height: 12px;
  border-radius: 6px;
  background: rgba(255, 255, 255, 0.08);
}

.ep-skeleton-line.lg {
  width: 72%;
}

.ep-skeleton-line.sm {
  width: 46%;
}

.media-info-wrap {
  margin-top: 22px;
}

.media-info-toggle-row {
  display: flex;
  justify-content: center;
}

.media-info-toggle {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 6px 2px;
  border: none;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 13.5px;
  font-weight: 500;
  cursor: pointer;
  transition: color 0.18s ease;
}

.media-info-toggle:hover {
  color: var(--ink-primary);
}

.media-toggle-icon {
  opacity: 0.78;
  transition: transform 0.22s ease, opacity 0.18s ease;
}

.media-info-toggle:hover .media-toggle-icon {
  opacity: 1;
}

.media-info-toggle.expanded .media-toggle-icon {
  transform: rotate(180deg);
}

.media-info-card {
  margin-top: 12px;
  padding: 20px 22px;
  border-radius: 16px;
  background: rgba(14, 18, 28, 0.56);
  border: 1px solid rgba(255, 255, 255, 0.12);
  backdrop-filter: blur(24px) saturate(150%);
  -webkit-backdrop-filter: blur(24px) saturate(150%);
  box-shadow: 0 18px 40px rgba(0, 0, 0, 0.28);
}

.media-info-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}

.media-info-title {
  font-size: 14.5px;
  font-weight: 600;
  color: #f8fafc;
  letter-spacing: -0.01em;
}

.media-info-path {
  margin-top: 10px;
  padding: 8px 12px;
  border-radius: 10px;
  background: rgba(0, 0, 0, 0.24);
  border: 1px solid rgba(255, 255, 255, 0.06);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  line-height: 1.5;
  color: rgba(226, 232, 240, 0.72);
  word-break: break-all;
}

.media-info-actions {
  display: flex;
  gap: 8px;
  flex-shrink: 0;
}

.ghost-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 6px 12px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: rgba(255, 255, 255, 0.06);
  color: rgba(241, 245, 249, 0.88);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.16s ease;
}

.ghost-btn:hover {
  color: #ffffff;
  border-color: rgba(255, 255, 255, 0.26);
  background: rgba(255, 255, 255, 0.13);
}

.media-info-tags {
  margin-top: 14px;
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.mi-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 28px;
  padding: 0 11px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.07);
  border: 1px solid rgba(255, 255, 255, 0.1);
  font-size: 12px;
  line-height: 1;
  color: #f1f5f9;
}

.mi-chip .mi-k {
  color: rgba(203, 213, 225, 0.66);
  font-weight: 500;
}

.mi-chip .mi-v {
  color: #f8fafc;
  font-weight: 600;
}

.mi-chip.accent {
  background: color-mix(in srgb, var(--accent) 24%, rgba(255, 255, 255, 0.04));
  border-color: color-mix(in srgb, var(--accent) 44%, rgba(255, 255, 255, 0.1));
  color: #eef2ff;
  font-weight: 600;
}

.mi-chip.ok {
  background: rgba(16, 185, 129, 0.16);
  border-color: rgba(52, 211, 153, 0.28);
}

.mi-chip.ok .mi-v {
  color: #a7f3d0;
}

.mi-chip.sub {
  background: rgba(56, 189, 248, 0.14);
  border-color: rgba(56, 189, 248, 0.26);
}

.mi-chip.sub .mi-k {
  color: rgba(186, 230, 253, 0.78);
}

.mi-chip.sub .mi-v {
  color: #e0f2fe;
}

.external-bar {
  margin-top: 16px;
  padding-top: 14px;
  border-top: 1px solid rgba(255, 255, 255, 0.08);
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.external-label {
  font-size: 12px;
  font-weight: 500;
  color: rgba(203, 213, 225, 0.62);
  margin-right: 2px;
}

.ext-pill {
  padding: 5px 12px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: rgba(255, 255, 255, 0.05);
  color: rgba(241, 245, 249, 0.86);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.16s ease;
}

.ext-pill:hover,
.ext-pill.active {
  color: #ffffff;
  border-color: color-mix(in srgb, var(--accent) 55%, rgba(255, 255, 255, 0.2));
  background: color-mix(in srgb, var(--accent) 26%, rgba(255, 255, 255, 0.06));
}

.version-bar {
  margin-top: 12px;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.actors-section {
  margin-top: 28px;
}

.actors-row {
  display: flex;
  gap: 14px;
  overflow-x: auto;
  padding-top: 8px;
  padding-bottom: 10px;
  margin-top: -8px;
}

.actor-card {
  flex: 0 0 96px;
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  cursor: pointer;
  transition: transform 0.16s ease;
}

.actor-card:hover {
  transform: translateY(-2px);
}

.actor-avatar {
  width: 68px;
  height: 68px;
  border-radius: 999px;
  overflow: hidden;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 20px;
  font-weight: 700;
  color: var(--ink-muted);
}

.actor-avatar img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.actor-name {
  margin-top: 8px;
  width: 100%;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.actor-role {
  margin-top: 2px;
  width: 100%;
  font-size: 11px;
  color: var(--ink-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.plot-modal-body {
  display: flex;
  gap: 18px;
  max-height: 60vh;
}

.plot-modal-poster {
  width: 132px;
  height: 196px;
  border-radius: 10px;
  object-fit: cover;
  flex-shrink: 0;
}

.plot-modal-text {
  overflow-y: auto;
  font-size: 14px;
  line-height: 1.8;
  color: var(--ink-secondary);
}

.plot-modal-text p {
  margin: 0 0 10px;
}

/* 手动重新识别（TMDB）毛玻璃弹窗 */
.more-menu-meta.is-accent {
  color: #a5b4fc;
  background: rgba(129, 140, 248, 0.22);
  border-color: rgba(129, 140, 248, 0.38);
}

.more-menu-item.is-danger {
  color: #fca5a5;
}

.more-menu-item.is-danger:hover {
  background: rgba(239, 68, 68, 0.14);
  color: #fecaca;
}

.eg-custom-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.eg-clear-btn {
  flex-shrink: 0;
  padding: 0 12px;
  height: 36px;
  border-radius: 10px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: rgba(255, 255, 255, 0.06);
  color: #cbd5e1;
  font-size: 12.5px;
  cursor: pointer;
  transition: background 0.16s ease, color 0.16s ease;
}

.eg-clear-btn:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.13);
  color: #ffffff;
}

.eg-modal-footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  padding-top: 4px;
}

.eg-cancel-btn {
  height: 36px;
  padding: 0 16px;
  border-radius: 10px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: rgba(255, 255, 255, 0.06);
  color: #e2e8f0;
  font-size: 13px;
  cursor: pointer;
  transition: background 0.16s ease;
}

.eg-cancel-btn:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.12);
}

.identify-modal-mask {
  position: fixed;
  inset: 0;
  z-index: 2600;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba(6, 10, 18, 0.62);
  backdrop-filter: blur(8px);
}

.identify-modal-card {
  width: min(640px, calc(100vw - 36px));
  max-height: min(78vh, 660px);
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 20px 22px;
  border-radius: 16px;
  background: rgba(18, 23, 35, 0.94);
  border: 1px solid rgba(255, 255, 255, 0.12);
  box-shadow: 0 24px 60px rgba(0, 0, 0, 0.5);
  color: #f1f5f9;
}

.identify-modal-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.identify-modal-title {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
  color: #f8fafc;
}

.identify-modal-sub {
  margin: 4px 0 0;
  font-size: 12px;
  color: #94a3b8;
}

.identify-close-btn {
  width: 28px;
  height: 28px;
  border: none;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.08);
  color: #cbd5e1;
  font-size: 18px;
  line-height: 1;
  cursor: pointer;
}

.identify-close-btn:hover {
  background: rgba(255, 255, 255, 0.16);
  color: #ffffff;
}

.identify-search-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.identify-type-seg {
  display: inline-flex;
  padding: 3px;
  border-radius: 9px;
  background: rgba(255, 255, 255, 0.07);
  border: 1px solid rgba(255, 255, 255, 0.08);
}

.identify-seg-btn {
  height: 28px;
  padding: 0 11px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: #cbd5e1;
  font-size: 12.5px;
  cursor: pointer;
}

.identify-seg-btn.active {
  background: var(--accent);
  color: #ffffff;
  font-weight: 600;
}

.identify-input {
  flex: 1;
  min-width: 160px;
  height: 34px;
  padding: 0 11px;
  border-radius: 9px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: rgba(255, 255, 255, 0.06);
  color: #f8fafc;
  font-size: 13px;
  outline: none;
}

.identify-input:focus {
  border-color: var(--accent);
}

.identify-input.year {
  flex: 0 0 74px;
  min-width: 74px;
}

.identify-submit-btn {
  height: 34px;
  padding: 0 14px;
  border: none;
  border-radius: 9px;
  background: var(--accent);
  color: #ffffff;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
}

.identify-submit-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.identify-nfo-opt {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 12px;
  color: #94a3b8;
  cursor: pointer;
}

.identify-results {
  display: block;
  flex: 1;
  min-height: 160px;
  max-height: 380px;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.identify-empty {
  padding: 36px 12px;
  text-align: center;
  font-size: 13px;
  color: #94a3b8;
}

.identify-item {
  width: 100%;
  box-sizing: border-box;
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 10px;
  border: 1px solid rgba(255, 255, 255, 0.07);
  border-radius: 11px;
  background: rgba(255, 255, 255, 0.04);
  color: #f1f5f9;
  text-align: left;
  cursor: pointer;
}

.identify-item + .identify-item {
  margin-top: 8px;
}

.identify-item:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.09);
  border-color: var(--accent-border);
}

.identify-poster {
  width: 54px;
  height: 80px;
  border-radius: 7px;
  object-fit: cover;
  flex-shrink: 0;
  background: rgba(255, 255, 255, 0.08);
}

.identify-poster.placeholder {
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 11px;
  color: #64748b;
}

.identify-meta {
  flex: 1;
  min-width: 0;
}

.identify-item-title {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 14px;
  font-weight: 600;
  color: #f8fafc;
}

.identify-year-tag,
.identify-id-tag {
  font-size: 11px;
  font-weight: 500;
  padding: 1px 6px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.1);
  color: #cbd5e1;
}

.identify-orig {
  margin-top: 2px;
  font-size: 12px;
  color: #94a3b8;
}

.identify-overview {
  margin-top: 5px;
  font-size: 12px;
  line-height: 1.45;
  color: #cbd5e1;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.identify-item.selected {
  background: color-mix(in srgb, var(--accent) 22%, rgba(255, 255, 255, 0.05));
  border-color: var(--accent);
}

.identify-group-step {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.identify-group-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 12px;
  border-radius: 10px;
  background: rgba(255, 255, 255, 0.05);
  border: 1px solid rgba(255, 255, 255, 0.08);
}

.identify-group-title {
  font-size: 13px;
  font-weight: 600;
  color: #f8fafc;
}

.identify-group-sub {
  margin-top: 2px;
  font-size: 11.5px;
  color: #94a3b8;
}

.identify-back-link {
  border: none;
  background: transparent;
  color: var(--accent);
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  flex-shrink: 0;
}

.identify-group-actions {
  display: flex;
  justify-content: flex-end;
}

/* 所属系列徽章与相关推荐横排海报栏 */
.collection-pill {
  display: inline-flex;
  align-items: center;
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 600;
  background: color-mix(in srgb, var(--accent) 22%, rgba(15, 23, 42, 0.45));
  border: 1px solid color-mix(in srgb, var(--accent) 45%, transparent);
  color: #e2e8f0;
  max-width: 240px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.related-section {
  margin-top: 26px;
}

.related-head {
  display: flex;
  align-items: baseline;
  gap: 10px;
  margin-bottom: 12px;
}

.related-title {
  font-size: 16px;
  font-weight: 700;
  color: rgba(248, 250, 252, 0.94);
  letter-spacing: -0.01em;
}

.related-count {
  font-size: 12px;
  color: rgba(203, 213, 225, 0.68);
}

.related-card {
  width: 142px;
  flex-shrink: 0;
  cursor: pointer;
  transition: transform 0.2s cubic-bezier(0.22, 1, 0.36, 1);
}

.related-card:hover {
  transform: translateY(-4px);
}

.related-poster {
  position: relative;
  width: 142px;
  aspect-ratio: 2 / 3;
  border-radius: 12px;
  overflow: hidden;
  background: rgba(255, 255, 255, 0.08);
  border: 1px solid rgba(255, 255, 255, 0.1);
  box-shadow: 0 10px 26px rgba(0, 0, 0, 0.32);
}

.related-poster img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.related-poster-empty {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 20px;
  font-weight: 700;
  color: rgba(226, 232, 240, 0.6);
}

.related-rating {
  position: absolute;
  left: 7px;
  bottom: 7px;
  padding: 2px 7px;
  border-radius: 999px;
  background: rgba(15, 23, 42, 0.78);
  backdrop-filter: blur(8px);
  color: #fbbf24;
  font-size: 11px;
  font-weight: 700;
}

.related-card-title {
  margin-top: 8px;
  font-size: 13px;
  font-weight: 600;
  color: #f1f5f9;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.related-card-year {
  margin-top: 2px;
  font-size: 11.5px;
  color: rgba(203, 213, 225, 0.68);
}
</style>
