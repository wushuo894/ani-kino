<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useStorage } from '@vueuse/core'
import { NButton, NCheckbox, NDropdown, NIcon, NModal, NPopover, NProgress, NSelect, NTag, useMessage } from 'naive-ui'
import {
  AddOutline,
  ArrowDownOutline,
  ArrowUpOutline,
  CheckmarkCircleOutline,
  CheckmarkOutline,
  ChevronBackOutline,
  ChevronForwardOutline,
  CloseCircleOutline,
  CopyOutline,
  FolderOpenOutline,
  FunnelOutline,
  GridOutline,
  Heart,
  HeartOutline,
  ImageOutline,
  InformationCircleOutline,
  LockClosedOutline,
  LockOpenOutline,
  PlayOutline,
  RefreshOutline,
  ReorderThreeOutline,
  ShuffleOutline,
  Star,
  TrashOutline,
} from '@vicons/ionicons5'
import ContextMenu, { type ContextMenuItem } from '../components/ContextMenu.vue'
import DeleteMetadataModal from '../components/DeleteMetadataModal.vue'
import HorizontalShelf from '../components/HorizontalShelf.vue'
import LibraryCoverModal from '../components/LibraryCoverModal.vue'
import MyMediaCoverCard from '../components/MyMediaCoverCard.vue'
import type { ShelfSubTab } from '../components/TopNavBar.vue'
import {
  App,
  type ContinueWatchingItem,
  type ForceScrapeOptions,
  type LibraryScanProgress,
  type MediaItem,
  type MediaShelf,
  type ScheduleDay,
} from '../mygo'
import type { UIPreferences } from '../App.vue'
import { applyMonetFromUrl } from '../composables/useMonetColor'
import { useCopy } from '../composables/useCopy'
import { getTitleInitial, getTitleSortKey, matchMediaItem } from '../utils/search'

const props = defineProps<{
  items: MediaItem[]
  continueWatching: ContinueWatchingItem[]
  shelves: MediaShelf[]
  schedule: ScheduleDay[]
  uiPrefs?: UIPreferences
  isDark: boolean
  loading: boolean
  title: string
  keyword: string
  mode: 'home' | 'library' | 'favorites'
  shelfSubTab?: ShelfSubTab
  actorFilter?: string
  visible?: boolean
}>()

const emit = defineEmits<{
  'open-detail': [sourceId: string, itemId: string]
  'open-shelf': [shelf: MediaShelf]
  'quick-play': [sourceId: string, itemId: string, episodeId: string]
  'add-source': []
  'clear-actor': []
  'switch-tab': [tab: 'library' | 'favorites']
  refresh: []
}>()

const message = useMessage()
const { copyText } = useCopy()
const pageScrollRef = ref<HTMLElement | null>(null)
const savedScrollTop = ref(0)
const activeSlide = ref(0)

function handlePageScroll() {
  if (props.visible === false) return
  if (pageScrollRef.value) {
    savedScrollTop.value = pageScrollRef.value.scrollTop
    scheduleAlphaScrollSync()
  }
}

watch(
  () => props.visible,
  async (vis) => {
    if (vis) {
      await nextTick()
      if (pageScrollRef.value) {
        pageScrollRef.value.scrollTop = savedScrollTop.value
      }
      requestAnimationFrame(() => {
        if (pageScrollRef.value) {
          pageScrollRef.value.scrollTop = savedScrollTop.value
        }
      })
    }
  },
)

// 封面右键上下文菜单状态
const ctxMenuShow = ref(false)
const ctxMenuX = ref(0)
const ctxMenuY = ref(0)
const ctxMenuTarget = ref<{ item: MediaItem; episodeId?: string } | null>(null)
const scanningItemKey = ref('')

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
  const matchedShelf = props.shelves.find((s) => s.sourceId === item.sourceId)
  if (matchedShelf) return Boolean(matchedShelf.canScan)
  return true
}

const ctxMenuItems = computed<ContextMenuItem[]>(() => {
  const target = ctxMenuTarget.value
  if (!target) return []
  const it = target.item
  const canScan = canScanItem(it)
  const isScanning = scanningItemKey.value === `${it.sourceId}:${it.id}`
  let scanLabel = it.sourceType === 'anirss' ? '刷新此订阅' : '扫描此作品'
  if (!canScan) {
    scanLabel = '扫描此作品（需管理权限）'
  } else if (isScanning) {
    scanLabel = '正在扫描...'
  }
  const items: ContextMenuItem[] = [
    { key: 'play', label: target.episodeId ? '继续播放' : '立即播放', icon: PlayOutline },
    { key: 'detail', label: '查看详情', icon: InformationCircleOutline },
    { key: 'scan-item', label: scanLabel, icon: RefreshOutline, disabled: !canScan || isScanning },
  ]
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
    {
      key: 'toggle-favorite',
      label: it.favorite ? '取消收藏' : '加入收藏',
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

function openCoverMenu(e: MouseEvent, item: MediaItem, episodeId?: string) {
  shelfMenuShow.value = false
  ctxMenuShow.value = false
  ctxMenuTarget.value = { item, episodeId }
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
const scanningShelfKey = ref('')
const activeScans = ref<
  Record<string, LibraryScanProgress & { title: string; startedAt: number; seenRunning: boolean }>
>({})
let scanPollTimer: ReturnType<typeof setInterval> | null = null

function shelfKey(sh: Pick<MediaShelf, 'sourceId' | 'id'>): string {
  return `${sh.sourceId}:${sh.id}`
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
  if (scanPollTimer) return
  setTimeout(() => {
    void pollActiveScans()
  }, 250)
  scanPollTimer = setInterval(() => {
    void pollActiveScans()
  }, 800)
}

function stopScanPollingIfIdle() {
  if (Object.keys(activeScans.value).length === 0 && scanPollTimer) {
    clearInterval(scanPollTimer)
    scanPollTimer = null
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
  let scanLabel = '扫描媒体库'
  if (!canScan) {
    scanLabel = '扫描媒体库（需管理权限）'
  } else if (isTriggering) {
    scanLabel = '正在触发扫描...'
  } else if (isRunning) {
    const pct = activeScans.value[k]?.progress ?? -1
    scanLabel = pct >= 0 ? `正在扫描 (${Math.round(pct)}%)` : '正在扫描中...'
  }
  const items: ContextMenuItem[] = [
    { key: 'open', label: '打开媒体库', icon: FolderOpenOutline },
    { key: 'scan', label: scanLabel, icon: RefreshOutline, disabled: !canScan || isTriggering || isRunning },
  ]
  const srcType = (sh?.sourceType || sh?.items?.[0]?.sourceType || '').toLowerCase()
  if (srcType === 'emby' || srcType === 'jellyfin') {
    items.push({
      key: 'edit-cover',
      label: canScan ? '更换媒体库封面...' : '更换媒体库封面（需管理权限）',
      icon: ImageOutline,
      disabled: !canScan,
    })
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
const forceOpts = ref<ForceScrapeOptions>({
  overwriteMetadata: true,
  overwriteNfo: false,
  overwriteImages: false,
  includeLocked: false,
})

function openForceScrapeModal(target: { kind: 'shelf'; shelf: MediaShelf } | { kind: 'item'; item: MediaItem }) {
  forceModalTarget.value = target
  forceOpts.value = {
    overwriteMetadata: true,
    overwriteNfo: false,
    overwriteImages: false,
    includeLocked: false,
  }
  forceModalShow.value = true
}

const forceHasSelection = computed(
  () => forceOpts.value.overwriteMetadata || forceOpts.value.overwriteNfo || forceOpts.value.overwriteImages,
)

async function handleConfirmForceScrape() {
  const target = forceModalTarget.value
  if (!target || !forceHasSelection.value || forceModalSubmitting.value) return
  forceModalSubmitting.value = true
  try {
    if (target.kind === 'shelf') {
      const sh = target.shelf
      await App.forceRescrapeLocalSource(sh.sourceId, { ...forceOpts.value })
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
      const msg = await App.forceRescrapeLocalItem(it.sourceId, it.id, { ...forceOpts.value })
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
  } else if (key === 'copy-title') {
    copyText(sh.title)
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
    try {
      const fav = await App.toggleFavorite(it.sourceId, it.id)
      it.favorite = fav
      message.success(fav ? `已收藏「${it.title}」` : `已取消收藏「${it.title}」`)
      emit('refresh')
    } catch (err: any) {
      message.error(err?.message || '切换收藏失败')
    }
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
    savedScrollTop.value = 0
    pageScrollRef.value?.scrollTo({ top: 0 })
  },
)

// 输入搜索关键词时滚回顶部，确保从详情页退出后第一时间看到顶部搜索结果
watch(
  () => props.keyword,
  (kw) => {
    if (kw.trim()) {
      savedScrollTop.value = 0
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
const denseGrid = ref(prefs.value.posterDensity === 'compact')
const groupByCollection = ref(false)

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
    denseGrid.value = val === 'compact'
  },
)

const posterGridDensityClass = computed(() => {
  if (denseGrid.value) return 'dense'
  if (prefs.value.posterDensity === 'large') return 'density-large'
  return ''
})

const sortDropdownOptions: { label: string; key: LibrarySortKey; defaultAsc?: boolean }[] = [
  { label: 'IMDb / 社区评分', key: 'rating' },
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

const currentSortLabel = computed(
  () => sortDropdownOptions.find((o) => o.key === sortBy.value)?.label ?? '加入日期',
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
  sortAsc.value = !sortAsc.value
  storedSort.value = { by: sortBy.value, asc: sortAsc.value }
}

function stableHash(str: string, seed: number): number {
  let h = seed ^ 0x811c9dc5
  for (let i = 0; i < str.length; i++) {
    h ^= str.charCodeAt(i)
    h = Math.imul(h, 0x01000193)
  }
  return h >>> 0
}

function pickRandomItem() {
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
  const set = new Set<number>()
  for (const it of props.items) {
    if (it.year > 0) set.add(it.year)
  }
  return Array.from(set)
    .sort((a, b) => b - a)
    .map((y) => ({ label: `${y} 年`, value: y }))
})

const sortOptions = [
  { label: '最近入库', value: 'updated' },
  { label: '评分最高', value: 'rating' },
  { label: '年份最新', value: 'year' },
  { label: '标题排序', value: 'title' },
]

const mediaTypeCards = computed(() => {
  const series = props.items.filter((i) => i.mediaType === 'series')
  const movies = props.items.filter((i) => i.mediaType === 'movie')
  const collections = new Set(props.items.map((i) => i.collection).filter(Boolean)).size
  const favs = props.items.filter((i) => i.favorite)
  return [
    {
      id: 'series',
      title: '番剧 / 剧集',
      sub: 'ANIME & SERIES',
      count: series.length,
      gradient: 'linear-gradient(135deg, rgba(79, 70, 229, 0.72) 0%, rgba(37, 99, 235, 0.52) 100%)',
      action: () => {
        selectedMediaType.value = 'series'
        groupByCollection.value = false
        emit('switch-tab', 'library')
      },
    },
    {
      id: 'movie',
      title: '电影 / 剧场版',
      sub: 'MOVIES',
      count: movies.length,
      gradient: 'linear-gradient(135deg, rgba(190, 24, 93, 0.72) 0%, rgba(234, 88, 12, 0.52) 100%)',
      action: () => {
        selectedMediaType.value = 'movie'
        groupByCollection.value = false
        emit('switch-tab', 'library')
      },
    },
    {
      id: 'collection',
      title: '系列合集',
      sub: 'BOXSETS',
      count: collections,
      gradient: 'linear-gradient(135deg, rgba(2, 132, 199, 0.72) 0%, rgba(5, 150, 105, 0.52) 100%)',
      action: () => {
        selectedMediaType.value = null
        groupByCollection.value = true
        emit('switch-tab', 'library')
      },
    },
    {
      id: 'favorites',
      title: '我的收藏',
      sub: 'FAVORITES',
      count: favs.length,
      gradient: 'linear-gradient(135deg, rgba(109, 40, 217, 0.72) 0%, rgba(190, 24, 93, 0.52) 100%)',
      action: () => emit('switch-tab', 'favorites'),
    },
  ]
})

const baseFilteredItems = computed(() => {
  let list = props.items
  if (props.mode === 'favorites' || (props.mode === 'library' && props.shelfSubTab === 'favorites')) {
    list = list.filter((it) => it.favorite)
  }
  if (props.mode === 'library' && props.shelfSubTab === 'continue') {
    const cwSet = new Set(props.continueWatching.map((c) => c.item.id))
    list = list.filter((it) => cwSet.has(it.id))
  }
  if (props.actorFilter) {
    const target = props.actorFilter
    list = list.filter((it) => (it.actors || []).some((a) => a.name === target))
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
    list = list.filter((it) => matchMediaItem(it, props.keyword))
  }
  return list
})

const effectiveGroupByCollection = computed(
  () => groupByCollection.value || (props.mode === 'library' && props.shelfSubTab === 'collections'),
)

// 二级媒体库标题排序时的首字母拼音自动滚动定位（# + A-Z）
const ALPHA_KEYS = ['#', ...'ABCDEFGHIJKLMNOPQRSTUVWXYZ'.split('')]
const activeInitial = ref<string>('')
const alphaToastLetter = ref<string>('')
const highlightedInitial = ref<string>('')
const alphaScrubbing = ref(false)
let alphaToastTimer: ReturnType<typeof setTimeout> | null = null
let alphaHighlightTimer: ReturnType<typeof setTimeout> | null = null
let alphaScrollLockUntil = 0
let alphaRafId = 0

const showAlphaIndexRail = computed(
  () =>
    props.mode === 'library' &&
    sortBy.value === 'title' &&
    !effectiveGroupByCollection.value &&
    baseFilteredItems.value.length > 0,
)

const alphaDisplayKeys = computed(() => (sortAsc.value ? ALPHA_KEYS : [...ALPHA_KEYS].reverse()))

const initialCountMap = computed<Record<string, number>>(() => {
  const counts: Record<string, number> = {}
  if (!showAlphaIndexRail.value) return counts
  for (const it of baseFilteredItems.value) {
    const ch = getTitleInitial(it)
    counts[ch] = (counts[ch] || 0) + 1
  }
  return counts
})

const filteredItems = computed(() => {
  const list = baseFilteredItems.value
  const dir = sortAsc.value ? 1 : -1
  const key = sortBy.value
  const seed = randomSeed.value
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

// 记录每个首字母在当前排序列表中首次出现的作品 ID，用于精准定位滚动锚点
const firstItemIdByInitial = computed<Record<string, string>>(() => {
  const map: Record<string, string> = {}
  if (!showAlphaIndexRail.value) return map
  for (const it of filteredItems.value) {
    const ch = getTitleInitial(it)
    if (!map[ch]) {
      map[ch] = it.id
    }
  }
  return map
})

function itemAlphaAnchor(item: MediaItem): string | undefined {
  if (!showAlphaIndexRail.value) return undefined
  const ch = getTitleInitial(item)
  return firstItemIdByInitial.value[ch] === item.id ? ch : undefined
}

function showAlphaToast(letter: string) {
  alphaToastLetter.value = letter
  highlightedInitial.value = letter
  if (alphaToastTimer) clearTimeout(alphaToastTimer)
  if (alphaHighlightTimer) clearTimeout(alphaHighlightTimer)
  alphaToastTimer = setTimeout(() => {
    if (!alphaScrubbing.value) {
      alphaToastLetter.value = ''
    }
  }, 680)
  alphaHighlightTimer = setTimeout(() => {
    if (!alphaScrubbing.value) {
      highlightedInitial.value = ''
    }
  }, 1800)
}

function isAlphaHighlighted(item: MediaItem): boolean {
  return Boolean(showAlphaIndexRail.value && highlightedInitial.value && getTitleInitial(item) === highlightedInitial.value)
}

function isAlphaFirstHighlighted(item: MediaItem): boolean {
  return Boolean(isAlphaHighlighted(item) && firstItemIdByInitial.value[highlightedInitial.value] === item.id)
}

function scrollToInitial(letter: string, instant = false) {
  if (!initialCountMap.value[letter]) return
  const container = pageScrollRef.value
  if (!container) return
  const escaped = letter === '#' ? '\\#' : letter
  const target = container.querySelector<HTMLElement>(`[data-alpha-anchor="${escaped}"]`)
  if (!target) return

  const containerRect = container.getBoundingClientRect()
  const targetRect = target.getBoundingClientRect()
  const top = Math.max(0, container.scrollTop + (targetRect.top - containerRect.top) - 96)

  activeInitial.value = letter
  alphaScrollLockUntil = Date.now() + (instant ? 120 : 480)
  showAlphaToast(letter)
  container.scrollTo({ top, behavior: instant ? 'auto' : 'smooth' })
}

function syncActiveInitialFromScroll() {
  if (!showAlphaIndexRail.value || Date.now() < alphaScrollLockUntil) return
  const container = pageScrollRef.value
  if (!container) return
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

function pickLetterFromPoint(clientX: number, clientY: number): string {
  const el = document.elementFromPoint(clientX, clientY) as HTMLElement | null
  return el?.dataset?.alphaKey || ''
}

function handleAlphaPointerDown(e: PointerEvent) {
  const letter = pickLetterFromPoint(e.clientX, e.clientY)
  if (!letter || !initialCountMap.value[letter]) return
  alphaScrubbing.value = true
  ;(e.currentTarget as HTMLElement | null)?.setPointerCapture?.(e.pointerId)
  scrollToInitial(letter, false)
}

function handleAlphaPointerMove(e: PointerEvent) {
  if (!alphaScrubbing.value) return
  const letter = pickLetterFromPoint(e.clientX, e.clientY)
  if (letter && letter !== activeInitial.value && initialCountMap.value[letter]) {
    scrollToInitial(letter, true)
  }
}

function handleAlphaPointerEnd() {
  if (!alphaScrubbing.value) return
  alphaScrubbing.value = false
  if (alphaToastTimer) clearTimeout(alphaToastTimer)
  if (alphaHighlightTimer) clearTimeout(alphaHighlightTimer)
  alphaToastTimer = setTimeout(() => {
    alphaToastLetter.value = ''
  }, 420)
  alphaHighlightTimer = setTimeout(() => {
    highlightedInitial.value = ''
  }, 1600)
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
  if (alphaToastTimer) clearTimeout(alphaToastTimer)
  if (alphaHighlightTimer) clearTimeout(alphaHighlightTimer)
  if (alphaRafId) cancelAnimationFrame(alphaRafId)
})

const collectionGroups = computed(() => {
  const map = new Map<string, MediaItem[]>()
  for (const it of filteredItems.value) {
    const key = it.collection || '独立作品'
    if (!map.has(key)) map.set(key, [])
    map.get(key)!.push(it)
  }
  return Array.from(map.entries()).sort((a, b) => {
    if (a[0] === '独立作品') return 1
    if (b[0] === '独立作品') return -1
    return b[1].length - a[1].length
  })
})

// 首页 Hero 独立随机种子：每次启动随机抽选 8 部不同作品，不受下方媒体库排序规则影响
const heroRandomSeed = ref(Math.floor(Math.random() * 0x7fffffff) + 1)

const heroCandidates = computed(() => {
  // 优先从全部作品中挑选拥有横版高清剧照（backdropUrl）的作品，避免竖版封面强行横铺导致发糊
  const sourcePool = props.items.filter((it) => Boolean(it.backdropUrl))
  const pool = sourcePool.length > 0 ? sourcePool : props.items.filter((it) => Boolean(it.posterUrl))
  if (pool.length <= 8) return pool
  const seed = heroRandomSeed.value
  return [...pool]
    .sort((a, b) => stableHash(a.sourceId + ':' + a.id, seed) - stableHash(b.sourceId + ':' + b.id, seed))
    .slice(0, 8)
})

const currentHero = computed(() => heroCandidates.value[activeSlide.value] ?? null)
const heroLowRes = ref(false)
// 双层交叉淡入淡出背景槽位，切换 Hero 剧照时预加载后平滑过渡（零硬切闪烁）
const heroBgSlots = ref<[string, string]>(['', ''])
const heroBgLowRes = ref<[boolean, boolean]>([false, false])
const activeHeroBgSlot = ref<0 | 1>(0)
let heroBgSwitchSeq = 0

function setHeroBackdrop(src: string, fallbackLowRes: boolean) {
  const curSlot = activeHeroBgSlot.value
  const curSrc = heroBgSlots.value[curSlot]
  if (!src) {
    heroBgSwitchSeq++
    heroBgSlots.value = ['', '']
    heroBgLowRes.value = [false, false]
    heroLowRes.value = false
    return
  }
  // 首次加载或与当前一致：直接写入当前槽位，无多余延迟
  if (!curSrc || curSrc === src) {
    const nextSlots: [string, string] = [...heroBgSlots.value] as [string, string]
    const nextLow: [boolean, boolean] = [...heroBgLowRes.value] as [boolean, boolean]
    nextSlots[curSlot] = src
    nextLow[curSlot] = fallbackLowRes
    heroBgSlots.value = nextSlots
    heroBgLowRes.value = nextLow
    heroLowRes.value = fallbackLowRes
    return
  }

  const seq = ++heroBgSwitchSeq
  const nextSlot: 0 | 1 = curSlot === 0 ? 1 : 0
  const commit = (lowRes: boolean) => {
    if (seq !== heroBgSwitchSeq) return
    const nextSlots: [string, string] = [...heroBgSlots.value] as [string, string]
    const nextLow: [boolean, boolean] = [...heroBgLowRes.value] as [boolean, boolean]
    nextSlots[nextSlot] = src
    nextLow[nextSlot] = lowRes
    heroBgSlots.value = nextSlots
    heroBgLowRes.value = nextLow
    heroLowRes.value = lowRes
    requestAnimationFrame(() => {
      if (seq !== heroBgSwitchSeq) return
      activeHeroBgSlot.value = nextSlot
    })
  }

  const preloader = new Image()
  preloader.onload = () => {
    const low =
      preloader.naturalWidth > 0 && preloader.naturalHeight > 0
        ? preloader.naturalWidth < preloader.naturalHeight || preloader.naturalWidth < 900
        : fallbackLowRes
    commit(low)
  }
  preloader.onerror = () => commit(fallbackLowRes)
  preloader.src = src
}

watch(
  currentHero,
  (hero) => {
    const src = hero?.backdropUrl || hero?.posterUrl || ''
    const fallbackLowRes = Boolean(hero && !hero.backdropUrl)
    setHeroBackdrop(src, fallbackLowRes)
    applyMonetFromUrl(src)
  },
  { immediate: true },
)

function handleHeroBackdropLoad(e: Event, slotIdx: 0 | 1) {
  const img = e.target as HTMLImageElement | null
  if (!img || !img.naturalWidth || !img.naturalHeight) return
  const low = img.naturalWidth < img.naturalHeight || img.naturalWidth < 900
  const nextLow: [boolean, boolean] = [...heroBgLowRes.value] as [boolean, boolean]
  nextLow[slotIdx] = low
  heroBgLowRes.value = nextLow
  if (slotIdx === activeHeroBgSlot.value) {
    heroLowRes.value = low
  }
}

watch(heroCandidates, (list) => {
  if (activeSlide.value >= list.length) activeSlide.value = 0
})

function stepHero(delta: number) {
  const len = heroCandidates.value.length
  if (len <= 1) return
  activeSlide.value = (activeSlide.value + delta + len) % len
}

// Hero 自动轮播（鼠标悬停暂停）
const heroHovering = ref(false)
let heroAutoTimer: ReturnType<typeof setInterval> | null = null

function clearHeroAutoTimer() {
  if (heroAutoTimer) {
    clearInterval(heroAutoTimer)
    heroAutoTimer = null
  }
}

watch(
  () => [
    props.mode,
    prefs.value.homeShowHero,
    prefs.value.heroAutoPlay,
    prefs.value.heroAutoPlaySec,
    heroCandidates.value.length,
    heroHovering.value,
    props.keyword,
    props.actorFilter,
  ],
  () => {
    clearHeroAutoTimer()
    if (
      props.mode !== 'home' ||
      !prefs.value.homeShowHero ||
      !prefs.value.heroAutoPlay ||
      heroHovering.value ||
      props.keyword ||
      props.actorFilter ||
      heroCandidates.value.length <= 1
    ) {
      return
    }
    const ms = Math.max(3, prefs.value.heroAutoPlaySec || 8) * 1000
    heroAutoTimer = setInterval(() => {
      stepHero(1)
    }, ms)
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  clearHeroAutoTimer()
  if (scanPollTimer) {
    clearInterval(scanPollTimer)
    scanPollTimer = null
  }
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

const showHeroBlock = computed(
  () => props.mode === 'home' && prefs.value.homeShowHero && Boolean(currentHero.value) && !props.keyword && !props.actorFilter,
)
const showContinueBlock = computed(
  () => props.mode === 'home' && prefs.value.homeShowContinue && props.continueWatching.length > 0 && !props.keyword && !props.actorFilter,
)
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
    shelves: showShelvesBlock.value,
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

// ---- 今日更新 / 追番时间表 ----
const selectedScheduleWeekday = ref<number | null>(null)

watch(
  () => props.schedule,
  (days) => {
    if (!days || days.length === 0) {
      selectedScheduleWeekday.value = null
      return
    }
    if (selectedScheduleWeekday.value !== null && days.some((d) => d.weekday === selectedScheduleWeekday.value)) {
      return
    }
    const today = days.find((d) => d.isToday)
    selectedScheduleWeekday.value = today ? today.weekday : days[0].weekday
  },
  { immediate: true },
)

const activeScheduleDay = computed<ScheduleDay | null>(() => {
  if (!props.schedule || props.schedule.length === 0) return null
  return (
    props.schedule.find((d) => d.weekday === selectedScheduleWeekday.value) ??
    props.schedule.find((d) => d.isToday) ??
    props.schedule[0]
  )
})

const scheduleSummaryText = computed(() => {
  const day = activeScheduleDay.value
  if (!day) return ''
  const total = day.items.length
  if (day.isToday) {
    const updated = day.items.filter((x) => x.updatedToday).length
    if (total === 0) return '今日暂无更新'
    return updated > 0 ? `今日 ${total} 部 · ${updated} 部已更新` : `今日共 ${total} 部`
  }
  return total > 0 ? `${day.label}共 ${total} 部` : `${day.label}暂无更新`
})

function formatRelativeUpdate(ts: number): string {
  if (!ts || ts <= 0) return ''
  const diffMin = Math.floor((Date.now() - ts) / 60000)
  if (diffMin < 1) return '刚刚更新'
  if (diffMin < 60) return `${diffMin} 分钟前`
  const diffHour = Math.floor(diffMin / 60)
  if (diffHour < 24) return `${diffHour} 小时前`
  const diffDay = Math.floor(diffHour / 24)
  if (diffDay < 7) return `${diffDay} 天前`
  return ''
}
</script>

<template>
  <div ref="pageScrollRef" class="home-page" @scroll.passive="handlePageScroll">
    <!-- 演职员反查提示条 -->
    <div v-if="actorFilter" class="actor-filter-bar">
      <span>正在筛选演职员 / 声优相关作品：</span>
      <NTag type="info" round closable @close="emit('clear-actor')">{{ actorFilter }}</NTag>
    </div>

    <!-- 空状态 -->
    <section v-if="!loading && filteredItems.length === 0" class="empty-stage">
      <div class="empty-card">
        <div class="empty-kicker">ANIKINO CINEMA</div>
        <h2>{{ mode === 'favorites' ? '还没有收藏的作品' : '开启你的沉浸式影院' }}</h2>
        <p>
          {{
            mode === 'favorites'
              ? '在任意作品详情页点击收藏按钮，即可将喜爱的番剧与电影加入此处。'
              : keyword || selectedGenre || selectedYear || actorFilter
                ? '没有符合当前搜索或筛选条件的作品，试试清除筛选条件。'
                : '添加本地刮削目录（支持 tvshow.nfo / movie.nfo 与外挂字幕）或接入 Emby / Jellyfin / Plex 播放源，立即构建剧场海报墙。'
          }}
        </p>
        <NButton v-if="mode !== 'favorites' && !keyword && !actorFilter" type="primary" size="large" round @click="emit('add-source')">
          <template #icon>
            <NIcon><AddOutline /></NIcon>
          </template>
          添加播放源
        </NButton>
      </div>
    </section>

    <!-- 首页专属 1:1 骨架屏（顶部 Hero 横幅 + 16:9 继续观看行 + 2:3 海报行） -->
    <section
      v-else-if="mode === 'home' && !keyword && !actorFilter && loading && shelves.length === 0 && filteredItems.length === 0"
      class="home-skeleton-stage"
    >
      <div class="home-sk-hero">
        <div class="home-sk-hero-content">
          <div class="home-sk-block logo" />
          <div class="home-sk-meta-row">
            <div class="home-sk-block chip" />
            <div class="home-sk-block chip short" />
            <div class="home-sk-block chip wide" />
          </div>
          <div class="home-sk-block plot" />
          <div class="home-sk-block plot short" />
          <div class="home-sk-block btn" />
        </div>
      </div>

      <div class="home-sk-shelf">
        <div class="home-sk-block shelf-title" />
        <div class="home-sk-row">
          <div v-for="n in 7" :key="'cw-sk-' + n" class="home-sk-cw-card">
            <div class="home-sk-block cw-thumb" />
            <div class="home-sk-block cw-label" />
          </div>
        </div>
      </div>

      <div class="home-sk-shelf">
        <div class="home-sk-block shelf-title short" />
        <div class="home-sk-row">
          <div v-for="n in 9" :key="'ps-sk-' + n" class="home-sk-poster-card">
            <div class="home-sk-block ps-thumb" />
            <div class="home-sk-block ps-label" />
            <div class="home-sk-block ps-year" />
          </div>
        </div>
      </div>
    </section>

    <template v-else>
      <!-- 首页专属：全屏 100vh 移轴景深 Hero Banner（延伸至继续观看背后，彻底零交界线） -->
      <section
        v-if="showHeroBlock && currentHero"
        class="hero-stage"
        :class="isDark ? 'is-dark' : 'is-light'"
        @mouseenter="heroHovering = true"
        @mouseleave="heroHovering = false"
      >
        <img
          v-if="heroBgSlots[0]"
          class="hero-backdrop"
          :class="{ 'is-active': activeHeroBgSlot === 0, 'is-ambient': heroBgLowRes[0] }"
          :src="heroBgSlots[0]"
          :alt="currentHero.title"
          @load="handleHeroBackdropLoad($event, 0)"
        />
        <img
          v-if="heroBgSlots[1]"
          class="hero-backdrop"
          :class="{ 'is-active': activeHeroBgSlot === 1, 'is-ambient': heroBgLowRes[1] }"
          :src="heroBgSlots[1]"
          :alt="currentHero.title"
          @load="handleHeroBackdropLoad($event, 1)"
        />
        <div class="hero-scrim" />

        <!-- 竖图或低清背景降级时，右侧清晰展示原比例高清海报 -->
        <div
          v-if="heroLowRes && currentHero.posterUrl"
          class="hero-poster-showcase"
          @click="emit('open-detail', currentHero.sourceId, currentHero.id)"
        >
          <img :src="currentHero.posterUrl" :alt="currentHero.title" />
        </div>

        <button v-if="heroCandidates.length > 1" type="button" class="hero-arrow left" @click="stepHero(-1)">
          <NIcon :size="20"><ChevronBackOutline /></NIcon>
        </button>
        <button v-if="heroCandidates.length > 1" type="button" class="hero-arrow right" @click="stepHero(1)">
          <NIcon :size="20"><ChevronForwardOutline /></NIcon>
        </button>

        <Transition name="hero-content-fade" mode="out-in">
          <div :key="currentHero.sourceId + ':' + currentHero.id" class="hero-content">
            <img v-if="currentHero.logoUrl" class="hero-logo" :src="currentHero.logoUrl" :alt="currentHero.title" />
            <h1 v-else class="hero-title">{{ currentHero.title }}</h1>

            <div class="hero-meta">
              <span v-if="currentHero.year">{{ currentHero.year }}</span>
              <span v-if="currentHero.rating > 0" class="hero-rating">
                <NIcon :size="14" color="#f59e0b"><Star /></NIcon>
                {{ currentHero.rating.toFixed(1) }}
              </span>
              <span v-if="currentHero.genres.length">{{ currentHero.genres.slice(0, 3).join(' · ') }}</span>
              <span v-if="currentHero.episodeCount > 0">{{ currentHero.episodeCount }} 集</span>
            </div>

            <p v-if="currentHero.plot" class="hero-plot">{{ currentHero.plot }}</p>

            <div class="hero-actions">
              <button type="button" class="hero-play-btn" @click="emit('open-detail', currentHero.sourceId, currentHero.id)">
                <NIcon :size="18"><PlayOutline /></NIcon>
                进入剧场详情
              </button>
            </div>
          </div>
        </Transition>

        <!-- 轮播横条指示器：居中位于 Hero 最底部 -->
        <div v-if="heroCandidates.length > 1" class="hero-dots-center">
          <button
            v-for="(item, idx) in heroCandidates"
            :key="item.id"
            type="button"
            class="hero-dot"
            :class="{ active: idx === activeSlide }"
            @click="activeSlide = idx"
          />
        </div>
      </section>

      <!-- 首页可自由排序的模块流容器（继续观看 / 追番时间表 / 我的媒体 / 媒体库海报行） -->
      <div
        v-if="showContinueBlock || showScheduleBlock || showMyMediaBlock || showShelvesBlock"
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
        <HorizontalShelf :item-count="continueWatching.length">
          <article
            v-for="cw in continueWatching"
            :key="cw.historyId"
            class="continue-card"
            @click="emit('open-detail', cw.item.sourceId, cw.item.id)"
            @contextmenu.prevent="openCoverMenu($event, cw.item, cw.episodeId)"
          >
            <div class="continue-thumb">
              <img
                v-if="cw.item.backdropUrl || cw.item.posterUrl"
                :src="cw.item.backdropUrl || cw.item.posterUrl"
                :alt="cw.item.title"
                loading="lazy"
              />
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
      <section
        v-if="showScheduleBlock"
        class="shelf-section schedule-section"
        :class="homeSectionTopClass('schedule')"
        :style="{ order: homeSectionOrderMap.schedule }"
      >
        <div class="schedule-head">
          <div class="schedule-title-wrap">
            <h3>追番时间表</h3>
            <span v-if="scheduleSummaryText" class="schedule-summary-pill">{{ scheduleSummaryText }}</span>
          </div>
          <div class="schedule-day-tabs" role="tablist" aria-label="星期切换">
            <button
              v-for="day in schedule"
              :key="day.weekday"
              type="button"
              role="tab"
              class="schedule-day-btn"
              :class="{
                active: activeScheduleDay?.weekday === day.weekday,
                today: day.isToday,
                empty: day.items.length === 0,
              }"
              @click="selectedScheduleWeekday = day.weekday"
            >
              <span>{{ day.isToday ? '今日' : day.label }}</span>
              <span v-if="day.items.length > 0" class="day-count">{{ day.items.length }}</span>
            </button>
          </div>
        </div>

        <HorizontalShelf v-if="activeScheduleDay && activeScheduleDay.items.length > 0" :item-count="activeScheduleDay.items.length">
          <article
            v-for="entry in activeScheduleDay.items"
            :key="entry.item.sourceId + ':' + entry.item.id"
            class="schedule-card"
            :class="{ 'is-updated': entry.updatedToday }"
            @click="emit('open-detail', entry.item.sourceId, entry.item.id)"
            @contextmenu.prevent="openCoverMenu($event, entry.item)"
          >
            <div class="schedule-poster">
              <img
                v-if="entry.item.posterUrl || entry.item.backdropUrl"
                :src="entry.item.posterUrl || entry.item.backdropUrl"
                :alt="entry.item.title"
                loading="lazy"
              />
              <div v-else class="poster-fallback">{{ entry.item.title.slice(0, 2) }}</div>
              <button
                type="button"
                class="schedule-play-btn"
                title="立即播放"
                @click.stop="emit('quick-play', entry.item.sourceId, entry.item.id, '')"
              >
                <NIcon :size="14"><PlayOutline /></NIcon>
              </button>
            </div>
            <div class="schedule-meta">
              <div class="schedule-top-row">
                <span v-if="entry.updatedToday" class="schedule-new-pill">今日已更</span>
                <span v-else-if="entry.subgroup" class="schedule-sub-pill">{{ entry.subgroup }}</span>
                <span v-if="prefs.showRatingBadge && entry.item.rating > 0" class="schedule-rating">
                  <NIcon :size="11"><Star /></NIcon>
                  {{ entry.item.rating.toFixed(1) }}
                </span>
              </div>
              <div class="schedule-item-title" :title="entry.item.title">{{ entry.item.title }}</div>
              <div class="schedule-ep-line">
                <span>
                  {{
                    entry.totalEpisode > 0
                      ? `第 ${entry.currentEpisode} / ${entry.totalEpisode} 集`
                      : entry.currentEpisode > 0
                        ? `更新至第 ${entry.currentEpisode} 集`
                        : '等待更新'
                  }}
                </span>
                <span v-if="entry.updatedToday && entry.lastDownloadTime > 0" class="schedule-time-dot">
                  · {{ formatRelativeUpdate(entry.lastDownloadTime) }}
                </span>
              </div>
            </div>
          </article>
        </HorizontalShelf>

        <div v-else class="schedule-empty-bar">
          {{ activeScheduleDay?.label || '当日' }}暂无在追番剧更新
        </div>
      </section>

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
            :key="sh.id"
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
            <div class="view-cover-title">{{ sh.title }}</div>
          </article>
        </HorizontalShelf>
      </section>

      <!-- 首页下方：按每个媒体库分排的 Full-Bleed 横向竖版海报行（电影 > / 番剧 > / 动画电影 >） -->
      <div
        v-if="showShelvesBlock"
        class="home-shelves-group"
        :style="{ order: homeSectionOrderMap.shelves }"
      >
        <section
          v-for="(sh, shIdx) in visibleShelves"
          :key="'row-' + sh.id"
          class="shelf-section poster-shelf-section"
          :class="shIdx === 0 ? homeSectionTopClass('shelves') : undefined"
        >
          <div
            class="section-head clickable"
            @click="emit('open-shelf', sh)"
            @contextmenu.prevent="openShelfMenu($event, sh)"
          >
            <h3>
              {{ sh.title }}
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
          <HorizontalShelf :item-count="sh.items.length">
            <article
              v-for="item in sh.items"
              :key="item.id"
              class="shelf-poster-card"
              @click="emit('open-detail', item.sourceId, item.id)"
              @contextmenu.prevent="openCoverMenu($event, item)"
            >
              <div class="shelf-poster-frame">
                <img
                  v-if="item.posterUrl || item.backdropUrl"
                  :src="item.posterUrl || item.backdropUrl"
                  :alt="item.title"
                  loading="lazy"
                />
                <div v-else class="poster-fallback">{{ item.title.slice(0, 2) }}</div>

                <span v-if="prefs.showPosterBadges && item.played" class="poster-played-badge" title="已看">
                  <NIcon :size="11"><CheckmarkOutline /></NIcon>
                </span>
                <span v-else-if="prefs.showPosterBadges && item.mediaType === 'series' && item.episodeCount > 0" class="poster-circle-badge">
                  {{ item.episodeCount }}
                </span>
                <span v-if="prefs.showRatingBadge && item.rating > 0" class="poster-rating-pill">
                  <NIcon :size="10"><Star /></NIcon>
                  {{ item.rating.toFixed(1) }}
                </span>
              </div>
              <div class="shelf-poster-info">
                <div class="shelf-poster-title" :title="item.title">{{ item.title }}</div>
                <div
                  v-if="prefs.showOriginalTitle && item.originalTitle && item.originalTitle !== item.title"
                  class="poster-orig-title"
                  :title="item.originalTitle"
                >
                  {{ item.originalTitle }}
                </div>
                <div class="shelf-poster-year">{{ item.year || '' }}</div>
              </div>
            </article>
          </HorizontalShelf>
        </section>
      </div>
      </div>

      <!-- 二级媒体库次级工具栏（左排序胶囊 + 右密度/筛选/随机/总数，完全对齐参考图） -->
      <section v-if="mode === 'library'" class="lib-toolbar">
        <div class="lib-toolbar-left">
          <div class="sort-capsule">
            <NPopover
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
              <div class="sort-popover">
                <div class="sort-pop-title">排序：</div>
                <button
                  v-for="opt in sortDropdownOptions"
                  :key="opt.key"
                  type="button"
                  class="sort-pop-item"
                  :class="{ active: sortBy === opt.key }"
                  @click="handleSelectSort(opt)"
                >
                  <span class="sort-pop-check">
                    <NIcon v-if="sortBy === opt.key" :size="14"><CheckmarkOutline /></NIcon>
                  </span>
                  <span class="sort-pop-label">{{ opt.label }}</span>
                  <span class="sort-pop-dir">
                    <template v-if="sortBy === opt.key && opt.key !== 'random'">
                      <NIcon :size="13">
                        <ArrowUpOutline v-if="sortAsc" />
                        <ArrowDownOutline v-else />
                      </NIcon>
                    </template>
                  </span>
                </button>
              </div>
            </NPopover>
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
          <button
            type="button"
            class="lib-icon-btn"
            :class="{ active: denseGrid }"
            title="切换海报网格密度"
            @click="denseGrid = !denseGrid"
          >
            <NIcon :size="15"><GridOutline /></NIcon>
          </button>

          <NPopover trigger="click" placement="bottom-end">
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
          </NPopover>

          <button
            type="button"
            class="lib-icon-btn"
            title="随机一部"
            @click="pickRandomItem"
          >
            <NIcon :size="15"><ShuffleOutline /></NIcon>
          </button>

          <span v-if="loading" class="lib-loading-badge">
            <span class="lib-loading-dot" />
            {{ filteredItems.length > 0 ? '刷新中' : '加载中' }}
          </span>
          <span v-else class="lib-count-text">{{ filteredItems.length }} 项目</span>
        </div>
      </section>

      <!-- 二级媒体库顶部极细加载流光条 -->
      <div v-if="mode === 'library' && loading" class="lib-progress-bar" aria-hidden="true">
        <div class="lib-progress-runner" />
      </div>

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

      <!-- 合集分组视图 -->
      <template v-if="mode === 'library' && effectiveGroupByCollection">
        <section v-for="[groupName, groupItems] in collectionGroups" :key="groupName" class="library-section">
          <div class="section-head">
            <h3>{{ groupName }}</h3>
            <span class="section-count">{{ groupItems.length }} 项目</span>
          </div>
          <div class="poster-grid" :class="posterGridDensityClass">
            <article
              v-for="item in groupItems"
              :key="item.id"
              class="poster-card"
              @click="emit('open-detail', item.sourceId, item.id)"
              @contextmenu.prevent="openCoverMenu($event, item)"
            >
              <div class="poster-frame">
                <img v-if="item.posterUrl || item.backdropUrl" :src="item.posterUrl || item.backdropUrl" :alt="item.title" loading="lazy" />
                <div v-else class="poster-fallback">{{ item.title.slice(0, 2) }}</div>
                <span v-if="prefs.showPosterBadges && item.played" class="poster-played-badge" title="已看">
                  <NIcon :size="11"><CheckmarkOutline /></NIcon>
                </span>
                <span v-else-if="prefs.showPosterBadges && item.mediaType === 'series' && item.episodeCount > 0" class="poster-circle-badge">
                  {{ item.episodeCount }}
                </span>
                <span v-if="prefs.showRatingBadge && item.rating > 0" class="poster-rating-pill">
                  <NIcon :size="10"><Star /></NIcon>
                  {{ item.rating.toFixed(1) }}
                </span>
              </div>
              <div class="poster-info">
                <div class="poster-title-2line" :title="item.title">{{ item.title }}</div>
                <div
                  v-if="prefs.showOriginalTitle && item.originalTitle && item.originalTitle !== item.title"
                  class="poster-orig-title"
                  :title="item.originalTitle"
                >
                  {{ item.originalTitle }}
                </div>
                <div class="poster-sub">{{ item.year || '' }}</div>
              </div>
            </article>
          </div>
        </section>
      </template>

      <!-- 标准海报墙（二级媒体库 / 收藏 / 搜索结果，或无货架时兜底） -->
      <section
        v-else-if="mode !== 'home' || shelves.length === 0 || keyword || actorFilter"
        class="library-section"
        :class="{ 'top-safe': mode !== 'library' && !actorFilter }"
      >
        <div v-if="mode !== 'library'" class="section-head">
          <h3>{{ mode === 'favorites' ? '我的收藏' : '全部作品' }}</h3>
          <span class="section-count">{{ filteredItems.length }} 项目</span>
        </div>

        <div v-if="loading && filteredItems.length === 0" class="poster-grid" :class="{ dense: mode === 'library' && denseGrid }">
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

        <div v-else class="poster-grid poster-grid-ready" :class="posterGridDensityClass">
          <article
            v-for="item in filteredItems"
            :key="item.id"
            class="poster-card"
            :class="{
              'alpha-match-highlight': isAlphaHighlighted(item),
              'alpha-first-highlight': isAlphaFirstHighlighted(item),
            }"
            :data-alpha-anchor="itemAlphaAnchor(item)"
            @click="emit('open-detail', item.sourceId, item.id)"
            @contextmenu.prevent="openCoverMenu($event, item)"
          >
            <div class="poster-frame">
              <img
                v-if="item.posterUrl || item.backdropUrl"
                :src="item.posterUrl || item.backdropUrl"
                :alt="item.title"
                loading="lazy"
              />
              <div v-else class="poster-fallback">{{ item.title.slice(0, 2) }}</div>

              <span v-if="prefs.showPosterBadges && item.played" class="poster-played-badge" title="已看">
                <NIcon :size="11"><CheckmarkOutline /></NIcon>
              </span>
              <span v-else-if="prefs.showPosterBadges && item.mediaType === 'series' && item.episodeCount > 0" class="poster-circle-badge">
                {{ item.episodeCount }}
              </span>
              <span v-if="prefs.showRatingBadge && item.rating > 0" class="poster-rating-pill">
                <NIcon :size="10"><Star /></NIcon>
                {{ item.rating.toFixed(1) }}
              </span>
            </div>

            <div class="poster-info">
              <div class="poster-title-2line" :title="item.title">{{ item.title }}</div>
              <div
                v-if="prefs.showOriginalTitle && item.originalTitle && item.originalTitle !== item.title"
                class="poster-orig-title"
                :title="item.originalTitle"
              >
                {{ item.originalTitle }}
              </div>
              <div class="poster-sub">{{ item.year || '' }}</div>
            </div>
          </article>
        </div>
      </section>
    </template>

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

    <!-- 二级媒体库标题排序：右侧悬浮拼音首字母自动滚动索引条 -->
    <nav
      v-if="showAlphaIndexRail"
      class="alpha-index-rail"
      aria-label="按标题首字母拼音快速定位"
      @pointerdown.prevent="handleAlphaPointerDown"
      @pointermove="handleAlphaPointerMove"
      @pointerup="handleAlphaPointerEnd"
      @pointercancel="handleAlphaPointerEnd"
    >
      <button
        v-for="ch in alphaDisplayKeys"
        :key="ch"
        type="button"
        class="alpha-rail-btn"
        :data-alpha-key="ch"
        :class="{
          active: activeInitial === ch,
          empty: !initialCountMap[ch],
        }"
        :disabled="!initialCountMap[ch]"
        :title="initialCountMap[ch] ? `${ch}（${initialCountMap[ch]} 部）` : `${ch}（无作品）`"
      >
        {{ ch }}
      </button>
    </nav>

    <!-- 切换首字母时的悬浮大字母气泡提示 -->
    <Transition name="alpha-toast-fade">
      <div v-if="showAlphaIndexRail && alphaToastLetter" class="alpha-toast-bubble" aria-hidden="true">
        {{ alphaToastLetter }}
      </div>
    </Transition>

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
    <NModal
      v-model:show="forceModalShow"
      preset="card"
      :title="
        forceModalTarget?.kind === 'shelf'
          ? `强制重新刮削 · ${forceModalTarget.shelf.title}`
          : `强制重新刮削 · ${forceModalTarget?.item.title || ''}`
      "
      style="width: 440px; max-width: 92vw; border-radius: 16px"
      :mask-closable="!forceModalSubmitting"
    >
      <div class="force-scrape-body">
        <div
          class="force-opt-row"
          role="checkbox"
          :aria-checked="forceOpts.overwriteMetadata"
          @click="forceOpts.overwriteMetadata = !forceOpts.overwriteMetadata"
        >
          <NCheckbox v-model:checked="forceOpts.overwriteMetadata" @click.stop />
          <div class="force-opt-text">
            <div class="force-opt-title">强制重新拉取元数据</div>
            <div class="force-opt-sub">忽略增量跳过与冷却期，从 TMDB 重新更新简介、评分与分集标题</div>
          </div>
        </div>

        <div
          class="force-opt-row"
          role="checkbox"
          :aria-checked="forceOpts.overwriteNfo"
          @click="forceOpts.overwriteNfo = !forceOpts.overwriteNfo"
        >
          <NCheckbox v-model:checked="forceOpts.overwriteNfo" @click.stop />
          <div class="force-opt-text">
            <div class="force-opt-title">强制覆盖本地 .nfo</div>
            <div class="force-opt-sub">重新生成并覆盖作品目录中的 movie.nfo / tvshow.nfo</div>
          </div>
        </div>

        <div
          class="force-opt-row"
          role="checkbox"
          :aria-checked="forceOpts.overwriteImages"
          @click="forceOpts.overwriteImages = !forceOpts.overwriteImages"
        >
          <NCheckbox v-model:checked="forceOpts.overwriteImages" @click.stop />
          <div class="force-opt-text">
            <div class="force-opt-title">强制覆盖图片</div>
            <div class="force-opt-sub">重新下载并覆盖海报（poster）、剧照（fanart）与分集封面</div>
          </div>
        </div>

        <div
          v-if="forceModalTarget?.kind === 'shelf'"
          class="force-opt-row force-opt-divider"
          role="checkbox"
          :aria-checked="forceOpts.includeLocked"
          @click="forceOpts.includeLocked = !forceOpts.includeLocked"
        >
          <NCheckbox v-model:checked="forceOpts.includeLocked" @click.stop />
          <div class="force-opt-text">
            <div class="force-opt-title">包含已手动锁定的作品</div>
            <div class="force-opt-sub">默认跳过此前手动指定 TMDB ID 的条目，防止误覆盖</div>
          </div>
        </div>
      </div>

      <template #footer>
        <div class="force-scrape-footer">
          <NButton size="small" :disabled="forceModalSubmitting" @click="forceModalShow = false">取消</NButton>
          <NButton
            size="small"
            type="primary"
            :loading="forceModalSubmitting"
            :disabled="!forceHasSelection"
            @click="handleConfirmForceScrape"
          >
            开始刮削
          </NButton>
        </div>
      </template>
    </NModal>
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
  background: color-mix(in srgb, var(--bg-canvas) 36%, rgba(15, 23, 42, 0.24));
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

.hero-stage {
  position: relative;
  /* 直接铺满整屏 100vh，延伸到下方「继续观看」背后，彻底消除截断边界 */
  height: 100vh;
  min-height: 620px;
  max-height: 980px;
  overflow: hidden;
  display: flex;
  align-items: flex-end;
}

.hero-backdrop {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center 20%;
  /* 长达半屏的超平缓羽化，与底层同构图模糊背景自然融为一体 */
  -webkit-mask-image: linear-gradient(
    180deg,
    #000 0%,
    #000 38%,
    rgba(0, 0, 0, 0.82) 54%,
    rgba(0, 0, 0, 0.46) 70%,
    rgba(0, 0, 0, 0.14) 86%,
    transparent 100%
  );
  mask-image: linear-gradient(
    180deg,
    #000 0%,
    #000 38%,
    rgba(0, 0, 0, 0.82) 54%,
    rgba(0, 0, 0, 0.46) 70%,
    rgba(0, 0, 0, 0.14) 86%,
    transparent 100%
  );
  opacity: 0;
  transition: opacity 0.85s ease, filter 0.35s ease, transform 0.35s ease;
}

.hero-backdrop.is-active {
  opacity: 1;
}

.hero-backdrop.is-ambient {
  filter: blur(36px) saturate(1.22);
  transform: scale(1.14);
}

.hero-backdrop.is-active.is-ambient {
  opacity: 0.78;
}

.hero-content-fade-enter-active,
.hero-content-fade-leave-active {
  transition: opacity 0.32s ease, transform 0.32s ease;
}

.hero-content-fade-enter-from {
  opacity: 0;
  transform: translateY(8px);
}

.hero-content-fade-leave-to {
  opacity: 0;
  transform: translateY(-6px);
}

.hero-poster-showcase {
  position: absolute;
  right: 88px;
  bottom: 248px;
  z-index: 4;
  width: 210px;
  aspect-ratio: 2 / 3;
  border-radius: 16px;
  overflow: hidden;
  cursor: pointer;
  border: 1px solid rgba(255, 255, 255, 0.16);
  box-shadow: 0 24px 56px rgba(0, 0, 0, 0.46);
  transition: transform 0.22s ease, box-shadow 0.22s ease;
}

.hero-poster-showcase:hover {
  transform: translateY(-4px) scale(1.02);
  box-shadow: 0 30px 64px rgba(0, 0, 0, 0.56);
}

.hero-poster-showcase img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

@media (max-width: 960px) {
  .hero-poster-showcase {
    display: none;
  }
}

/* 深色模式：柔和深炭雾化；浅色模式：彻底去掉黑色暗角，改用柔和亮白雾化 */
.hero-scrim {
  position: absolute;
  inset: 0;
  pointer-events: none;
  transition: background 0.4s ease;
}

.hero-stage.is-dark .hero-scrim {
  background:
    linear-gradient(
      180deg,
      rgba(10, 13, 19, 0.2) 0%,
      transparent 34%,
      rgba(10, 13, 19, 0.28) 66%,
      transparent 100%
    ),
    radial-gradient(
      ellipse 68% 60% at 18% 64%,
      rgba(10, 13, 19, 0.48) 0%,
      rgba(10, 13, 19, 0.16) 54%,
      transparent 82%
    );
}

.hero-stage.is-light .hero-scrim {
  background:
    linear-gradient(
      180deg,
      rgba(255, 255, 255, 0.12) 0%,
      transparent 32%,
      rgba(250, 252, 255, 0.46) 66%,
      transparent 100%
    ),
    radial-gradient(
      ellipse 66% 58% at 18% 64%,
      rgba(250, 252, 255, 0.62) 0%,
      rgba(250, 252, 255, 0.24) 52%,
      transparent 80%
    );
}

.hero-arrow {
  position: absolute;
  top: 40%;
  transform: translateY(-50%);
  z-index: 6;
  width: 38px;
  height: 38px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.18);
  background: rgba(15, 23, 42, 0.36);
  backdrop-filter: blur(12px);
  color: #fff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  opacity: 0;
  transition: opacity 0.2s ease, background 0.2s ease;
}

.hero-stage:hover .hero-arrow {
  opacity: 0.9;
}

.hero-arrow:hover {
  background: rgba(15, 23, 42, 0.65);
}

.hero-arrow.left { left: 20px; }
.hero-arrow.right { right: 20px; }

.hero-content {
  position: relative;
  z-index: 3;
  width: 100%;
  /* 预留底部空间给浮在雾化区上的「继续观看」行与轮播横条 */
  padding: 0 42px 262px;
  max-width: 780px;
  color: #f8fafc;
}

.hero-stage.is-light .hero-content {
  color: #1e293b;
}

.hero-logo {
  max-width: 320px;
  max-height: 92px;
  object-fit: contain;
  margin-bottom: 14px;
  filter: drop-shadow(0 6px 18px rgba(0, 0, 0, 0.28));
}

.hero-title {
  margin: 0 0 12px;
  font-size: 32px;
  font-weight: 800;
  text-shadow: 0 4px 20px rgba(0, 0, 0, 0.45);
}

.hero-stage.is-light .hero-title {
  color: #0f172a;
  text-shadow: 0 2px 14px rgba(255, 255, 255, 0.7);
}

.hero-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
  font-size: 13px;
  color: rgba(241, 245, 249, 0.9);
  margin-bottom: 10px;
}

.hero-stage.is-light .hero-meta {
  color: #334155;
  font-weight: 500;
}

.hero-rating {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-weight: 600;
}

.hero-plot {
  margin: 0 0 18px;
  font-size: 13.5px;
  line-height: 1.65;
  color: rgba(226, 232, 240, 0.88);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.hero-stage.is-light .hero-plot {
  color: #334155;
}

.hero-play-btn {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 10px 22px;
  border-radius: 12px;
  border: none;
  background: #ffffff;
  color: #0f172a;
  font-size: 14px;
  font-weight: 700;
  cursor: pointer;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.22);
}

.hero-stage.is-light .hero-play-btn {
  background: rgba(15, 23, 42, 0.86);
  color: #ffffff;
  box-shadow: 0 8px 22px rgba(15, 23, 42, 0.16);
}

.hero-dots-center {
  position: absolute;
  left: 50%;
  bottom: 224px;
  transform: translateX(-50%);
  z-index: 5;
  display: flex;
  align-items: center;
  gap: 8px;
}

.hero-dot {
  width: 14px;
  height: 3px;
  border-radius: 999px;
  border: none;
  padding: 0;
  background: rgba(255, 255, 255, 0.36);
  cursor: pointer;
  transition: all 0.22s ease;
}

.hero-dot.active {
  width: 24px;
  background: #ffffff;
}

.hero-stage.is-light .hero-dot {
  background: rgba(15, 23, 42, 0.22);
}

.hero-stage.is-light .hero-dot.active {
  background: rgba(15, 23, 42, 0.78);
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

.continue-row-wrap {
  position: relative;
  /* Full-bleed：左右突破父级 42px 内边距直达窗口边缘 */
  margin: 0 -42px;
}

.continue-row-wrap.fade-right .continue-row {
  -webkit-mask-image: linear-gradient(90deg, #000 0%, #000 calc(100% - 76px), transparent 100%);
  mask-image: linear-gradient(90deg, #000 0%, #000 calc(100% - 76px), transparent 100%);
}

.continue-row-wrap.fade-left.fade-right .continue-row {
  -webkit-mask-image: linear-gradient(90deg, transparent 0%, #000 56px, #000 calc(100% - 76px), transparent 100%);
  mask-image: linear-gradient(90deg, transparent 0%, #000 56px, #000 calc(100% - 76px), transparent 100%);
}

.continue-row-wrap.fade-left:not(.fade-right) .continue-row {
  -webkit-mask-image: linear-gradient(90deg, transparent 0%, #000 56px, #000 100%);
  mask-image: linear-gradient(90deg, transparent 0%, #000 56px, #000 100%);
}

.continue-edge-blur {
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  width: 68px;
  pointer-events: none;
  backdrop-filter: blur(4px);
  -webkit-backdrop-filter: blur(4px);
  -webkit-mask-image: linear-gradient(90deg, transparent 0%, #000 100%);
  mask-image: linear-gradient(90deg, transparent 0%, #000 100%);
}

.continue-row {
  display: flex;
  align-items: flex-start;
  gap: 14px;
  overflow-x: auto;
  padding: 24px 42px 20px;
  margin-top: -24px;
  margin-bottom: -16px;
  scrollbar-width: none;
}

.continue-row::-webkit-scrollbar {
  display: none;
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

.force-scrape-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.force-opt-row {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  cursor: pointer;
}

.force-opt-divider {
  padding-top: 12px;
  border-top: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
}

.force-opt-text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.force-opt-title {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ink-primary);
  line-height: 1.3;
}

.force-opt-sub {
  font-size: 12px;
  color: var(--ink-muted);
  line-height: 1.4;
}

.force-scrape-footer {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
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

/* 首页横向 2:3 竖版海报卡（锁死尺寸 + 右上角白色圆形集数气泡） */
.shelf-poster-card {
  flex: 0 0 148px;
  width: 148px;
  max-width: 148px;
  min-width: 0;
  cursor: pointer;
  transition: transform 0.18s ease;
}

.shelf-poster-card:hover {
  transform: translateY(-4px);
}

.shelf-poster-frame {
  position: relative;
  width: 148px;
  height: 222px;
  border-radius: 10px;
  overflow: hidden;
  background: var(--bg-surface);
  box-shadow: 0 10px 26px rgba(0, 0, 0, 0.22);
}

.shelf-poster-frame img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
  transition: transform 0.3s ease;
}

.shelf-poster-card:hover .shelf-poster-frame img {
  transform: scale(1.04);
}

.poster-circle-badge {
  position: absolute;
  top: 7px;
  right: 7px;
  min-width: 22px;
  height: 22px;
  padding: 0 6px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.94);
  color: #0f172a;
  font-size: 11px;
  font-weight: 700;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.28);
}

.shelf-poster-info {
  padding: 8px 2px 0;
}

.shelf-poster-title {
  font-size: 13px;
  font-weight: 500;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.shelf-poster-year {
  margin-top: 2px;
  font-size: 11.5px;
  color: var(--ink-muted);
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

.continue-thumb img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
  transition: transform 0.28s ease;
}

.continue-card:hover .continue-thumb img {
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

.lib-loading-badge {
  margin-left: 6px;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  font-weight: 500;
  color: var(--accent);
}

.lib-loading-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: var(--accent);
  animation: pulse-dot 1.1s ease-in-out infinite;
}

.lib-progress-bar {
  position: relative;
  height: 2px;
  margin: 0 32px 6px;
  border-radius: 999px;
  overflow: hidden;
  background: var(--border-subtle);
}

.lib-progress-runner {
  position: absolute;
  inset: 0;
  width: 36%;
  border-radius: 999px;
  background: linear-gradient(90deg, transparent, var(--accent), transparent);
  animation: progress-slide 1.25s cubic-bezier(0.4, 0, 0.2, 1) infinite;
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

/* 首页专属 1:1 影院骨架屏（Hero + 16:9 继续观看 + 2:3 竖版海报行） */
.home-skeleton-stage {
  width: 100%;
  min-height: 100%;
  padding-bottom: 42px;
  animation: sk-fade-in 0.2s ease;
}

.home-sk-block {
  position: relative;
  overflow: hidden;
  border-radius: 10px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
}

.home-sk-block::after {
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

.home-sk-hero {
  position: relative;
  height: min(68vh, 560px);
  min-height: 400px;
  display: flex;
  align-items: flex-end;
  padding: 0 36px 42px;
  background: linear-gradient(
    180deg,
    color-mix(in srgb, var(--bg-surface) 45%, transparent) 0%,
    color-mix(in srgb, var(--bg-surface) 18%, transparent) 62%,
    transparent 100%
  );
}

.home-sk-hero-content {
  width: min(520px, 72vw);
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.home-sk-block.logo {
  width: 240px;
  height: 54px;
  border-radius: 12px;
}

.home-sk-meta-row {
  display: flex;
  gap: 10px;
}

.home-sk-block.chip {
  width: 62px;
  height: 16px;
  border-radius: 999px;
}

.home-sk-block.chip.short {
  width: 48px;
}

.home-sk-block.chip.wide {
  width: 118px;
}

.home-sk-block.plot {
  width: 100%;
  height: 14px;
  border-radius: 7px;
}

.home-sk-block.plot.short {
  width: 72%;
}

.home-sk-block.btn {
  margin-top: 6px;
  width: 152px;
  height: 40px;
  border-radius: 999px;
}

.home-sk-shelf {
  margin-top: 12px;
  padding: 0 36px 24px;
}

.home-sk-block.shelf-title {
  width: 104px;
  height: 18px;
  border-radius: 8px;
  margin-bottom: 14px;
}

.home-sk-block.shelf-title.short {
  width: 82px;
}

.home-sk-row {
  display: flex;
  gap: 14px;
  overflow: hidden;
}

.home-sk-cw-card {
  flex: 0 0 218px;
  width: 218px;
}

.home-sk-block.cw-thumb {
  width: 218px;
  height: 123px;
  border-radius: 12px;
}

.home-sk-block.cw-label {
  margin-top: 8px;
  width: 132px;
  height: 13px;
  border-radius: 6px;
}

.home-sk-poster-card {
  flex: 0 0 148px;
  width: 148px;
}

.home-sk-block.ps-thumb {
  width: 148px;
  height: 222px;
  border-radius: 12px;
}

.home-sk-block.ps-label {
  margin-top: 8px;
  width: 112px;
  height: 13px;
  border-radius: 6px;
}

.home-sk-block.ps-year {
  margin-top: 5px;
  width: 46px;
  height: 11px;
  border-radius: 6px;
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

@keyframes pulse-dot {
  0%,
  100% {
    opacity: 0.35;
    transform: scale(0.85);
  }
  50% {
    opacity: 1;
    transform: scale(1.15);
  }
}

@keyframes progress-slide {
  0% {
    transform: translateX(-120%);
  }
  100% {
    transform: translateX(320%);
  }
}

.filter-popover {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 4px 2px;
}

.sort-popover {
  position: relative;
  width: 224px;
  padding: 8px;
  border-radius: 16px;
  isolation: isolate;
  display: flex;
  flex-direction: column;
  gap: 2px;
  user-select: none;
  box-shadow: 0 18px 42px rgba(0, 0, 0, 0.34);
  color: var(--ink-primary);
}

.sort-popover::before {
  content: '';
  position: absolute;
  inset: 0;
  z-index: -1;
  border-radius: 16px;
  clip-path: inset(0 round 16px);
  background: color-mix(in srgb, var(--bg-surface-strong) 84%, transparent);
  border: 1px solid var(--border-strong);
  backdrop-filter: blur(26px) saturate(160%);
  -webkit-backdrop-filter: blur(26px) saturate(160%);
  pointer-events: none;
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
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(154px, 1fr));
  gap: 20px 16px;
}

.poster-grid.dense {
  grid-template-columns: repeat(auto-fill, minmax(124px, 1fr));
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

/* ---- 今日更新 / 追番时间表 ---- */
.schedule-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  flex-wrap: wrap;
  margin-bottom: 14px;
}

.schedule-title-wrap {
  display: inline-flex;
  align-items: center;
  gap: 10px;
}

.schedule-title-wrap h3 {
  margin: 0;
  font-size: 18px;
  font-weight: 700;
  letter-spacing: -0.01em;
  color: var(--ink-primary);
}

.schedule-summary-pill {
  font-size: 12px;
  font-weight: 500;
  color: var(--accent);
  background: var(--accent-soft);
  padding: 2px 10px;
  border-radius: 999px;
}

.schedule-day-tabs {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px;
  border-radius: 999px;
  background: var(--surface-subtle, rgba(255, 255, 255, 0.05));
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
}

.schedule-day-btn {
  border: none;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 12.5px;
  font-weight: 500;
  padding: 5px 11px;
  border-radius: 999px;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  transition: background 0.16s ease, color 0.16s ease;
}

.schedule-day-btn.empty {
  opacity: 0.55;
}

.schedule-day-btn:hover {
  color: var(--ink-primary);
  background: rgba(129, 140, 248, 0.12);
}

.schedule-day-btn.active {
  background: var(--accent);
  color: #ffffff;
  opacity: 1;
}

.schedule-day-btn .day-count {
  font-size: 11px;
  opacity: 0.78;
}

.schedule-day-btn.active .day-count {
  opacity: 0.92;
}

.schedule-card {
  flex: 0 0 286px;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 10px;
  border-radius: 14px;
  background: var(--surface-card, rgba(255, 255, 255, 0.04));
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
  cursor: pointer;
  transition: transform 0.18s ease, border-color 0.18s ease, background 0.18s ease;
}

.schedule-card:hover {
  transform: translateY(-2px);
  border-color: rgba(129, 140, 248, 0.42);
  background: var(--surface-hover, rgba(255, 255, 255, 0.07));
}

.schedule-card.is-updated {
  border-color: rgba(129, 140, 248, 0.34);
}

.schedule-poster {
  position: relative;
  flex: 0 0 64px;
  width: 64px;
  height: 92px;
  border-radius: 9px;
  overflow: hidden;
  background: rgba(15, 23, 42, 0.45);
}

.schedule-poster img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.schedule-play-btn {
  position: absolute;
  inset: 0;
  margin: auto;
  width: 30px;
  height: 30px;
  border-radius: 999px;
  border: none;
  background: rgba(15, 23, 42, 0.78);
  color: #fff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  opacity: 0;
  transition: opacity 0.16s ease, transform 0.16s ease, background 0.16s ease;
}

.schedule-card:hover .schedule-play-btn {
  opacity: 1;
}

.schedule-play-btn:hover {
  background: var(--accent);
  transform: scale(1.06);
}

.schedule-meta {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.schedule-top-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

.schedule-new-pill {
  font-size: 11px;
  font-weight: 600;
  color: #ffffff;
  background: var(--accent);
  padding: 1px 7px;
  border-radius: 999px;
  white-space: nowrap;
}

.schedule-sub-pill {
  font-size: 11px;
  font-weight: 500;
  color: var(--ink-secondary);
  background: rgba(129, 140, 248, 0.12);
  padding: 1px 7px;
  border-radius: 999px;
  max-width: 130px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.schedule-rating {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  font-size: 11.5px;
  font-weight: 600;
  color: #fbbf24;
  flex-shrink: 0;
}

.schedule-item-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--ink-primary);
  line-height: 1.35;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.schedule-ep-line {
  font-size: 12px;
  color: var(--ink-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.schedule-time-dot {
  color: var(--accent);
  font-weight: 500;
}

.schedule-empty-bar {
  padding: 18px 20px;
  border-radius: 12px;
  font-size: 13px;
  color: var(--ink-muted);
  background: var(--surface-card, rgba(255, 255, 255, 0.03));
  border: 1px dashed var(--border-subtle, rgba(255, 255, 255, 0.08));
}

.home-no-hero-top {
  padding-top: 78px;
}

.poster-grid.density-large {
  grid-template-columns: repeat(auto-fill, minmax(196px, 1fr));
  gap: 24px 20px;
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

.alpha-index-rail {
  position: fixed;
  right: 8px;
  top: 52%;
  transform: translateY(-50%);
  z-index: 60;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 1px;
  padding: 5px 3px;
  border-radius: 999px;
  background: var(--surface-floating, rgba(20, 24, 34, 0.68));
  backdrop-filter: blur(14px);
  -webkit-backdrop-filter: blur(14px);
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.22);
  max-height: calc(100vh - 120px);
  overflow-y: auto;
  scrollbar-width: none;
  touch-action: none;
  user-select: none;
}

.alpha-toast-bubble {
  position: fixed;
  right: 46px;
  top: 52%;
  transform: translateY(-50%);
  z-index: 65;
  width: 54px;
  height: 54px;
  border-radius: 16px;
  background: var(--surface-floating, rgba(20, 24, 34, 0.84));
  backdrop-filter: blur(16px);
  -webkit-backdrop-filter: blur(16px);
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.14));
  box-shadow: 0 12px 32px rgba(0, 0, 0, 0.34);
  color: var(--ink-primary, #ffffff);
  font-size: 24px;
  font-weight: 800;
  display: flex;
  align-items: center;
  justify-content: center;
  pointer-events: none;
}

.alpha-toast-fade-enter-active,
.alpha-toast-fade-leave-active {
  transition: opacity 0.16s ease, transform 0.16s ease;
}

.alpha-toast-fade-enter-from,
.alpha-toast-fade-leave-to {
  opacity: 0;
  transform: translateY(-50%) scale(0.88);
}

.poster-card.alpha-match-highlight .poster-frame {
  box-shadow:
    0 0 0 2px var(--accent-primary, #6d7cff),
    0 10px 26px rgba(109, 124, 255, 0.34);
  transition: box-shadow 0.28s ease, transform 0.28s ease;
}

.poster-card.alpha-match-highlight .poster-title-2line {
  color: var(--accent-primary, #8ea0ff);
  transition: color 0.24s ease;
}

.poster-card.alpha-first-highlight .poster-frame {
  animation: alpha-first-pulse 0.55s cubic-bezier(0.22, 1, 0.36, 1);
}

@keyframes alpha-first-pulse {
  0% {
    transform: scale(1);
  }
  42% {
    transform: scale(1.045) translateY(-3px);
  }
  100% {
    transform: scale(1);
  }
}

.alpha-index-rail::-webkit-scrollbar {
  display: none;
}

.alpha-rail-btn {
  width: 20px;
  height: 18px;
  padding: 0;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: var(--ink-secondary, rgba(255, 255, 255, 0.78));
  font-size: 10.5px;
  font-weight: 600;
  line-height: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  flex-shrink: 0;
  transition: background 0.14s ease, color 0.14s ease, transform 0.14s ease;
}

.alpha-rail-btn:hover:not(:disabled) {
  background: rgba(124, 140, 255, 0.2);
  color: var(--ink-primary, #ffffff);
  transform: scale(1.1);
}

.alpha-rail-btn.active {
  background: var(--accent-primary, #6d7cff);
  color: #ffffff;
}

.alpha-rail-btn.empty {
  color: var(--ink-muted, rgba(255, 255, 255, 0.22));
  opacity: 0.45;
  cursor: default;
}
</style>
