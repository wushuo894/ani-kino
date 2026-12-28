<script setup lang="ts">
import type { DetailNavigationState } from '../utils/detailNavigation'
import { getEpisodeSeasons, groupEpisodeVersions } from '../utils/episodes'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useDocumentVisibility, useIntersectionObserver, useIntervalFn, usePreferredReducedMotion, useStorage } from '@vueuse/core'
import { useCrossSourceGrouping } from '../composables/useCrossSourceGrouping'
import { useCopy } from '../composables/useCopy'
import { NButton, NDropdown, NIcon, NModal, NSkeleton, NSwitch, useMessage } from 'naive-ui'
import AppPopover from '../components/common/AppPopover.vue'
import ClickAwayBackdrop from '../components/common/ClickAwayBackdrop.vue'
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
  ShareSocialOutline,
  Star,
  SwapVerticalOutline,
  SyncOutline,
  TrashOutline,
} from '@vicons/ionicons5'
import BatchDownloadModal from '../components/common/BatchDownloadModal.vue'
import AlternateSourceMenu from '../components/detail/AlternateSourceMenu.vue'
import ContextMenu, { type ContextMenuItem } from '../components/common/ContextMenu.vue'
import DeleteMetadataModal from '../components/common/DeleteMetadataModal.vue'
import DetailRelatedSection from '../components/detail/DetailRelatedSection.vue'
import EpisodeGroupModal from '../components/detail/EpisodeGroupModal.vue'
import HorizontalShelf from '../components/common/HorizontalShelf.vue'
import ShareLinkModal from '../components/common/ShareLinkModal.vue'
import TmdbRematchModal from '../components/detail/TmdbRematchModal.vue'
import { App, type DownloadTask, type EpisodeItem, type MediaItem, type MediaSource, type PlayDetail, type RelatedMedia } from '../mygo'
import { applyMonetFromUrl } from '../composables/useMonetColor'
import { confirmAction } from '../composables/useConfirmDialog'
import { EXTERNAL_PLAYERS, formatDateCN, formatFileSize } from '../utils/externalPlayer'
import { formatClock } from '../utils/format'

const props = defineProps<{
  sourceId: string
  itemId: string
  visible?: boolean
  previewItem?: MediaItem
  returnState?: DetailNavigationState
  defaultPresetId: string
  showOriginalTitle?: boolean
  downloadTasks?: DownloadTask[]
  sources: MediaSource[]
}>()

const emit = defineEmits<{
  back: []
  'favorite-changed': []
  'history-deleted': []
  'filter-actor': [actorName: string]
  'open-detail': [sourceId: string, itemId: string, preview?: MediaItem]
  'open-downloads': []
  'play-started': [
    payload: {
      sourceId: string
      itemId: string
      episodeId: string
      title: string
      media: MediaItem
      episodes: EpisodeItem[]
      presetId: string
    },
  ]
}>()

const message = useMessage()
const { copyText } = useCopy()
const showSeasonDropdown = ref(false)
const loading = ref(true)
const detail = ref<PlayDetail | null>(null)
const detailPageRef = ref<HTMLElement | null>(null)
const episodesSectionRef = ref<HTMLElement | null>(null)
const episodesShelfRef = ref<InstanceType<typeof HorizontalShelf> | HTMLElement | null>(null)
let autoScrolledItemKey = ''
let savedDetailScrollTop = 0
const selectedEpisodeId = ref('')
const activeSeason = ref<number>(1)
const viewMode = useStorage<'row' | 'grid'>('anikino:detail-episode-view-mode', 'row')
const gridSortDesc = useStorage<boolean>('anikino:detail-episode-grid-desc', false)

// 自动将剧集横向列表滚动定位到当前选中集（不触发外层详情页垂直跳动）
async function scrollSelectedEpisodeIntoView(smooth = false) {
  await nextTick()
  const inst = episodesShelfRef.value as { scrollToSelector?: (sel: string, smooth?: boolean) => void } | null
  if (inst && typeof inst.scrollToSelector === 'function') {
    inst.scrollToSelector('.ep-card.selected', smooth)
  }
}

watch(viewMode, (mode) => {
  if (mode === 'row') {
    void scrollSelectedEpisodeIntoView(false)
  }
})
// 剧集卡片可见字段偏好
const epCardFields = useStorage(
  'anikino:detail-episode-card-fields',
  {
    showOverview: true,
    showAired: true,
    showFileName: true,
    showFileSize: true,
    showVideoSpecs: true,
  },
  undefined,
  { mergeDefaults: true },
)
const showPlotModal = ref(false)
const mediaInfoExpanded = ref(false)
const currentPresetId = ref(props.defaultPresetId || 'anime4k')

// 所属系列与相关推荐（异步加载，不阻塞首屏）
const relatedMedia = ref<RelatedMedia | null>(null)
const relatedTarget = ref<HTMLElement>()
const relatedNearViewport = ref(false)
const groupRelatedAcrossSources = useCrossSourceGrouping()
let relatedSequence = 0
let refreshRelatedOnEntry = false

useIntersectionObserver(relatedTarget, ([entry]) => {
  relatedNearViewport.value = Boolean(entry?.isIntersecting)
}, { root: detailPageRef, rootMargin: '320px 0px' })

// 本地媒体手动重新识别（TMDB）与维护剧集组弹窗状态
const showIdentifyModal = ref(false)
const showEpisodeGroupModal = ref(false)

function openIdentifyModal() {
  if (!item.value) return
  showIdentifyModal.value = true
}

function handleIdentifyApplied(updated: PlayDetail) {
  detail.value = updated
  applyMonetFromUrl(updated.item.backdropUrl || updated.item.posterUrl)
  emit('favorite-changed')
  refreshRelatedOnEntry = true
  if (relatedNearViewport.value) void loadRelated()
}

function openEpisodeGroupModal() {
  const cur = item.value
  if (!cur) return
  if (cur.sourceType === 'emby') {
    showEpisodeGroupModal.value = true
    return
  }
  if (!cur.tmdbId || cur.tmdbId <= 0) {
    message.info('当前作品尚未绑定 TMDB ID，请先通过「手动重新识别」绑定')
    openIdentifyModal()
    return
  }
  showEpisodeGroupModal.value = true
}

function handleEpisodeGroupApplied(updated: PlayDetail) {
  detail.value = updated
  applyMonetFromUrl(updated.item.backdropUrl || updated.item.posterUrl)
  emit('favorite-changed')
}

function handleRemoteMetadataApplied() {
  emit('favorite-changed')
  setTimeout(() => {
    void loadDetail({ preserveState: true })
  }, 1600)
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

// 格式化字幕芯片文案，避免标题已含格式后缀时重复拼出 "(ASS) (ASS)"
function formatSubtitleChip(sub: { title?: string; language?: string; format?: string }): string {
  const base = (sub.title || sub.language || '未知').trim()
  const fmt = (sub.format || '').trim().toUpperCase()
  if (!fmt) return base
  if (base.toUpperCase().includes(fmt)) return base
  return `${base} · ${fmt}`
}

let loadSeq = 0

// 先显示同源卡片，再补充系列关系及跨源候选，避免慢源挡住第一批。
async function loadRelated() {
  const refresh = refreshRelatedOnEntry
  refreshRelatedOnEntry = false
  const seq = ++relatedSequence
  const sourceId = props.sourceId
  const itemId = props.itemId
  const isCurrent = () => seq === relatedSequence && sourceId === props.sourceId && itemId === props.itemId
  try {
    const own = await App.getRelatedItems(sourceId, itemId, refresh)
    if (!isCurrent()) return
    const expand = groupRelatedAcrossSources.value || Boolean(detail.value?.item.bangumiId)
    // 返回时先保留已显示的完整推荐行，避免同源结果更少导致滚动位置被压缩。
    if (!relatedMedia.value || !expand) relatedMedia.value = own
    if (!expand) return
    const expanded = await App.getExpandedRelatedItems(sourceId, itemId, groupRelatedAcrossSources.value)
    if (isCurrent()) relatedMedia.value = expanded
  } catch {
    // 某个远程推荐失败时保留同源结果，让详情页本身继续使用。
  }
}

const relatedSourceState = computed(() => props.sources.map(source =>
  JSON.stringify([source.id, source.activeLineId, source.updatedAt]),
).join(','))

watch([
  () => props.sourceId, () => props.itemId, () => props.visible !== false, groupRelatedAcrossSources,
  () => detail.value?.item.id, () => detail.value?.item.sourceId, relatedNearViewport, relatedSourceState,
], ([sourceId, itemId, visible, crossSource, loadedItem, loadedSource, near, sourceState], previous) => {
  relatedSequence++
  if (!visible || (!crossSource && previous[3]) || previous[7] !== sourceState) relatedMedia.value = null
  if (visible && near && loadedItem === itemId && loadedSource === sourceId) {
    // 滚出再返回时利用后端短缓存，源列表变化时重新核对卡片。
    void loadRelated()
  }
})
onBeforeUnmount(() => { relatedSequence++ })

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

const episodePageTarget = ref<HTMLElement>()
const episodePageLoading = ref(false)
const episodePageFailed = ref(false)

// 只读取一个目录页，切换作品后丢弃迟到的结果。
async function loadNextEpisodePage() {
  const current = detail.value
  const start = current?.episodeNextStart
  if (!current || !start || loading.value || episodePageLoading.value) return
  const seq = loadSeq
  episodePageLoading.value = true
  episodePageFailed.value = false
  try {
    const page = await App.getEpisodePage(props.sourceId, props.itemId, start)
    if (seq !== loadSeq || detail.value !== current) return
    const episodes = new Map(current.episodes.map(episode => [episode.id, episode]))
    for (const episode of page.episodes ?? []) episodes.set(episode.id, episode)
    current.episodes = [...episodes.values()]
    current.episodeNextStart = page.nextStart > start ? page.nextStart : 0
    if (!selectedEpisodeId.value && current.episodes.length) {
      selectedEpisodeId.value = current.episodes[0].id
      activeSeason.value = current.episodes[0].season
    }
  } catch {
    if (seq === loadSeq) episodePageFailed.value = true
  } finally {
    if (seq === loadSeq) episodePageLoading.value = false
  }
}

useIntersectionObserver(episodePageTarget, ([entry]) => {
  if (entry?.isIntersecting && !episodePageFailed.value) void loadNextEpisodePage()
})

interface LoadDetailOptions {
  /** 保留当前已选集/季、展开状态与滚动位置（用于从播放页返回或手动刷新详情） */
  preserveState?: boolean
  /** 优先聚焦到指定剧集 ID（如播放页内切集后返回） */
  focusEpisodeId?: string
  /** 主动刷新时，让推荐和影片详情一起更新。 */
  refreshRecommendations?: boolean
}

async function loadDetail(options: LoadDetailOptions = {}) {
  const restore = options.preserveState ? undefined : props.returnState
  const preserveState = Boolean(options.preserveState || restore)
  if (restore) {
    savedDetailScrollTop = restore.scrollTop
    selectedEpisodeId.value = restore.episodeId
    activeSeason.value = restore.season
    mediaInfoExpanded.value = restore.mediaInfoExpanded
    const related = restore.relatedMedia
    if (related) {
      const visibleSources = new Set(props.sources.map(source => source.id))
      const visible = (item: MediaItem) => visibleSources.has(item.sourceId) &&
        (groupRelatedAcrossSources.value || item.sourceId === props.sourceId)
      const collectionItems = related.collectionItems.filter(visible)
      relatedMedia.value = {
        collectionName: collectionItems.length === related.collectionItems.length ? related.collectionName : '',
        collectionItems,
        similarItems: related.similarItems.filter(visible),
      }
    }
  }
  const focusEpisodeId = options?.focusEpisodeId?.trim() || ''
  const seq = ++loadSeq
  episodePageLoading.value = false
  episodePageFailed.value = false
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
    if (restore && restore.episodes.length) {
      // 后续分集页仍保留，刷新得到的首屏数据覆盖旧分集状态。
      const episodes = new Map(restore.episodes.map(episode => [episode.id, episode]))
      for (const episode of res.episodes) episodes.set(episode.id, episode)
      res.episodes = [...episodes.values()]
      res.episodeNextStart = restore.episodeNextStart
    }
    detail.value = res
    if (options.refreshRecommendations) {
      refreshRelatedOnEntry = true
      if (relatedNearViewport.value) void loadRelated()
    }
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
      if (savedDetailScrollTop > 0) {
        await nextTick()
        if (seq === loadSeq && detailPageRef.value) {
          detailPageRef.value.scrollTop = savedDetailScrollTop
        }
      }
      if (seq === loadSeq) {
        void scrollSelectedEpisodeIntoView(true)
      }
    } else {
      const preferred =
        res.episodes.find((ep) => ep.id === res.lastEpisodeId) ??
        res.episodes.find((ep) => ep.season > 0) ??
        res.episodes[0] ??
        null
      selectedEpisodeId.value = preferred?.id ?? ''
      activeSeason.value = preferred?.season ?? 1
      // 若进入时缺少 previewItem 导致首帧未能定位，此处再做一次无动画兜底定位
      if (autoScrolledItemKey !== `${props.sourceId}:${props.itemId}`) {
        await nextTick()
        if (seq === loadSeq) {
          alignInitialPeek()
        }
      }
      if (seq === loadSeq) {
        void scrollSelectedEpisodeIntoView(false)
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
    if (!props.returnState) alignInitialPeek()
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
// 保存推荐跳转前的垂直位置、已加载分集和推荐内容。
function captureNavigationState(): DetailNavigationState {
  return {
    scrollTop: detailPageRef.value?.scrollTop ?? savedDetailScrollTop,
    episodeId: selectedEpisodeId.value,
    season: activeSeason.value,
    episodes: detail.value?.episodes ?? [],
    episodeNextStart: detail.value?.episodeNextStart,
    relatedMedia: relatedMedia.value,
    mediaInfoExpanded: mediaInfoExpanded.value,
  }
}

defineExpose({ reload: loadDetail, captureNavigationState })

const item = computed(() => detail.value?.item ?? props.previewItem ?? null)
const isRemoteServer = computed(() => {
  const t = item.value?.sourceType
  return t === 'emby' || t === 'jellyfin' || t === 'plex'
})
const isRemoteAdmin = computed(() => isRemoteServer.value && Boolean(detail.value?.isAdmin))

// 服务端下载权限检查（严格遵循 Emby/Jellyfin EnableContentDownloading 与 Plex allowSync，本地源自动隐藏）
const canDownloadFromSource = ref(false)
watch(
  () => props.sourceId,
  async (sid) => {
    canDownloadFromSource.value = false
    if (!sid) return
    try {
      canDownloadFromSource.value = await App.canDownloadSource(sid)
    } catch {
      canDownloadFromSource.value = false
    }
  },
  { immediate: true },
)

const downloadedEpSet = computed(() => {
  const set = new Set<string>()
  for (const t of props.downloadTasks || []) {
    if (
      t.sourceId === props.sourceId &&
      t.itemId === props.itemId &&
      t.status === 'completed' &&
      !t.fileMissing
    ) {
      set.add(t.episodeId)
    }
  }
  return set
})

function isEpisodeDownloaded(ep?: EpisodeItem | null): boolean {
  if (!ep) return false
  return downloadedEpSet.value.has(ep.id)
}

function canDownloadEpisode(ep?: EpisodeItem | null): boolean {
  if (!canDownloadFromSource.value || !ep) return false
  if (ep.canDownload === false) return false
  return true
}

const canDownloadCurrentMovie = computed(() => {
  if (item.value?.mediaType !== 'movie') return false
  return canDownloadEpisode(selectedEpisode.value)
})

const canBatchDownloadSeries = computed(() => {
  if (item.value?.mediaType === 'movie' || !canDownloadFromSource.value) return false
  return episodeGroups.value.some((g) => canDownloadEpisode(g.primary))
})

const downloadingAction = ref(false)
const batchDownloadShow = ref(false)

async function handleDownloadEpisodes(eps: EpisodeItem[]) {
  if (!item.value || eps.length === 0 || downloadingAction.value) return
  downloadingAction.value = true
  try {
    const reqs = eps.map((ep) => ({
      sourceId: props.sourceId,
      itemId: props.itemId,
      episodeId: ep.id,
    }))
    const added = await App.enqueueDownloads(reqs)
    message.success(
      added.length === 1
        ? `已加入下载队列：${eps[0].episodeTitle || item.value.title}`
        : `已添加 ${added.length} 集到下载队列`,
    )
    batchDownloadShow.value = false
  } catch (err: any) {
    message.error(err?.message || '添加下载任务失败')
  } finally {
    downloadingAction.value = false
  }
}

function openBatchDownloadModal() {
  batchDownloadShow.value = true
}

async function confirmDownloadMovie(ep: EpisodeItem | null) {
  if (!ep || !item.value) return
  const meta: string[] = []
  if (ep.videoResolution) meta.push(ep.videoResolution)
  if (ep.videoRange && ep.videoRange !== 'SDR') meta.push(ep.videoRange === 'DV' ? '杜比视界' : ep.videoRange)
  if (ep.fileSize > 0) meta.push(formatFileSize(ep.fileSize))
  const suffix = meta.length > 0 ? `（${meta.join(' · ')}）` : ''
  const ok = await confirmAction({
    title: '确认下载影片',
    content: `确定要下载电影「${item.value.title}」${suffix} 吗？`,
    tone: 'info',
    confirmText: '开始下载',
  })
  if (ok) {
    void handleDownloadEpisodes([ep])
  }
}
const remoteScraping = ref(false)
const backdropLowRes = ref(false)
const refreshingAniRSS = ref(false)
const syncingBangumi = ref(false)

async function handleRemoteScrape(targetId: string, targetKind: 'item' | 'episode', force: boolean) {
  if (!item.value || !isRemoteAdmin.value || remoteScraping.value) return
  remoteScraping.value = true
  try {
    const msg = await App.refreshRemoteTarget(item.value.sourceId, targetId, targetKind, force)
    message.success(msg || (force ? '已触发服务端强制重新刮削' : '已触发服务端刮削刷新'))
    handleRemoteMetadataApplied()
  } catch (err: any) {
    message.error(err?.message || (force ? '触发强制刮削失败' : '触发刮削刷新失败'))
  } finally {
    remoteScraping.value = false
  }
}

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
  } else if (key === 'remote-refresh') {
    if (item.value) void handleRemoteScrape(item.value.id, 'item', false)
  } else if (key === 'remote-force') {
    if (item.value) void handleRemoteScrape(item.value.id, 'item', true)
  } else if (key === 'identify-tmdb') {
    openIdentifyModal()
  } else if (key === 'episode-group') {
    void openEpisodeGroupModal()
  } else if (key === 'toggle-lock') {
    void handleToggleMetadataLock()
  } else if (key === 'delete-watch-history') {
    void handleDeleteMediaHistory()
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
const documentVisibility = useDocumentVisibility()
const reducedMotion = usePreferredReducedMotion()
const backdropVisible = computed(() => props.visible !== false && documentVisibility.value === 'visible')
const backdropEffectsActive = computed(() => backdropVisible.value && reducedMotion.value !== 'reduce')
let backdropIndex = 0
let backdropSwitchSeq = 0

const { pause: pauseBackdropTimer, resume: resumeBackdropTimer } = useIntervalFn(
  advanceBackdrop,
  15000,
  { immediate: false },
)

function stopBackdropCarousel() {
  pauseBackdropTimer()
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
  if (!backdropEffectsActive.value || backdropList.value.length <= 1) return
  resumeBackdropTimer()
}

// 详情隐藏、窗口隐藏或系统要求减少动态效果时停止背景轮播。
watch(backdropEffectsActive, startBackdropCarousel)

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
  [item, backdropVisible],
  ([val, visible]) => {
    backdropLowRes.value = Boolean(val && !val.backdropUrl)
    if (val && visible) applyMonetFromUrl(backdropSlots.value[activeBackdropSlot.value] || val.backdropUrl || val.posterUrl)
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

const episodeGroups = computed(() => groupEpisodeVersions(episodes.value))
const seasons = computed(() => getEpisodeSeasons(episodeGroups.value.map(group => group.primary), true))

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

const displayedEpisodeGroups = computed(() => {
  const list = visibleEpisodeGroups.value
  if (viewMode.value === 'grid' && gridSortDesc.value && list.length > 1) {
    return [...list].reverse()
  }
  return list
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

function formatBitrate(bps?: number): string {
  if (!bps || bps <= 0) return ''
  if (bps >= 1_000_000) {
    const mbps = bps / 1_000_000
    return mbps >= 100 ? `${Math.round(mbps)} Mbps` : `${mbps.toFixed(1)} Mbps`
  }
  if (bps >= 1_000) {
    return `${Math.round(bps / 1_000)} kbps`
  }
  return `${bps} bps`
}

function formatVideoRangeLabel(vr?: string): string {
  if (!vr) return ''
  if (vr === 'DV') return '杜比视界'
  return vr
}

function videoRangeBadgeClass(vr?: string): string {
  if (!vr) return ''
  if (vr === 'DV') return 'is-dolby'
  if (vr === 'HDR10+' || vr === 'HDR Vivid') return 'is-hdr-plus'
  if (vr === 'HDR10' || vr === 'HLG' || vr === 'HDR') return 'is-hdr'
  return 'is-sdr'
}

const movieHeroSpecs = computed(() => {
  if (item.value?.mediaType !== 'movie' || !selectedEpisode.value) return null
  const ep = selectedEpisode.value
  const res = ep.videoResolution || ''
  const range = ep.videoRange || ''
  const bitrateText = formatBitrate(ep.bitrate)
  const codec = ep.videoCodec || ''
  if (!res && !range && !bitrateText) return null
  return {
    res,
    dims: ep.videoWidth && ep.videoHeight ? `${ep.videoWidth} × ${ep.videoHeight}` : '',
    range,
    rangeLabel: formatVideoRangeLabel(range),
    rangeClass: videoRangeBadgeClass(range),
    bitrateText,
    codec,
  }
})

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

function handlePlayEpisode(ep: EpisodeItem) {
  if (!item.value) return
  selectedEpisodeId.value = ep.id
  const fullTitle =
    ep.episodeTitle && ep.episodeTitle !== item.value.title
      ? `${item.value.title} · ${ep.episodeTitle}`
      : item.value.title
  emit('play-started', {
    sourceId: item.value.sourceId,
    itemId: item.value.id,
    episodeId: ep.id,
    title: fullTitle,
    media: item.value,
    episodes: detail.value?.episodes ?? [],
    presetId: currentPresetId.value,
  })
}

function handlePlaySelected() {
  if (!selectedEpisode.value) return
  handlePlayEpisode(selectedEpisode.value)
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

// 从详情页清除整部作品或指定单集，并回读服务端或本地的最新观看状态。
async function handleDeleteMediaHistory(ep?: EpisodeItem) {
  const media = item.value
  if (!media) return
  const label = ep ? `第 ${ep.season} 季第 ${ep.episode} 集` : media.title
  const ok = await confirmAction({
    title: `删除「${label}」的播放记录？`,
    content: `将清除${ep ? '此集' : '整部作品'}的播放记录、续播进度和已看状态。`,
    tone: 'warning',
    confirmText: '删除',
  })
  if (!ok) return
  try {
    await App.deleteMediaWatchHistory(media.sourceId, media.id, ep?.id || '')
    message.success('已删除播放记录')
  } catch (err: any) {
    message.error(err?.message || '删除播放记录失败')
  } finally {
    emit('history-deleted')
    await loadDetail({ preserveState: true })
  }
}

const epMenuItems = computed<ContextMenuItem[]>(() => {
  const ep = epMenuTarget.value
  if (!ep) return []
  const items: ContextMenuItem[] = [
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
    { key: 'delete-watch-history', label: '删除此集播放记录…', icon: TrashOutline },
  ]
  if (canDownloadEpisode(ep)) {
    items.push({
      key: 'download-ep',
      label: isEpisodeDownloaded(ep) ? '已下载（查看下载管理）' : '下载此集',
      icon: CloudDownloadOutline,
      iconColor: isEpisodeDownloaded(ep) ? '#34d399' : undefined,
    })
  }
  if (isRemoteAdmin.value) {
    items.push(
      { key: 'd-admin', type: 'divider' },
      {
        key: 'remote-refresh-ep',
        label: remoteScraping.value ? '正在提交刮削...' : '重新刮削此集',
        icon: RefreshOutline,
        disabled: remoteScraping.value,
      },
      {
        key: 'remote-force-ep',
        label: '强制刮削此集',
        icon: RefreshOutline,
        disabled: remoteScraping.value,
      },
    )
  }
  items.push(
    { key: 'd2', type: 'divider' },
    { key: 'share-ep', label: '分享此集', icon: ShareSocialOutline },
    { key: 'copy-title', label: '复制集标题', icon: CopyOutline },
    ...(ep.filePath ? [{ key: 'copy-path', label: '复制文件路径', icon: DocumentTextOutline }] : []),
  )
  return items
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
  else if (key === 'delete-watch-history') void handleDeleteMediaHistory(ep)
  else if (key === 'download-ep') {
    if (isEpisodeDownloaded(ep)) emit('open-downloads')
    else void handleDownloadEpisodes([ep])
  }
  else if (key === 'remote-refresh-ep') void handleRemoteScrape(ep.id, 'episode', false)
  else if (key === 'remote-force-ep') void handleRemoteScrape(ep.id, 'episode', true)
  else if (key === 'share-ep') void handleShareEpisode(ep)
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

const shareModalShow = ref(false)
const shareTargetEpisode = ref<EpisodeItem | null>(null)

function handleShareItem() {
  if (!item.value) return
  shareTargetEpisode.value = null
  shareModalShow.value = true
}

function handleShareEpisode(ep: EpisodeItem) {
  if (!item.value) return
  shareTargetEpisode.value = ep
  shareModalShow.value = true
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
              <img v-if="item.logoUrl" class="clear-logo" data-image-fallback="title" :src="item.logoUrl" :alt="item.title" />
              <h1 class="fallback-title">{{ item.title }}</h1>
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
                v-if="canDownloadCurrentMovie"
                type="button"
                class="tool-circle"
                :class="{ active: isEpisodeDownloaded(selectedEpisode) }"
                :disabled="downloadingAction"
                :title="isEpisodeDownloaded(selectedEpisode) ? '已下载（点击查看下载管理）' : '下载此影片'"
                @click="
                  isEpisodeDownloaded(selectedEpisode)
                    ? emit('open-downloads')
                    : confirmDownloadMovie(selectedEpisode)
                "
              >
                <NIcon :size="18" :color="isEpisodeDownloaded(selectedEpisode) ? '#34d399' : undefined">
                  <CloudDownloadOutline />
                </NIcon>
              </button>

              <button
                v-else-if="canBatchDownloadSeries"
                type="button"
                class="tool-circle"
                :disabled="downloadingAction"
                title="批量下载剧集"
                @click="openBatchDownloadModal"
              >
                <NIcon :size="18"><CloudDownloadOutline /></NIcon>
              </button>

              <button
                type="button"
                class="tool-circle"
                title="分享作品"
                @click="handleShareItem"
              >
                <NIcon :size="18"><ShareSocialOutline /></NIcon>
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

              <AppPopover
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
                <div class="detail-more-menu rounded-popover" role="menu">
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

                  <template v-if="isRemoteAdmin">
                    <button
                      type="button"
                      class="more-menu-item"
                      :disabled="remoteScraping"
                      @click="handleMoreActionSelect('remote-refresh')"
                    >
                      <NIcon :size="15" class="more-menu-icon" :class="{ 'spin-icon': remoteScraping }">
                        <RefreshOutline />
                      </NIcon>
                      <span class="more-menu-label">重新刮削</span>
                    </button>

                    <button
                      type="button"
                      class="more-menu-item"
                      :disabled="remoteScraping"
                      @click="handleMoreActionSelect('remote-force')"
                    >
                      <NIcon :size="15" class="more-menu-icon"><RefreshOutline /></NIcon>
                      <span class="more-menu-label">强制刮削</span>
                    </button>

                    <button
                      type="button"
                      class="more-menu-item"
                      @click="handleMoreActionSelect('identify-tmdb')"
                    >
                      <NIcon :size="15" class="more-menu-icon"><SearchOutline /></NIcon>
                      <span class="more-menu-label">更改匹配</span>
                      <span class="more-menu-meta">TMDB</span>
                    </button>

                    <button
                      v-if="item.sourceType === 'emby' && item.mediaType === 'series'"
                      type="button"
                      class="more-menu-item"
                      @click="handleMoreActionSelect('episode-group')"
                    >
                      <NIcon :size="15" class="more-menu-icon"><LayersOutline /></NIcon>
                      <span class="more-menu-label">维护剧集组</span>
                      <span class="more-menu-meta">神医助手</span>
                    </button>
                  </template>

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

                  <button
                    type="button"
                    class="more-menu-item is-danger"
                    @click="handleMoreActionSelect('delete-watch-history')"
                  >
                    <NIcon :size="15" class="more-menu-icon"><TrashOutline /></NIcon>
                    <span class="more-menu-label">删除播放记录…</span>
                  </button>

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
              </AppPopover>
            </div>

            <button
              type="button"
              class="primary-play-btn"
              :disabled="!selectedEpisode"
              @click="handlePlaySelected"
            >
              <NIcon :size="18"><Play /></NIcon>
              <span>{{ playButtonLabel }}</span>
            </button>

            <div class="hero-playback-options">
              <AlternateSourceMenu
                :item="item"
                :sources="sources"
                :visible="visible !== false && Boolean(detail)"
                @select="candidate => emit('open-detail', candidate.sourceId, candidate.id, candidate)"
              />
              <!-- 多版本快捷切换胶囊（定制毛玻璃浮层） -->
              <AppPopover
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
                <div class="detail-more-menu rounded-popover version-glass-menu" role="menu">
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
              </AppPopover>
            </div>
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
              <div v-if="movieHeroSpecs" class="hero-tech-badges">
                <span
                  v-if="movieHeroSpecs.res"
                  class="spec-badge"
                  :class="{ 'is-uhd': movieHeroSpecs.res === '4K' || movieHeroSpecs.res === '8K' }"
                  :title="movieHeroSpecs.dims ? `分辨率 ${movieHeroSpecs.dims}` : movieHeroSpecs.res"
                >
                  {{ movieHeroSpecs.res }}
                </span>
                <span
                  v-if="movieHeroSpecs.range"
                  class="spec-badge"
                  :class="movieHeroSpecs.rangeClass"
                  :title="`动态范围：${movieHeroSpecs.rangeLabel}`"
                >
                  <svg
                    v-if="movieHeroSpecs.range === 'DV'"
                    class="dolby-dd-icon"
                    viewBox="0 0 24 14"
                    fill="currentColor"
                    aria-hidden="true"
                  >
                    <path d="M1 1.5h4.2C8.7 1.5 11 3.9 11 7s-2.3 5.5-5.8 5.5H1V1.5zm3 2.4v6.2h1.2c1.8 0 2.9-1.2 2.9-3.1s-1.1-3.1-2.9-3.1H4z" />
                    <path d="M23 1.5h-4.2C15.3 1.5 13 3.9 13 7s2.3 5.5 5.8 5.5H23V1.5zm-3 2.4v6.2h-1.2c-1.8 0-2.9-1.2-2.9-3.1s1.1-3.1 2.9-3.1H20z" />
                  </svg>
                  <span>{{ movieHeroSpecs.rangeLabel }}</span>
                </span>
                <span
                  v-if="movieHeroSpecs.bitrateText"
                  class="spec-badge is-bitrate"
                  :title="movieHeroSpecs.codec ? `码率 · ${movieHeroSpecs.codec}` : '媒体码率'"
                >
                  {{ movieHeroSpecs.bitrateText }}
                </span>
              </div>
            </div>
          </div>
        </div>
      </section>

      <!-- 剧集墙区域（电影页面不显示剧集列表，仅保留下方媒体信息与演职员） -->
      <section ref="episodesSectionRef" class="episodes-section">
        <template v-if="item.mediaType !== 'movie'">
          <div class="episodes-head">
            <div class="episodes-head-left">
              <ClickAwayBackdrop :show="showSeasonDropdown" @close="showSeasonDropdown = false" />
              <NDropdown
                v-if="seasons.length > 1"
                :show="showSeasonDropdown"
                :z-index="2010"
                trigger="click"
                placement="bottom-start"
                :options="seasonDropdownOptions"
                @update:show="(v: boolean) => (showSeasonDropdown = v)"
                @select="(key: number) => { showSeasonDropdown = false; handleSelectSeason(key) }"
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
              <AppPopover trigger="click" placement="bottom-end" :show-arrow="false">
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
                  <label class="ep-fields-row">
                    <span>画质规格</span>
                    <NSwitch v-model:value="epCardFields.showVideoSpecs" size="small" />
                  </label>
                </div>
              </AppPopover>
              <button
                v-if="viewMode === 'grid' && visibleEpisodeGroups.length > 1"
                type="button"
                class="ep-sort-btn"
                :class="{ active: gridSortDesc }"
                :title="gridSortDesc ? '当前倒序（最新在前），点击切换正序' : '当前正序，点击切换倒序'"
                @click="gridSortDesc = !gridSortDesc"
              >
                <NIcon :size="14"><SwapVerticalOutline /></NIcon>
                <span>{{ gridSortDesc ? '倒序' : '正序' }}</span>
              </button>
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
            ref="episodesShelfRef"
            :item-count="visibleEpisodeGroups.length"
            :class="viewMode === 'grid' ? ['episodes-list', 'grid'] : undefined"
          >
            <article
              v-for="grp in displayedEpisodeGroups"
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
                  :alt="grp.primary.episodeTitle || item.title"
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
                <span
                  v-if="isEpisodeDownloaded(grp.primary)"
                  class="ep-downloaded-tag"
                  title="已下载到本地（点击查看下载管理）"
                  @click.stop="emit('open-downloads')"
                >
                  <NIcon :size="11"><CloudDownloadOutline /></NIcon>
                  <span>已下载</span>
                </span>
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
                <div
                  v-if="epCardFields.showFileName && grp.primary.versionLabel"
                  class="ep-filename"
                  :title="grp.primary.versionLabel"
                >
                  {{ grp.primary.versionLabel }}
                </div>
                <div
                  v-if="
                    epCardFields.showVideoSpecs &&
                    (grp.primary.videoResolution || grp.primary.videoRange || grp.primary.bitrate)
                  "
                  class="ep-specs-row"
                >
                  <span
                    v-if="grp.primary.videoResolution"
                    class="spec-badge compact"
                    :class="{ 'is-uhd': grp.primary.videoResolution === '4K' || grp.primary.videoResolution === '8K' }"
                  >
                    {{ grp.primary.videoResolution }}
                  </span>
                  <span
                    v-if="grp.primary.videoRange"
                    class="spec-badge compact"
                    :class="videoRangeBadgeClass(grp.primary.videoRange)"
                  >
                    <svg
                      v-if="grp.primary.videoRange === 'DV'"
                      class="dolby-dd-icon"
                      viewBox="0 0 24 14"
                      fill="currentColor"
                      aria-hidden="true"
                    >
                      <path d="M1 1.5h4.2C8.7 1.5 11 3.9 11 7s-2.3 5.5-5.8 5.5H1V1.5zm3 2.4v6.2h1.2c1.8 0 2.9-1.2 2.9-3.1s-1.1-3.1-2.9-3.1H4z" />
                      <path d="M23 1.5h-4.2C15.3 1.5 13 3.9 13 7s2.3 5.5 5.8 5.5H23V1.5zm-3 2.4v6.2h-1.2c-1.8 0-2.9-1.2-2.9-3.1s1.1-3.1 2.9-3.1H20z" />
                    </svg>
                    <span>{{ formatVideoRangeLabel(grp.primary.videoRange) }}</span>
                  </span>
                  <span v-if="grp.primary.bitrate" class="spec-badge compact is-bitrate">
                    {{ formatBitrate(grp.primary.bitrate) }}
                  </span>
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
          <div v-if="detail?.episodeNextStart" ref="episodePageTarget" class="episode-page-controls">
            <NButton size="small" secondary :loading="episodePageLoading" @click="loadNextEpisodePage">
              {{ episodePageFailed ? '重试加载分集' : '加载更多分集' }}
            </NButton>
          </div>
        </template>

        <!-- 接近推荐区时触发查询，给空区保留可观察的位置。 -->
        <div ref="relatedTarget" class="related-target" aria-hidden="true" />
        <DetailRelatedSection
          :actors="item.actors"
          :related-media="relatedMedia"
          :source-id="sourceId"
          :sources="sources"
          @filter-actor="(name) => emit('filter-actor', name)"
          @open-detail="(sid, iid, preview) => emit('open-detail', sid, iid, preview)"
        />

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
              <span
                v-if="selectedEpisode.videoResolution"
                class="spec-badge"
                :class="{ 'is-uhd': selectedEpisode.videoResolution === '4K' || selectedEpisode.videoResolution === '8K' }"
              >
                {{ selectedEpisode.videoResolution }}
              </span>
              <span
                v-if="selectedEpisode.videoRange"
                class="spec-badge"
                :class="videoRangeBadgeClass(selectedEpisode.videoRange)"
              >
                <svg
                  v-if="selectedEpisode.videoRange === 'DV'"
                  class="dolby-dd-icon"
                  viewBox="0 0 24 14"
                  fill="currentColor"
                  aria-hidden="true"
                >
                  <path d="M1 1.5h4.2C8.7 1.5 11 3.9 11 7s-2.3 5.5-5.8 5.5H1V1.5zm3 2.4v6.2h1.2c1.8 0 2.9-1.2 2.9-3.1s-1.1-3.1-2.9-3.1H4z" />
                  <path d="M23 1.5h-4.2C15.3 1.5 13 3.9 13 7s2.3 5.5 5.8 5.5H23V1.5zm-3 2.4v6.2h-1.2c-1.8 0-2.9-1.2-2.9-3.1s1.1-3.1 2.9-3.1H20z" />
                </svg>
                <span>{{ formatVideoRangeLabel(selectedEpisode.videoRange) }}</span>
              </span>
              <span v-if="selectedEpisode.videoCodec" class="mi-chip">
                <span class="mi-k">编码</span>
                <span class="mi-v">{{ selectedEpisode.videoCodec }}</span>
              </span>
              <span v-if="selectedEpisode.bitrate" class="mi-chip">
                <span class="mi-k">码率</span>
                <span class="mi-v">{{ formatBitrate(selectedEpisode.bitrate) }}</span>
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

      <!-- 手动重新识别（TMDB）弹窗 -->
      <TmdbRematchModal
        v-model:show="showIdentifyModal"
        :source-id="sourceId"
        :item-id="itemId"
        :item="item"
        @applied="handleIdentifyApplied"
        @remote-applied="handleRemoteMetadataApplied"
      />

      <!-- 维护剧集组弹窗（本地剧集 / Emby 神医助手） -->
      <EpisodeGroupModal
        v-model:show="showEpisodeGroupModal"
        :source-id="sourceId"
        :item-id="itemId"
        :item="item"
        @applied="handleEpisodeGroupApplied"
        @remote-applied="handleRemoteMetadataApplied"
      />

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

      <!-- 作品与单集分享弹窗 -->
      <ShareLinkModal
        v-model:show="shareModalShow"
        :item="item"
        :source-id="sourceId"
        :item-id="itemId"
        :season="shareTargetEpisode?.season"
        :episode="shareTargetEpisode?.episode"
        :episode-title="shareTargetEpisode?.episodeTitle"
      />

      <!-- 剧集批量下载弹窗（与封面右键共享同一组件） -->
      <BatchDownloadModal
        v-model:show="batchDownloadShow"
        :source-id="sourceId"
        :item-id="itemId"
        :title="item.title"
        :episodes="episodes"
        :initial-season="activeSeason"
        :download-tasks="downloadTasks"
      />
    </template>
  </div>
</template>

<style scoped>
.related-target {
  height: 1px;
}

.episode-page-controls {
  display: flex;
  justify-content: center;
  margin-top: 16px;
}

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
  background: var(--bg-floating-pill-dark, rgba(15, 23, 42, 0.5));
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
  background: linear-gradient(
    180deg,
    rgba(11, 14, 20, 0) 0px,
    rgba(11, 14, 20, 0.34) 110px,
    rgba(11, 14, 20, 0.72) 250px,
    rgba(11, 14, 20, 0.86) 380px,
    rgba(11, 14, 20, 0.9) 100%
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

@media (prefers-reduced-motion: reduce) {
  .cinema-fixed-bg .cinema-backdrop {
    transition: none;
  }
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

/* 次级入口按内容宽度居中，无可切换的来源或版本时收起整行。 */
.hero-playback-options {
  display: flex;
  justify-content: center;
  gap: 6px;
  max-width: 100%;
}

.hero-playback-options:empty {
  display: none;
}

.hero-version-pill,
.hero-playback-options :deep(.alternate-source-trigger) {
  min-width: 0;
  height: 28px;
  padding: 0 8px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: rgba(15, 20, 30, 0.52);
  color: #f1f5f9;
  font-size: 11px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
  transition: background 0.16s ease, border-color 0.16s ease;
}

.hero-version-pill:hover,
.hero-version-pill.open,
.hero-playback-options :deep(.alternate-source-trigger:hover),
.hero-playback-options :deep(.alternate-source-trigger.open) {
  background: rgba(15, 20, 30, 0.82);
  border-color: rgba(255, 255, 255, 0.26);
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
  --popover-radius: 14px;
  position: relative;
  min-width: 212px;
  padding: 6px;
  --popover-background: var(--bg-floating-dark-menu, rgba(15, 20, 32, 0.78));
  --popover-backdrop-filter: blur(26px) saturate(150%);
  --popover-border: 1px solid rgba(255, 255, 255, 0.14);
  box-shadow: 0 18px 44px rgba(0, 0, 0, 0.52);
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

.hero-tech-badges {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 7px;
}

.spec-badge {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 22px;
  padding: 0 8px;
  border-radius: 6px;
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.03em;
  line-height: 1;
  color: rgba(241, 245, 249, 0.92);
  background: rgba(15, 23, 42, 0.52);
  border: 1px solid rgba(255, 255, 255, 0.16);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
  white-space: nowrap;
}

.spec-badge.is-uhd {
  color: #ffffff;
  background: linear-gradient(135deg, rgba(255, 255, 255, 0.18), rgba(148, 163, 184, 0.14));
  border-color: rgba(255, 255, 255, 0.34);
  box-shadow: 0 2px 10px rgba(0, 0, 0, 0.22);
}

/* 杜比视界专属黑金流光金标 */
.spec-badge.is-dolby {
  color: #fde68a;
  background: linear-gradient(135deg, rgba(28, 22, 10, 0.92), rgba(56, 41, 12, 0.88));
  border: 1px solid rgba(245, 197, 66, 0.72);
  box-shadow:
    0 0 12px rgba(245, 189, 54, 0.28),
    inset 0 1px 0 rgba(255, 243, 196, 0.35);
  text-shadow: 0 0 8px rgba(251, 191, 36, 0.45);
}

.spec-badge.is-dolby .dolby-dd-icon {
  width: 14px;
  height: 9px;
  color: #facc15;
  flex-shrink: 0;
  filter: drop-shadow(0 0 4px rgba(250, 204, 21, 0.55));
}

.spec-badge.is-hdr-plus {
  color: #fed7aa;
  background: linear-gradient(135deg, rgba(124, 45, 18, 0.72), rgba(154, 52, 18, 0.62));
  border-color: rgba(251, 146, 60, 0.56);
  box-shadow: 0 0 10px rgba(249, 115, 22, 0.2);
}

.spec-badge.is-hdr {
  color: #fde68a;
  background: rgba(120, 53, 15, 0.56);
  border-color: rgba(245, 158, 11, 0.44);
}

.spec-badge.is-sdr {
  color: rgba(203, 213, 225, 0.85);
  background: rgba(15, 23, 42, 0.42);
  border-color: rgba(148, 163, 184, 0.22);
  font-weight: 600;
}

.spec-badge.is-bitrate {
  font-variant-numeric: tabular-nums;
  font-weight: 600;
  color: rgba(226, 232, 240, 0.9);
  background: rgba(15, 23, 42, 0.46);
  border-color: rgba(148, 163, 184, 0.24);
}

.ep-specs-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
  margin-top: 2px;
}

.spec-badge.compact {
  height: 18px;
  padding: 0 6px;
  border-radius: 5px;
  font-size: 10px;
  gap: 3px;
}

.spec-badge.compact.is-dolby .dolby-dd-icon {
  width: 11px;
  height: 7px;
}

.ep-downloaded-tag {
  position: absolute;
  left: 8px;
  top: 8px;
  height: 21px;
  padding: 0 7px;
  border-radius: 999px;
  background: rgba(16, 185, 129, 0.9);
  color: #ffffff;
  font-size: 10.5px;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 3px;
  cursor: pointer;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.32);
  backdrop-filter: blur(6px);
  -webkit-backdrop-filter: blur(6px);
}

.batch-dl-seasons {
  display: flex;
  align-items: center;
  gap: 6px;
  overflow-x: auto;
  padding-bottom: 10px;
  margin-bottom: 10px;
  border-bottom: 1px solid rgba(148, 163, 184, 0.12);
  scrollbar-width: none;
}

.batch-dl-seasons::-webkit-scrollbar {
  display: none;
}

.batch-season-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 12px;
  border-radius: 999px;
  border: none;
  background: rgba(148, 163, 184, 0.1);
  color: var(--text-secondary, #94a3b8);
  font-size: 12px;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  flex-shrink: 0;
  transition: all 0.15s ease;
}

.batch-season-pill:hover:not(.active) {
  color: var(--text-primary);
  background: rgba(148, 163, 184, 0.16);
}

.batch-season-pill.active {
  background: var(--accent, #6366f1);
  color: #ffffff;
  font-weight: 600;
}

.batch-season-cnt {
  font-size: 10.5px;
  font-weight: 700;
  padding: 0 5px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.22);
}

.batch-dl-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
}

.batch-dl-quick {
  display: flex;
  gap: 6px;
}

.batch-dl-count {
  font-size: 12px;
  color: var(--text-tertiary, #94a3b8);
}

.batch-dl-right {
  display: inline-flex;
  align-items: center;
  gap: 10px;
}

.batch-view-toggle {
  display: inline-flex;
  padding: 2px;
  border-radius: 8px;
  background: rgba(148, 163, 184, 0.12);
  gap: 2px;
}

.batch-view-btn {
  width: 24px;
  height: 24px;
  border-radius: 6px;
  border: none;
  background: transparent;
  color: var(--text-secondary, #94a3b8);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: all 0.15s ease;
}

.batch-view-btn.active {
  background: var(--accent, #6366f1);
  color: #ffffff;
}

.batch-dl-scroll {
  max-height: 52vh;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding-right: 2px;
}

.batch-dl-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.batch-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 2px 2px 4px;
  border-bottom: 1px solid rgba(148, 163, 184, 0.12);
}

.batch-section-title {
  font-size: 12.5px;
  font-weight: 700;
  color: var(--text-primary);
}

.batch-section-meta {
  font-size: 11.5px;
  color: var(--text-tertiary, #94a3b8);
  font-variant-numeric: tabular-nums;
}

.batch-dl-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(84px, 1fr));
  gap: 8px;
  padding: 2px;
}

.batch-grid-cell {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 3px;
  padding: 10px 6px;
  border-radius: 10px;
  border: 1px solid transparent;
  background: rgba(148, 163, 184, 0.09);
  color: var(--text-primary);
  cursor: pointer;
  transition: all 0.15s ease;
}

.batch-grid-cell:hover:not(.disabled) {
  background: rgba(148, 163, 184, 0.16);
}

.batch-grid-cell.selected {
  background: var(--accent-soft, rgba(99, 102, 241, 0.18));
  border-color: var(--accent, #6366f1);
  color: var(--accent, #a5b4fc);
}

.batch-grid-cell.downloaded:not(.selected) {
  background: rgba(16, 185, 129, 0.1);
}

.batch-grid-cell.disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.batch-grid-ep {
  font-size: 12.5px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}

.batch-grid-sub {
  font-size: 10.5px;
  color: var(--text-tertiary, #94a3b8);
  font-variant-numeric: tabular-nums;
}

.batch-grid-sub.is-done {
  color: #34d399;
  font-weight: 600;
}

.batch-grid-check {
  position: absolute;
  top: 4px;
  right: 4px;
  width: 15px;
  height: 15px;
  border-radius: 999px;
  background: var(--accent, #6366f1);
  color: #ffffff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.batch-dl-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.batch-dl-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 7px 10px;
  border-radius: 8px;
  background: rgba(148, 163, 184, 0.08);
  cursor: pointer;
  user-select: none;
  font-size: 12.5px;
}

.batch-dl-row.disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.batch-dl-ep {
  font-weight: 700;
  color: var(--accent, #818cf8);
  min-width: 44px;
  flex-shrink: 0;
}

.batch-dl-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.batch-dl-size {
  font-size: 11.5px;
  color: var(--text-tertiary, #94a3b8);
  flex-shrink: 0;
}

.batch-dl-done {
  font-size: 11px;
  font-weight: 600;
  color: #34d399;
  flex-shrink: 0;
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

.ep-sort-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 34px;
  padding: 0 10px;
  border-radius: 9px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--ink-secondary);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  transition: color 0.16s ease, border-color 0.16s ease, background-color 0.16s ease;
}

.ep-sort-btn:hover {
  color: var(--ink-primary);
  border-color: var(--border-strong);
}

.ep-sort-btn.active {
  color: #ffffff;
  background: var(--accent);
  border-color: transparent;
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
  background: var(--bg-floating-pill-dark, rgba(15, 23, 42, 0.5));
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
  background: rgba(15, 23, 42, 0.84);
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
  background: rgba(15, 23, 42, 0.72);
  border: 1px solid rgba(255, 255, 255, 0.28);
  opacity: 0.78;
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
  flex: 0 0 100px;
  width: 100px;
  max-width: 100px;
  min-width: 0;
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
