<script setup lang="ts">
import { imageURL } from '../utils/imageURL'
import { stableHash } from '../utils/stableHash'
import { computed, nextTick, onBeforeUnmount, ref, watch, type ObjectDirective } from 'vue'
import { useIntervalFn, useStorage, useTimeoutFn } from '@vueuse/core'
import { NButton, NCheckbox, NCheckboxGroup, NIcon, NModal, NProgress, NSelect, NTag, useMessage } from 'naive-ui'
import SourceChoicePopover, { type SourceChoice } from '../components/common/SourceChoicePopover.vue'
import SourceTypeIcon from '../components/common/SourceTypeIcon.vue'
import AppPopover from '../components/common/AppPopover.vue'
import {
  AddOutline,
  ArrowDownOutline,
  ArrowUpOutline,
  ChatbubbleEllipsesOutline,
  CheckmarkCircleOutline,
  CheckmarkOutline,
  ChevronDownOutline,
  ChevronForwardOutline,
  CloseCircleOutline,
  CloseOutline,
  CloudDownloadOutline,
  CopyOutline,
  EyeOffOutline,
  FolderOpenOutline,
  FunnelOutline,
  GlobeOutline,
  GridOutline,
  Heart,
  HeartOutline,
  ImageOutline,
  ImagesOutline,
  InformationCircleOutline,
  LayersOutline,
  LockClosedOutline,
  LockOpenOutline,
  PlayOutline,
  RefreshOutline,
  ReorderThreeOutline,
  SearchOutline,
  ShuffleOutline,
  TextOutline,
  TrashOutline,
  WarningOutline,
} from '@vicons/ionicons5'
import AlphaIndexRail from '../components/home/AlphaIndexRail.vue'
import AnimeScheduleSection from '../components/home/AnimeScheduleSection.vue'
import ContextMenu, { type ContextMenuItem } from '../components/common/ContextMenu.vue'
import DeleteMetadataModal from '../components/common/DeleteMetadataModal.vue'
import EpisodeGroupModal from '../components/detail/EpisodeGroupModal.vue'
import ForceScrapeModal from '../components/home/ForceScrapeModal.vue'
import HomeHeroBanner from '../components/home/HomeHeroBanner.vue'
import HomeSourceRetry from '../components/home/HomeSourceRetry.vue'
import HorizontalShelf from '../components/common/HorizontalShelf.vue'
import LibraryCoverModal from '../components/home/LibraryCoverModal.vue'
import MyMediaCoverCard from '../components/home/MyMediaCoverCard.vue'
import PageLoadingLogo from '../components/common/PageLoadingLogo.vue'
import PosterCard, { type ArtworkView } from '../components/common/PosterCard.vue'
import PosterPlaceholder from '../components/common/PosterPlaceholder.vue'
import ShelfCollectionsBrowser from '../components/home/ShelfCollectionsBrowser.vue'
import ShelfFolderBrowser from '../components/home/ShelfFolderBrowser.vue'
import TmdbRematchModal from '../components/detail/TmdbRematchModal.vue'
import type { ShelfSubTab } from '../components/layout/TopNavBar.vue'
import {
  App,
  type ContinueWatchingItem,
  type ForceScrapeOptions,
  type LibraryScanProgress,
  type MediaItem,
  type MediaShelf,
  type MediaSource,
  type ScheduleDay,
  type ShelfFilter,
} from '../mygo'
import type { UIPreferences } from '../App.vue'
import { useCopy } from '../composables/useCopy'
import { useCrossSourceGrouping } from '../composables/useCrossSourceGrouping'
import { confirmAction } from '../composables/useConfirmDialog'
import { usePosterGridWindow } from '../composables/usePosterGridWindow'
import { getTitleInitial, getTitleSortKey, matchMediaItem } from '../utils/search'
import { alternateWorkMatch, catalogWorkIdentity, groupContinueWatching, groupCrossSourceWorks, sourceWorkDescription } from '../utils/alternateMediaSources'
import { formatClock, formatShelfTitle } from '../utils/format'
import { shelfPageStart, supportsShelfFilters, supportsShelfPaging, supportsShelfSort, type ShelfPageOrder, type ShelfRange } from '../utils/shelfPaging'

const props = defineProps<{
  items: MediaItem[]
  continueWatching: ContinueWatchingItem[]
  sources?: MediaSource[]
  aggregateSources?: boolean
  shelves: MediaShelf[]
  homeShelfFailures?: ReadonlySet<string>
  homeShelfPending?: ReadonlySet<string>
  aniRssHomeHero?: MediaItem[]
  schedule: ScheduleDay[]
  uiPrefs?: UIPreferences
  isDark: boolean
  loading: boolean
  hasSources?: boolean
  favoritesHasMore?: boolean
  favoritesLoading?: boolean
  loadError?: string
  title: string
  keyword: string
  remoteSearchKeys?: ReadonlySet<string>
  searchPending?: boolean
  indexedSearchHasMore?: boolean
  indexedSearchLoading?: boolean
  searchFailedSources?: number
  canSearchAll?: boolean
  mode: 'home' | 'library' | 'favorites'
  shelfSubTab?: ShelfSubTab
  shelfSourceId?: string
  shelfSourceType?: string
  shelfId?: string
  shelfPageOrder?: ShelfPageOrder
  shelfRecordMode?: boolean
  shelfRecordsStart?: number
  shelfRecordsNext?: number
  shelfTotal?: number
  shelfTotalExact?: boolean
  shelfRandomPending?: boolean
  shelfNativePaging?: boolean
  shelfNativeFilters?: boolean
  shelfNativeKeyword?: boolean
  shelfNativeRandom?: boolean
  shelfPages?: ReadonlyMap<number, MediaItem[]>
  shelfTitlePrefixes?: string[]
  shelfTitleJump?: { index: number }
  shelfPageFailures?: ReadonlyMap<number, string>
  shelfPageError?: string
  actorFilter?: string
  visible?: boolean
}>()

const emit = defineEmits<{
  'open-detail': [sourceId: string, itemId: string, preview?: MediaItem]
  'open-batch-download': [sourceId: string, itemId: string]
  'open-shelf': [shelf: MediaShelf]
  'quick-play': [sourceId: string, itemId: string, episodeId: string]
  'add-source': []
  'clear-actor': []
  'clear-search': []
  'search-all': []
  'switch-tab': [tab: 'library' | 'favorites']
  refresh: []
  'history-deleted': []
  'shelf-query': [sourceId: string, shelfId: string, order?: ShelfPageOrder]
  'load-shelf-range': [range: ShelfRange]
  'load-more-indexed-search': []
  'pick-random-shelf-item': []
  'load-shelf-records': [offset: number]
  'load-more-favorites': []
  'retry-shelf-page': [start?: number]
  'retry-home-source': [sourceId: string]
  'jump-shelf-title': [target: string]
  'prefetch-shelf-title': [target: string]
}>()

const message = useMessage()
const { copyText } = useCopy()
const pageScrollRef = ref<HTMLElement | null>(null)
const showBackToTop = ref(false)
let savedScrollTop = 0
interface BrowseAnchor {
  attribute: 'data-shelf-card-key' | 'data-home-shelf-key'
  key: string
  offset: number
}
let savedBrowseAnchor: BrowseAnchor | undefined

// 记录视口中的原卡片或海报行，列表更新后按原来在屏幕上的位置恢复。
function captureBrowseAnchor(container: HTMLElement, shelfRowsOnly = false): BrowseAnchor | undefined {
  if (container.scrollTop < 1) return
  const bounds = container.getBoundingClientRect()
  const selector = shelfRowsOnly ? '[data-home-shelf-key]' : '[data-shelf-card-key], [data-home-shelf-key]'
  for (const element of container.querySelectorAll<HTMLElement>(selector)) {
    const rect = element.getBoundingClientRect()
    if (rect.height <= 0 || rect.bottom <= bounds.top || rect.top >= bounds.bottom) continue
    const attribute = element.hasAttribute('data-home-shelf-key') ? 'data-home-shelf-key' : 'data-shelf-card-key'
    const key = element.getAttribute(attribute)
    if (key) return { attribute, key, offset: rect.top - bounds.top }
  }
}

function restoreBrowseAnchor(anchor?: BrowseAnchor) {
  const container = pageScrollRef.value
  if (!anchor || !container || props.visible === false) return
  const element = container.querySelector<HTMLElement>(`[${anchor.attribute}="${CSS.escape(anchor.key)}"]`)
  if (!element) return
  const offset = element.getBoundingClientRect().top - container.getBoundingClientRect().top
  container.scrollTop += offset - anchor.offset
  handlePageScroll()
}

// 滚动事件只更新网格窗口；分页请求由窗口的绝对作品范围触发。
function handlePageScroll() {
  const container = pageScrollRef.value
  if (props.visible === false || !container) return
  savedScrollTop = container.scrollTop
  showBackToTop.value = savedScrollTop > 400
  schedulePosterGridMeasure()
  scheduleAlphaScrollSync()
}

// 返回媒体库自身滚动容器的顶部，并尊重系统减少动态效果设置。
function scrollLibraryToTop() {
  const reduceMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  pageScrollRef.value?.scrollTo({ top: 0, behavior: reduceMotion ? 'instant' : 'smooth' })
}

watch(
  () => props.visible,
  async (vis) => {
    const container = pageScrollRef.value
    if (!container) return
    if (!vis) {
      savedScrollTop = container.scrollTop
      savedBrowseAnchor = captureBrowseAnchor(container)
      return
    }
    await nextTick()
    if (props.visible === false) return
    container.scrollTop = savedScrollTop
    restorePosterScrollAnchor()
    requestAnimationFrame(() => restoreBrowseAnchor(savedBrowseAnchor))
  },
)

// 封面右键上下文菜单状态
const ctxMenuShow = ref(false)
const ctxMenuX = ref(0)
const ctxMenuY = ref(0)
const ctxMenuTarget = ref<{ item: MediaItem; episodeId?: string; fromContinueWatching?: boolean; posterGridKey?: string } | null>(null)
const scanningItemKey = ref('')
const sourceAdminMap = ref<Record<string, boolean>>({})
const sourceAdminPending = new Set<string>()

// 服务端右键更改匹配（TMDB）与 Emby 剧集组弹窗状态
const remoteRematchShow = ref(false)
const remoteRematchTarget = ref<MediaItem | null>(null)
const remoteEgShow = ref(false)
const remoteEgTarget = ref<MediaItem | null>(null)

function isRemoteServerType(srcType?: string): boolean {
  return srcType === 'emby' || srcType === 'jellyfin' || srcType === 'plex'
}

function ensureSourceAdminChecked(sourceId: string, srcType?: string) {
  if (!sourceId || !isRemoteServerType(srcType)) return
  if (sourceId in sourceAdminMap.value || sourceAdminPending.has(sourceId)) return
  // 若首页 shelves 已经带回 canScan，则直接同步无需额外请求
  const matchedShelf = props.shelves.find((s) => s.sourceId === sourceId)
  if (matchedShelf) {
    sourceAdminMap.value = { ...sourceAdminMap.value, [sourceId]: Boolean(matchedShelf.canScan) }
    return
  }
  sourceAdminPending.add(sourceId)
  void App.checkSourceAdmin(sourceId)
    .then((ok) => {
      sourceAdminMap.value = { ...sourceAdminMap.value, [sourceId]: Boolean(ok) }
    })
    .catch(() => {})
    .finally(() => {
      sourceAdminPending.delete(sourceId)
    })
}

const sourceDownloadMap = ref<Record<string, boolean>>({})
const sourceDownloadPending = new Set<string>()
const sourceHideResumeMap = ref<Record<string, boolean>>({})
const sourceHideResumePending = new Set<string>()

// 当首页书架数据刷新（如编辑播放源或重新加载）时清空前端权限缓存，避免旧结果长期滞留
watch(
  () => props.shelves,
  () => {
    sourceAdminMap.value = {}
    sourceDownloadMap.value = {}
    sourceHideResumeMap.value = {}
  },
)

function ensureSourceHideResumeChecked(sourceId: string) {
  if (!sourceId) return
  if (sourceId in sourceHideResumeMap.value || sourceHideResumePending.has(sourceId)) return
  sourceHideResumePending.add(sourceId)
  void App.canHideFromContinueWatching(sourceId)
    .then((ok) => {
      sourceHideResumeMap.value = { ...sourceHideResumeMap.value, [sourceId]: Boolean(ok) }
    })
    .catch(() => {})
    .finally(() => {
      sourceHideResumePending.delete(sourceId)
    })
}

function ensureSourceDownloadChecked(sourceId: string, srcType?: string) {
  if (!sourceId || srcType === 'local') return
  if (sourceId in sourceDownloadMap.value || sourceDownloadPending.has(sourceId)) return
  sourceDownloadPending.add(sourceId)
  void App.canDownloadSource(sourceId)
    .then((ok) => {
      sourceDownloadMap.value = { ...sourceDownloadMap.value, [sourceId]: Boolean(ok) }
    })
    .catch(() => {})
    .finally(() => {
      sourceDownloadPending.delete(sourceId)
    })
}

function canDownloadItem(item: MediaItem): boolean {
  if (!item.sourceId || item.sourceType === 'local') return false
  return Boolean(sourceDownloadMap.value[item.sourceId])
}

function isRemoteAdminForItem(item: MediaItem): boolean {
  if (!isRemoteServerType(item.sourceType)) return false
  const matchedShelf = props.shelves.find((s) => s.sourceId === item.sourceId)
  if (matchedShelf) return Boolean(matchedShelf.canScan)
  return Boolean(sourceAdminMap.value[item.sourceId])
}

function canHideFromContinueWatching(item: MediaItem): boolean {
  if (!item.sourceId) return false
  if (item.sourceId in sourceHideResumeMap.value) {
    return Boolean(sourceHideResumeMap.value[item.sourceId])
  }
  switch (item.sourceType) {
    case 'emby':
    case 'plex':
    case 'local':
    case 'webdav':
    case 'openlist':
    case 'smb':
    case 'nfs':
    case 'anirss':
      return true
    default:
      return false
  }
}

function canScanItem(item: MediaItem): boolean {
  if (
    item.sourceType === 'local' ||
    item.sourceType === 'webdav' ||
    item.sourceType === 'openlist' ||
    item.sourceType === 'smb' ||
    item.sourceType === 'nfs' ||
    item.sourceType === 'anirss'
  ) {
    return true
  }
  return isRemoteAdminForItem(item)
}

const ctxMenuItems = computed<ContextMenuItem[]>(() => {
  const target = ctxMenuTarget.value
  if (!target) return []
  const it = target.item
  const isRemote = isRemoteServerType(it.sourceType)
  const isAdmin = isRemote ? isRemoteAdminForItem(it) : canScanItem(it)
  const isScanning = scanningItemKey.value === `${it.sourceId}:${it.id}`

  const items: ContextMenuItem[] = [
    { key: 'play', label: target.episodeId ? '继续播放' : '立即播放', icon: PlayOutline },
    { key: 'detail', label: '查看详情', icon: InformationCircleOutline },
  ]
  if (canDownloadItem(it)) {
    items.push({
      key: it.mediaType === 'movie' ? 'download-movie' : 'batch-download',
      label: it.mediaType === 'movie' ? '下载此影片' : '批量下载...',
      icon: CloudDownloadOutline,
    })
  }

  // 服务端刮削、强制刮削、更改匹配与 Emby 剧集组入口仅对管理员开放，单独成组（非管理员完全隐藏）
  if (isRemote) {
    if (isAdmin) {
      items.push(
        { key: 'd-admin', type: 'divider' },
        {
          key: 'remote-refresh-item',
          label: isScanning ? '正在提交刮削...' : '重新刮削',
          icon: RefreshOutline,
          disabled: isScanning,
        },
        {
          key: 'remote-force-item',
          label: '强制刮削',
          icon: RefreshOutline,
          disabled: isScanning,
        },
        {
          key: 'remote-rematch-item',
          label: '更改匹配（TMDB）...',
          icon: SearchOutline,
          disabled: isScanning,
        },
      )
      if (it.sourceType === 'emby' && it.mediaType === 'series') {
        items.push({
          key: 'remote-episode-group',
          label: '维护剧集组（神医助手）...',
          icon: LayersOutline,
          disabled: isScanning,
        })
      }
    }
  } else {
    const scanLabel = isScanning
      ? '正在扫描...'
      : it.sourceType === 'anirss'
        ? '刷新此订阅'
        : '扫描此作品'
    items.push({ key: 'scan-item', label: scanLabel, icon: RefreshOutline, disabled: isScanning })
  }
  if (
    it.sourceType === 'local' ||
    it.sourceType === 'webdav' ||
    it.sourceType === 'openlist' ||
    it.sourceType === 'smb' ||
    it.sourceType === 'nfs'
  ) {
    items.push(
      {
        key: 'force-scrape-item',
        label: '强制重新刮削...',
        icon: RefreshOutline,
        disabled: isScanning,
      },
      {
        key: 'toggle-lock',
        label: it.metadataLocked ? '解除元数据锁定' : '锁定元数据',
        icon: it.metadataLocked ? LockOpenOutline : LockClosedOutline,
        iconColor: it.metadataLocked ? '#fbbf24' : undefined,
      },
    )
    if (it.sourceType === 'local') {
      items.push({
        key: 'delete-local-meta-item',
        label: '清除本地元数据...',
        icon: TrashOutline,
        iconColor: '#f87171',
        disabled: isScanning,
      })
    }
  }
  items.push(
    { key: 'd1', type: 'divider' },
    {
      key: 'toggle-played',
      label: it.played ? '标记为未看' : '标记为已看',
      icon: it.played ? CloseCircleOutline : CheckmarkCircleOutline,
      iconColor: it.played ? undefined : '#818cf8',
    },
  )
  if (target.fromContinueWatching && canHideFromContinueWatching(it)) {
    items.push({
      key: 'hide-from-resume',
      label: '移出继续观看',
      icon: EyeOffOutline,
    })
  }
  items.push(
    {
      key: 'delete-watch-history',
      label: '删除播放记录…',
      icon: TrashOutline,
    },
    {
      key: 'toggle-favorite',
      label: it.favorite && isFavoritesView.value
        ? favoriteMenuSources.value.length > 1
          ? '取消收藏（多来源）…'
          : `取消「${sourceNames.value.get(it.sourceId) || it.sourceId}」的收藏…`
        : it.favorite ? '取消收藏' : '加入收藏',
      icon: it.favorite ? Heart : HeartOutline,
      iconColor: it.favorite ? '#fb7185' : undefined,
    },
    { key: 'd2', type: 'divider' },
    { key: 'copy-title', label: '复制标题', icon: CopyOutline },
  )
  return items
})

const ctxMenuSubtitle = computed(() => {
  const it = ctxMenuTarget.value?.item
  if (!it) return ''
  const parts: string[] = []
  if (it.year) parts.push(`${it.year}`)
  if (it.mediaType === 'series' && it.episodeCount > 0) parts.push(`${it.episodeCount} 集`)
  if (it.played) parts.push('已看')
  if (it.metadataLocked) parts.push('已锁定')
  return parts.join(' · ')
})

function openCoverMenu(e: MouseEvent, item: MediaItem, episodeId?: string, fromContinueWatching = false, posterGridKey?: string) {
  shelfMenuShow.value = false
  ctxMenuShow.value = false
  ensureSourceAdminChecked(item.sourceId, item.sourceType)
  ensureSourceDownloadChecked(item.sourceId, item.sourceType)
  if (fromContinueWatching) {
    ensureSourceHideResumeChecked(item.sourceId)
  }
  ctxMenuTarget.value = { item, episodeId, fromContinueWatching, posterGridKey }
  nextTick(() => {
    ctxMenuX.value = e.clientX
    ctxMenuY.value = e.clientY
    ctxMenuShow.value = true
  })
}

// 媒体库卡片毛玻璃右键菜单与实时扫描进度
const shelfMenuShow = ref(false)
const shelfMenuX = ref(0)
const shelfMenuY = ref(0)
const shelfMenuTarget = ref<MediaShelf | null>(null)
const disabledDanmakuShelves = ref<string[]>([])
const scanningShelfKey = ref('')
const activeScans = ref<
  Record<string, LibraryScanProgress & { title: string; startedAt: number; seenRunning: boolean }>
>({})
const {
  isActive: isScanPolling,
  pause: pauseScanPolling,
  resume: resumeScanPolling,
} = useIntervalFn(
  () => {
    void pollActiveScans()
  },
  800,
  { immediate: false },
)

function shelfKey(sh: Pick<MediaShelf, 'sourceId' | 'id'>): string {
  return `${sh.sourceId}:${sh.id}`
}

function shelfDanmakuKey(sh: MediaShelf): string {
  const srcType = (sh.sourceType || sh.items?.[0]?.sourceType || '').toLowerCase()
  return srcType === 'anirss' ? `${sh.sourceId}:all` : shelfKey(sh)
}

function getShelfScan(sh: MediaShelf) {
  const entry = activeScans.value[shelfKey(sh)]
  return entry?.running ? entry : null
}

function formatShelfScanShort(scan: (LibraryScanProgress & { title: string }) | null): string {
  if (!scan) return ''
  if (scan.progress >= 0) {
    return `扫描 ${Math.round(scan.progress)}%`
  }
  return '扫描中'
}

function ensureScanPolling() {
  if (isScanPolling.value) return
  setTimeout(() => {
    void pollActiveScans()
  }, 250)
  resumeScanPolling()
}

function stopScanPollingIfIdle() {
  if (Object.keys(activeScans.value).length === 0 && isScanPolling.value) {
    pauseScanPolling()
  }
}

async function pollActiveScans() {
  const keys = Object.keys(activeScans.value)
  if (keys.length === 0) {
    stopScanPollingIfIdle()
    return
  }
  let anyFinished = false
  await Promise.all(
    keys.map(async (k) => {
      const cur = activeScans.value[k]
      if (!cur) return
      try {
        const latest = await App.getLibraryScanProgress(cur.sourceId, cur.libraryId)
        if (latest.running) {
          activeScans.value[k] = {
            ...cur,
            running: true,
            seenRunning: true,
            progress: latest.progress,
            message: latest.message || '正在扫描媒体库...',
            lastError: latest.lastError || '',
          }
          return
        }
        // 远端服务端触发后短时间内任务可能尚未进入队列；若已观察到运行过或已明确返回完成/失败文案，则立即结束
        const explicitDone = Boolean(latest.lastError) || (latest.message && latest.message.includes('完成'))
        if (!cur.seenRunning && !explicitDone && Date.now() - cur.startedAt < 2500) {
          return
        }
        delete activeScans.value[k]
        anyFinished = true
        if (latest.lastError) {
          message.error(`媒体库「${cur.title}」扫描出错：${latest.lastError}`)
        } else {
          message.success(`媒体库「${cur.title}」扫描完成`)
        }
      } catch {
        // 网络抖动时保留当前状态，待下一轮重试
      }
    }),
  )
  if (anyFinished) {
    emit('refresh')
  }
  stopScanPollingIfIdle()
}

const shelfMenuItems = computed<ContextMenuItem[]>(() => {
  const sh = shelfMenuTarget.value
  const k = sh ? shelfKey(sh) : ''
  const isTriggering = !!k && scanningShelfKey.value === k
  const isRunning = !!k && Boolean(activeScans.value[k]?.running)
  const canScan = Boolean(sh?.canScan)
  const srcType = (sh?.sourceType || sh?.items?.[0]?.sourceType || '').toLowerCase()
  const isRemote = isRemoteServerType(srcType)

  const dmKey = sh ? shelfDanmakuKey(sh) : ''
  const dmDisabled = !!dmKey && disabledDanmakuShelves.value.includes(dmKey)

  const items: ContextMenuItem[] = [
    { key: 'open', label: '打开媒体库', icon: FolderOpenOutline },
    {
      key: 'toggle-shelf-danmaku',
      label: dmDisabled ? '开启此库自动弹幕' : '关闭此库自动弹幕',
      icon: ChatbubbleEllipsesOutline,
    },
  ]
  if (canScan) {
    let scanLabel = isRemote ? '扫描刮削媒体库' : '扫描媒体库'
    if (isTriggering) {
      scanLabel = '正在触发扫描...'
    } else if (isRunning) {
      const pct = activeScans.value[k]?.progress ?? -1
      scanLabel = pct >= 0 ? `正在扫描 (${Math.round(pct)}%)` : '正在扫描中...'
    }
    items.push(
      { key: 'd-admin', type: 'divider' },
      { key: 'scan', label: scanLabel, icon: RefreshOutline, disabled: isTriggering || isRunning },
    )
    if (isRemote) {
      items.push({
        key: 'remote-force-shelf',
        label: '强制刮削媒体库...',
        icon: RefreshOutline,
        disabled: isTriggering || isRunning,
      })
    }
    if (srcType === 'emby' || srcType === 'jellyfin') {
      items.push({
        key: 'edit-cover',
        label: '更换媒体库封面...',
        icon: ImageOutline,
      })
    }
  }
  if (sh && sh.id.startsWith('local-dir:')) {
    items.push(
      {
        key: 'force-scrape',
        label: '强制重新刮削...',
        icon: RefreshOutline,
        disabled: isTriggering || isRunning,
      },
      {
        key: 'delete-local-meta-shelf',
        label: '清除本地元数据...',
        icon: TrashOutline,
        iconColor: '#f87171',
        disabled: isTriggering || isRunning,
      },
    )
  }
  items.push(
    { key: 'd1', type: 'divider' },
    { key: 'copy-title', label: '复制媒体库名称', icon: CopyOutline },
  )
  return items
})

// 强制重新刮削弹窗状态（支持批量本地媒体库与单个本地作品）
const forceModalShow = ref(false)
const forceModalSubmitting = ref(false)
const forceModalTarget = ref<
  | { kind: 'shelf'; shelf: MediaShelf }
  | { kind: 'item'; item: MediaItem }
  | null
>(null)

// 清除本地元数据弹窗状态（支持整库与单作品）
const delMetaModalShow = ref(false)
const delMetaSubmitting = ref(false)
const delMetaTarget = ref<
  | { kind: 'shelf'; shelf: MediaShelf }
  | { kind: 'item'; item: MediaItem }
  | null
>(null)

// Emby / Jellyfin 更换媒体库封面弹窗状态
const coverModalShow = ref(false)
const coverModalShelf = ref<MediaShelf | null>(null)

function openDeleteMetaModal(target: { kind: 'shelf'; shelf: MediaShelf } | { kind: 'item'; item: MediaItem }) {
  delMetaTarget.value = target
  delMetaModalShow.value = true
}

async function handleConfirmDeleteMeta(payload: { deleteNfo: boolean; deleteImages: boolean }) {
  const target = delMetaTarget.value
  if (!target || delMetaSubmitting.value) return
  delMetaSubmitting.value = true
  try {
    const msg =
      target.kind === 'shelf'
        ? await App.deleteLocalSourceMetadata(target.shelf.sourceId, payload.deleteNfo, payload.deleteImages)
        : await App.deleteLocalItemMetadata(
            target.item.sourceId,
            target.item.id,
            payload.deleteNfo,
            payload.deleteImages,
          )
    delMetaModalShow.value = false
    message.success(msg || '已清除本地元数据')
    emit('refresh')
  } catch (err: any) {
    message.error(err?.message || '清除本地元数据失败')
  } finally {
    delMetaSubmitting.value = false
  }
}
function openForceScrapeModal(target: { kind: 'shelf'; shelf: MediaShelf } | { kind: 'item'; item: MediaItem }) {
  forceModalTarget.value = target
  forceModalShow.value = true
}

async function handleConfirmForceScrape(opts: ForceScrapeOptions) {
  const target = forceModalTarget.value
  if (!target || forceModalSubmitting.value) return
  forceModalSubmitting.value = true
  try {
    if (target.kind === 'shelf') {
      const sh = target.shelf
      await App.forceRescrapeLocalSource(sh.sourceId, { ...opts })
      const k = shelfKey(sh)
      activeScans.value[k] = {
        sourceId: sh.sourceId,
        libraryId: sh.id,
        running: true,
        seenRunning: false,
        progress: -1,
        message: '正在强制重新刮削...',
        lastError: '',
        title: sh.title,
        startedAt: Date.now(),
      }
      ensureScanPolling()
      forceModalShow.value = false
      message.success(`已开始强制重新刮削「${sh.title}」`)
    } else {
      const it = target.item
      const msg = await App.forceRescrapeLocalItem(it.sourceId, it.id, { ...opts })
      forceModalShow.value = false
      message.success(msg || `已完成「${it.title}」的强制刮削`)
      emit('refresh')
    }
  } catch (err: any) {
    message.error(err?.message || '强制重新刮削失败')
  } finally {
    forceModalSubmitting.value = false
  }
}

function openShelfMenu(e: MouseEvent, shelf: MediaShelf) {
  ctxMenuShow.value = false
  shelfMenuShow.value = false
  shelfMenuTarget.value = shelf
  App.getSettings()
    .then((cfg) => {
      disabledDanmakuShelves.value = Array.isArray(cfg?.danmakuDisabledShelves) ? cfg.danmakuDisabledShelves : []
    })
    .catch(() => {})
  nextTick(() => {
    shelfMenuX.value = e.clientX
    shelfMenuY.value = e.clientY
    shelfMenuShow.value = true
  })
}

async function handleShelfMenuSelect(key: string) {
  shelfMenuShow.value = false
  const sh = shelfMenuTarget.value
  if (!sh) return
  if (key === 'open') {
    emit('open-shelf', sh)
  } else if (key === 'scan') {
    if (!sh.canScan) {
      message.warning('当前账号没有管理员权限，无法扫描该媒体库')
      return
    }
    const k = shelfKey(sh)
    if (scanningShelfKey.value === k || activeScans.value[k]?.running) return
    scanningShelfKey.value = k
    try {
      const msg = await App.scanMediaLibrary(sh.sourceId, sh.id)
      activeScans.value[k] = {
        sourceId: sh.sourceId,
        libraryId: sh.id,
        running: true,
        seenRunning: false,
        progress: -1,
        message: '正在扫描媒体库...',
        lastError: '',
        title: sh.title,
        startedAt: Date.now(),
      }
      ensureScanPolling()
      message.success(msg || `已开始扫描媒体库「${sh.title}」`)
    } catch (err: any) {
      message.error(err?.message || '触发扫描媒体库失败')
    } finally {
      if (scanningShelfKey.value === k) {
        scanningShelfKey.value = ''
      }
    }
  } else if (key === 'remote-force-shelf') {
    if (!sh.canScan) return
    const confirmed = await confirmAction({
      title: `强制重新刮削「${sh.title}」`,
      content: '将向服务端提交整库强制刷新任务，覆盖该媒体库内所有作品的元数据与图像，耗时较长。确定继续？',
      tone: 'warning',
      confirmText: '确认强制刮削',
    })
    if (!confirmed) return
    const k = shelfKey(sh)
    scanningShelfKey.value = k
    try {
      const msg = await App.refreshRemoteTarget(sh.sourceId, sh.id, 'library', true)
      activeScans.value[k] = {
        sourceId: sh.sourceId,
        libraryId: sh.id,
        running: true,
        seenRunning: false,
        progress: -1,
        message: '正在强制刮削媒体库...',
        lastError: '',
        title: sh.title,
        startedAt: Date.now(),
      }
      ensureScanPolling()
      message.success(msg || `已开始强制刮削媒体库「${sh.title}」`)
    } catch (err: any) {
      message.error(err?.message || '触发强制刮削失败')
    } finally {
      if (scanningShelfKey.value === k) {
        scanningShelfKey.value = ''
      }
    }
  } else if (key === 'edit-cover') {
    if (!sh.canScan) {
      message.warning('当前账号没有管理员权限，无法更换该媒体库封面')
      return
    }
    coverModalShelf.value = sh
    coverModalShow.value = true
  } else if (key === 'force-scrape') {
    openForceScrapeModal({ kind: 'shelf', shelf: sh })
  } else if (key === 'delete-local-meta-shelf') {
    openDeleteMetaModal({ kind: 'shelf', shelf: sh })
  } else if (key === 'toggle-shelf-danmaku') {
    const k = shelfDanmakuKey(sh)
    try {
      const cfg = await App.getSettings()
      if (!cfg) return
      const list = Array.isArray(cfg.danmakuDisabledShelves) ? [...cfg.danmakuDisabledShelves] : []
      const idx = list.indexOf(k)
      const willEnable = idx >= 0
      if (willEnable) {
        list.splice(idx, 1)
      } else {
        list.push(k)
      }
      await App.saveSettings({ ...cfg, danmakuDisabledShelves: list })
      disabledDanmakuShelves.value = list
      message.success(willEnable ? `已为「${sh.title}」开启自动弹幕` : `已为「${sh.title}」关闭自动弹幕`)
    } catch (err: any) {
      message.error(err?.message || '更新媒体库弹幕设置失败')
    }
  } else if (key === 'copy-title') {
    copyText(sh.title)
  }
}

// 将作品从「继续观看」移出并保留已看记录（Emby 走 HideFromResume，Plex 走 removeFromContinueWatching）。
async function handleHideFromContinueWatching(it: MediaItem, episodeId?: string) {
  const ok = await confirmAction({
    title: `将「${it.title}」移出继续观看？`,
    content: '仅从「继续观看」列表隐藏，不会清除已看状态。',
    tone: 'info',
    confirmText: '移出',
  })
  if (!ok) return
  try {
    await App.hideFromContinueWatching(it.sourceId, it.id, episodeId || '')
    message.success(`已将「${it.title}」移出继续观看`)
    emit('history-deleted')
  } catch (err: any) {
    message.error(err?.message || '移出继续观看失败')
  }
}

// 删除指定作品的播放记录、续播进度和已看状态（继续观看中如需保留已看状态可使用「移出继续观看」）。
async function handleDeleteCoverHistory(it: MediaItem) {
  const ok = await confirmAction({
    title: `删除「${it.title}」的播放记录？`,
    content: '将清除整部作品的播放记录、续播进度和已看状态。',
    tone: 'warning',
    confirmText: '删除',
  })
  if (!ok) return
  try {
    await App.deleteMediaWatchHistory(it.sourceId, it.id, '')
    message.success('已删除播放记录')
  } catch (err: any) {
    message.error(err?.message || '删除播放记录失败')
  } finally {
    // 整剧的远端请求可能部分成功，失败时也回读当前记录。
    emit('history-deleted')
  }
}

async function handleCoverMenuSelect(key: string) {
  ctxMenuShow.value = false
  const target = ctxMenuTarget.value
  if (!target) return
  const it = target.item
  if (key === 'play') {
    emit('quick-play', it.sourceId, it.id, target.episodeId || '')
  } else if (key === 'detail') {
    emit('open-detail', it.sourceId, it.id)
  } else if (key === 'batch-download') {
    emit('open-batch-download', it.sourceId, it.id)
  } else if (key === 'download-movie') {
    const ok = await confirmAction({
      title: '确认下载影片',
      content: `确定要将电影「${it.title}」加入下载队列吗？`,
      tone: 'info',
      confirmText: '开始下载',
    })
    if (!ok) return
    try {
      await App.enqueueDownloads([{ sourceId: it.sourceId, itemId: it.id, episodeId: '' }])
      message.success(`已加入下载队列：${it.title}`)
    } catch (err: any) {
      message.error(err?.message || '添加下载任务失败')
    }
  } else if (key === 'remote-refresh-item' || key === 'remote-force-item') {
    if (!isRemoteAdminForItem(it)) return
    const force = key === 'remote-force-item'
    const k = `${it.sourceId}:${it.id}`
    if (scanningItemKey.value === k) return
    scanningItemKey.value = k
    try {
      const msg = await App.refreshRemoteTarget(it.sourceId, it.id, 'item', force)
      message.success(msg || (force ? `已触发强制刮削「${it.title}」` : `已触发刮削刷新「${it.title}」`))
      setTimeout(() => emit('refresh'), 1600)
    } catch (err: any) {
      message.error(err?.message || (force ? '强制刮削失败' : '刮削刷新失败'))
    } finally {
      if (scanningItemKey.value === k) {
        scanningItemKey.value = ''
      }
    }
  } else if (key === 'remote-rematch-item') {
    if (!isRemoteAdminForItem(it)) return
    remoteRematchTarget.value = it
    remoteRematchShow.value = true
  } else if (key === 'remote-episode-group') {
    if (!isRemoteAdminForItem(it) || it.sourceType !== 'emby' || it.mediaType !== 'series') return
    remoteEgTarget.value = it
    remoteEgShow.value = true
  } else if (key === 'scan-item') {
    if (!canScanItem(it)) {
      message.warning('当前账号没有管理员权限，无法扫描该作品')
      return
    }
    const k = `${it.sourceId}:${it.id}`
    if (scanningItemKey.value === k) return
    scanningItemKey.value = k
    try {
      const msg = await App.scanMediaItem(it.sourceId, it.id)
      message.success(msg || `已触发扫描「${it.title}」`)
      emit('refresh')
    } catch (err: any) {
      message.error(err?.message || '扫描作品失败')
    } finally {
      if (scanningItemKey.value === k) {
        scanningItemKey.value = ''
      }
    }
  } else if (key === 'force-scrape-item') {
    openForceScrapeModal({ kind: 'item', item: it })
  } else if (key === 'delete-local-meta-item') {
    openDeleteMetaModal({ kind: 'item', item: it })
  } else if (key === 'toggle-lock') {
    const next = !it.metadataLocked
    try {
      await App.setLocalMetadataLocked(it.sourceId, it.id, next)
      it.metadataLocked = next
      message.success(next ? `已锁定「${it.title}」元数据` : `已解除「${it.title}」元数据锁定`)
      emit('refresh')
    } catch (err: any) {
      message.error(err?.message || '切换锁定状态失败')
    }
  } else if (key === 'hide-from-resume') {
    await handleHideFromContinueWatching(it, target.episodeId)
  } else if (key === 'delete-watch-history') {
    await handleDeleteCoverHistory(it)
  } else if (key === 'toggle-played') {
    const next = !it.played
    try {
      await App.setPlayed(it.sourceId, it.id, '', next)
      it.played = next
      message.success(next ? `「${it.title}」已标记为已看` : `「${it.title}」已标记为未看`)
      emit('refresh')
    } catch (err: any) {
      message.error(err?.message || '更新观看状态失败')
    }
  } else if (key === 'toggle-favorite') {
    if (favoriteMenuSources.value.length > 1) openFavoriteRemoval(favoriteMenuSources.value)
    else if (it.favorite && isFavoritesView.value) await removeFavoriteFromSource(it)
    else await updateFavoriteForItem(it)
  } else if (key === 'copy-title') {
    const ok = await copyText(it.title)
    if (ok) message.success('已复制标题')
    else message.error('复制失败')
  }
}

// 切换视图（首页 / 二级媒体库 / 收藏）或媒体库子视角时，自动重置滚动条到顶部（隐藏态不误清原滚动位置）
watch(
  () => [props.mode, props.title, props.shelfSubTab],
  () => {
    if (props.visible === false) return
    savedScrollTop = 0
    pageScrollRef.value?.scrollTo({ top: 0 })
  },
)

// 输入搜索关键词时滚回顶部，确保从详情页退出后第一时间看到顶部搜索结果
watch(
  () => props.keyword,
  (kw) => {
    if (kw.trim()) {
      savedScrollTop = 0
      pageScrollRef.value?.scrollTo({ top: 0 })
    }
  },
)
const prefs = computed<UIPreferences>(() => ({
  enableMonetBg: props.uiPrefs?.enableMonetBg ?? true,
  homeShowHero: props.uiPrefs?.homeShowHero ?? true,
  homeShowContinue: props.uiPrefs?.homeShowContinue ?? true,
  homeShowSchedule: props.uiPrefs?.homeShowSchedule ?? true,
  homeShowMyMedia: props.uiPrefs?.homeShowMyMedia ?? true,
  myMediaCoverStyle: props.uiPrefs?.myMediaCoverStyle || 'wall',
  homeSectionOrder:
    Array.isArray(props.uiPrefs?.homeSectionOrder) && props.uiPrefs.homeSectionOrder.length > 0
      ? props.uiPrefs.homeSectionOrder
      : ['continue', 'schedule', 'mymedia', 'shelves'],
  homeShelfOrder: Array.isArray(props.uiPrefs?.homeShelfOrder) ? props.uiPrefs.homeShelfOrder : [],
  homeHiddenShelves: Array.isArray(props.uiPrefs?.homeHiddenShelves) ? props.uiPrefs.homeHiddenShelves : [],
  heroAutoPlay: props.uiPrefs?.heroAutoPlay ?? true,
  heroAutoPlaySec: props.uiPrefs?.heroAutoPlaySec ?? 8,
  posterDensity: props.uiPrefs?.posterDensity ?? 'normal',
  defaultSortBy: props.uiPrefs?.defaultSortBy ?? 'updated',
  showPosterBadges: props.uiPrefs?.showPosterBadges ?? true,
  showRatingBadge: props.uiPrefs?.showRatingBadge ?? true,
  showOriginalTitle: props.uiPrefs?.showOriginalTitle ?? false,
}))

const selectedGenre = ref<string | null>(null)
const selectedYear = ref<number | null>(null)
const selectedMediaType = ref<string | null>(null)
const selectedWatched = ref<'all' | 'unwatched' | 'watched'>('all')
const selectedMinRating = ref<number | null>(null)

const watchedFilterOptions = [
  { label: '全部状态', value: 'all' },
  { label: '仅看未看', value: 'unwatched' },
  { label: '仅看已看', value: 'watched' },
]

const minRatingOptions = [
  { label: '7.0 分以上', value: 7 },
  { label: '8.0 分以上', value: 8 },
  { label: '9.0 分以上', value: 9 },
]
type LibrarySortKey =
  | 'rating'
  | 'lastEpisodeAdded'
  | 'lastEpisodeReleased'
  | 'updated'
  | 'premiered'
  | 'officialRating'
  | 'director'
  | 'year'
  | 'criticRating'
  | 'lastPlayed'
  | 'runtime'
  | 'title'
  | 'random'

// 持久化用户主动选择的排序字段与升降序状态
const storedSort = useStorage<{ by: LibrarySortKey; asc: boolean } | null>(
  'anikino:library-sort',
  null,
  undefined,
  {
    serializer: {
      read: (raw) => {
        try {
          const parsed = JSON.parse(raw)
          if (parsed && typeof parsed.by === 'string') {
            return { by: parsed.by as LibrarySortKey, asc: Boolean(parsed.asc) }
          }
        } catch {
          // 忽略损坏的本地缓存
        }
        return null
      },
      write: (val) => JSON.stringify(val),
    },
  },
)

const sortBy = ref<LibrarySortKey>(storedSort.value?.by ?? prefs.value.defaultSortBy)
const sortAsc = ref(storedSort.value?.asc ?? false)
const sortMenuOpen = ref(false)
const randomSeed = ref(1)
const posterDensity = ref(prefs.value.posterDensity)

watch(
  () => prefs.value.defaultSortBy,
  (val) => {
    // 仅在用户尚未通过排序菜单保存自定义排序时，跟随全局默认排序设置
    if (!storedSort.value) {
      sortBy.value = val
    }
  },
)

watch(
  () => prefs.value.posterDensity,
  (val) => {
    posterDensity.value = val
  },
)

const posterGridDensityClass = computed(() => {
  if (posterDensity.value === 'compact') return 'dense'
  if (posterDensity.value === 'large') return 'density-large'
  return ''
})

const artworkOptions = [
  { key: 'poster', label: '海报', icon: GridOutline },
  { key: 'thumb', label: '缩略图', icon: ImageOutline },
  { key: 'logo', label: '徽标', icon: TextOutline },
  { key: 'banner', label: '横幅', icon: ImagesOutline },
] as const
const densityOptions = [
  { key: 'compact', label: '紧凑' },
  { key: 'normal', label: '标准' },
  { key: 'large', label: '大图' },
] as const
const shelfArtworkViews = useStorage<Record<string, ArtworkView>>('anikino-shelf-artwork-views', {})
const shelfArtworkKey = computed(() => props.mode === 'library' && props.shelfId && props.shelfSourceId
  ? JSON.stringify([props.shelfSourceId, props.shelfId]) : '')
const currentArtworkOption = computed(() => artworkOptions.find(option =>
  option.key === shelfArtworkViews.value[shelfArtworkKey.value],
) ?? artworkOptions[0])
const layoutMenuOpen = ref(false)
const artworkGridClass = computed(() => `${posterGridDensityClass.value} artwork-${currentArtworkOption.value.key}`)

// 视图按播放源和媒体库保存，避免同名库互相影响。
function selectArtworkView(view: ArtworkView) {
  const key = shelfArtworkKey.value
  if (key) shelfArtworkViews.value = { ...shelfArtworkViews.value, [key]: view }
}

const sortOptions: { label: string; key: LibrarySortKey; defaultAsc?: boolean }[] = [
  { label: 'IMDb / 社区评分', key: 'rating' },
  { label: '上次发布集日期', key: 'lastEpisodeReleased' },
  { label: '上次添加集日期', key: 'lastEpisodeAdded' },
  { label: '加入日期', key: 'updated' },
  { label: '发行日期', key: 'premiered' },
  { label: '家长分级', key: 'officialRating', defaultAsc: true },
  { label: '导演', key: 'director', defaultAsc: true },
  { label: '年份', key: 'year' },
  { label: '影评人评分', key: 'criticRating' },
  { label: '播放日期', key: 'lastPlayed' },
  { label: '播放时长', key: 'runtime' },
  { label: '标题', key: 'title', defaultAsc: true },
  { label: '随机', key: 'random' },
]

const pagedShelfSource = computed(() => Boolean(props.shelfId) && supportsShelfPaging(props.shelfSourceType, props.shelfNativePaging))
const serverShelfFilters = computed(() => Boolean(props.shelfId) && (props.shelfNativeFilters || supportsShelfFilters(props.shelfSourceType)))
const sortDropdownOptions = computed(() => sortOptions.filter(option =>
  props.shelfId ? supportsShelfSort(props.shelfSourceType || '', option.key) : option.key !== 'lastEpisodeReleased',
))
const effectiveSort = computed(() => sortDropdownOptions.value.some(option => option.key === sortBy.value) ? sortBy.value : 'updated')
const currentSortLabel = computed(
  () => sortDropdownOptions.value.find(option => option.key === effectiveSort.value)?.label ?? '加入日期',
)

function handleSelectSort(opt: { key: LibrarySortKey; defaultAsc?: boolean }) {
  if (opt.key === 'random') {
    sortBy.value = 'random'
    randomSeed.value = Math.floor(Math.random() * 1_000_000) + 1
    storedSort.value = { by: 'random', asc: sortAsc.value }
    sortMenuOpen.value = false
    return
  }
  if (sortBy.value === opt.key) {
    sortAsc.value = !sortAsc.value
  } else {
    sortBy.value = opt.key
    sortAsc.value = Boolean(opt.defaultAsc)
  }
  storedSort.value = { by: sortBy.value, asc: sortAsc.value }
  sortMenuOpen.value = false
}

function toggleSortAsc() {
  sortBy.value = effectiveSort.value
  sortAsc.value = !sortAsc.value
  storedSort.value = { by: sortBy.value, asc: sortAsc.value }
}

// 原生随机查询和本机索引可以直接选片，其余来源需要确切的分页总数。
const shelfRandomAvailable = computed(() => {
  if (!props.shelfId) return true
  const native = props.shelfNativeRandom || supportsShelfFilters(props.shelfSourceType) || props.shelfSourceType === 'plex' || props.shelfSourceType === 'anirss'
  if (native) return !props.shelfTotalExact || Boolean(props.shelfTotal)
  return props.shelfTotalExact && Boolean(props.shelfTotal)
})

function pickRandomItem() {
  if (props.shelfId) {
    if (props.shelfPageOrder) emit('pick-random-shelf-item')
    return
  }
  const list = filteredItems.value
  if (list.length === 0) return
  const picked = list[Math.floor(Math.random() * list.length)]
  emit('open-detail', picked.sourceId, picked.id)
}

const genreOptions = computed(() => {
  const set = new Set<string>()
  for (const it of props.items) {
    for (const g of it.genres || []) set.add(g)
  }
  return Array.from(set).sort().map((g) => ({ label: g, value: g }))
})

const yearOptions = computed(() => {
  const lastYear = new Date().getFullYear() + 1
  const set = new Set<number>(Array.from({ length: lastYear - 1899 }, (_, i) => lastYear - i))
  for (const it of props.items) {
    if (it.year > 0) set.add(it.year)
  }
  return Array.from(set)
    .sort((a, b) => b - a)
    .map((y) => ({ label: `${y} 年`, value: y }))
})

const isFavoritesView = computed(
  () => props.mode === 'favorites' || (props.mode === 'library' && props.shelfSubTab === 'favorites'),
)
// 聚合收藏的每张封面都标记实际来源，关闭合并时也能区分同名作品。
const showFavoriteSource = computed(() => isFavoritesView.value && props.aggregateSources)

const baseFilteredItems = computed(() => {
  let list = props.items
  if (props.shelfPageOrder || props.shelfRecordMode) return list
  if (isFavoritesView.value) {
    list = list.filter((it) => it.favorite)
  }
  if (props.mode === 'library' && props.shelfSubTab === 'continue') {
    const cwSet = new Set(props.continueWatching.map((c) => c.item.id))
    list = list.filter((it) => cwSet.has(it.id))
  }
  if (props.actorFilter) {
    const target = props.actorFilter
    list = list.filter((it) => props.remoteSearchKeys?.has(JSON.stringify([it.sourceId, it.id])) || (it.actors || []).some((a) => a.name === target))
  }
  if (selectedMediaType.value) {
    list = list.filter((it) => it.mediaType === selectedMediaType.value)
  }
  if (selectedGenre.value) {
    list = list.filter((it) => (it.genres || []).includes(selectedGenre.value!))
  }
  if (selectedYear.value) {
    list = list.filter((it) => it.year === selectedYear.value)
  }
  if (selectedWatched.value === 'watched') {
    list = list.filter((it) => it.played)
  } else if (selectedWatched.value === 'unwatched') {
    list = list.filter((it) => !it.played)
  }
  if (selectedMinRating.value) {
    list = list.filter((it) => (it.rating || 0) >= selectedMinRating.value!)
  }
  if (props.keyword.trim()) {
    list = list.filter((it) => props.remoteSearchKeys?.has(JSON.stringify([it.sourceId, it.id])) || matchMediaItem(it, props.keyword))
  }
  return list
})

// 每次筛选都作为查询参数发送，列表只接收当前视口需要的数据页。
const shelfQuery = computed<ShelfPageOrder | undefined>(() => {
  if (!pagedShelfSource.value) return
  const filter: ShelfFilter = {}
  if (serverShelfFilters.value) {
    if (selectedGenre.value) filter.genre = selectedGenre.value
    if (selectedYear.value) filter.year = selectedYear.value
    if (selectedWatched.value !== 'all') filter.played = selectedWatched.value
    if (selectedMinRating.value) filter.minRating = selectedMinRating.value
    if (props.keyword.trim()) filter.keyword = props.keyword.trim()
    if (isFavoritesView.value) filter.favorite = true
    if (props.shelfSubTab === 'continue') filter.resumable = true
  } else if ((props.shelfNativeKeyword || props.shelfSourceType === 'plex' || props.shelfSourceType === 'anirss') && props.keyword.trim() && !isFavoritesView.value && props.shelfSubTab !== 'continue') {
    filter.keyword = props.keyword.trim()
  } else if (isFavoritesView.value || props.keyword.trim() || props.shelfSubTab === 'continue') {
    // 没有服务器筛选能力的播放源只对已有预览提供本地筛选。
    return
  }
  return { by: effectiveSort.value, asc: effectiveSort.value === sortBy.value && sortAsc.value, filter }
})

watch(
  [shelfQuery, () => props.shelfSourceId, () => props.shelfId, () => props.visible, () => props.shelfSubTab, () => props.shelfRecordMode],
  ([order, sourceId, shelfId, visible, subTab, records]) => {
    if (visible === false || records || props.mode !== 'library' || !sourceId || !shelfId ||
        subTab === 'folders' || subTab === 'collections') return
    emit('shelf-query', sourceId, shelfId, order)
  },
  { immediate: true },
)

// 二级媒体库标题排序时的首字母拼音自动滚动定位（# + A-Z）
const ALPHA_KEYS = ['#', ...'ABCDEFGHIJKLMNOPQRSTUVWXYZ'.split('')]
const activeInitial = ref<string>('')
const alphaToastLetter = ref<string>('')
const highlightedInitial = ref<string>('')
const alphaScrubbing = ref(false)
const alphaToastDelay = ref(680)
const alphaHighlightDelay = ref(1800)
const { start: startAlphaToastTimer, stop: stopAlphaToastTimer } = useTimeoutFn(
  () => {
    if (!alphaScrubbing.value) {
      alphaToastLetter.value = ''
    }
  },
  alphaToastDelay,
  { immediate: false },
)
const { start: startAlphaHighlightTimer, stop: stopAlphaHighlightTimer } = useTimeoutFn(
  () => {
    if (!alphaScrubbing.value) {
      highlightedInitial.value = ''
    }
  },
  alphaHighlightDelay,
  { immediate: false },
)
let alphaScrollLockUntil = 0
let alphaRafId = 0

const showAlphaIndexRail = computed(
  () =>
    props.mode === 'library' &&
    props.shelfSubTab !== 'folders' &&
    props.shelfSubTab !== 'collections' &&
    effectiveSort.value === 'title' &&
    (!props.shelfPageOrder || nativeTitleIndex.value) &&
    (props.shelfTotal ?? baseFilteredItems.value.length) > 0,
)

const alphaDisplayKeys = computed(() => (sortAsc.value ? ALPHA_KEYS : [...ALPHA_KEYS].reverse()))
const nativeTitleIndex = computed(() => props.shelfSourceType === 'emby' && props.shelfPageOrder?.by === 'title' &&
  !Object.keys(props.shelfPageOrder.filter).length)

// Emby 分页按服务端排序名划分索引，本地全量浏览仍使用拼音。
function shelfTitleInitial(item: MediaItem) {
  if (!nativeTitleIndex.value) return getTitleInitial(item)
  const first = (item.sortName || item.title).trim().charAt(0).toUpperCase()
  return /^[A-Z]$/.test(first) ? first : '#'
}

const initialCountMap = computed<Record<string, number>>(() => {
  const counts: Record<string, number> = {}
  if (!showAlphaIndexRail.value || nativeTitleIndex.value) return counts
  for (const it of baseFilteredItems.value) {
    const ch = getTitleInitial(it)
    counts[ch] = (counts[ch] || 0) + 1
  }
  return counts
})

const filteredItems = computed(() => {
  const list = baseFilteredItems.value
  const dir = sortAsc.value ? 1 : -1
  const key = effectiveSort.value
  const seed = randomSeed.value
  const sourceType = list[0]?.sourceType
  if (props.shelfPageOrder || props.shelfRecordMode) return list
  // Emby / Jellyfin 可按最新内容排序，但不一定返回对应日期。二级媒体库保留接口的分页顺序。
  if (key === 'lastEpisodeAdded' && props.mode === 'library' && props.shelfId &&
      (sourceType === 'emby' || sourceType === 'jellyfin')) {
    return sortAsc.value ? [...list].reverse() : list
  }
  return [...list].sort((a, b) => {
    switch (key) {
      case 'random':
        return stableHash(a.sourceId + ':' + a.id, seed) - stableHash(b.sourceId + ':' + b.id, seed)
      case 'rating':
        return ((a.rating || 0) - (b.rating || 0)) * dir
      case 'criticRating':
        return ((a.criticRating || 0) - (b.criticRating || 0)) * dir
      case 'lastEpisodeAdded':
        return ((a.lastEpisodeAddedAt || a.updatedAt || 0) - (b.lastEpisodeAddedAt || b.updatedAt || 0)) * dir
      case 'updated':
        return ((a.dateAdded || a.updatedAt || 0) - (b.dateAdded || b.updatedAt || 0)) * dir
      case 'premiered':
        return (a.premiered || '').localeCompare(b.premiered || '') * dir
      case 'year':
        return ((a.year || 0) - (b.year || 0)) * dir
      case 'lastPlayed':
        return ((a.lastPlayedAt || 0) - (b.lastPlayedAt || 0)) * dir
      case 'runtime':
        return ((a.runtime || 0) - (b.runtime || 0)) * dir
      case 'officialRating':
        return (a.officialRating || 'ZZZ').localeCompare(b.officialRating || 'ZZZ') * dir
      case 'director':
        return (a.director || 'ZZZ').localeCompare(b.director || 'ZZZ', 'zh-CN') * dir
      case 'title':
      default:
        return getTitleSortKey(a).localeCompare(getTitleSortKey(b)) * dir
    }
  })
})

// 按排序数据定位每个首字母的第一张海报，不依赖对应 DOM 已挂载。
const firstItemIndexByInitial = computed<Record<string, number>>(() => {
  const map: Record<string, number> = {}
  if (!showAlphaIndexRail.value || nativeTitleIndex.value) return map
  filteredItems.value.forEach((item, index) => {
    const ch = shelfTitleInitial(item)
    if (map[ch] === undefined) map[ch] = index
  })
  return map
})

function itemAlphaAnchor(item: MediaItem): string | undefined {
  if (!showAlphaIndexRail.value) return undefined
  const ch = shelfTitleInitial(item)
  return filteredItems.value[firstItemIndexByInitial.value[ch]] === item ? ch : undefined
}

function showAlphaToast(letter: string) {
  alphaToastLetter.value = letter
  highlightedInitial.value = letter
  alphaToastDelay.value = 680
  alphaHighlightDelay.value = 1800
  startAlphaToastTimer()
  startAlphaHighlightTimer()
}

function isAlphaHighlighted(item: MediaItem): boolean {
  return Boolean(showAlphaIndexRail.value && highlightedInitial.value && shelfTitleInitial(item) === highlightedInitial.value)
}

function isAlphaFirstHighlighted(item: MediaItem): boolean {
  return Boolean(isAlphaHighlighted(item) && itemAlphaAnchor(item) === highlightedInitial.value)
}

function scrollToInitial(letter: string, instant = false) {
  if (nativeTitleIndex.value) {
    if (!props.shelfTitlePrefixes?.includes(letter)) return
    activeInitial.value = letter
    showAlphaToast(letter)
    alphaScrollLockUntil = Date.now() + 500
    emit('jump-shelf-title', letter)
    return
  }
  if (!initialCountMap.value[letter]) return
  const container = pageScrollRef.value
  if (!container) return
  let targetTop: number
  if (useVirtualPosters.value && posterGridRef.value) {
    const index = firstItemIndexByInitial.value[letter]
    if (index === undefined) return
    targetTop = posterItemTop(index)
  } else {
    const escaped = letter === '#' ? '\\#' : letter
    const target = container.querySelector<HTMLElement>(`[data-alpha-anchor="${escaped}"]`)
    if (!target) return
    targetTop = container.scrollTop + target.getBoundingClientRect().top - container.getBoundingClientRect().top
  }
  const top = Math.max(0, targetTop - 96)

  activeInitial.value = letter
  alphaScrollLockUntil = Date.now() + (instant ? 120 : 480)
  showAlphaToast(letter)
  container.scrollTo({ top, behavior: instant ? 'auto' : 'smooth' })
}

function syncActiveInitialFromScroll() {
  if (!showAlphaIndexRail.value || Date.now() < alphaScrollLockUntil) return
  const container = pageScrollRef.value
  if (!container) return
  if (useVirtualPosters.value && posterGridRef.value) {
    const end = posterRowEndIndex(container.scrollTop + 136)
    if (nativeTitleIndex.value) {
      const item = shelfItemAt(end)
      if (item) activeInitial.value = shelfTitleInitial(item)
      return
    }
    const first = Object.entries(firstItemIndexByInitial.value)
    let current = first[0]?.[0]
    for (const [letter, index] of first) {
      if (index > end) break
      current = letter
    }
    if (current) activeInitial.value = current
    return
  }
  const anchors = container.querySelectorAll<HTMLElement>('[data-alpha-anchor]')
  if (!anchors.length) return

  const containerTop = container.getBoundingClientRect().top
  const threshold = containerTop + 136
  let current = anchors[0].dataset.alphaAnchor || ''
  for (const el of anchors) {
    if (el.getBoundingClientRect().top <= threshold) {
      current = el.dataset.alphaAnchor || current
    } else {
      break
    }
  }
  if (current && activeInitial.value !== current) {
    activeInitial.value = current
  }
}

function scheduleAlphaScrollSync() {
  if (!showAlphaIndexRail.value || alphaRafId) return
  alphaRafId = requestAnimationFrame(() => {
    alphaRafId = 0
    syncActiveInitialFromScroll()
  })
}

function handleAlphaJump(letter: string, instant: boolean) {
  alphaScrubbing.value = instant
  scrollToInitial(letter, instant)
}

function handleAlphaScrubEnd() {
  alphaScrubbing.value = false
  alphaToastDelay.value = 420
  alphaHighlightDelay.value = 1600
  startAlphaToastTimer()
  startAlphaHighlightTimer()
}

watch(
  () => [showAlphaIndexRail.value, filteredItems.value.length, sortAsc.value, props.title] as const,
  async ([vis]) => {
    if (!vis) {
      activeInitial.value = ''
      alphaToastLetter.value = ''
      highlightedInitial.value = ''
      return
    }
    await nextTick()
    syncActiveInitialFromScroll()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  stopAlphaToastTimer()
  stopAlphaHighlightTimer()
  if (alphaRafId) cancelAnimationFrame(alphaRafId)
})

const DEFAULT_HOME_SECTION_ORDER = ['continue', 'schedule', 'mymedia', 'shelves'] as const
type HomeSectionKey = (typeof DEFAULT_HOME_SECTION_ORDER)[number]

// 按用户自定义排序与显隐配置过滤首页展示的媒体库（同时作用于「我的媒体」与下方海报行）
const visibleShelves = computed<MediaShelf[]>(() => {
  const hiddenSet = new Set(prefs.value.homeHiddenShelves || [])
  const orderList = prefs.value.homeShelfOrder || []
  const orderIdx = new Map<string, number>()
  orderList.forEach((k, idx) => orderIdx.set(k, idx))

  return props.shelves
    .map((sh, origIdx) => ({ sh, origIdx, key: shelfKey(sh) }))
    .filter((entry) => !hiddenSet.has(entry.key))
    .sort((a, b) => {
      const ia = orderIdx.has(a.key) ? (orderIdx.get(a.key) as number) : Number.MAX_SAFE_INTEGER
      const ib = orderIdx.has(b.key) ? (orderIdx.get(b.key) as number) : Number.MAX_SAFE_INTEGER
      if (ia !== ib) return ia - ib
      return a.origIdx - b.origIdx
    })
    .map((entry) => entry.sh)
})

// 来源恢复或晚到的媒体库插入时，正在浏览的海报行保持在原位。
watch(visibleShelves, () => {
  const container = pageScrollRef.value
  if (!container || props.mode !== 'home' || props.visible === false) return
  const anchor = captureBrowseAnchor(container, true)
  if (anchor) void nextTick(() => restoreBrowseAnchor(anchor))
})

const quarkPreviewItems = ref(new Map<string, MediaItem[]>())
const quarkPreviewTargets = new Map<Element, MediaShelf>()
const quarkPreviewVisible = new Map<Element, MediaShelf>()
let quarkPreviewObserver: IntersectionObserver | undefined
let quarkPreviewLoading = false
let quarkPreviewRevision = 0

// 只预取进到视口附近的夸克书架，一次读取一个目录。
async function loadVisibleQuarkPreview() {
  if (quarkPreviewLoading || props.visible === false) return
  const shelf = [...quarkPreviewVisible.values()].find(sh => !quarkPreviewItems.value.has(shelfKey(sh)))
  if (!shelf) return
  const key = shelfKey(shelf)
  const revision = quarkPreviewRevision
  quarkPreviewLoading = true
  try {
    const page = await App.browseShelfFolder(shelf.sourceId, shelf.id, '', 0)
    if (revision !== quarkPreviewRevision) return
    const items = (page.entries ?? []).flatMap(entry => entry.item ? [entry.item] : [])
    quarkPreviewItems.value.set(key, items.slice(0, 12))
  } catch {
    // 首页书架可继续打开，滚出视口后再进入时可重试预览。
    for (const [el, sh] of quarkPreviewVisible) {
      if (shelfKey(sh) === key) quarkPreviewVisible.delete(el)
    }
  } finally {
    quarkPreviewLoading = false
    void loadVisibleQuarkPreview()
  }
}

const vQuarkPreview: ObjectDirective<HTMLElement, MediaShelf> = {
  mounted(el, { value: shelf }) {
    if (shelf.sourceType !== 'quark' || shelf.items.length || typeof IntersectionObserver === 'undefined') return
    quarkPreviewTargets.set(el, shelf)
    quarkPreviewObserver ??= new IntersectionObserver(entries => {
      for (const entry of entries) {
        const observedShelf = quarkPreviewTargets.get(entry.target)
        if (entry.isIntersecting && observedShelf) quarkPreviewVisible.set(entry.target, observedShelf)
        else quarkPreviewVisible.delete(entry.target)
      }
      void loadVisibleQuarkPreview()
    }, { rootMargin: '160px 0px' })
    quarkPreviewObserver.observe(el)
  },
  unmounted(el) {
    quarkPreviewObserver?.unobserve(el)
    quarkPreviewTargets.delete(el)
    quarkPreviewVisible.delete(el)
  },
}

watch(() => props.shelves, () => {
  quarkPreviewRevision++
  quarkPreviewItems.value.clear()
  void loadVisibleQuarkPreview()
})
watch(() => props.visible, visible => {
  if (visible !== false) void loadVisibleQuarkPreview()
})
onBeforeUnmount(() => {
  quarkPreviewRevision++
  quarkPreviewObserver?.disconnect()
  quarkPreviewTargets.clear()
  quarkPreviewVisible.clear()
})

function shelfPreviewItems(shelf: MediaShelf) {
  return quarkPreviewItems.value.get(shelfKey(shelf)) ?? shelf.items
}

const heroSourceItems = computed<MediaItem[]>(() => {
  const enriched = new Map((props.aniRssHomeHero ?? []).map(item => [JSON.stringify([item.sourceId, item.id]), item]))
  const candidates = props.items.map(item => enriched.get(JSON.stringify([item.sourceId, item.id])) ?? item)
  const known = new Set(candidates.map(item => JSON.stringify([item.sourceId, item.id])))
  for (const [key, item] of enriched) {
    if (!known.has(key)) candidates.push(item)
  }
  if (candidates.some(item => item.backdropUrl || item.posterUrl)) return candidates
  const seen = new Set<string>()
  const out: MediaItem[] = []
  for (const sh of visibleShelves.value.length > 0 ? visibleShelves.value : props.shelves) {
    for (const it of sh.items || []) {
      const k = `${it.sourceId}:${it.id}`
      if (!seen.has(k) && (it.backdropUrl || it.posterUrl)) {
        seen.add(k)
        out.push(it)
      }
    }
  }
  if (out.length === 0) {
    for (const cw of props.continueWatching) {
      const it = cw.item
      const k = `${it.sourceId}:${it.id}`
      if (!seen.has(k) && (it.backdropUrl || it.posterUrl)) {
        seen.add(k)
        out.push(it)
      }
    }
  }
  return out
})

const hasHeroArtwork = computed(() => heroSourceItems.value.length > 0)
const showHeroBlock = computed(
  () => props.mode === 'home' && prefs.value.homeShowHero && hasHeroArtwork.value && !props.keyword && !props.actorFilter,
)

// 首屏任一分区完成加载或已从缓存恢复时，直接显示现有内容。
const showHomeLoading = computed(() =>
  props.mode === 'home' && !props.keyword && !props.actorFilter && props.loading &&
  props.items.length === 0 && props.shelves.length === 0 && props.continueWatching.length === 0 &&
  !props.aniRssHomeHero?.length && !props.schedule.some(day => day.items?.length),
)

const showContinueBlock = computed(
  () => props.mode === 'home' && prefs.value.homeShowContinue && props.continueWatching.length > 0 && !props.keyword && !props.actorFilter,
)

const groupAcrossSources = useCrossSourceGrouping()
const openContinueMenu = ref<ContinueWatchingItem | null>(null)

// 续播快照可能没有年份和元数据 ID，优先使用页面已加载的同源作品补全。
const continueCatalog = computed(() => {
  const entries = new Map<string, MediaItem>()
  for (const item of [...props.items, ...props.shelves.flatMap(shelf => shelf.items || [])]) {
    const key = JSON.stringify([item.sourceId, item.id])
    if (!entries.has(key)) entries.set(key, item)
  }
  return entries
})

// 仅补全作品身份，播放仍使用续播记录原有的分集和进度。
function continueIdentity(item: MediaItem) {
  return catalogWorkIdentity(item, continueCatalog.value.get(JSON.stringify([item.sourceId, item.id])))
}

const continueCards = computed(() => {
  const groups = groupAcrossSources.value
    ? groupContinueWatching(props.continueWatching, continueIdentity)
    : props.continueWatching.map(entry => [entry])
  return groups.map(([primary, ...alternatives]) => ({ primary, alternatives }))
})
const continueMultiSourceItems = computed(() => new Set(
  props.continueWatching.map(entry => entry.item).filter(item =>
    props.continueWatching.some(({ item: other }) =>
      other.sourceId !== item.sourceId && alternateWorkMatch(continueIdentity(item), continueIdentity(other)) > 0,
    ),
  ),
))
const sourceNames = computed(() => new Map(props.sources?.map(source => [source.id, source.name])))

// 聚合首页的媒体库展示名称以来源开头，保留原始名称供打开、扫描和刮削使用。
function homeShelfTitle(shelf: MediaShelf) {
  const sourceName = props.aggregateSources ? sourceNames.value.get(shelf.sourceId) : undefined
  return formatShelfTitle(shelf.title, sourceName)
}

// 来源菜单使用分季集号和该来源自己的续播位置。
function continueChoice(entry: ContinueWatchingItem, primary: boolean): SourceChoice {
  const { item, season, episode, episodeTitle, positionSec, historyId } = entry
  const episodeLabel = season > 0 && episode > 0
    ? `S${String(season).padStart(2, '0')}E${String(episode).padStart(2, '0')}`
    : episodeTitle || item.title
  return {
    key: JSON.stringify([item.sourceId, historyId]),
    name: sourceNames.value.get(item.sourceId) || item.sourceId,
    sourceType: item.sourceType,
    description: `${episodeLabel} · ${formatClock(positionSec)}`,
    badge: primary ? '最近观看' : undefined,
  }
}

// 海报选源保留各来源自己的作品名称和发布信息。
function posterSourceChoice(item: MediaItem, primary: boolean): SourceChoice {
  return {
    key: JSON.stringify([item.sourceId, item.id]),
    name: sourceNames.value.get(item.sourceId) || item.sourceId,
    sourceType: item.sourceType,
    description: sourceWorkDescription(item),
    badge: primary ? '主卡' : undefined,
  }
}

// 在来源菜单里直接续播该来源的分集，缺少分集时打开该来源的详情。
function playContinueEntry(entry: ContinueWatchingItem) {
  openContinueMenu.value = null
  const { item, episodeId } = entry
  if (episodeId) emit('quick-play', item.sourceId, item.id, episodeId)
  else emit('open-detail', item.sourceId, item.id)
}
const showScheduleBlock = computed(
  () => props.mode === 'home' && prefs.value.homeShowSchedule && props.schedule.length > 0 && !props.keyword && !props.actorFilter,
)
const showMyMediaBlock = computed(
  () => props.mode === 'home' && prefs.value.homeShowMyMedia && visibleShelves.value.length > 0 && !props.keyword && !props.actorFilter,
)

const ANIRSS_SHELF_IDS = new Set(['recent', 'watching', 'ova', 'all'])

function isCustomArtShelf(sh: MediaShelf): boolean {
  return (
    sh.id.startsWith('local-dir:') ||
    sh.sourceType === 'anirss' ||
    ANIRSS_SHELF_IDS.has(sh.id)
  )
}

// 为本地 / 网盘（OpenList / WebDAV / SMB / NFS）与 ANI-RSS 媒体库抽取最多 9 张竖版海报生成艺术封面，
// 同时优先跨媒体库错开选图避免撞图。
const shelfFanPostersMap = computed<Record<string, { posters: string[]; ambient: string }>>(() => {
  const result: Record<string, { posters: string[]; ambient: string }> = {}
  const globalUsed = new Set<string>()

  for (const sh of visibleShelves.value) {
    if (!isCustomArtShelf(sh)) continue
    const key = `${sh.sourceId}:${sh.id}`
    const candidates: string[] = []
    const localSeen = new Set<string>()
    let ambient = ''
    for (const it of sh.items || []) {
      if (!ambient) {
        ambient = (it.backdropUrl || it.posterUrl || '').trim()
      }
      const p = (it.posterUrl || '').trim()
      if (!p || localSeen.has(p)) continue
      localSeen.add(p)
      candidates.push(p)
    }
    if (candidates.length < 2) continue

    const picked: string[] = []
    for (const url of candidates) {
      if (picked.length >= 9) break
      if (!globalUsed.has(url)) {
        picked.push(url)
        globalUsed.add(url)
      }
    }
    if (picked.length < 9) {
      for (const url of candidates) {
        if (picked.length >= 9) break
        if (!picked.includes(url)) {
          picked.push(url)
        }
      }
    }
    // 不足 9 张时按序补齐 9 格，保证倾斜海报墙与经典斜墙饱满不留黑洞
    const baseLen = picked.length
    while (picked.length < 9 && baseLen > 0) {
      picked.push(picked[picked.length % baseLen])
    }
    result[key] = { posters: picked, ambient: ambient || picked[0] }
  }
  return result
})

const myMediaCoverStyle = computed(() => prefs.value.myMediaCoverStyle || 'wall')

function getShelfFanCard(sh: MediaShelf) {
  return shelfFanPostersMap.value[`${sh.sourceId}:${sh.id}`] || null
}
const showShelvesBlock = computed(
  () => props.mode === 'home' && visibleShelves.value.length > 0 && !props.keyword && !props.actorFilter,
)
const homeSourceWarnings = computed(() => {
  if (props.mode !== 'home' || props.keyword || props.actorFilter || !props.homeShelfFailures?.size) return []
  return (props.sources ?? []).filter(source => props.homeShelfFailures?.has(source.id)).map(source => ({
    id: source.id,
    name: source.name,
    firstShelf: visibleShelves.value.find(shelf => shelf.sourceId === source.id),
  }))
})
const sourceWarningRows = computed(() => new Map(
  homeSourceWarnings.value.flatMap(warning => warning.firstShelf ? [[shelfKey(warning.firstShelf), warning] as const] : []),
))
const showHomeShelfArea = computed(() => showShelvesBlock.value || homeSourceWarnings.value.length > 0)

const normalizedHomeSectionOrder = computed<HomeSectionKey[]>(() => {
  const seen = new Set<HomeSectionKey>()
  const out: HomeSectionKey[] = []
  for (const raw of prefs.value.homeSectionOrder || []) {
    if ((DEFAULT_HOME_SECTION_ORDER as readonly string[]).includes(raw) && !seen.has(raw as HomeSectionKey)) {
      seen.add(raw as HomeSectionKey)
      out.push(raw as HomeSectionKey)
    }
  }
  for (const def of DEFAULT_HOME_SECTION_ORDER) {
    if (!seen.has(def)) out.push(def)
  }
  return out
})

const homeSectionOrderMap = computed<Record<HomeSectionKey, number>>(() => {
  const m = { continue: 0, schedule: 1, mymedia: 2, shelves: 3 }
  normalizedHomeSectionOrder.value.forEach((k, idx) => {
    m[k] = idx
  })
  return m
})

const firstVisibleHomeSection = computed<HomeSectionKey | null>(() => {
  const visibility: Record<HomeSectionKey, boolean> = {
    continue: showContinueBlock.value,
    schedule: showScheduleBlock.value,
    mymedia: showMyMediaBlock.value,
    shelves: showHomeShelfArea.value,
  }
  for (const key of normalizedHomeSectionOrder.value) {
    if (visibility[key]) return key
  }
  return null
})

function homeSectionTopClass(key: HomeSectionKey) {
  if (firstVisibleHomeSection.value !== key) return undefined
  return showHeroBlock.value ? 'continue-first-shelf' : 'home-no-hero-top'
}

// 全库和当前播放源搜索共用结果区，二级媒体库保留原来的本地筛选界面。
const showSearchHeader = computed(() => Boolean(props.keyword.trim()) && (props.mode !== 'library' || !props.shelfId))
const isShelfBrowser = computed(() => props.mode === 'library' && Boolean(props.shelfId) &&
  (props.shelfSubTab === 'folders' || props.shelfSubTab === 'collections'))

// 合集和文件夹使用各自的请求状态。普通媒体库已有海报时继续显示网格。
const showPageLoading = computed(() =>
  showHomeLoading.value ||
  (props.mode === 'favorites' && !showSearchHeader.value && props.loading && filteredItems.value.length === 0) ||
  (props.mode === 'library' && Boolean(props.shelfId) && !isShelfBrowser.value && props.loading && props.items.length === 0),
)
const searchBusy = computed(() => showSearchHeader.value && (props.searchPending || (props.loading && filteredItems.value.length === 0)))
const searchWaitingForResults = computed(() =>
  filteredItems.value.length === 0 && (searchBusy.value || Boolean(props.actorFilter && props.searchPending)),
)
const showSearchLogo = ref(false)

// 首批搜索结果较慢时才显示图标，连续输入或收到结果时取消本轮等待。
watch([searchWaitingForResults, () => props.keyword.trim(), () => props.actorFilter], ([waiting], _, onCleanup) => {
  showSearchLogo.value = false
  if (!waiting) return
  const timer = window.setTimeout(() => { showSearchLogo.value = true }, 400)
  onCleanup(() => window.clearTimeout(timer))
}, { immediate: true })

const openPosterSourceMenu = ref('')
const posterCards = computed(() => {
  const items = filteredItems.value
  const groups = groupAcrossSources.value && (showSearchHeader.value || showFavoriteSource.value)
    ? groupCrossSourceWorks(items, item => item)
    : items.map(item => [item])
  return groups.map(([item, ...alternatives]) => ({ key: JSON.stringify([item.sourceId, item.id]), item, alternatives }))
})

// 服务端分页按绝对索引保留全库高度，本地完整列表沿用原有网格。
const indexedShelfCount = computed(() => props.shelfPageOrder ? props.shelfTotal : undefined)
const useVirtualPosters = computed(() => props.mode === 'library' && Boolean(props.shelfId) &&
  (indexedShelfCount.value !== undefined ? indexedShelfCount.value > 0 : posterCards.value.length >= 240))
const posterCardKeys = computed(() => indexedShelfCount.value === undefined ? posterCards.value.map(card => card.key) : [])
const {
  grid: posterGridRef,
  style: posterGridStyle,
  range: posterRange,
  scheduleMeasure: schedulePosterGridMeasure,
  restoreScrollAnchor: restorePosterScrollAnchor,
  itemTop: posterItemTop,
  rowEndIndex: posterRowEndIndex,
  measureNow: measurePosterGrid,
} = usePosterGridWindow(
  pageScrollRef, useVirtualPosters, computed(() => props.visible !== false), posterCardKeys,
  artworkGridClass, computed(() => prefs.value.showOriginalTitle),
  top => { savedScrollTop = top },
  indexedShelfCount,
)

// 根据绝对位置读取标准分页，缺页时由网格显示封面占位。
function shelfItemAt(index: number) {
  const start = shelfPageStart(index)
  return props.shelfPages?.get(start)?.[index - start]
}

const visiblePosterCards = computed(() => {
  const { start, end } = posterRange.value
  if (indexedShelfCount.value === undefined) return posterCards.value.slice(start, end)
  return Array.from({ length: Math.max(0, Math.min(end, indexedShelfCount.value) - start) }, (_, offset) => {
    const index = start + offset
    const item = shelfItemAt(index)
    return { key: JSON.stringify([index, item?.id]), item, alternatives: [] }
  })
})

// 换服务器排序、筛选或子视图时回到开头，追加页和静默刷新保留位置。
watch([shelfQuery, () => props.shelfSubTab], () => {
  if (!props.shelfId || props.visible === false) return
  const container = pageScrollRef.value
  if (container) container.scrollTop = 0
  savedScrollTop = 0
  showBackToTop.value = false
  schedulePosterGridMeasure()
})

// 标题跳转定位到目标的绝对行，滚动条和前后区间随即可以继续使用。
watch(() => props.shelfTitleJump, (jump) => {
  const container = pageScrollRef.value
  if (!jump || !container || !posterGridRef.value || props.visible === false) return
  measurePosterGrid()
  alphaScrollLockUntil = Date.now() + 500
  container.scrollTop = jump.index ? Math.max(0, posterItemTop(jump.index) - 96) : 0
  handlePageScroll()
  measurePosterGrid()
}, { flush: 'post' })

watch([posterRange, indexedShelfCount, posterGridRef, () => props.visible, () => props.loading], ([range, count, grid, visible, loading]) => {
  if (!count || visible === false || loading || !grid) return
  emit('load-shelf-range', range)
  scheduleAlphaScrollSync()
}, { flush: 'post' })

// 只在失败页的首个可见空位提供重试，普通补页没有进度提示。
function failedPageForSlot(offset: number) {
  const index = posterRange.value.start + offset
  const start = shelfPageStart(index)
  if ((offset === 0 || index === start) && props.shelfPageFailures?.has(start)) return start
  return undefined
}

// 当前行在数据块返回后才具备首字母，普通滚动和补页都更新索引高亮。
watch(visiblePosterCards, scheduleAlphaScrollSync)

// 海报卸载后收起依附于它的菜单，避免浮层留在滚动视口里。
watch(visiblePosterCards, (cards) => {
  if (!useVirtualPosters.value) return
  const contextKey = ctxMenuTarget.value?.posterGridKey
  if (ctxMenuShow.value && contextKey && !cards.some(card => card.key === contextKey)) ctxMenuShow.value = false
  if (openPosterSourceMenu.value && !cards.some(card => card.key === openPosterSourceMenu.value)) openPosterSourceMenu.value = ''
})

// 换关键词、退出页面或关闭合并时收起旧的来源菜单。
watch([() => props.keyword, () => props.visible, () => props.aggregateSources, isFavoritesView, groupAcrossSources], () => {
  openPosterSourceMenu.value = ''
  openContinueMenu.value = null
})

// 打开选中的来源，并把当前海报信息用作预览。
function openPosterSource(item: MediaItem) {
  openPosterSourceMenu.value = ''
  emit('open-detail', item.sourceId, item.id, item)
}

const favoriteChanges = new Set<string>()
const favoriteRemovalShow = ref(false)
const favoriteRemovalTitle = ref('')
const favoriteRemovalItems = ref<MediaItem[]>([])
const favoriteRemovalSelected = ref<string[]>([])
const favoriteRemovalPending = ref(false)

// 同名收藏可以使用相同的服务端作品 ID，选择和操作都按来源区分。
function favoriteKey(item: MediaItem) {
  return JSON.stringify([item.sourceId, item.id])
}

// 独立于海报是否折叠，使用当前可见的收藏候选及同一套跨源匹配规则。
const favoriteMenuSources = computed(() => {
  const item = ctxMenuTarget.value?.item
  if (!showFavoriteSource.value || !item?.favorite) return []
  const otherFavorites = props.items.filter(candidate =>
    candidate.favorite && candidate.sourceId !== item.sourceId && alternateWorkMatch(item, candidate) > 0,
  )
  return groupCrossSourceWorks([item, ...otherFavorites], candidate => candidate)[0]
})

// 单条与批量取消共用幂等删除，避免同一来源和作品并发切换。
async function persistFavoriteChange(item: MediaItem, remove: boolean) {
  const key = favoriteKey(item)
  if (favoriteChanges.has(key)) throw new Error('该来源的收藏正在更新')
  favoriteChanges.add(key)
  try {
    let fav = false
    if (remove) await App.removeFavorite(item.sourceId, item.id)
    else fav = await App.toggleFavorite(item.sourceId, item.id)
    item.favorite = fav
    return fav
  } finally {
    favoriteChanges.delete(key)
  }
}

// 单条操作沿用原有提示，批量操作由弹窗统一汇总结果。
async function updateFavoriteForItem(item: MediaItem, remove = false) {
  try {
    const fav = await persistFavoriteChange(item, remove)
    message.success(fav ? `已收藏「${item.title}」` : `已取消收藏「${item.title}」`)
    emit('refresh')
  } catch (err: any) {
    message.error(err?.message || '切换收藏失败')
  }
}

// 对话框固定这次右键选中的候选，默认只勾选封面所属来源。
function openFavoriteRemoval(items: MediaItem[]) {
  favoriteRemovalTitle.value = items[0].title
  favoriteRemovalItems.value = items
  favoriteRemovalSelected.value = [favoriteKey(items[0])]
  favoriteRemovalShow.value = true
}

// 并发取消已勾选的来源。部分失败时保留失败项供重试，成功项只刷新一次。
async function confirmFavoriteRemoval() {
  if (favoriteRemovalPending.value) return
  const selected = new Set(favoriteRemovalSelected.value)
  const targets = favoriteRemovalItems.value.filter(item => selected.has(favoriteKey(item)))
  if (!targets.length) return
  favoriteRemovalPending.value = true
  try {
    const results = await Promise.allSettled(targets.map(item => persistFavoriteChange(item, true)))
    const failed = targets.filter((_, index) => results[index].status === 'rejected')
    const succeededCount = targets.length - failed.length
    if (succeededCount) emit('refresh')
    if (failed.length) {
      const succeeded = new Set(targets.filter((_, index) => results[index].status === 'fulfilled').map(favoriteKey))
      favoriteRemovalItems.value = favoriteRemovalItems.value.filter(item => !succeeded.has(favoriteKey(item)))
      favoriteRemovalSelected.value = failed.map(favoriteKey)
      const sourceList = failed.map(item => sourceNames.value.get(item.sourceId) || item.sourceId).join('、')
      message.error(succeededCount
        ? `已取消 ${succeededCount} 个来源的收藏，「${sourceList}」取消失败`
        : `「${sourceList}」取消收藏失败`)
    } else {
      favoriteRemovalShow.value = false
      message.success(`已取消 ${succeededCount} 个来源的收藏`)
    }
  } finally {
    favoriteRemovalPending.value = false
  }
}

// 确认框标明要取消收藏的来源，分组中其他来源的收藏继续保留。
async function removeFavoriteFromSource(item: MediaItem) {
  openPosterSourceMenu.value = ''
  const name = sourceNames.value.get(item.sourceId) || item.sourceId
  const ok = await confirmAction({
    title: '取消收藏',
    content: `从「${name}」取消收藏《${item.title}》？`,
    tone: 'warning',
    confirmText: '取消收藏',
  })
  if (ok) await updateFavoriteForItem(item, true)
}
</script>

<template>
  <div
    ref="pageScrollRef"
    class="home-page"
    @scroll.passive="handlePageScroll"
    :class="{ 'has-shelf-scrollbar': shelfPageOrder }"
  >
    <!-- 演职员反查提示条 -->
    <div v-if="actorFilter" class="actor-filter-bar">
      <span>正在筛选演职员 / 声优相关作品：</span>
      <NTag type="info" round closable @close="emit('clear-actor')">{{ actorFilter }}</NTag>
    </div>

    <!-- 空状态：首页模式下只要货架、继续观看或追番表任意非空就不应误落入空态 -->
    <section
      v-if="
        !showSearchHeader && !isShelfBrowser && !homeSourceWarnings.length && !loading && !searchPending &&
        filteredItems.length === 0 &&
        (keyword.trim() || mode !== 'home' || (!showHeroBlock && shelves.length === 0 && continueWatching.length === 0 && schedule.length === 0))
      "
      class="empty-stage"
    >
      <div class="empty-card">
        <div class="empty-kicker">
          {{ hasSources && loadError && mode !== 'favorites' ? 'CONNECTION ISSUE' : 'ANIKINO CINEMA' }}
        </div>
        <h2>
          {{
            mode === 'favorites'
              ? '还没有收藏的作品'
              : keyword || selectedGenre || selectedYear || actorFilter
                ? '未找到匹配的作品'
                : hasSources && loadError
                  ? '无法连接播放源'
                  : hasSources
                    ? '当前播放源暂无作品'
                    : '开启你的沉浸式影院'
          }}
        </h2>
        <p>
          {{
            mode === 'favorites'
              ? '在任意作品详情页点击收藏按钮，即可将喜爱的番剧与电影加入此处。'
              : keyword || selectedGenre || selectedYear || actorFilter
                ? '没有符合当前搜索或筛选条件的作品，试试清除筛选条件。'
                : hasSources && loadError
                  ? '连接远端播放源失败，请检查网络连接、服务器状态或代理配置后重试。'
                  : hasSources
                    ? '当前播放源尚未返回任何作品，可尝试重新加载或在播放源管理中检查目录与刮削状态。'
                    : '添加本地刮削目录（支持 tvshow.nfo / movie.nfo 与外挂字幕）或接入 Emby / Jellyfin / Plex 播放源，立即构建剧场海报墙。'
          }}
        </p>
        <div v-if="hasSources && loadError && mode !== 'favorites' && !keyword && !actorFilter" class="empty-error-detail">
          {{ loadError }}
        </div>
        <div v-if="mode !== 'favorites' && !keyword && !actorFilter" class="empty-actions">
          <NButton v-if="hasSources" type="primary" size="large" round @click="emit('refresh')">
            <template #icon>
              <NIcon><RefreshOutline /></NIcon>
            </template>
            重新加载
          </NButton>
          <NButton
            :type="hasSources ? 'default' : 'primary'"
            :secondary="hasSources"
            size="large"
            round
            @click="emit('add-source')"
          >
            <template #icon>
              <NIcon><AddOutline /></NIcon>
            </template>
            {{ hasSources ? '管理播放源' : '添加播放源' }}
          </NButton>
        </div>
      </div>
    </section>

    <template v-else-if="mode === 'library' || !showPageLoading">
      <!-- 首页专属：全屏 100vh 移轴景深 Hero Banner -->
      <HomeHeroBanner
        v-if="showHeroBlock"
        :items="heroSourceItems"
        :is-dark="isDark"
        :auto-play="prefs.heroAutoPlay"
        :auto-play-sec="prefs.heroAutoPlaySec"
        :active="visible !== false"
        @open-detail="(sid, iid) => emit('open-detail', sid, iid)"
      />

      <!-- 首页可自由排序的模块流容器（继续观看 / 追番时间表 / 我的媒体 / 媒体库海报行） -->
      <div
        v-if="showContinueBlock || showScheduleBlock || showMyMediaBlock || showHomeShelfArea"
        class="home-sections-flow"
      >
      <!-- 首页模块：「继续观看」一列 16:9 横图卡片 -->
      <section
        v-if="showContinueBlock"
        class="shelf-section"
        :class="homeSectionTopClass('continue')"
        :style="{ order: homeSectionOrderMap.continue }"
      >
        <div class="section-head">
          <h3>继续观看</h3>
        </div>
        <HorizontalShelf :item-count="continueCards.length">
          <article
            v-for="{ primary: cw, alternatives } in continueCards"
            :key="JSON.stringify([cw.item.sourceId, cw.historyId])"
            class="continue-card"
            @click="emit('open-detail', cw.item.sourceId, cw.item.id)"
            @contextmenu.prevent="openCoverMenu($event, cw.item, cw.episodeId, true)"
          >
            <div class="continue-thumb">
              <img
                v-if="cw.item.backdropUrl || cw.item.posterUrl"
                :src="imageURL(cw.item.backdropUrl || cw.item.posterUrl)"
                :alt="cw.item.title"
                loading="lazy"
                decoding="async"
              />
              <!-- 浮层入口定位在封面内，保持卡片标题与网格高度一致。 -->
              <SourceChoicePopover
                v-if="alternatives.length"
                :show="visible !== false && openContinueMenu === cw"
                :options="[cw, ...alternatives].map((entry, index) => continueChoice(entry, index === 0))"
                @update:show="show => { openContinueMenu = show ? cw : null }"
                @select="index => playContinueEntry([cw, ...alternatives][index])"
              >
                <template #trigger>
                  <button
                    type="button"
                    class="card-source-badge"
                    :aria-expanded="openContinueMenu === cw"
                    :aria-label="`选择续播来源，共 ${alternatives.length + 1} 个`"
                    @click.stop
                  >
                    <SourceTypeIcon :type="cw.item.sourceType" :size="16" :radius="8" />
                    <span class="card-source-name">{{ sourceNames.get(cw.item.sourceId) || cw.item.sourceId }}</span>
                    <span class="card-source-count">+{{ alternatives.length }}</span>
                    <NIcon :size="11" aria-hidden="true"><ChevronDownOutline /></NIcon>
                  </button>
                </template>
              </SourceChoicePopover>
              <span
                v-else-if="continueMultiSourceItems.has(cw.item) || (groupAcrossSources && aggregateSources && (sources?.length ?? 0) > 1)"
                class="card-source-badge"
                :title="sourceNames.get(cw.item.sourceId)"
              >
                <SourceTypeIcon :type="cw.item.sourceType" :size="16" :radius="8" />
                <span class="card-source-name">{{ sourceNames.get(cw.item.sourceId) || cw.item.sourceId }}</span>
              </span>
              <span v-if="cw.completed" class="cw-done-badge" title="已看完">
                <NIcon :size="11"><CheckmarkOutline /></NIcon>
              </span>
              <button
                v-if="cw.episodeId"
                type="button"
                class="continue-play-btn"
                title="继续播放"
                @click.stop="emit('quick-play', cw.item.sourceId, cw.item.id, cw.episodeId)"
              >
                <NIcon :size="15"><PlayOutline /></NIcon>
              </button>
              <div v-if="cw.progressPct > 0 && !cw.completed" class="continue-bar">
                <NProgress type="line" :percentage="cw.progressPct" :show-indicator="false" :height="3" />
              </div>
            </div>
            <div class="continue-info">
              <div class="cw-title" :title="cw.item.title">{{ cw.item.title }}</div>

            </div>
          </article>
        </HorizontalShelf>
      </section>

      <!-- 首页模块：「今日更新 / 追番时间表」（聚合 ANI-RSS 在追周表） -->
      <AnimeScheduleSection
        v-if="showScheduleBlock"
        :schedule="schedule"
        :show-rating-badge="prefs.showRatingBadge"
        :top-class="homeSectionTopClass('schedule')"
        :order="homeSectionOrderMap.schedule"
        @open-detail="(sid, iid) => emit('open-detail', sid, iid)"
        @quick-play="(sid, iid, eid) => emit('quick-play', sid, iid, eid)"
        @contextmenu="(e, it) => openCoverMenu(e, it)"
      />

      <!-- 首页模块：「我的媒体」真实媒体库横向封面卡片 -->
      <section
        v-if="showMyMediaBlock"
        class="shelf-section"
        :class="homeSectionTopClass('mymedia')"
        :style="{ order: homeSectionOrderMap.mymedia }"
      >
        <div class="section-head">
          <h3>我的媒体</h3>
        </div>
        <HorizontalShelf :item-count="visibleShelves.length">
          <article
            v-for="sh in visibleShelves"
            :key="shelfKey(sh)"
            class="view-cover-card"
            @click="emit('open-shelf', sh)"
            @contextmenu.prevent="openShelfMenu($event, sh)"
          >
            <div class="view-cover-thumb">
              <MyMediaCoverCard
                :shelf="sh"
                :style-mode="myMediaCoverStyle"
                :posters="getShelfFanCard(sh)?.posters"
                :ambient="getShelfFanCard(sh)?.ambient"
              />
              <template v-if="getShelfScan(sh)">
                <div class="view-scan-badge" :title="getShelfScan(sh)?.message || '正在扫描媒体库...'">
                  <span class="scan-ring" aria-hidden="true" />
                  <span>{{ formatShelfScanShort(getShelfScan(sh)) }}</span>
                </div>
                <div class="view-scan-bar">
                  <div
                    class="view-scan-fill"
                    :class="{ indeterminate: (getShelfScan(sh)?.progress ?? -1) < 0 }"
                    :style="
                      (getShelfScan(sh)?.progress ?? -1) >= 0
                        ? { width: `${Math.round(getShelfScan(sh)?.progress ?? 0)}%` }
                        : undefined
                    "
                  />
                </div>
              </template>
            </div>
            <div class="view-cover-title" :title="homeShelfTitle(sh)">{{ homeShelfTitle(sh) }}</div>
          </article>
        </HorizontalShelf>
      </section>

      <!-- 首页下方：按每个媒体库分排的 Full-Bleed 横向竖版海报行（电影 > / 番剧 > / 动画电影 >） -->
      <div
        v-if="showHomeShelfArea"
        class="home-shelves-group"
        :style="{ order: homeSectionOrderMap.shelves }"
      >
        <section
          v-for="(sh, shIdx) in visibleShelves"
          :key="shelfKey(sh)"
          v-quark-preview="sh"
          :data-home-shelf-key="shelfKey(sh)"
          class="shelf-section poster-shelf-section"
          :class="shIdx === 0 ? homeSectionTopClass('shelves') : undefined"
        >
          <HomeSourceRetry
            v-if="sourceWarningRows.has(shelfKey(sh))"
            :source-name="sourceWarningRows.get(shelfKey(sh))!.name"
            :pending="homeShelfPending?.has(sh.sourceId) ?? false"
            @retry="emit('retry-home-source', sh.sourceId)"
          />
          <div
            class="section-head clickable"
            @click="emit('open-shelf', sh)"
            @contextmenu.prevent="openShelfMenu($event, sh)"
          >
            <h3>
              {{ homeShelfTitle(sh) }}
              <NIcon :size="14" class="head-chevron"><ChevronForwardOutline /></NIcon>
              <span
                v-if="getShelfScan(sh)"
                class="shelf-scan-pill"
                :title="getShelfScan(sh)?.message || '正在扫描媒体库...'"
              >
                <span class="scan-ring" aria-hidden="true" />
                <span>{{ formatShelfScanShort(getShelfScan(sh)) }}</span>
              </span>
            </h3>
          </div>
          <HorizontalShelf :item-count="shelfPreviewItems(sh).length">
            <PosterCard
              v-for="item in shelfPreviewItems(sh)"
              :key="item.id"
              :item="item"
              variant="shelf"
              :show-poster-badges="prefs.showPosterBadges"
              :show-rating-badge="prefs.showRatingBadge"
              :show-original-title="prefs.showOriginalTitle"
              @select="(it) => emit('open-detail', it.sourceId, it.id)"
              @contextmenu="(e, it) => openCoverMenu(e, it)"
            />
          </HorizontalShelf>
        </section>
        <section
          v-for="(warning, index) in homeSourceWarnings.filter(entry => !entry.firstShelf)"
          :key="warning.id"
          class="shelf-section"
          :class="!visibleShelves.length && index === 0 ? homeSectionTopClass('shelves') : undefined"
        >
          <HomeSourceRetry
            :source-name="warning.name"
            :pending="homeShelfPending?.has(warning.id) ?? false"
            @retry="emit('retry-home-source', warning.id)"
          />
        </section>
      </div>
      </div>

      <!-- 二级媒体库次级工具栏（文件夹与合集子视角下改由专属浏览组件自带导航栏接管） -->
      <section v-if="mode === 'library' && shelfSubTab !== 'folders' && shelfSubTab !== 'collections'" class="lib-toolbar">
        <div class="lib-toolbar-left">
          <div class="sort-capsule">
            <AppPopover
              v-model:show="sortMenuOpen"
              raw
              trigger="click"
              placement="bottom-start"
              :show-arrow="false"
              :offset="8"
              :style="{ padding: 0, background: 'transparent', boxShadow: 'none' }"
            >
              <template #trigger>
                <button type="button" class="sort-trigger">
                  <NIcon :size="14"><ReorderThreeOutline /></NIcon>
                  <span>{{ currentSortLabel }}</span>
                </button>
              </template>
              <div class="sort-popover rounded-popover">
                <div class="sort-pop-title">排序：</div>
                <button
                  v-for="opt in sortDropdownOptions"
                  :key="opt.key"
                  type="button"
                  class="sort-pop-item"
                  :class="{ active: effectiveSort === opt.key }"
                  @click="handleSelectSort(opt)"
                >
                  <span class="sort-pop-check">
                    <NIcon v-if="effectiveSort === opt.key" :size="14"><CheckmarkOutline /></NIcon>
                  </span>
                  <span class="sort-pop-label">{{ opt.label }}</span>
                  <span class="sort-pop-dir">
                    <template v-if="effectiveSort === opt.key && opt.key !== 'random'">
                      <NIcon :size="13">
                        <ArrowUpOutline v-if="sortAsc" />
                        <ArrowDownOutline v-else />
                      </NIcon>
                    </template>
                  </span>
                </button>
              </div>
            </AppPopover>
            <button
              v-if="sortBy !== 'random'"
              type="button"
              class="sort-dir-btn"
              :title="sortAsc ? '当前升序，点击切换降序' : '当前降序，点击切换升序'"
              @click="toggleSortAsc"
            >
              <NIcon :size="13">
                <ArrowUpOutline v-if="sortAsc" />
                <ArrowDownOutline v-else />
              </NIcon>
            </button>
          </div>
        </div>

        <div class="lib-toolbar-right">
          <AppPopover
            v-model:show="layoutMenuOpen"
            raw
            keyboard-menu
            trigger="click"
            placement="bottom-end"
            :show-arrow="false"
          >
            <template #trigger>
              <button
                type="button"
                class="lib-icon-btn"
                aria-label="媒体库显示设置"
                title="媒体库显示设置"
                :aria-expanded="layoutMenuOpen"
                aria-haspopup="menu"
              >
                <NIcon :size="15" :component="currentArtworkOption.icon" />
              </button>
            </template>
            <div class="sort-popover library-layout-menu rounded-popover" role="menu" aria-label="媒体库显示设置">
              <div v-if="shelfArtworkKey" class="library-layout-views" role="group" aria-label="视图">
                <div class="library-layout-heading" aria-hidden="true">视图</div>
                <button
                  v-for="option in artworkOptions"
                  :key="option.key"
                  class="sort-pop-item"
                  :class="{ active: currentArtworkOption.key === option.key }"
                  type="button"
                  role="menuitemradio"
                  :aria-checked="currentArtworkOption.key === option.key"
                  @click="selectArtworkView(option.key)"
                >
                  <NIcon :size="14" :component="option.icon" />
                  <span class="sort-pop-label">{{ option.label }}</span>
                  <NIcon v-if="currentArtworkOption.key === option.key" :size="14"><CheckmarkOutline /></NIcon>
                </button>
              </div>
              <div role="group" aria-label="密度">
                <div class="library-layout-heading" aria-hidden="true">密度</div>
                <div class="library-density-options">
                  <button
                    v-for="option in densityOptions"
                    :key="option.key"
                    class="library-density-option"
                    :class="{ active: posterDensity === option.key }"
                    type="button"
                    role="menuitemradio"
                    :aria-checked="posterDensity === option.key"
                    @click="posterDensity = option.key"
                  >
                    {{ option.label }}
                  </button>
                </div>
              </div>
            </div>
          </AppPopover>

          <AppPopover
            v-if="serverShelfFilters"
            trigger="click"
            placement="bottom-end"
          >
            <template #trigger>
              <button
                type="button"
                class="lib-icon-btn"
                :class="{ active: !!selectedGenre || !!selectedYear || selectedWatched !== 'all' || !!selectedMinRating }"
                title="多维筛选（类型 / 年份 / 状态 / 评分）"
              >
                <NIcon :size="15"><FunnelOutline /></NIcon>
              </button>
            </template>
            <div class="filter-popover">
              <div class="filter-pop-row">
                <span>类型</span>
                <NSelect
                  v-model:value="selectedGenre"
                  size="small"
                  clearable
                  placeholder="全部类型"
                  filterable
                  tag
                  :options="genreOptions"
                  style="width: 150px"
                />
              </div>
              <div class="filter-pop-row">
                <span>年份</span>
                <NSelect
                  v-model:value="selectedYear"
                  size="small"
                  clearable
                  placeholder="全部年份"
                  filterable
                  :options="yearOptions"
                  style="width: 150px"
                />
              </div>
              <div class="filter-pop-row">
                <span>状态</span>
                <NSelect
                  v-model:value="selectedWatched"
                  size="small"
                  :options="watchedFilterOptions"
                  style="width: 150px"
                />
              </div>
              <div class="filter-pop-row">
                <span>评分</span>
                <NSelect
                  v-model:value="selectedMinRating"
                  size="small"
                  clearable
                  placeholder="不限评分"
                  :options="minRatingOptions"
                  style="width: 150px"
                />
              </div>
              <NButton
                v-if="selectedGenre || selectedYear || selectedWatched !== 'all' || selectedMinRating"
                size="tiny"
                quaternary
                block
                @click="
                  selectedGenre = null;
                  selectedYear = null;
                  selectedWatched = 'all';
                  selectedMinRating = null
                "
              >
                重置筛选
              </NButton>
            </div>
          </AppPopover>

          <button
            type="button"
            class="lib-icon-btn"
            v-if="!shelfId || shelfPageOrder"
            :disabled="loading || shelfRandomPending || !shelfRandomAvailable"
            title="随机一部"
            @click="pickRandomItem"
          >
            <NIcon :size="15"><ShuffleOutline /></NIcon>
          </button>

          <template v-if="!showSearchHeader">
            <span v-if="shelfTotal !== undefined || !loading" class="lib-count-text">
              {{ shelfId && !shelfPageOrder && !shelfRecordMode ? '预览 · ' : '' }}{{ shelfTotalExact ? shelfTotal : filteredItems.length }} 项目
            </span>
          </template>
        </div>
      </section>

      <!-- 类型子视角：快捷类型胶囊筛选条 -->
      <section v-if="mode === 'library' && shelfSubTab === 'genres'" class="genre-chips-bar">
        <button
          type="button"
          class="genre-chip"
          :class="{ active: !selectedGenre }"
          @click="selectedGenre = null"
        >
          全部类型
        </button>
        <button
          v-for="g in genreOptions"
          :key="g.value"
          type="button"
          class="genre-chip"
          :class="{ active: selectedGenre === g.value }"
          @click="selectedGenre = selectedGenre === g.value ? null : g.value"
        >
          {{ g.label }}
        </button>
      </section>

      <!-- 文件夹层级浏览视图（Emby / Jellyfin / Plex / 本地 / 网盘全支持） -->
      <ShelfFolderBrowser
        v-if="mode === 'library' && shelfSubTab === 'folders' && shelfId"
        :source-id="shelfSourceId || ''"
        :shelf-id="shelfId"
        :shelf-title="title"
        :keyword="keyword"
        :grid-density-class="posterGridDensityClass"
        :show-poster-badges="prefs.showPosterBadges"
        :show-rating-badge="prefs.showRatingBadge"
        :show-original-title="prefs.showOriginalTitle"
        @open-detail="(sid, iid, preview) => emit('open-detail', sid, iid, preview)"
        @item-contextmenu="(e, it) => openCoverMenu(e, it)"
      />

      <!-- 真实合集视图（Emby/Jellyfin BoxSet、Plex Collections、本地按 TMDB 合集聚合） -->
      <ShelfCollectionsBrowser
        v-else-if="mode === 'library' && shelfSubTab === 'collections' && shelfId"
        :source-id="shelfSourceId || ''"
        :shelf-id="shelfId"
        :source-type="shelfSourceType"
        :keyword="keyword"
        :grid-density-class="posterGridDensityClass"
        :show-poster-badges="prefs.showPosterBadges"
        :show-rating-badge="prefs.showRatingBadge"
        :show-original-title="prefs.showOriginalTitle"
        @open-detail="(sid, iid) => emit('open-detail', sid, iid)"
        @item-contextmenu="(e, it) => openCoverMenu(e, it)"
      />

      <!-- 标准海报墙（二级媒体库 / 收藏 / 搜索结果，或无货架时兜底） -->
      <section
        v-else-if="!showPageLoading && (mode !== 'home' || shelves.length === 0 || keyword || actorFilter)"
        class="library-section"
        :class="{ 'top-safe': mode !== 'library' && !actorFilter, 'search-results-section': showSearchHeader }"
      >
        <div v-if="showSearchHeader" class="section-head search-results-head">
          <h3>搜索结果</h3>
          <div class="search-results-meta">
            <span v-if="posterCards.length" class="section-count">{{ posterCards.length }} 部作品</span>
            <span v-if="searchBusy" class="search-status-chip" :role="posterCards.length ? 'status' : undefined">
              搜索中
            </span>
            <span v-else-if="searchFailedSources && filteredItems.length" class="search-status-chip search-status-warning" role="status">
              <NIcon :size="14" aria-hidden="true"><WarningOutline /></NIcon>
              {{ searchFailedSources }} 个来源搜索失败
            </span>
          </div>
        </div>
        <div v-else-if="mode !== 'library'" class="section-head">
          <h3>{{ mode === 'favorites' ? '我的收藏' : '全部作品' }}</h3>
          <span class="section-count">{{ posterCards.length }} 项目</span>
        </div>

        <!-- 搜索等待使用独立描边，其他海报墙保留已有占位逻辑。 -->
        <div
          v-if="!showSearchHeader && !searchWaitingForResults && indexedShelfCount === undefined && loading && filteredItems.length === 0"
          class="poster-grid"
          :class="artworkGridClass"
          aria-hidden="true"
        >
          <div
            v-for="n in 24"
            :key="n"
            class="poster-card poster-sk-card"
            :style="{ animationDelay: `${(n % 8) * 45}ms` }"
          >
            <div class="poster-frame poster-sk-frame" />
            <div class="poster-info">
              <div class="poster-sk-line title" />
              <div class="poster-sk-line sub" />
            </div>
          </div>
        </div>

        <div v-else-if="showSearchHeader && !searchWaitingForResults && filteredItems.length === 0" class="search-empty" role="status">
          <div class="search-empty-card">
            <span class="search-empty-icon" :class="{ 'is-warning': Boolean(searchFailedSources) }" aria-hidden="true">
              <NIcon :size="24">
                <WarningOutline v-if="searchFailedSources" />
                <SearchOutline v-else />
              </NIcon>
            </span>
            <h4>{{ searchFailedSources ? '暂无可显示的结果' : `没有找到「${keyword.trim()}」` }}</h4>
            <p>
              {{ searchFailedSources
                ? `${searchFailedSources} 个来源搜索失败，请检查网络连接后再试。`
                : canSearchAll
                  ? '当前范围内未匹配到作品，可以尝试切换到全库搜索。'
                  : '试试更短的片名、英文/日文原名，或检查拼写。' }}
            </p>
            <div class="search-empty-actions">
              <button
                v-if="canSearchAll"
                type="button"
                class="search-empty-btn primary"
                @click="emit('search-all')"
              >
                <NIcon :size="14"><GlobeOutline /></NIcon>
                <span>在全库中搜索</span>
              </button>
              <button
                type="button"
                class="search-empty-btn secondary"
                @click="emit('clear-search')"
              >
                <NIcon :size="14"><CloseOutline /></NIcon>
                <span>清除搜索</span>
              </button>
            </div>
          </div>
        </div>

        <div
          v-else-if="!searchWaitingForResults"
          ref="posterGridRef"
          class="poster-grid poster-grid-ready"
          :class="[artworkGridClass, { 'is-virtual': useVirtualPosters, 'is-favorites': isFavoritesView }]"
          :style="posterGridStyle"
        >
          <template v-for="({ key, item, alternatives }, offset) in visiblePosterCards" :key="key">
            <!-- 分页返回前保留当前视图的封面轮廓，补页失败时在同一位置重试。 -->
            <div v-if="!item">
              <div class="poster-frame shelf-grid-placeholder">
                <NButton
                  v-if="failedPageForSlot(offset) !== undefined"
                  size="small"
                  secondary
                  :title="shelfPageFailures?.get(failedPageForSlot(offset)!)"
                  @click="emit('retry-shelf-page', failedPageForSlot(offset))"
                >
                  重试加载
                </NButton>
                <PosterPlaceholder v-else />
              </div>
            </div>
            <PosterCard
              v-else
              :data-shelf-card-key="key"
              :item="item"
              variant="grid"
              :artwork-view="currentArtworkOption.key"
              :show-poster-badges="prefs.showPosterBadges"
              :show-rating-badge="prefs.showRatingBadge"
              :show-original-title="prefs.showOriginalTitle"
              :alpha-anchor="itemAlphaAnchor(item)"
              :alpha-highlight="isAlphaHighlighted(item)"
              :alpha-first-highlight="isAlphaFirstHighlighted(item)"
              @select="it => emit('open-detail', it.sourceId, it.id, it)"
              @contextmenu="(e, it) => openCoverMenu(e, it, undefined, false, key)"
            >
              <template v-if="alternatives.length || showFavoriteSource" #cover-actions>
                <SourceChoicePopover
                  v-if="alternatives.length"
                  :show="visible !== false && openPosterSourceMenu === key"
                  :options="[item, ...alternatives].map((candidate, index) => posterSourceChoice(candidate, index === 0))"
                  @update:show="show => { openPosterSourceMenu = show ? key : '' }"
                  @select="index => openPosterSource([item, ...alternatives][index])"
                >
                  <template #trigger>
                    <button
                      type="button"
                      class="card-source-badge"
                      :aria-expanded="openPosterSourceMenu === key"
                      :aria-label="showFavoriteSource
                        ? `封面来自 ${sourceNames.get(item.sourceId) || item.sourceId}，共 ${alternatives.length + 1} 个来源`
                        : `选择播放源，共 ${alternatives.length + 1} 个`"
                      :title="showFavoriteSource ? sourceNames.get(item.sourceId) || item.sourceId : undefined"
                      @click.stop
                    >
                      <template v-if="showFavoriteSource">
                        <SourceTypeIcon :type="item.sourceType" :size="16" :radius="8" />
                        <span class="card-source-name">{{ sourceNames.get(item.sourceId) || item.sourceId }}</span>
                        <span class="card-source-count">+{{ alternatives.length }}</span>
                        <NIcon :size="11" aria-hidden="true"><ChevronDownOutline /></NIcon>
                      </template>
                      <template v-else>
                        <NIcon :size="13" aria-hidden="true"><LayersOutline /></NIcon>
                        {{ alternatives.length + 1 }} 源
                      </template>
                    </button>
                  </template>
                  <template v-if="isFavoritesView" #action="{ index, option }">
                    <NButton
                      quaternary
                      circle
                      size="tiny"
                      type="error"
                      :title="`取消「${option.name}」的收藏`"
                      :aria-label="`取消「${option.name}」的收藏`"
                      @click.stop="removeFavoriteFromSource([item, ...alternatives][index])"
                    >
                      <template #icon><NIcon><Heart /></NIcon></template>
                    </NButton>
                  </template>
                </SourceChoicePopover>
                <span v-else class="card-source-badge" :title="sourceNames.get(item.sourceId) || item.sourceId">
                  <SourceTypeIcon :type="item.sourceType" :size="16" :radius="8" />
                  <span class="card-source-name">{{ sourceNames.get(item.sourceId) || item.sourceId }}</span>
                </span>
              </template>
            </PosterCard>
          </template>
        </div>
        <div v-if="shelfRecordMode && (shelfRecordsStart || shelfRecordsNext)" class="shelf-pagination">
          <NButton size="small" secondary :disabled="loading || !shelfRecordsStart"
            @click="emit('load-shelf-records', Math.max(0, (shelfRecordsStart ?? 0) - 50))">上一页</NButton>
          <NButton size="small" secondary :disabled="loading || !shelfRecordsNext"
            @click="emit('load-shelf-records', shelfRecordsNext ?? 0)">下一页</NButton>
        </div>
        <div v-if="indexedSearchHasMore" class="shelf-pagination">
          <NButton size="small" secondary :loading="indexedSearchLoading" @click="emit('load-more-indexed-search')">加载更多搜索结果</NButton>
        </div>
        <div v-if="mode === 'favorites' && favoritesHasMore" class="shelf-pagination">
          <NButton size="small" secondary :loading="favoritesLoading" @click="emit('load-more-favorites')">加载更多收藏</NButton>
        </div>
        <div v-if="shelfPageError && indexedShelfCount === undefined" class="shelf-pagination" role="status">
          <span>{{ shelfPageError }}</span>
          <NButton size="small" secondary @click="emit('retry-shelf-page')">重试</NButton>
        </div>
      </section>
    </template>

    <PageLoadingLogo
      :show="showPageLoading"
      :label="mode === 'library' ? '正在加载媒体库' : mode === 'favorites' ? '正在加载收藏' : '正在加载首页'"
    />
    <PageLoadingLogo :show="searchWaitingForResults && showSearchLogo" label="正在搜索" compact />

    <!-- 封面毛玻璃右键菜单 -->
    <ContextMenu
      v-model:show="ctxMenuShow"
      :x="ctxMenuX"
      :y="ctxMenuY"
      :title="ctxMenuTarget?.item.title"
      :subtitle="ctxMenuSubtitle"
      :items="ctxMenuItems"
      @select="handleCoverMenuSelect"
    />

    <NModal
      v-model:show="favoriteRemovalShow"
      preset="card"
      class="favorite-removal-modal"
      title="取消收藏"
      :closable="!favoriteRemovalPending"
      :mask-closable="!favoriteRemovalPending"
      :close-on-esc="!favoriteRemovalPending"
    >
      <div class="favorite-removal-head">
        <p>选择要取消收藏《{{ favoriteRemovalTitle }}》的播放源。</p>
        <NButton
          text
          type="primary"
          size="small"
          :disabled="favoriteRemovalPending || favoriteRemovalSelected.length === favoriteRemovalItems.length"
          @click="favoriteRemovalSelected = favoriteRemovalItems.map(favoriteKey)"
        >
          全选
        </NButton>
      </div>
      <NCheckboxGroup v-model:value="favoriteRemovalSelected" :disabled="favoriteRemovalPending" class="favorite-removal-list">
        <NCheckbox v-for="item in favoriteRemovalItems" :key="favoriteKey(item)" :value="favoriteKey(item)" class="favorite-removal-source">
          <span class="favorite-removal-source-label">
            <SourceTypeIcon :type="item.sourceType" :size="20" :radius="10" />
            {{ sourceNames.get(item.sourceId) || item.sourceId }}
          </span>
        </NCheckbox>
      </NCheckboxGroup>
      <template #action>
        <div class="favorite-removal-actions">
          <NButton :disabled="favoriteRemovalPending" @click="favoriteRemovalShow = false">返回</NButton>
          <NButton
            type="error"
            :disabled="favoriteRemovalSelected.length === 0"
            :loading="favoriteRemovalPending"
            @click="confirmFavoriteRemoval"
          >
            取消收藏{{ favoriteRemovalSelected.length ? `（${favoriteRemovalSelected.length}）` : '' }}
          </NButton>
        </div>
      </template>
    </NModal>

    <!-- 媒体库毛玻璃右键菜单 -->
    <ContextMenu
      v-model:show="shelfMenuShow"
      :x="shelfMenuX"
      :y="shelfMenuY"
      :title="shelfMenuTarget?.title"
      :items="shelfMenuItems"
      @select="handleShelfMenuSelect"
    />

    <!-- Emby / Jellyfin 更换媒体库封面弹窗 -->
    <LibraryCoverModal
      v-model:show="coverModalShow"
      :shelf="coverModalShelf"
      :default-style="myMediaCoverStyle"
      @updated="emit('refresh')"
    />

    <!-- 服务端作品右键更改匹配（TMDB）弹窗 -->
    <TmdbRematchModal
      v-model:show="remoteRematchShow"
      :source-id="remoteRematchTarget?.sourceId || ''"
      :item-id="remoteRematchTarget?.id || ''"
      :item="remoteRematchTarget"
      @remote-applied="emit('refresh')"
    />

    <!-- Emby 剧集右键维护剧集组（神医助手）弹窗 -->
    <EpisodeGroupModal
      v-model:show="remoteEgShow"
      :source-id="remoteEgTarget?.sourceId || ''"
      :item-id="remoteEgTarget?.id || ''"
      :item="remoteEgTarget"
      @remote-applied="emit('refresh')"
    />

    <!-- 二级媒体库标题排序：右侧悬浮拼音首字母自动滚动索引条 -->
    <AlphaIndexRail
      v-if="showAlphaIndexRail"
      :keys="alphaDisplayKeys"
      :counts="initialCountMap"
      :available="nativeTitleIndex ? shelfTitlePrefixes ?? [] : undefined"
      :active-key="activeInitial"
      :toast-letter="alphaToastLetter"
      @jump="handleAlphaJump"
      @prefetch="letter => emit('prefetch-shelf-title', letter)"
      @scrub-end="handleAlphaScrubEnd"
    />

    <button
      v-if="mode === 'library' && shelfId && visible !== false && showBackToTop"
      type="button"
      class="library-back-to-top"
      title="回到顶部"
      aria-label="回到顶部"
      @click="scrollLibraryToTop"
    >
      <NIcon :size="19" aria-hidden="true"><ArrowUpOutline /></NIcon>
    </button>

    <!-- 清除本地元数据确认弹窗 -->
    <DeleteMetadataModal
      v-model:show="delMetaModalShow"
      :title="
        delMetaTarget?.kind === 'shelf'
          ? `清除本地元数据 · ${delMetaTarget.shelf.title}`
          : `清除本地元数据 · ${delMetaTarget?.item.title || ''}`
      "
      :submitting="delMetaSubmitting"
      @confirm="handleConfirmDeleteMeta"
    />

    <!-- 强制重新刮削勾选弹窗 -->
    <ForceScrapeModal
      v-model:show="forceModalShow"
      :title="
        forceModalTarget?.kind === 'shelf'
          ? `强制重新刮削 · ${forceModalTarget.shelf.title}`
          : `强制重新刮削 · ${forceModalTarget?.item.title || ''}`
      "
      :submitting="forceModalSubmitting"
      :show-include-locked="forceModalTarget?.kind === 'shelf'"
      @confirm="handleConfirmForceScrape"
    />
  </div>
</template>

<style scoped>
.home-page {
  position: relative;
  width: 100%;
  height: 100%;
  overflow-y: auto;
  overflow-x: hidden;
  overscroll-behavior-y: none;
  scrollbar-width: none;
}

.home-page::-webkit-scrollbar {
  display: none;
  width: 0;
  height: 0;
}

.home-page.has-shelf-scrollbar {
  scrollbar-width: thin;
  scrollbar-color: var(--ink-secondary) transparent;
}

.home-page.has-shelf-scrollbar::-webkit-scrollbar {
  display: block;
  width: 8px;
}

.home-page.has-shelf-scrollbar::-webkit-scrollbar-thumb {
  border-radius: 8px;
  background: color-mix(in srgb, var(--ink-secondary) 55%, transparent);
}

.shelf-pagination {
  display: flex;
  justify-content: center;
  align-items: center;
  gap: 12px;
  min-height: 48px;
  margin-top: 16px;
  color: var(--ink-secondary);
  font-size: 12px;
}

.library-back-to-top {
  position: fixed;
  right: 28px;
  bottom: 24px;
  z-index: 60;
  display: grid;
  place-items: center;
  width: 40px;
  height: 40px;
  padding: 0;
  border: 1px solid var(--border-strong);
  border-radius: 50%;
  background: var(--bg-floating-popover);
  color: var(--ink-primary);
  box-shadow: 0 6px 18px rgba(0, 0, 0, 0.18);
  cursor: pointer;
}

.library-back-to-top:hover {
  color: var(--accent);
  background: var(--bg-surface-strong);
}

.library-back-to-top:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
}

.floating-topbar {
  position: fixed;
  top: 0;
  left: var(--active-sidebar-width);
  right: 0;
  z-index: 35;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: calc(14px + var(--desktop-titlebar-height) * 0.2) 32px 14px;
  background: linear-gradient(180deg, rgba(11, 14, 20, 0.42) 0%, transparent 100%);
  pointer-events: none;
  transition: left 0.24s cubic-bezier(0.22, 1, 0.36, 1);
}

.floating-topbar > * {
  pointer-events: auto;
}

.topbar-title {
  font-size: 16px;
  font-weight: 600;
  color: var(--ink-primary);
}

.search-capsule {
  width: min(296px, 42vw);
  height: 36px;
  padding: 0 10px 0 13px;
  border-radius: 999px;
  display: flex;
  align-items: center;
  gap: 8px;
  background: var(--bg-search-capsule, color-mix(in srgb, var(--bg-canvas) 36%, rgba(15, 23, 42, 0.24)));
  backdrop-filter: blur(22px) saturate(160%);
  -webkit-backdrop-filter: blur(22px) saturate(160%);
  border: 1px solid rgba(255, 255, 255, 0.18);
  box-shadow: 0 6px 20px rgba(0, 0, 0, 0.14);
  transition: width 0.24s cubic-bezier(0.22, 1, 0.36, 1), background 0.2s ease, border-color 0.2s ease, box-shadow 0.2s ease;
}

.search-capsule:hover {
  background: color-mix(in srgb, var(--bg-canvas) 44%, rgba(15, 23, 42, 0.3));
  border-color: rgba(255, 255, 255, 0.28);
}

.search-capsule.focused {
  width: min(368px, 48vw);
  background: color-mix(in srgb, var(--bg-canvas) 76%, rgba(15, 23, 42, 0.22));
  border-color: rgba(var(--monet-rgb), 0.65);
  box-shadow: 0 0 0 3px rgba(var(--monet-rgb), 0.18), 0 10px 28px rgba(0, 0, 0, 0.2);
}

.search-icon {
  color: rgba(255, 255, 255, 0.78);
  flex-shrink: 0;
  transition: color 0.18s ease;
}

.search-capsule.focused .search-icon {
  color: var(--accent);
}

.search-native-input {
  flex: 1;
  min-width: 0;
  height: 100%;
  border: none;
  outline: none;
  background: transparent;
  color: #f8fafc;
  font-size: 13px;
  font-family: inherit;
}

.search-native-input::placeholder {
  color: rgba(241, 245, 249, 0.68);
}

.search-capsule.focused .search-native-input {
  color: var(--ink-primary);
}

.search-capsule.focused .search-native-input::placeholder {
  color: var(--ink-muted);
}

.search-clear-btn {
  width: 20px;
  height: 20px;
  border-radius: 999px;
  border: none;
  background: rgba(148, 163, 184, 0.26);
  color: var(--ink-primary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  flex-shrink: 0;
}

.search-clear-btn:hover {
  background: rgba(148, 163, 184, 0.42);
}

.search-kbd {
  padding: 2px 6px;
  border-radius: 6px;
  font-size: 10.5px;
  font-family: inherit;
  font-weight: 600;
  color: rgba(241, 245, 249, 0.72);
  background: rgba(255, 255, 255, 0.12);
  border: 1px solid rgba(255, 255, 255, 0.14);
  flex-shrink: 0;
  user-select: none;
}

.search-capsule.focused .search-kbd {
  color: var(--ink-muted);
  background: var(--bg-nav-hover);
  border-color: var(--border-subtle);
}

.circle-action {
  width: 34px;
  height: 34px;
  border-radius: 999px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-glass-pill);
  backdrop-filter: blur(14px);
  color: var(--ink-primary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.actor-filter-bar {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 72px 36px 12px;
  font-size: 13px;
  color: var(--ink-secondary);
}

.filter-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  padding: 72px 36px 10px;
}

.empty-stage {
  min-height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 36px;
}

.empty-card {
  max-width: 480px;
  text-align: center;
  padding: 40px 34px;
  border-radius: 22px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(20px);
}

.empty-kicker {
  font-size: 11px;
  letter-spacing: 0.24em;
  color: var(--accent);
  font-weight: 700;
  margin-bottom: 10px;
}

.empty-card h2 {
  margin: 0 0 12px;
  font-size: 22px;
  font-weight: 700;
}

.empty-card p {
  margin: 0 0 24px;
  font-size: 13.5px;
  line-height: 1.7;
  color: var(--ink-secondary);
}

.empty-error-detail {
  margin: -10px 0 22px;
  padding: 10px 14px;
  border-radius: 12px;
  background: rgba(239, 68, 68, 0.1);
  border: 1px solid rgba(239, 68, 68, 0.24);
  color: var(--ink-secondary);
  font-size: 12px;
  line-height: 1.55;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  word-break: break-word;
  text-align: left;
}

.empty-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 10px;
}

.home-sections-flow {
  display: flex;
  flex-direction: column;
}

.home-shelves-group {
  display: flex;
  flex-direction: column;
}

.shelf-section,
.library-section {
  position: relative;
  z-index: 5;
  padding: 18px 42px 26px;
}

.library-section.top-safe {
  padding-top: 76px;
}

.hero-overlap-shelf {
  margin-top: -66px;
}

.section-head {
  position: relative;
  z-index: 2;
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  margin-bottom: 14px;
}

.section-head h3 {
  margin: 0;
  font-size: 17px;
  font-weight: 700;
}

.section-count {
  font-size: 12.5px;
  color: var(--ink-muted);
}

.search-results-section {
  padding-inline: clamp(16px, 3.3vw, 42px);
}

.search-results-head {
  align-items: center;
  min-height: 28px;
  gap: 12px;
  margin-bottom: 18px;
}

.search-results-head h3 {
  flex: none;
  font-size: 19px;
}

.search-results-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: 6px 12px;
}

.search-status-chip {
  display: inline-flex;
  min-height: 28px;
  align-items: center;
  gap: 7px;
  padding: 3px 10px;
  border: 1px solid var(--border-subtle);
  border-radius: 999px;
  background: color-mix(in srgb, var(--accent) 10%, var(--bg-surface));
  color: var(--ink-primary);
  font-size: 12px;
}

.search-status-warning {
  border-color: rgba(245, 158, 11, 0.28);
  background: rgba(245, 158, 11, 0.12);
  color: #f59e0b;
}

.search-empty {
  display: flex;
  justify-content: center;
  padding: clamp(36px, 9vh, 88px) 16px;
}

.search-empty-card {
  width: min(400px, 100%);
  padding: 28px 24px 24px;
  border-radius: 18px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  display: grid;
  justify-items: center;
  gap: 10px;
  text-align: center;
}

.search-empty-icon {
  display: grid;
  width: 48px;
  height: 48px;
  place-items: center;
  border: 1px solid var(--accent-border);
  border-radius: 14px;
  background: var(--accent-soft);
  color: var(--accent);
}

.search-empty-icon.is-warning {
  border-color: rgba(245, 158, 11, 0.3);
  background: rgba(245, 158, 11, 0.13);
  color: #f59e0b;
}

.search-empty h4,
.search-empty p {
  margin: 0;
}

.search-empty h4 {
  font-size: 16px;
  font-weight: 650;
  color: var(--ink-primary);
  word-break: break-word;
}

.search-empty p {
  color: var(--ink-secondary);
  font-size: 13px;
  line-height: 1.55;
}

.search-empty-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 8px;
  margin-top: 6px;
}

.search-empty-btn {
  height: 32px;
  padding: 0 14px;
  border-radius: 999px;
  border: 1px solid var(--border-subtle);
  font-size: 12.5px;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
  transition: all 0.15s ease;
}

.search-empty-btn.primary {
  border-color: var(--accent-border);
  background: var(--accent);
  color: #fff;
}

.search-empty-btn.primary:hover {
  filter: brightness(1.06);
}

.search-empty-btn.secondary {
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
}

.search-empty-btn.secondary:hover {
  border-color: var(--border-strong);
  color: var(--ink-primary);
}

.media-cat-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(210px, 1fr));
  gap: 14px;
}

.media-cat-card {
  position: relative;
  height: 106px;
  border-radius: 16px;
  padding: 16px 18px;
  color: #ffffff;
  cursor: pointer;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  justify-content: flex-end;
  border: 1px solid rgba(255, 255, 255, 0.12);
  backdrop-filter: blur(18px);
  box-shadow: 0 14px 32px rgba(0, 0, 0, 0.26);
  transition: transform 0.2s ease, box-shadow 0.2s ease;
}

.media-cat-card:hover {
  transform: translateY(-3px);
  box-shadow: 0 16px 34px rgba(0, 0, 0, 0.28);
}

.cat-title {
  font-size: 17px;
  font-weight: 800;
  letter-spacing: -0.01em;
}

.cat-sub {
  font-size: 10px;
  letter-spacing: 0.18em;
  opacity: 0.8;
  margin-top: 2px;
}

.cat-count {
  position: absolute;
  top: 12px;
  right: 16px;
  font-size: 26px;
  font-weight: 800;
  opacity: 0.26;
}

.continue-first-shelf {
  /* 直接浮在 100vh 清晰剧照最底部的雾化区之上，与剧照彻底无缝 */
  margin-top: -210px;
  padding-top: 8px;
  padding-bottom: 18px;
}

.poster-shelf-section {
  padding-top: 8px;
  padding-bottom: 18px;
}

.section-head.clickable {
  cursor: pointer;
}

.section-head h3 {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.head-chevron {
  opacity: 0.6;
  transition: transform 0.16s ease, opacity 0.16s ease;
}

.section-head.clickable:hover .head-chevron {
  opacity: 1;
  transform: translateX(3px);
}

/* 「我的媒体」真实媒体库横图卡片 */
.view-cover-card {
  flex: 0 0 218px;
  width: 218px;
  max-width: 218px;
  min-width: 0;
  cursor: pointer;
  transition: transform 0.18s ease;
}

.view-cover-card:hover {
  transform: translateY(-3px);
}

.view-cover-thumb {
  position: relative;
  width: 218px;
  height: 123px;
  border-radius: 10px;
  overflow: hidden;
  background: linear-gradient(135deg, rgba(99, 102, 241, 0.32), rgba(15, 23, 42, 0.72));
  box-shadow: 0 8px 22px rgba(0, 0, 0, 0.22);
}

.view-scan-badge {
  position: absolute;
  top: 8px;
  right: 8px;
  z-index: 2;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 22px;
  padding: 0 9px;
  border-radius: 999px;
  background: rgba(10, 14, 24, 0.72);
  border: 1px solid rgba(255, 255, 255, 0.16);
  backdrop-filter: blur(14px);
  -webkit-backdrop-filter: blur(14px);
  color: rgba(255, 255, 255, 0.94);
  font-size: 11px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  letter-spacing: 0.01em;
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.32);
  pointer-events: none;
}

.view-scan-bar {
  position: absolute;
  inset: auto 0 0 0;
  z-index: 2;
  height: 3px;
  background: rgba(255, 255, 255, 0.16);
  overflow: hidden;
  pointer-events: none;
}

.view-scan-fill {
  height: 100%;
  border-radius: 999px;
  background: linear-gradient(90deg, var(--accent, #818cf8), #38bdf8);
  box-shadow: 0 0 8px var(--accent, rgba(129, 140, 248, 0.65));
  transition: width 0.3s cubic-bezier(0.22, 1, 0.36, 1);
}

.view-scan-fill.indeterminate {
  width: 38%;
  animation: scan-bar-slide 1.3s ease-in-out infinite;
}

.shelf-scan-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin-left: 10px;
  height: 22px;
  padding: 0 9px;
  border-radius: 999px;
  background: var(--bg-surface, rgba(255, 255, 255, 0.08));
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.12));
  color: var(--ink-secondary, rgba(226, 232, 240, 0.85));
  font-size: 11px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  vertical-align: middle;
}

.scan-ring {
  width: 10px;
  height: 10px;
  border-radius: 50%;
  border: 1.6px solid rgba(255, 255, 255, 0.28);
  border-top-color: var(--accent, #818cf8);
  animation: scan-icon-spin 0.85s linear infinite;
  flex-shrink: 0;
}

@keyframes scan-icon-spin {
  to {
    transform: rotate(360deg);
  }
}

@keyframes scan-bar-slide {
  0% {
    transform: translateX(-100%);
  }
  100% {
    transform: translateX(280%);
  }
}

.view-cover-thumb img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.view-cover-title {
  margin-top: 7px;
  font-size: 13px;
  font-weight: 500;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.continue-card {
  flex: 0 0 218px;
  width: 218px;
  max-width: 218px;
  min-width: 0;
  cursor: pointer;
  transition: transform 0.18s ease;
}

.continue-card:hover {
  transform: translateY(-3px);
}

.continue-thumb {
  position: relative;
  width: 218px;
  height: 123px;
  border-radius: 10px;
  overflow: hidden;
  background: var(--bg-surface);
  box-shadow: 0 8px 22px rgba(0, 0, 0, 0.22);
}

.continue-thumb > img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
  transition: transform 0.28s ease;
}

.continue-card:hover .continue-thumb > img {
  transform: scale(1.04);
}

.cw-done-badge {
  position: absolute;
  top: 7px;
  right: 7px;
  width: 18px;
  height: 18px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.92);
  color: #0f172a;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.3);
}

.continue-play-btn {
  position: absolute;
  right: 8px;
  bottom: 10px;
  width: 32px;
  height: 32px;
  border-radius: 999px;
  border: none;
  background: rgba(255, 255, 255, 0.92);
  color: #0f172a;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  opacity: 0;
  box-shadow: 0 6px 16px rgba(0, 0, 0, 0.35);
  transition: opacity 0.18s ease, transform 0.18s ease;
}

.continue-card:hover .continue-play-btn {
  opacity: 1;
}

.continue-bar {
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0;
}

.continue-info {
  padding: 7px 2px 0;
}

.cw-title {
  font-size: 13px;
  font-weight: 500;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.card-source-badge {
  position: absolute;
  top: 7px;
  left: 7px;
  z-index: 1;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  max-width: calc(100% - 42px);
  min-height: 23px;
  padding: 2px 6px;
  border: 1px solid rgba(255, 255, 255, 0.18);
  border-radius: 999px;
  background: rgba(15, 23, 42, 0.73);
  backdrop-filter: blur(12px);
  -webkit-backdrop-filter: blur(12px);
  color: #f1f5f9;
  font-size: 11px;
  line-height: 1;
}

button.card-source-badge {
  cursor: pointer;
}

button.card-source-badge:hover,
button.card-source-badge[aria-expanded="true"] {
  background: rgba(15, 23, 42, 0.92);
}

button.card-source-badge:focus-visible {
  outline: 2px solid #fff;
  outline-offset: 1px;
}

.card-source-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.card-source-count {
  flex: none;
  color: #d3ddff;
  font-variant-numeric: tabular-nums;
}

.favorite-removal-modal {
  width: min(420px, calc(100vw - 32px));
  border-radius: 16px;
}

.favorite-removal-head,
.favorite-removal-actions {
  display: flex;
  align-items: center;
  gap: 12px;
}

.favorite-removal-head {
  justify-content: space-between;
  margin-bottom: 12px;
}

.favorite-removal-head p {
  margin: 0;
  color: var(--ink-secondary);
  overflow-wrap: anywhere;
}

.favorite-removal-list {
  display: grid;
  gap: 6px;
  max-height: 48vh;
  overflow-y: auto;
}

.favorite-removal-source {
  align-items: center;
  padding: 8px 10px;
  border-radius: 8px;
  background: var(--bg-nav-hover);
}

.favorite-removal-source-label {
  display: flex;
  align-items: center;
  gap: 8px;
  overflow-wrap: anywhere;
}

.favorite-removal-actions {
  justify-content: flex-end;
}

.lib-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 66px 32px 10px;
}

.lib-toolbar-left,
.lib-toolbar-right {
  display: flex;
  align-items: center;
  gap: 8px;
}

.sort-capsule {
  display: inline-flex;
  align-items: center;
  height: 30px;
  border-radius: 999px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  padding: 0 4px 0 10px;
}

.sort-trigger {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  border: none;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
}

.sort-dir-btn {
  width: 22px;
  height: 22px;
  border-radius: 999px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.sort-dir-btn:hover {
  color: var(--ink-primary);
}

.lib-icon-btn {
  width: 28px;
  height: 28px;
  border-radius: 8px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: all 0.16s ease;
}

.lib-icon-btn:hover,
.lib-icon-btn.active {
  color: var(--ink-primary);
  background: var(--bg-nav-hover);
}

.lib-count-text {
  margin-left: 6px;
  font-size: 12px;
  color: var(--ink-muted);
}

.poster-sk-card {
  pointer-events: none;
  animation: sk-fade-in 0.24s ease both;
}

.poster-sk-frame {
  position: relative;
  aspect-ratio: 2 / 3;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  box-shadow: none;
  overflow: hidden;
}

.poster-sk-frame::after,
.poster-sk-line::after {
  content: '';
  position: absolute;
  inset: 0;
  transform: translateX(-100%);
  background: linear-gradient(
    90deg,
    transparent 0%,
    color-mix(in srgb, var(--ink-primary) 7%, transparent) 50%,
    transparent 100%
  );
  animation: sk-shimmer 1.5s ease-in-out infinite;
}

.poster-sk-line {
  position: relative;
  border-radius: 6px;
  background: var(--bg-surface);
  overflow: hidden;
}

.poster-sk-line.title {
  height: 13px;
  width: 78%;
}

.poster-sk-line.sub {
  margin-top: 6px;
  height: 11px;
  width: 36%;
}

.poster-grid-ready {
  animation: sk-fade-in 0.2s ease;
}

@keyframes sk-shimmer {
  100% {
    transform: translateX(100%);
  }
}

@keyframes sk-fade-in {
  from {
    opacity: 0;
  }
  to {
    opacity: 1;
  }
}

.filter-popover {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 4px 2px;
}

.sort-popover {
  --popover-background: var(--bg-floating-menu, color-mix(in srgb, var(--bg-surface-strong) 84%, transparent));
  --popover-border: 1px solid var(--border-strong);
  --popover-backdrop-filter: blur(26px) saturate(160%);
  position: relative;
  width: 224px;
  padding: 8px;
  display: flex;
  flex-direction: column;
  gap: 2px;
  user-select: none;
  box-shadow: 0 18px 42px rgba(0, 0, 0, 0.34);
  color: var(--ink-primary);
}

.sort-pop-title {
  padding: 4px 10px 6px;
  text-align: center;
  font-size: 12px;
  font-weight: 600;
  color: var(--ink-muted);
}

.sort-pop-item {
  width: 100%;
  height: 32px;
  padding: 0 10px;
  border-radius: 10px;
  border: none;
  background: transparent;
  color: var(--ink-primary);
  font-size: 13px;
  display: grid;
  grid-template-columns: 18px 1fr 16px;
  align-items: center;
  gap: 8px;
  text-align: left;
  cursor: pointer;
  transition: background 0.14s ease;
}

.sort-pop-item:hover {
  background: var(--bg-nav-hover);
}

.sort-pop-item.active {
  background: var(--accent-soft);
  font-weight: 600;
}

.sort-pop-check,
.sort-pop-dir {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--accent);
}

.sort-pop-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.filter-pop-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  font-size: 12.5px;
}

.genre-chips-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  padding: 4px 32px 10px;
}

.genre-chip {
  padding: 4px 12px;
  border-radius: 999px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--ink-secondary);
  font-size: 12px;
  cursor: pointer;
  transition: all 0.16s ease;
}

.genre-chip.active {
  background: var(--accent-soft);
  border-color: var(--accent-border);
  color: var(--accent);
  font-weight: 600;
}

.poster-grid {
  --poster-column-min: 154px;
  --poster-image-height-ratio: 1.5;
  --poster-info-height: 63px;
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(var(--poster-column-min), 1fr));
  gap: 20px 16px;
}

.poster-grid.dense {
  --poster-column-min: 124px;
  gap: 18px 14px;
}

.poster-title-2line {
  font-size: 12.5px;
  font-weight: 500;
  line-height: 1.38;
  color: var(--ink-primary);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.poster-card {
  cursor: pointer;
  transition: transform 0.2s ease;
}

.poster-card:hover {
  transform: translateY(-4px);
}

.poster-frame {
  position: relative;
  aspect-ratio: 2 / 3;
  border-radius: 13px;
  overflow: hidden;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  box-shadow: 0 10px 26px rgba(0, 0, 0, 0.16);
}

.shelf-grid-placeholder {
  display: grid;
  place-items: center;
  aspect-ratio: 1 / var(--poster-image-height-ratio);
  box-shadow: none;
}

.poster-frame img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.poster-fallback {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 28px;
  font-weight: 800;
  color: var(--ink-muted);
}

.poster-score,
.poster-ep-badge {
  position: absolute;
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  color: #fff;
  background: rgba(15, 23, 42, 0.72);
  backdrop-filter: blur(8px);
}

.poster-score {
  top: 8px;
  left: 8px;
  display: inline-flex;
  align-items: center;
  gap: 3px;
}

.poster-ep-badge {
  bottom: 8px;
  right: 8px;
}

.poster-played-badge {
  position: absolute;
  top: 7px;
  right: 7px;
  width: 21px;
  height: 21px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.94);
  color: #111827;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.35);
}

.poster-info {
  padding: 9px 2px 0;
}

.poster-title {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.poster-sub {
  margin-top: 2px;
  font-size: 12px;
  color: var(--ink-muted);
  display: flex;
  gap: 5px;
}

.home-no-hero-top {
  padding-top: 78px;
}

.poster-grid.density-large {
  --poster-column-min: 196px;
  gap: 24px 20px;
}

.poster-grid:is(.artwork-thumb, .artwork-logo) {
  --poster-column-min: 224px;
  --poster-image-height-ratio: 0.5625;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, var(--poster-column-min)), 1fr));
}

.poster-grid:is(.artwork-thumb, .artwork-logo).dense {
  --poster-column-min: 184px;
}

.poster-grid:is(.artwork-thumb, .artwork-logo).density-large {
  --poster-column-min: 280px;
}

.poster-grid.artwork-logo {
  --poster-info-height: 28px;
}

.poster-grid.artwork-banner {
  --poster-column-min: 296px;
  --poster-image-height-ratio: 0.2;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, var(--poster-column-min)), 1fr));
}

.poster-grid.artwork-banner.dense {
  --poster-column-min: 248px;
}

.poster-grid.artwork-banner.density-large {
  --poster-column-min: 360px;
}

.sort-popover.library-layout-menu {
  width: 188px;
}

.library-layout-heading {
  padding: 5px 8px;
  color: var(--ink-muted);
  font-size: 11px;
}

.library-layout-views {
  display: grid;
  gap: 2px;
  padding-bottom: 6px;
  margin-bottom: 3px;
  border-bottom: 1px solid var(--border-subtle);
}

.library-density-options {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 3px;
  padding: 3px;
  border-radius: 9px;
  background: var(--bg-nav-hover);
}

.library-density-option {
  border: 0;
  border-radius: 6px;
  padding: 5px 4px;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 12px;
  cursor: pointer;
}

.library-density-option:hover {
  color: var(--ink-primary);
}

.library-density-option.active {
  background: var(--accent-soft);
  color: var(--accent);
}

.poster-grid.is-virtual {
  overflow-anchor: none;
}

/* 收藏海报的阴影需要越过卡片边缘，避免被 content-visibility 的绘制边界截成直线。 */
.poster-grid:is(.is-virtual, .is-favorites) :deep(.poster-card) {
  content-visibility: visible;
}

.poster-rating-pill {
  position: absolute;
  left: 7px;
  bottom: 7px;
  display: inline-flex;
  align-items: center;
  gap: 3px;
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  color: #fbbf24;
  background: rgba(15, 23, 42, 0.72);
  backdrop-filter: blur(8px);
}

.poster-orig-title {
  margin-top: 2px;
  font-size: 11.5px;
  color: var(--ink-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

</style>
