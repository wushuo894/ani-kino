<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { NIcon, NModal, useMessage } from 'naive-ui'
import {
  CheckmarkCircleOutline,
  ChevronDownOutline,
  CloseOutline,
  CloudDownloadOutline,
  FolderOpenOutline,
  PauseOutline,
  PlayOutline,
  RefreshOutline,
  SearchOutline,
  TrashOutline,
} from '@vicons/ionicons5'
import { App, type DownloadTask } from '../../mygo'
import { confirmAction, confirmWithCheckbox } from '../../composables/useConfirmDialog'

interface SeasonBucket {
  season: number
  label: string
  tasks: DownloadTask[]
  hasDownloading: boolean
  allCompleted: boolean
}

interface SeriesDownloadGroup {
  kind: 'series'
  key: string
  title: string
  posterUrl: string
  sourceName: string
  tasks: DownloadTask[]
  seasons: SeasonBucket[]
  totalBytes: number
  downloadedBytes: number
  speedBps: number
  overallPct: number
  completedCount: number
  remainingCount: number
  downloadingCount: number
  queuedCount: number
  pausedCount: number
  failedCount: number
  hasRunningOrQueued: boolean
  hasPausedOrFailed: boolean
  seasonSummary: string
}

interface MovieDownloadEntry {
  kind: 'movie'
  key: string
  task: DownloadTask
}

type DownloadListEntry = MovieDownloadEntry | SeriesDownloadGroup

const props = defineProps<{
  show: boolean
  tasks: DownloadTask[]
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  'play-local': [task: DownloadTask]
  refresh: []
}>()

const message = useMessage()
const activeTab = ref<'active' | 'completed'>('active')
const expandedGroups = ref<Record<string, boolean>>({})
const selectedSeasonByGroup = ref<Record<string, number>>({})
const completedKeyword = ref('')

watch(
  () => props.show,
  (vis) => {
    if (vis) {
      // 打开下载管理弹窗时刷新一次，实时同步本地文件是否存在
      emit('refresh')
    }
  },
)

function seriesGroupKey(t: DownloadTask): string {
  return `${t.sourceId || ''}:${t.itemId || t.title}`
}

// 剩余未完成的任务（用于顶栏/Tab 徽标计数、速度汇总与批量暂停/继续）
const activeTasks = computed(() =>
  props.tasks.filter((t) => t.status !== 'completed'),
)

// 只要同一剧集存在任意未完成分集，该剧全部已下载与未完成分集均自动合并归入「进行中」Tab
const activeSeriesKeySet = computed(() => {
  const set = new Set<string>()
  for (const t of activeTasks.value) {
    if (t.mediaType !== 'movie') {
      set.add(seriesGroupKey(t))
    }
  }
  return set
})

const activeTabTasks = computed(() =>
  props.tasks.filter(
    (t) =>
      t.status !== 'completed' ||
      (t.mediaType !== 'movie' && activeSeriesKeySet.value.has(seriesGroupKey(t))),
  ),
)

// 「已完成」Tab 仅展示已完成的电影及整剧全部下载完成的剧集，与「进行中」互斥不分裂
const completedTasks = computed(() =>
  props.tasks.filter(
    (t) =>
      t.status === 'completed' &&
      (t.mediaType === 'movie' || !activeSeriesKeySet.value.has(seriesGroupKey(t))),
  ),
)

function formatSeasonLabel(season: number): string {
  return season === 0 ? '特别篇' : `第 ${season} 季`
}

function formatEpisodeBadge(t: DownloadTask): string {
  if (!t.episode && t.episode !== 0) return 'EP'
  const e = Number.isInteger(t.episode) ? String(t.episode).padStart(2, '0') : String(t.episode)
  return `E${e}`
}

function buildGroupedEntries(list: DownloadTask[], tabKey: string): DownloadListEntry[] {
  const result: DownloadListEntry[] = []
  const seriesMap = new Map<string, DownloadTask[]>()
  const orderKeys: { kind: 'movie' | 'series'; key: string; movie?: DownloadTask }[] = []

  for (const t of list) {
    if (t.mediaType === 'movie') {
      orderKeys.push({ kind: 'movie', key: `${tabKey}:movie:${t.id}`, movie: t })
      continue
    }
    const sKey = `${tabKey}:series:${t.sourceId || ''}:${t.itemId || t.title}`
    let bucket = seriesMap.get(sKey)
    if (!bucket) {
      bucket = []
      seriesMap.set(sKey, bucket)
      orderKeys.push({ kind: 'series', key: sKey })
    }
    bucket.push(t)
  }

  for (const item of orderKeys) {
    if (item.kind === 'movie' && item.movie) {
      result.push({ kind: 'movie', key: item.key, task: item.movie })
      continue
    }
    const tasks = seriesMap.get(item.key) || []
    if (tasks.length === 0) continue

    const seasonMap = new Map<number, DownloadTask[]>()
    let totalBytes = 0
    let downloadedBytes = 0
    let speedBps = 0
    let completedCount = 0
    let downloadingCount = 0
    let queuedCount = 0
    let pausedCount = 0
    let failedCount = 0
    let hasUnknownTotalBytes = false
    let posterUrl = ''
    let sourceName = ''

    for (const t of tasks) {
      const s = Number.isFinite(t.season) ? Math.max(0, t.season) : 1
      let arr = seasonMap.get(s)
      if (!arr) {
        arr = []
        seasonMap.set(s, arr)
      }
      arr.push(t)

      if (!posterUrl && t.posterUrl) posterUrl = t.posterUrl
      if (!sourceName && t.sourceName) sourceName = t.sourceName

      const tb = t.totalBytes || 0
      const db = t.status === 'completed' ? (tb || t.downloadedBytes || 0) : (t.downloadedBytes || 0)
      if (t.status !== 'completed' && tb <= 0) {
        hasUnknownTotalBytes = true
      }
      totalBytes += tb > 0 ? tb : db
      downloadedBytes += db
      if (t.status === 'completed') {
        completedCount++
      } else if (t.status === 'downloading') {
        downloadingCount++
        speedBps += t.speedBps || 0
      } else if (t.status === 'queued') {
        queuedCount++
      } else if (t.status === 'paused') {
        pausedCount++
      } else if (t.status === 'failed') {
        failedCount++
      }
    }

    const seasons: SeasonBucket[] = Array.from(seasonMap.entries())
      .sort(([a], [b]) => {
        // 正片季按升序，特别篇（第 0 季）排在末尾
        if (a === 0 && b !== 0) return 1
        if (b === 0 && a !== 0) return -1
        return a - b
      })
      .map(([season, list]) => {
        const sorted = [...list].sort((x, y) => (x.episode || 0) - (y.episode || 0))
        return {
          season,
          label: formatSeasonLabel(season),
          tasks: sorted,
          hasDownloading: sorted.some((x) => x.status === 'downloading'),
          allCompleted: sorted.every((x) => x.status === 'completed'),
        }
      })

    const remainingCount = tasks.length - completedCount
    let overallPct = 0
    if (tabKey === 'completed' || remainingCount === 0) {
      overallPct = 100
    } else if (!hasUnknownTotalBytes && totalBytes > 0) {
      // 全部分集均已知大小时按真实字节占比计算
      overallPct = Math.min(99, Math.round((downloadedBytes / totalBytes) * 100))
    } else {
      // 存在尚未获取大小的排队集时按分集进度均值计算，避免总进度条回跳
      const sumPct = tasks.reduce((acc, t) => acc + progressPct(t), 0)
      overallPct = Math.min(99, Math.round(sumPct / tasks.length))
    }

    const seasonSummary =
      seasons.length === 1
        ? `${seasons[0].label} · 共 ${tasks.length} 集`
        : `共 ${seasons.length} 季 · ${tasks.length} 集`

    result.push({
      kind: 'series',
      key: item.key,
      title: tasks[0].title,
      posterUrl,
      sourceName,
      tasks,
      seasons,
      totalBytes,
      downloadedBytes,
      speedBps,
      overallPct,
      completedCount,
      remainingCount,
      downloadingCount,
      queuedCount,
      pausedCount,
      failedCount,
      hasRunningOrQueued: downloadingCount > 0 || queuedCount > 0,
      hasPausedOrFailed: pausedCount > 0 || failedCount > 0,
      seasonSummary,
    })
  }

  return result
}

const activeEntries = computed(() => buildGroupedEntries(activeTabTasks.value, 'active'))
const completedEntries = computed(() => buildGroupedEntries(completedTasks.value, 'completed'))
const filteredCompletedEntries = computed(() => {
  const kw = completedKeyword.value.trim().toLowerCase()
  if (!kw) return completedEntries.value
  return completedEntries.value.filter((entry) => {
    if (entry.kind === 'movie') {
      const t = entry.task
      return (
        t.title.toLowerCase().includes(kw) ||
        (t.originalTitle || '').toLowerCase().includes(kw) ||
        (t.sourceName || '').toLowerCase().includes(kw)
      )
    }
    return (
      entry.title.toLowerCase().includes(kw) ||
      (entry.sourceName || '').toLowerCase().includes(kw)
    )
  })
})

function isGroupExpanded(key: string): boolean {
  return Boolean(expandedGroups.value[key])
}

function toggleGroupExpanded(key: string) {
  expandedGroups.value = {
    ...expandedGroups.value,
    [key]: !expandedGroups.value[key],
  }
}

function activeSeasonForGroup(g: SeriesDownloadGroup): SeasonBucket {
  const picked = selectedSeasonByGroup.value[g.key]
  if (picked !== undefined) {
    const found = g.seasons.find((s) => s.season === picked)
    if (found) return found
  }
  const running = g.seasons.find((s) => s.hasDownloading)
  return running || g.seasons[0]
}

function selectGroupSeason(groupKey: string, season: number) {
  selectedSeasonByGroup.value = {
    ...selectedSeasonByGroup.value,
    [groupKey]: season,
  }
}

function groupActiveStatusText(g: SeriesDownloadGroup): string {
  const parts: string[] = []
  if (g.completedCount > 0) {
    parts.push(`已完成 ${g.completedCount}/${g.tasks.length} 集`)
  }
  if (g.downloadingCount > 0) {
    const speed = g.speedBps > 0 ? ` · ${formatSpeed(g.speedBps)}` : ''
    parts.push(`${g.downloadingCount} 集下载中${speed}`)
  } else if (g.queuedCount > 0) {
    parts.push(`${g.queuedCount} 集排队中`)
  } else if (g.failedCount > 0) {
    parts.push(`${g.failedCount} 集失败`)
  } else if (g.pausedCount > 0) {
    parts.push(`${g.pausedCount} 集已暂停`)
  }
  return parts.join(' · ')
}

function groupStatusClass(g: SeriesDownloadGroup): string {
  if (g.downloadingCount > 0) return 'is-downloading'
  if (g.failedCount > 0) return 'is-failed'
  if (g.pausedCount > 0) return 'is-paused'
  return 'is-queued'
}

async function handlePauseGroup(g: SeriesDownloadGroup) {
  const targets = g.tasks.filter((t) => t.status === 'downloading' || t.status === 'queued')
  await Promise.allSettled(targets.map((t) => App.pauseDownload(t.id)))
  emit('refresh')
}

async function handleResumeGroup(g: SeriesDownloadGroup) {
  const targets = g.tasks.filter((t) => t.status === 'paused' || t.status === 'failed')
  await Promise.allSettled(targets.map((t) => App.resumeDownload(t.id)))
  emit('refresh')
}

async function confirmDeleteGroup(g: SeriesDownloadGroup, isCompleted: boolean) {
  if (isCompleted) {
    const { confirmed, checked: deleteFile } = await confirmWithCheckbox({
      title: '删除整剧下载记录',
      content: `确定要删除「${g.title}」的全部 ${g.tasks.length} 集下载记录吗？`,
      tone: 'warning',
      confirmText: '确认删除',
      checkboxLabel: '同时删除本地已下载文件',
    })
    if (!confirmed) return
    await Promise.allSettled(g.tasks.map((t) => App.deleteDownload(t.id, deleteFile)))
    emit('refresh')
    message.success(deleteFile ? `已删除「${g.title}」的记录与本地文件` : `已删除「${g.title}」的下载记录`)
    return
  }

  const pendingTasks = g.tasks.filter((t) => t.status !== 'completed')
  if (pendingTasks.length === 0) return
  const ok = await confirmAction({
    title: '取消整剧未完成任务',
    content:
      g.completedCount > 0
        ? `仅取消并移除「${g.title}」剩余的 ${pendingTasks.length} 项未完成任务，已下载完成的 ${g.completedCount} 集将保留。`
        : `确定要取消并移除「${g.title}」的 ${pendingTasks.length} 项进行中任务吗？`,
    tone: 'danger',
    confirmText: '确认取消',
  })
  if (!ok) return
  await Promise.allSettled(pendingTasks.map((t) => App.deleteDownload(t.id, false)))
  emit('refresh')
}

const downloadingCount = computed(() =>
  activeTasks.value.filter((t) => t.status === 'downloading').length,
)

const totalSpeedBps = computed(() =>
  activeTasks.value.reduce((acc, t) => acc + (t.status === 'downloading' ? t.speedBps || 0 : 0), 0),
)

const hasRunningOrQueued = computed(() =>
  activeTasks.value.some((t) => t.status === 'downloading' || t.status === 'queued'),
)

const hasPausedOrFailed = computed(() =>
  activeTasks.value.some((t) => t.status === 'paused' || t.status === 'failed'),
)

const completedTotalBytes = computed(() =>
  completedTasks.value.reduce((acc, t) => acc + (t.totalBytes || t.downloadedBytes || 0), 0),
)

const missingCompletedTasks = computed(() =>
  completedTasks.value.filter((t) => t.fileMissing),
)

function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let val = bytes
  let idx = 0
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx++
  }
  return val >= 100 || idx === 0 ? `${Math.round(val)} ${units[idx]}` : `${val.toFixed(1)} ${units[idx]}`
}

function formatSpeed(bps?: number): string {
  if (!bps || bps <= 0) return '0 KB/s'
  return `${formatBytes(bps)}/s`
}

function formatETA(t: DownloadTask): string {
  if (t.status !== 'downloading' || !t.speedBps || t.speedBps <= 0 || !t.totalBytes || t.totalBytes <= t.downloadedBytes) {
    return ''
  }
  const sec = Math.ceil((t.totalBytes - t.downloadedBytes) / t.speedBps)
  if (sec < 60) return `${sec}s`
  const min = Math.floor(sec / 60)
  const remSec = sec % 60
  if (min < 60) return `${min}m ${remSec}s`
  const hr = Math.floor(min / 60)
  return `${hr}h ${min % 60}m`
}

function progressPct(t: DownloadTask): number {
  if (t.status === 'completed') return 100
  if (!t.totalBytes || t.totalBytes <= 0) return 0
  return Math.min(100, Math.round((t.downloadedBytes / t.totalBytes) * 100))
}

function statusText(t: DownloadTask): string {
  switch (t.status) {
    case 'downloading':
      return t.errorMsg || formatSpeed(t.speedBps)
    case 'queued':
      return '排队中'
    case 'paused':
      return '已暂停'
    case 'failed':
      return t.errorMsg || '下载失败'
    default:
      return ''
  }
}

function taskSubtitle(t: DownloadTask): string {
  const parts: string[] = []
  if (t.mediaType !== 'movie') {
    const s = String(Math.max(1, t.season || 1)).padStart(2, '0')
    const e = Number.isInteger(t.episode) ? String(t.episode).padStart(2, '0') : String(t.episode)
    parts.push(`S${s}E${e}`)
    if (t.episodeTitle && t.episodeTitle !== t.title) {
      parts.push(t.episodeTitle)
    }
  } else if (t.versionLabel) {
    parts.push(t.versionLabel)
  }
  if (t.sourceName) parts.push(t.sourceName)
  return parts.join(' · ')
}

function videoRangeClass(vr?: string): string {
  if (!vr) return ''
  if (vr === 'DV') return 'is-dv'
  if (vr === 'HDR10+' || vr === 'HDR Vivid' || vr === 'HDR10' || vr === 'HDR' || vr === 'HLG') return 'is-hdr'
  return ''
}

async function handlePause(t: DownloadTask) {
  try {
    await App.pauseDownload(t.id)
  } catch (err: any) {
    message.error(err?.message || '暂停失败')
  }
}

async function handleResume(t: DownloadTask) {
  try {
    await App.resumeDownload(t.id)
  } catch (err: any) {
    message.error(err?.message || '继续下载失败')
  }
}

async function handlePauseAll() {
  await App.pauseAllDownloads()
}

async function handleResumeAll() {
  await App.resumeAllDownloads()
}

async function handleOpenFolder(taskId = '') {
  try {
    await App.openDownloadFolder(taskId)
  } catch (err: any) {
    message.error(err?.message || '打开目录失败')
  }
}

async function confirmDelete(t: DownloadTask) {
  if (t.status === 'completed') {
    const { confirmed, checked: deleteFile } = await confirmWithCheckbox({
      title: '删除下载记录',
      content: `确定要删除「${t.title}」的下载记录吗？`,
      tone: 'warning',
      confirmText: '确认删除',
      checkboxLabel: '同时删除本地已下载文件',
    })
    if (!confirmed) return
    await App.deleteDownload(t.id, deleteFile)
    emit('refresh')
    if (deleteFile) {
      message.success('已删除记录与本地文件')
    }
    return
  }
  void App.deleteDownload(t.id, false).then(() => emit('refresh'))
}

async function confirmClearMissingCompleted() {
  const targets = missingCompletedTasks.value
  if (targets.length === 0) return
  const ok = await confirmAction({
    title: '清理失效下载记录',
    content: `确定要清理 ${targets.length} 条本地文件已被移除的失效记录吗？`,
    tone: 'warning',
    confirmText: '确认清理',
  })
  if (!ok) return
  await Promise.allSettled(targets.map((t) => App.deleteDownload(t.id, false)))
  emit('refresh')
  message.success(`已清理 ${targets.length} 条失效记录`)
}

async function confirmClearCompleted() {
  if (completedTasks.value.length === 0) return
  const ok = await confirmAction({
    title: '清空已完成记录',
    content: `仅清除列表中的 ${completedTasks.value.length} 条记录，保留本地已下载文件。`,
    tone: 'warning',
    confirmText: '确认清空',
  })
  if (ok) {
    if (activeSeriesKeySet.value.size === 0) {
      await App.clearCompletedDownloads(false)
    } else {
      await Promise.allSettled(completedTasks.value.map((t) => App.deleteDownload(t.id, false)))
    }
    emit('refresh')
    message.success('已清空记录')
  }
}
</script>

<template>
  <NModal
    :show="show"
    :mask-closable="true"
    @update:show="emit('update:show', $event)"
  >
    <div class="dl-shell" role="dialog" aria-modal="true" aria-label="下载管理">
      <!-- 顶部一体化极简顶栏 -->
      <header class="dl-topbar">
        <div class="dl-topbar-left">
          <span class="dl-heading">下载管理</span>
          <span v-if="downloadingCount > 0" class="dl-live-chip">
            <span class="dl-live-dot" />
            <span>{{ formatSpeed(totalSpeedBps) }}</span>
          </span>
        </div>

        <div class="dl-segmented">
          <button
            type="button"
            class="dl-seg-btn"
            :class="{ active: activeTab === 'active' }"
            @click="activeTab = 'active'"
          >
            <span>进行中</span>
            <span v-if="activeTasks.length > 0" class="dl-seg-num">{{ activeTasks.length }}</span>
          </button>
          <button
            type="button"
            class="dl-seg-btn"
            :class="{ active: activeTab === 'completed' }"
            @click="activeTab = 'completed'"
          >
            <span>已完成</span>
            <span v-if="completedTasks.length > 0" class="dl-seg-num">{{ completedTasks.length }}</span>
          </button>
        </div>

        <button
          type="button"
          class="dl-close-btn"
          aria-label="关闭"
          @click="emit('update:show', false)"
        >
          <NIcon :size="17"><CloseOutline /></NIcon>
        </button>
      </header>

      <!-- 主内容区 -->
      <section class="dl-content">
        <template v-if="activeTab === 'active'">
          <div v-if="activeTasks.length === 0" class="dl-empty">
            <div class="dl-empty-glow">
              <NIcon :size="30"><CloudDownloadOutline /></NIcon>
            </div>
            <div class="dl-empty-title">暂无进行中的任务</div>
            <div class="dl-empty-desc">在电影或剧集详情页点击下载即可加入队列</div>
          </div>

          <div v-else class="dl-list">
            <template v-for="entry in activeEntries" :key="entry.key">
              <!-- 电影：独立单行 -->
              <article
                v-if="entry.kind === 'movie'"
                class="dl-row"
                :class="`is-${entry.task.status}`"
              >
                <div class="dl-thumb">
                  <img v-if="entry.task.posterUrl" :src="entry.task.posterUrl" :alt="entry.task.title" />
                  <div v-else class="dl-thumb-fallback">
                    <NIcon :size="18"><CloudDownloadOutline /></NIcon>
                  </div>
                </div>

                <div class="dl-row-body">
                  <div class="dl-row-top">
                    <div class="dl-title-wrap">
                      <span class="dl-title" :title="entry.task.title">{{ entry.task.title }}</span>
                      <span v-if="entry.task.videoResolution" class="dl-tag">{{ entry.task.videoResolution }}</span>
                      <span
                        v-if="entry.task.videoRange && entry.task.videoRange !== 'SDR'"
                        class="dl-tag"
                        :class="videoRangeClass(entry.task.videoRange)"
                      >
                        {{ entry.task.videoRange === 'DV' ? '杜比视界' : entry.task.videoRange }}
                      </span>
                    </div>
                    <span class="dl-pct-text">{{ progressPct(entry.task) }}%</span>
                  </div>

                  <div class="dl-sub" :title="entry.task.savePath">{{ taskSubtitle(entry.task) }}</div>

                  <div class="dl-bar-track">
                    <div
                      class="dl-bar-fill"
                      :class="`is-${entry.task.status}`"
                      :style="{ width: `${progressPct(entry.task)}%` }"
                    />
                  </div>

                  <div class="dl-meta">
                    <span class="dl-meta-bytes">
                      {{ formatBytes(entry.task.downloadedBytes) }}
                      <template v-if="entry.task.totalBytes > 0"> / {{ formatBytes(entry.task.totalBytes) }}</template>
                    </span>
                    <span class="dl-meta-status" :class="`is-${entry.task.status}`" :title="entry.task.errorMsg || ''">
                      {{ statusText(entry.task) }}
                      <template v-if="formatETA(entry.task)"> · 剩余 {{ formatETA(entry.task) }}</template>
                    </span>
                  </div>
                </div>

                <div class="dl-row-actions">
                  <button
                    v-if="entry.task.status === 'downloading' || entry.task.status === 'queued'"
                    type="button"
                    class="dl-ghost-btn"
                    title="暂停"
                    @click="handlePause(entry.task)"
                  >
                    <NIcon :size="16"><PauseOutline /></NIcon>
                  </button>
                  <button
                    v-else
                    type="button"
                    class="dl-ghost-btn is-accent"
                    :title="entry.task.status === 'failed' ? '重试' : '继续'"
                    @click="handleResume(entry.task)"
                  >
                    <NIcon :size="16">
                      <RefreshOutline v-if="entry.task.status === 'failed'" />
                      <PlayOutline v-else />
                    </NIcon>
                  </button>
                  <button
                    type="button"
                    class="dl-ghost-btn is-danger"
                    title="取消并移除"
                    @click="confirmDelete(entry.task)"
                  >
                    <NIcon :size="15"><TrashOutline /></NIcon>
                  </button>
                </div>
              </article>

              <!-- 剧集：一级折叠主卡片 + 季胶囊切换 + 精简子集行 -->
              <div
                v-else
                class="dl-group"
                :class="{ 'is-expanded': isGroupExpanded(entry.key) }"
              >
                <article
                  class="dl-row dl-group-head"
                  :class="groupStatusClass(entry)"
                  @click="toggleGroupExpanded(entry.key)"
                >
                  <div class="dl-thumb">
                    <img v-if="entry.posterUrl" :src="entry.posterUrl" :alt="entry.title" />
                    <div v-else class="dl-thumb-fallback">
                      <NIcon :size="18"><CloudDownloadOutline /></NIcon>
                    </div>
                  </div>

                  <div class="dl-row-body">
                    <div class="dl-row-top">
                      <div class="dl-title-wrap">
                        <span class="dl-title" :title="entry.title">{{ entry.title }}</span>
                        <span class="dl-tag">{{ entry.seasonSummary }}</span>
                      </div>
                      <span class="dl-pct-text">{{ entry.overallPct }}%</span>
                    </div>

                    <div class="dl-sub">
                      <template v-if="entry.sourceName">{{ entry.sourceName }}</template>
                      <template v-else>剧集下载队列</template>
                    </div>

                    <div class="dl-bar-track">
                      <div
                        class="dl-bar-fill"
                        :class="groupStatusClass(entry)"
                        :style="{ width: `${entry.overallPct}%` }"
                      />
                    </div>

                    <div class="dl-meta">
                      <span class="dl-meta-bytes">
                        {{ formatBytes(entry.downloadedBytes) }}
                        <template v-if="entry.totalBytes > 0"> / {{ formatBytes(entry.totalBytes) }}</template>
                      </span>
                      <span class="dl-meta-status" :class="groupStatusClass(entry)">
                        {{ groupActiveStatusText(entry) }}
                      </span>
                    </div>
                  </div>

                  <div class="dl-row-actions" @click.stop>
                    <button
                      v-if="entry.hasRunningOrQueued"
                      type="button"
                      class="dl-ghost-btn"
                      title="暂停整剧"
                      @click="handlePauseGroup(entry)"
                    >
                      <NIcon :size="16"><PauseOutline /></NIcon>
                    </button>
                    <button
                      v-if="entry.hasPausedOrFailed"
                      type="button"
                      class="dl-ghost-btn is-accent"
                      title="继续整剧"
                      @click="handleResumeGroup(entry)"
                    >
                      <NIcon :size="16"><PlayOutline /></NIcon>
                    </button>
                    <button
                      type="button"
                      class="dl-ghost-btn is-danger"
                      title="取消整剧下载"
                      @click="confirmDeleteGroup(entry, false)"
                    >
                      <NIcon :size="15"><TrashOutline /></NIcon>
                    </button>
                    <button
                      type="button"
                      class="dl-ghost-btn dl-chevron-btn"
                      :class="{ 'is-open': isGroupExpanded(entry.key) }"
                      :title="isGroupExpanded(entry.key) ? '收起分集' : '展开分集'"
                      @click="toggleGroupExpanded(entry.key)"
                    >
                      <NIcon :size="15"><ChevronDownOutline /></NIcon>
                    </button>
                  </div>
                </article>

                <div v-if="isGroupExpanded(entry.key)" class="dl-group-panel">
                  <div v-if="entry.seasons.length > 1" class="dl-season-tabs">
                    <button
                      v-for="sb in entry.seasons"
                      :key="sb.season"
                      type="button"
                      class="dl-season-pill"
                      :class="{ active: activeSeasonForGroup(entry).season === sb.season }"
                      @click="selectGroupSeason(entry.key, sb.season)"
                    >
                      <span v-if="sb.hasDownloading" class="dl-season-dot" />
                      <span>{{ sb.label }}</span>
                      <span class="dl-season-cnt">{{ sb.tasks.length }}</span>
                    </button>
                  </div>

                  <div class="dl-ep-list">
                    <div
                      v-for="t in activeSeasonForGroup(entry).tasks"
                      :key="t.id"
                      class="dl-ep-row"
                      :class="`is-${t.status}`"
                    >
                      <span class="dl-ep-badge" :class="{ 'is-done': t.status === 'completed' }">
                        {{ formatEpisodeBadge(t) }}
                      </span>

                      <div class="dl-ep-body">
                        <div class="dl-ep-top">
                          <div class="dl-title-wrap">
                            <span class="dl-ep-title" :title="t.episodeTitle || t.title">
                              {{ t.episodeTitle && t.episodeTitle !== t.title ? t.episodeTitle : `第 ${t.episode} 集` }}
                            </span>
                            <span v-if="t.videoResolution" class="dl-tag">{{ t.videoResolution }}</span>
                            <span
                              v-if="t.videoRange && t.videoRange !== 'SDR'"
                              class="dl-tag"
                              :class="videoRangeClass(t.videoRange)"
                            >
                              {{ t.videoRange === 'DV' ? '杜比视界' : t.videoRange }}
                            </span>
                          </div>
                          <span v-if="t.status === 'completed' && t.fileMissing" class="dl-missing-label">文件已移除</span>
                          <span v-else-if="t.status === 'completed'" class="dl-done-label">已完成</span>
                          <span v-else class="dl-pct-text">{{ progressPct(t) }}%</span>
                        </div>

                        <template v-if="t.status === 'completed'">
                          <div class="dl-meta">
                            <span class="dl-meta-bytes">{{ formatBytes(t.totalBytes || t.downloadedBytes) }}</span>
                            <span class="dl-path-hint" :title="t.savePath">{{ t.savePath }}</span>
                          </div>
                        </template>
                        <template v-else>
                          <div class="dl-bar-track is-thin">
                            <div
                              class="dl-bar-fill"
                              :class="`is-${t.status}`"
                              :style="{ width: `${progressPct(t)}%` }"
                            />
                          </div>

                          <div class="dl-meta">
                            <span class="dl-meta-bytes">
                              {{ formatBytes(t.downloadedBytes) }}
                              <template v-if="t.totalBytes > 0"> / {{ formatBytes(t.totalBytes) }}</template>
                            </span>
                            <span class="dl-meta-status" :class="`is-${t.status}`" :title="t.errorMsg || ''">
                              {{ statusText(t) }}
                              <template v-if="formatETA(t)"> · 剩余 {{ formatETA(t) }}</template>
                            </span>
                          </div>
                        </template>
                      </div>

                      <div class="dl-row-actions">
                        <template v-if="t.status === 'completed'">
                          <button
                            v-if="!t.fileMissing"
                            type="button"
                            class="dl-play-btn is-sm"
                            title="直接播放"
                            @click="emit('play-local', t)"
                          >
                            <NIcon :size="12"><PlayOutline /></NIcon>
                            <span>播放</span>
                          </button>
                          <button
                            v-if="!t.fileMissing"
                            type="button"
                            class="dl-ghost-btn is-sm"
                            title="在文件夹中显示"
                            @click="handleOpenFolder(t.id)"
                          >
                            <NIcon :size="14"><FolderOpenOutline /></NIcon>
                          </button>
                          <button
                            type="button"
                            class="dl-ghost-btn is-sm is-danger"
                            title="删除"
                            @click="confirmDelete(t)"
                          >
                            <NIcon :size="14"><TrashOutline /></NIcon>
                          </button>
                        </template>
                        <template v-else>
                          <button
                            v-if="t.status === 'downloading' || t.status === 'queued'"
                            type="button"
                            class="dl-ghost-btn is-sm"
                            title="暂停"
                            @click="handlePause(t)"
                          >
                            <NIcon :size="15"><PauseOutline /></NIcon>
                          </button>
                          <button
                            v-else
                            type="button"
                            class="dl-ghost-btn is-sm is-accent"
                            :title="t.status === 'failed' ? '重试' : '继续'"
                            @click="handleResume(t)"
                          >
                            <NIcon :size="15">
                              <RefreshOutline v-if="t.status === 'failed'" />
                              <PlayOutline v-else />
                            </NIcon>
                          </button>
                          <button
                            type="button"
                            class="dl-ghost-btn is-sm is-danger"
                            title="取消并移除"
                            @click="confirmDelete(t)"
                          >
                            <NIcon :size="14"><TrashOutline /></NIcon>
                          </button>
                        </template>
                      </div>
                    </div>
                  </div>
                </div>
              </div>
            </template>
          </div>
        </template>

        <template v-else>
          <div v-if="completedTasks.length === 0" class="dl-empty">
            <div class="dl-empty-glow is-done">
              <NIcon :size="30"><CheckmarkCircleOutline /></NIcon>
            </div>
            <div class="dl-empty-title">还没有已完成的下载</div>
            <div class="dl-empty-desc">下载完成的视频将保留在这里，支持直接播放或打开目录</div>
          </div>

          <div v-else class="dl-list">
            <div v-if="completedEntries.length > 6 || completedKeyword" class="dl-search-bar">
              <NIcon :size="14" class="dl-search-icon"><SearchOutline /></NIcon>
              <input
                v-model="completedKeyword"
                type="text"
                class="dl-search-input"
                placeholder="搜索已下载作品或播放源..."
              />
              <button
                v-if="completedKeyword"
                type="button"
                class="dl-search-clear"
                aria-label="清空搜索"
                @click="completedKeyword = ''"
              >
                <NIcon :size="13"><CloseOutline /></NIcon>
              </button>
            </div>

            <div v-if="filteredCompletedEntries.length === 0" class="dl-empty is-compact">
              <div class="dl-empty-desc">未找到匹配「{{ completedKeyword }}」的已下载作品</div>
            </div>

            <template v-for="entry in filteredCompletedEntries" :key="entry.key">
              <!-- 电影：独立单行 -->
              <article
                v-if="entry.kind === 'movie'"
                class="dl-row is-completed"
              >
                <div class="dl-thumb">
                  <img v-if="entry.task.posterUrl" :src="entry.task.posterUrl" :alt="entry.task.title" />
                  <div v-else class="dl-thumb-fallback">
                    <NIcon :size="18"><CheckmarkCircleOutline /></NIcon>
                  </div>
                </div>

                <div class="dl-row-body">
                  <div class="dl-row-top">
                    <div class="dl-title-wrap">
                      <span class="dl-title" :title="entry.task.title">{{ entry.task.title }}</span>
                      <span v-if="entry.task.videoResolution" class="dl-tag">{{ entry.task.videoResolution }}</span>
                      <span
                        v-if="entry.task.videoRange && entry.task.videoRange !== 'SDR'"
                        class="dl-tag"
                        :class="videoRangeClass(entry.task.videoRange)"
                      >
                        {{ entry.task.videoRange === 'DV' ? '杜比视界' : entry.task.videoRange }}
                      </span>
                      <span v-if="entry.task.fileMissing" class="dl-tag is-missing">文件已移除</span>
                    </div>
                  </div>

                  <div class="dl-sub">{{ taskSubtitle(entry.task) }}</div>
                  <div class="dl-meta">
                    <span class="dl-meta-bytes">{{ formatBytes(entry.task.totalBytes || entry.task.downloadedBytes) }}</span>
                    <span class="dl-path-hint" :title="entry.task.savePath">{{ entry.task.savePath }}</span>
                  </div>
                </div>

                <div class="dl-row-actions">
                  <button
                    v-if="!entry.task.fileMissing"
                    type="button"
                    class="dl-play-btn"
                    title="直接播放"
                    @click="emit('play-local', entry.task)"
                  >
                    <NIcon :size="13"><PlayOutline /></NIcon>
                    <span>播放</span>
                  </button>
                  <button
                    v-if="!entry.task.fileMissing"
                    type="button"
                    class="dl-ghost-btn"
                    title="在文件夹中显示"
                    @click="handleOpenFolder(entry.task.id)"
                  >
                    <NIcon :size="15"><FolderOpenOutline /></NIcon>
                  </button>
                  <button
                    type="button"
                    class="dl-ghost-btn is-danger"
                    title="删除"
                    @click="confirmDelete(entry.task)"
                  >
                    <NIcon :size="15"><TrashOutline /></NIcon>
                  </button>
                </div>
              </article>

              <!-- 剧集：一级折叠主卡片 + 季胶囊切换 + 精简子集行 -->
              <div
                v-else
                class="dl-group"
                :class="{ 'is-expanded': isGroupExpanded(entry.key) }"
              >
                <article
                  class="dl-row dl-group-head is-completed"
                  @click="toggleGroupExpanded(entry.key)"
                >
                  <div class="dl-thumb">
                    <img v-if="entry.posterUrl" :src="entry.posterUrl" :alt="entry.title" />
                    <div v-else class="dl-thumb-fallback">
                      <NIcon :size="18"><CheckmarkCircleOutline /></NIcon>
                    </div>
                  </div>

                  <div class="dl-row-body">
                    <div class="dl-row-top">
                      <div class="dl-title-wrap">
                        <span class="dl-title" :title="entry.title">{{ entry.title }}</span>
                        <span class="dl-tag">{{ entry.seasonSummary }}</span>
                      </div>
                    </div>

                    <div class="dl-sub">
                      <template v-if="entry.sourceName">{{ entry.sourceName }}</template>
                      <template v-else>已下载剧集</template>
                    </div>

                    <div class="dl-meta">
                      <span class="dl-meta-bytes">{{ formatBytes(entry.totalBytes) }}</span>
                      <span class="dl-path-hint">点击展开选择分集播放</span>
                    </div>
                  </div>

                  <div class="dl-row-actions" @click.stop>
                    <button
                      type="button"
                      class="dl-ghost-btn"
                      title="打开所在文件夹"
                      @click="handleOpenFolder(entry.tasks[0]?.id || '')"
                    >
                      <NIcon :size="15"><FolderOpenOutline /></NIcon>
                    </button>
                    <button
                      type="button"
                      class="dl-ghost-btn is-danger"
                      title="删除整剧记录"
                      @click="confirmDeleteGroup(entry, true)"
                    >
                      <NIcon :size="15"><TrashOutline /></NIcon>
                    </button>
                    <button
                      type="button"
                      class="dl-ghost-btn dl-chevron-btn"
                      :class="{ 'is-open': isGroupExpanded(entry.key) }"
                      :title="isGroupExpanded(entry.key) ? '收起分集' : '展开分集'"
                      @click="toggleGroupExpanded(entry.key)"
                    >
                      <NIcon :size="15"><ChevronDownOutline /></NIcon>
                    </button>
                  </div>
                </article>

                <div v-if="isGroupExpanded(entry.key)" class="dl-group-panel">
                  <div v-if="entry.seasons.length > 1" class="dl-season-tabs">
                    <button
                      v-for="sb in entry.seasons"
                      :key="sb.season"
                      type="button"
                      class="dl-season-pill"
                      :class="{ active: activeSeasonForGroup(entry).season === sb.season }"
                      @click="selectGroupSeason(entry.key, sb.season)"
                    >
                      <span>{{ sb.label }}</span>
                      <span class="dl-season-cnt">{{ sb.tasks.length }}</span>
                    </button>
                  </div>

                  <div class="dl-ep-list">
                    <div
                      v-for="t in activeSeasonForGroup(entry).tasks"
                      :key="t.id"
                      class="dl-ep-row is-completed"
                    >
                      <span class="dl-ep-badge">{{ formatEpisodeBadge(t) }}</span>

                      <div class="dl-ep-body">
                        <div class="dl-ep-top">
                          <div class="dl-title-wrap">
                            <span class="dl-ep-title" :title="t.episodeTitle || t.title">
                              {{ t.episodeTitle && t.episodeTitle !== t.title ? t.episodeTitle : `第 ${t.episode} 集` }}
                            </span>
                            <span v-if="t.videoResolution" class="dl-tag">{{ t.videoResolution }}</span>
                            <span
                              v-if="t.videoRange && t.videoRange !== 'SDR'"
                              class="dl-tag"
                              :class="videoRangeClass(t.videoRange)"
                            >
                              {{ t.videoRange === 'DV' ? '杜比视界' : t.videoRange }}
                            </span>
                            <span v-if="t.fileMissing" class="dl-tag is-missing">文件已移除</span>
                          </div>
                        </div>

                        <div class="dl-meta">
                          <span class="dl-meta-bytes">{{ formatBytes(t.totalBytes || t.downloadedBytes) }}</span>
                          <span class="dl-path-hint" :title="t.savePath">{{ t.savePath }}</span>
                        </div>
                      </div>

                      <div class="dl-row-actions">
                        <button
                          v-if="!t.fileMissing"
                          type="button"
                          class="dl-play-btn is-sm"
                          title="直接播放"
                          @click="emit('play-local', t)"
                        >
                          <NIcon :size="12"><PlayOutline /></NIcon>
                          <span>播放</span>
                        </button>
                        <button
                          v-if="!t.fileMissing"
                          type="button"
                          class="dl-ghost-btn is-sm"
                          title="在文件夹中显示"
                          @click="handleOpenFolder(t.id)"
                        >
                          <NIcon :size="14"><FolderOpenOutline /></NIcon>
                        </button>
                        <button
                          type="button"
                          class="dl-ghost-btn is-sm is-danger"
                          title="删除"
                          @click="confirmDelete(t)"
                        >
                          <NIcon :size="14"><TrashOutline /></NIcon>
                        </button>
                      </div>
                    </div>
                  </div>
                </div>
              </div>
            </template>
          </div>
        </template>
      </section>

      <!-- 底部轻盈状态与操作脚栏 -->
      <footer class="dl-footer">
        <div class="dl-footer-summary">
          <template v-if="activeTab === 'active'">
            共 {{ activeTasks.length }} 项任务
          </template>
          <template v-else>
            共 {{ completedTasks.length }} 个文件 · {{ formatBytes(completedTotalBytes) }}
          </template>
        </div>

        <div class="dl-footer-actions">
          <template v-if="activeTab === 'active'">
            <button
              v-if="hasRunningOrQueued"
              type="button"
              class="dl-text-btn"
              @click="handlePauseAll"
            >
              全部暂停
            </button>
            <button
              v-if="hasPausedOrFailed"
              type="button"
              class="dl-text-btn is-accent"
              @click="handleResumeAll"
            >
              全部继续
            </button>
          </template>
          <template v-else>
            <button
              v-if="missingCompletedTasks.length > 0"
              type="button"
              class="dl-text-btn is-accent"
              @click="confirmClearMissingCompleted"
            >
              清理失效记录 ({{ missingCompletedTasks.length }})
            </button>
            <button
              v-if="completedTasks.length > 0"
              type="button"
              class="dl-text-btn"
              @click="confirmClearCompleted"
            >
              清空记录
            </button>
          </template>
          <button
            type="button"
            class="dl-text-btn"
            @click="handleOpenFolder('')"
          >
            <NIcon :size="14"><FolderOpenOutline /></NIcon>
            <span>打开下载目录</span>
          </button>
        </div>
      </footer>
    </div>
  </NModal>
</template>

<style scoped>
.dl-shell {
  width: 720px;
  max-width: 92vw;
  max-height: 80vh;
  display: flex;
  flex-direction: column;
  border-radius: 20px;
  overflow: hidden;
  color: var(--ink-primary);
  background: var(--bg-modal-surface, rgba(255, 255, 255, 0.92));
  border: 1px solid var(--border-subtle, rgba(15, 23, 42, 0.08));
  backdrop-filter: blur(28px) saturate(165%);
  -webkit-backdrop-filter: blur(28px) saturate(165%);
  box-shadow: 0 24px 64px rgba(15, 23, 42, 0.16);
}

:global(:root[data-appearance="dark"]) .dl-shell {
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: 0 28px 70px rgba(0, 0, 0, 0.45);
}

.dl-topbar {
  display: grid;
  grid-template-columns: 1fr auto 1fr;
  align-items: center;
  padding: 16px 20px;
  border-bottom: 1px solid var(--border-subtle, rgba(15, 23, 42, 0.08));
}

.dl-topbar-left {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.dl-heading {
  font-size: 15px;
  font-weight: 700;
  letter-spacing: -0.01em;
}

.dl-live-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  color: #059669;
  background: rgba(16, 185, 129, 0.12);
}

:global(:root[data-appearance="dark"]) .dl-live-chip {
  color: #34d399;
  background: rgba(16, 185, 129, 0.14);
}

.dl-live-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: currentColor;
  animation: dl-pulse 1.5s ease-in-out infinite;
}

@keyframes dl-pulse {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.35; }
}

.dl-segmented {
  display: inline-flex;
  padding: 3px;
  border-radius: 999px;
  background: rgba(15, 23, 42, 0.06);
  gap: 2px;
}

:global(:root[data-appearance="dark"]) .dl-segmented {
  background: rgba(148, 163, 184, 0.12);
}

.dl-seg-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 5px 16px;
  border-radius: 999px;
  border: none;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.18s ease;
}

.dl-seg-btn:hover:not(.active) {
  color: var(--ink-primary);
}

.dl-seg-btn.active {
  background: var(--accent, #4f46e5);
  color: #ffffff;
  box-shadow: 0 2px 10px rgba(79, 70, 229, 0.28);
}

.dl-seg-num {
  font-size: 10.5px;
  font-weight: 700;
  opacity: 0.88;
}

.dl-close-btn {
  justify-self: end;
  width: 30px;
  height: 30px;
  border-radius: 999px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background-color 0.16s ease, color 0.16s ease;
}

.dl-close-btn:hover {
  background: rgba(15, 23, 42, 0.07);
  color: var(--ink-primary);
}

:global(:root[data-appearance="dark"]) .dl-close-btn:hover {
  background: rgba(148, 163, 184, 0.16);
}

.dl-content {
  flex: 1;
  min-height: 280px;
  max-height: 56vh;
  overflow-y: auto;
  padding: 12px 14px;
}

.dl-empty {
  height: 260px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  text-align: center;
  padding: 0 24px;
}

.dl-empty-glow {
  width: 64px;
  height: 64px;
  border-radius: 999px;
  display: flex;
  align-items: center;
  justify-content: center;
  background: radial-gradient(circle, var(--accent-soft, rgba(79, 70, 229, 0.16)) 0%, transparent 72%);
  color: var(--accent, #4f46e5);
  margin-bottom: 12px;
}

.dl-empty-glow.is-done {
  background: radial-gradient(circle, rgba(16, 185, 129, 0.18) 0%, transparent 72%);
  color: #10b981;
}

:global(:root[data-appearance="dark"]) .dl-empty-glow.is-done {
  color: #34d399;
}

.dl-empty-title {
  font-size: 14px;
  font-weight: 600;
  margin-bottom: 5px;
}

.dl-empty-desc {
  font-size: 12.5px;
  color: var(--ink-muted);
}

.dl-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.dl-row {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 10px 12px;
  border-radius: 14px;
  transition: background-color 0.18s ease;
}

.dl-row:hover {
  background: rgba(15, 23, 42, 0.045);
}

:global(:root[data-appearance="dark"]) .dl-row:hover {
  background: rgba(148, 163, 184, 0.09);
}

.dl-row.is-downloading {
  background: linear-gradient(90deg, var(--accent-soft, rgba(79, 70, 229, 0.1)), transparent 85%);
}

.dl-thumb {
  width: 46px;
  height: 64px;
  border-radius: 9px;
  overflow: hidden;
  flex-shrink: 0;
  background: rgba(15, 23, 42, 0.06);
  box-shadow: 0 4px 12px rgba(15, 23, 42, 0.12);
}

:global(:root[data-appearance="dark"]) .dl-thumb {
  background: rgba(148, 163, 184, 0.12);
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.24);
}

.dl-thumb img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.dl-thumb-fallback {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--ink-muted);
}

.dl-row-body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 5px;
}

.dl-row-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.dl-title-wrap {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.dl-title {
  font-size: 13.5px;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dl-tag {
  flex-shrink: 0;
  font-size: 10px;
  font-weight: 700;
  padding: 1px 6px;
  border-radius: 5px;
  color: var(--ink-secondary);
  background: rgba(15, 23, 42, 0.08);
}

:global(:root[data-appearance="dark"]) .dl-tag {
  background: rgba(148, 163, 184, 0.16);
}

.dl-tag.is-dv {
  color: #fde68a;
  background: linear-gradient(135deg, rgba(28, 22, 10, 0.92), rgba(56, 41, 12, 0.88));
}

.dl-tag.is-hdr {
  color: #c2410c;
  background: rgba(234, 88, 12, 0.14);
}

:global(:root[data-appearance="dark"]) .dl-tag.is-hdr {
  color: #fed7aa;
  background: rgba(154, 52, 18, 0.48);
}

.dl-pct-text {
  font-size: 12px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  color: var(--accent, #4f46e5);
  flex-shrink: 0;
}

.dl-sub {
  font-size: 12px;
  color: var(--ink-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dl-bar-track {
  position: relative;
  height: 4px;
  border-radius: 999px;
  background: rgba(15, 23, 42, 0.1);
  overflow: hidden;
}

:global(:root[data-appearance="dark"]) .dl-bar-track {
  background: rgba(148, 163, 184, 0.16);
}

.dl-bar-fill {
  position: relative;
  height: 100%;
  border-radius: 999px;
  background: var(--accent, #4f46e5);
  transition: width 0.28s ease;
}

.dl-bar-fill.is-downloading::after {
  content: '';
  position: absolute;
  inset: 0;
  background: linear-gradient(90deg, transparent, rgba(255, 255, 255, 0.4), transparent);
  animation: dl-shimmer 1.5s linear infinite;
}

@keyframes dl-shimmer {
  from { transform: translateX(-100%); }
  to { transform: translateX(100%); }
}

.dl-bar-fill.is-paused {
  background: #f59e0b;
}

.dl-bar-fill.is-failed {
  background: #ef4444;
}

.dl-bar-fill.is-queued {
  background: rgba(100, 116, 139, 0.45);
}

.dl-meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  font-size: 11.5px;
  color: var(--ink-muted);
  font-variant-numeric: tabular-nums;
}

.dl-meta-status {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dl-meta-status.is-downloading {
  color: var(--accent, #4f46e5);
  font-weight: 600;
}

.dl-meta-status.is-paused {
  color: #d97706;
}

:global(:root[data-appearance="dark"]) .dl-meta-status.is-paused {
  color: #fbbf24;
}

.dl-meta-status.is-failed {
  color: #dc2626;
}

:global(:root[data-appearance="dark"]) .dl-meta-status.is-failed {
  color: #f87171;
}

.dl-path-hint {
  flex: 1;
  min-width: 0;
  text-align: right;
  font-size: 11px;
  opacity: 0.75;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dl-row-actions {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.dl-play-btn {
  height: 30px;
  padding: 0 12px;
  border-radius: 999px;
  border: none;
  background: var(--accent, #4f46e5);
  color: #ffffff;
  font-size: 12px;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  cursor: pointer;
  margin-right: 2px;
  transition: filter 0.15s ease, transform 0.15s ease;
}

.dl-play-btn:hover {
  filter: brightness(1.08);
  transform: translateY(-0.5px);
}

.dl-ghost-btn {
  width: 32px;
  height: 32px;
  border-radius: 999px;
  border: none;
  background: transparent;
  color: var(--ink-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background-color 0.16s ease, color 0.16s ease;
}

.dl-ghost-btn:hover {
  background: rgba(15, 23, 42, 0.07);
  color: var(--ink-primary);
}

:global(:root[data-appearance="dark"]) .dl-ghost-btn:hover {
  background: rgba(148, 163, 184, 0.14);
}

.dl-ghost-btn.is-accent {
  color: var(--accent, #4f46e5);
}

.dl-ghost-btn.is-accent:hover {
  background: var(--accent-soft, rgba(79, 70, 229, 0.14));
}

.dl-ghost-btn.is-danger:hover {
  background: rgba(239, 68, 68, 0.12);
  color: #dc2626;
}

:global(:root[data-appearance="dark"]) .dl-ghost-btn.is-danger:hover {
  background: rgba(248, 113, 113, 0.14);
  color: #f87171;
}

.dl-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 11px 20px;
  border-top: 1px solid var(--border-subtle, rgba(15, 23, 42, 0.08));
  background: rgba(15, 23, 42, 0.025);
}

:global(:root[data-appearance="dark"]) .dl-footer {
  background: rgba(148, 163, 184, 0.04);
}

.dl-footer-summary {
  font-size: 12px;
  color: var(--ink-muted);
  font-variant-numeric: tabular-nums;
}

.dl-footer-actions {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.dl-text-btn {
  height: 28px;
  padding: 0 10px;
  border-radius: 8px;
  border: none;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 12px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.dl-text-btn:hover {
  background: rgba(15, 23, 42, 0.07);
  color: var(--ink-primary);
}

:global(:root[data-appearance="dark"]) .dl-text-btn:hover {
  background: rgba(148, 163, 184, 0.14);
}

.dl-text-btn.is-accent {
  color: var(--accent, #4f46e5);
}

.dl-text-btn.is-accent:hover {
  background: var(--accent-soft, rgba(79, 70, 229, 0.14));
}

/* 剧集一级折叠分组 + 季胶囊切换 + 精简子集行 */
.dl-group {
  border-radius: 15px;
  border: 1px solid transparent;
  transition: background-color 0.18s ease, border-color 0.18s ease;
}

.dl-group.is-expanded {
  background: rgba(15, 23, 42, 0.025);
  border-color: var(--border-subtle, rgba(15, 23, 42, 0.08));
}

:global(:root[data-appearance="dark"]) .dl-group.is-expanded {
  background: rgba(255, 255, 255, 0.025);
  border-color: rgba(255, 255, 255, 0.07);
}

.dl-group-head {
  cursor: pointer;
}

.dl-chevron-btn {
  transition: transform 0.2s ease, background-color 0.16s ease, color 0.16s ease;
}

.dl-chevron-btn.is-open {
  transform: rotate(180deg);
  color: var(--ink-primary);
}

.dl-group-panel {
  padding: 2px 12px 10px 14px;
  border-top: 1px solid var(--border-subtle, rgba(15, 23, 42, 0.06));
}

.dl-season-tabs {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  padding: 8px 0 6px;
}

.dl-season-pill {
  height: 26px;
  padding: 0 10px;
  border-radius: 999px;
  border: 1px solid var(--border-subtle, rgba(15, 23, 42, 0.08));
  background: rgba(15, 23, 42, 0.04);
  color: var(--ink-secondary);
  font-size: 11.5px;
  font-weight: 600;
  font-family: inherit;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
  transition: all 0.15s ease;
}

:global(:root[data-appearance="dark"]) .dl-season-pill {
  background: rgba(148, 163, 184, 0.09);
  border-color: rgba(148, 163, 184, 0.12);
}

.dl-season-pill:hover:not(.active) {
  color: var(--ink-primary);
  background: rgba(15, 23, 42, 0.08);
}

:global(:root[data-appearance="dark"]) .dl-season-pill:hover:not(.active) {
  background: rgba(148, 163, 184, 0.16);
}

.dl-season-pill.active {
  background: var(--accent, #4f46e5);
  border-color: transparent;
  color: #ffffff;
}

.dl-season-dot {
  width: 5px;
  height: 5px;
  border-radius: 999px;
  background: #10b981;
}

.dl-season-pill.active .dl-season-dot {
  background: #ffffff;
}

.dl-season-cnt {
  font-size: 10.5px;
  opacity: 0.78;
}

.dl-ep-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding-top: 4px;
}

.dl-ep-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 7px 10px;
  border-radius: 10px;
  transition: background-color 0.15s ease;
}

.dl-ep-row:hover {
  background: rgba(15, 23, 42, 0.045);
}

:global(:root[data-appearance="dark"]) .dl-ep-row:hover {
  background: rgba(148, 163, 184, 0.08);
}

.dl-ep-row.is-downloading {
  background: linear-gradient(90deg, var(--accent-soft, rgba(79, 70, 229, 0.08)), transparent 85%);
}

.dl-ep-badge {
  flex-shrink: 0;
  min-width: 38px;
  height: 24px;
  padding: 0 7px;
  border-radius: 7px;
  background: rgba(15, 23, 42, 0.06);
  color: var(--ink-secondary);
  font-size: 11px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

:global(:root[data-appearance="dark"]) .dl-ep-badge {
  background: rgba(148, 163, 184, 0.14);
}

.dl-ep-badge.is-done {
  color: #059669;
  background: rgba(16, 185, 129, 0.14);
}

:global(:root[data-appearance="dark"]) .dl-ep-badge.is-done {
  color: #34d399;
  background: rgba(16, 185, 129, 0.16);
}

.dl-done-label {
  font-size: 11px;
  font-weight: 600;
  color: #059669;
  flex-shrink: 0;
}

:global(:root[data-appearance="dark"]) .dl-done-label {
  color: #34d399;
}

.dl-missing-label {
  font-size: 11px;
  font-weight: 600;
  color: var(--ink-muted);
  flex-shrink: 0;
}

.dl-tag.is-missing {
  color: #b45309;
  background: rgba(245, 158, 11, 0.14);
}

:global(:root[data-appearance="dark"]) .dl-tag.is-missing {
  color: #fbbf24;
  background: rgba(245, 158, 11, 0.16);
}

.dl-ep-body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.dl-ep-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.dl-ep-title {
  font-size: 12.5px;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dl-bar-track.is-thin {
  height: 3px;
}

.dl-play-btn.is-sm {
  height: 26px;
  padding: 0 10px;
  font-size: 11.5px;
}

.dl-ghost-btn.is-sm {
  width: 28px;
  height: 28px;
}

.dl-search-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 34px;
  margin-bottom: 6px;
  padding: 0 11px;
  border-radius: 10px;
  background: rgba(15, 23, 42, 0.045);
  border: 1px solid var(--border-subtle, rgba(15, 23, 42, 0.08));
}

:global(:root[data-appearance="dark"]) .dl-search-bar {
  background: rgba(148, 163, 184, 0.09);
  border-color: rgba(148, 163, 184, 0.12);
}

.dl-search-icon {
  color: var(--ink-muted);
  flex-shrink: 0;
}

.dl-search-input {
  flex: 1;
  min-width: 0;
  border: none;
  outline: none;
  background: transparent;
  color: var(--ink-primary);
  font-size: 12.5px;
  font-family: inherit;
}

.dl-search-input::placeholder {
  color: var(--ink-muted);
}

.dl-search-clear {
  width: 20px;
  height: 20px;
  border-radius: 999px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.dl-search-clear:hover {
  color: var(--ink-primary);
  background: rgba(148, 163, 184, 0.16);
}

.dl-empty.is-compact {
  height: 140px;
}
</style>
