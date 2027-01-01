<script setup lang="ts">
import { imageURL } from '../utils/imageURL'
import { computed, ref, watch } from 'vue'
import { NButton, NIcon, NProgress, NTag, useMessage } from 'naive-ui'
import { ChevronDownOutline, PlayOutline, TimeOutline, TrashOutline } from '@vicons/ionicons5'
import PageLoadingLogo from '../components/common/PageLoadingLogo.vue'
import SourceChoicePopover, { type SourceChoice } from '../components/common/SourceChoicePopover.vue'
import SourceTypeIcon from '../components/common/SourceTypeIcon.vue'
import { App, type ContinueWatchingItem, type MediaItem, type MediaSource } from '../mygo'
import { confirmAction } from '../composables/useConfirmDialog'
import { useCrossSourceGrouping } from '../composables/useCrossSourceGrouping'
import { catalogWorkIdentity, groupWatchHistory } from '../utils/alternateMediaSources'
import { formatClock } from '../utils/format'

const props = defineProps<{
  records: ContinueWatchingItem[]
  hasMore?: boolean
  activeSourceId?: string
  sources?: MediaSource[]
  catalog: MediaItem[]
  visible?: boolean
  loading: boolean
}>()

const currentSource = computed(() =>
  (props.sources || []).find((s) => s.id === props.activeSourceId) ?? null,
)

const groupAcrossSources = useCrossSourceGrouping()
const openHistoryMenu = ref('')
const sourceNames = computed(() => new Map(props.sources?.map(source => [source.id, source.name])))
const catalogBySourceWork = computed(() => new Map(
  props.catalog.map(item => [JSON.stringify([item.sourceId, item.id]), item]),
))

const historyCards = computed(() => {
  const grouped = groupAcrossSources.value && !props.activeSourceId
    ? groupWatchHistory(props.records, item => catalogWorkIdentity(item, catalogBySourceWork.value.get(JSON.stringify([item.sourceId, item.id]))))
    : props.records.map(record => [record])
  return grouped.map(entries => ({
    key: JSON.stringify([entries[0].item.sourceId, entries[0].historyId]),
    primary: entries[0],
    entries,
    sourceCount: new Set(entries.map(entry => entry.item.sourceId)).size,
  }))
})

// 切换范围、页面或合并开关时关闭旧记录的来源菜单。
watch([() => props.activeSourceId, () => props.visible, groupAcrossSources], () => {
  openHistoryMenu.value = ''
})

function isRemoteSourceType(t?: string): boolean {
  return t === 'emby' || t === 'jellyfin' || t === 'plex'
}

const headerSubtitle = computed(() => {
  if (!props.activeSourceId) {
    return '聚合各媒体服务器与本机观看记录，服务端记录删除将同步清除服务端进度'
  }
  if (isRemoteSourceType(currentSource.value?.type)) {
    return `同步自 ${currentSource.value?.name || '服务端'} 观看记录，删除或清空将同步清除服务端进度`
  }
  return '本机播放产生的观看记录，数据保存在本地'
})

const watchStats = computed(() => {
  const list = props.records || []
  let totalSec = 0
  let completedCount = 0
  const itemSet = new Set(historyCards.value.map(({ primary }) => JSON.stringify([primary.item.sourceId, primary.item.id])))
  const now = new Date()
  const dayBuckets: { label: string; count: number }[] = []
  for (let i = 6; i >= 0; i--) {
    const d = new Date(now.getFullYear(), now.getMonth(), now.getDate() - i)
    dayBuckets.push({
      label: i === 0 ? '今' : `${d.getMonth() + 1}/${d.getDate()}`,
      count: 0,
    })
  }
  const todayStart = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime()
  for (const r of list) {
    totalSec += r.completed && r.durationSec > 0 ? r.durationSec : r.positionSec || 0
    if (r.completed) completedCount++
    if (r.updatedAt > 0) {
      const ts = r.updatedAt > 1e12 ? r.updatedAt : r.updatedAt * 1000
      const diffDays = Math.floor((todayStart - new Date(ts).setHours(0, 0, 0, 0)) / 86400000)
      if (diffDays >= 0 && diffDays < 7) {
        dayBuckets[6 - diffDays].count++
      }
    }
  }
  const maxDayCount = Math.max(1, ...dayBuckets.map((b) => b.count))
  const hours = totalSec / 3600
  const totalLabel = hours >= 1 ? `${hours.toFixed(1)} 小时` : `${Math.max(1, Math.round(totalSec / 60))} 分钟`
  return {
    totalLabel: totalSec > 0 ? totalLabel : '0 分钟',
    recordCount: list.length,
    completedCount,
    uniqueWorks: itemSet.size,
    dayBuckets,
    maxDayCount,
  }
})

const emit = defineEmits<{
  'open-detail': [sourceId: string, itemId: string]
  'quick-play': [sourceId: string, itemId: string, episodeId: string]
  updated: []
  'load-more': []
}>()

const message = useMessage()

// 展开的每行使用原始来源的季集和进度，已看完的记录单独标注。
function historyChoice(rec: ContinueWatchingItem, primary: boolean): SourceChoice {
  const episode = rec.item.mediaType === 'series' && rec.episode > 0
    ? [rec.season > 0 ? `第 ${rec.season} 季` : '', `第 ${rec.episode} 集`].filter(Boolean).join(' ')
    : rec.episodeTitle || '正片'
  return {
    key: JSON.stringify([rec.item.sourceId, rec.historyId]),
    name: sourceNames.value.get(rec.item.sourceId) || rec.item.sourceId,
    sourceType: rec.item.sourceType,
    description: `${episode} · ${rec.completed ? '已看完' : formatClock(rec.positionSec)}`,
    badge: primary ? '最近观看' : undefined,
  }
}

// 从合并卡打开所选记录，不复用主卡的作品或分集 ID。
function playHistoryEntry(rec: ContinueWatchingItem) {
  const { item, episodeId } = rec
  if (episodeId) emit('quick-play', item.sourceId, item.id, episodeId)
  else emit('open-detail', item.sourceId, item.id)
}

async function doRemove(rec: ContinueWatchingItem) {
  try {
    await App.deleteWatchHistory(rec.historyId)
    message.success(isRemoteSourceType(rec.item.sourceType) ? '已同步清除服务端观看记录' : '已移除记录')
    emit('updated')
  } catch (err: any) {
    message.error(err?.message || '移除记录失败')
  }
}

// 组内删除只清除指定历史 ID，全部来源均需二次确认并标明来源名称。
async function handleRemove(rec: ContinueWatchingItem) {
  openHistoryMenu.value = ''
  const source = sourceNames.value.get(rec.item.sourceId) || rec.item.sourceId
  if (isRemoteSourceType(rec.item.sourceType)) {
    const ok = await confirmAction({
      title: '清除服务端观看记录',
      content: rec.historyId.startsWith('anikino:')
        ? `确定移除「${source}」中《${rec.item.title}》的这次观看记录？将保留其他记录、续播进度和已看状态。`
        : `确定移除「${source}」中《${rec.item.title}》的这条观看记录？此操作将同步清除服务端该条目的观看进度与已看状态。`,
      tone: 'warning',
      confirmText: '确认清除',
    })
    if (ok) {
      await doRemove(rec)
    }
    return
  }
  const episodePart = rec.item.mediaType === 'series' && rec.episode > 0
    ? [rec.season > 0 ? `第 ${rec.season} 季` : '', `第 ${rec.episode} 集`].filter(Boolean).join(' ')
    : ''
  const workLabel = episodePart ? `《${rec.item.title}》（${episodePart}）` : `《${rec.item.title}》`
  const ok = await confirmAction({
    title: '删除观看记录',
    content: source
      ? `确定移除「${source}」中${workLabel}的这条本机观看记录？`
      : `确定移除${workLabel}的这条本机观看记录？`,
    tone: 'warning',
    confirmText: '确认删除',
  })
  if (ok) {
    await doRemove(rec)
  }
}

// 确认时冻结播放源范围，避免根据最近 50 条记录猜测是否涉及远端。
async function confirmClearAll() {
  const sourceId = props.activeSourceId || ''
  const remote = (props.sources || []).filter(s =>
    isRemoteSourceType(s.type) && (!sourceId || sourceId === s.id),
  )
  const remoteIds = remote.map(s => s.id)
  const local = !sourceId || !remote.length
  const scope = currentSource.value?.name || '全部播放源'
  const ok = await confirmAction({
    title: '清空观看记录',
    content: remote.length
      ? `将重置「${remote.map(s => s.name).join('、')}」服务端全部观看进度和已看状态（包括列表以外的分集）${local ? '，同时清空本机观看记录' : ''}。服务器可能仍保留播放日志。确定继续？`
      : `确定清空「${scope}」的本机观看记录？`,
    tone: 'danger',
    confirmText: '清空',
  })
  if (ok) {
    await handleClearAll(sourceId, remoteIds)
  }
}

// 部分失败也刷新列表，展示服务端已执行的操作。
async function handleClearAll(sourceId: string, remoteIds: string[]) {
  try {
    await App.clearWatchHistory(sourceId, remoteIds)
    message.success(remoteIds.length ? '已重置观看进度和已看状态' : '已清空本机观看记录')
  } catch (err: any) {
    message.error(err?.message || '清空记录失败')
  } finally {
    emit('updated')
  }
}
</script>

<template>
  <div class="history-page">
    <div class="page-header">
      <div>
        <h2>观看记录</h2>
        <p>{{ headerSubtitle }}</p>
      </div>
      <NButton v-if="records.length > 0" secondary type="error" round size="small" @click="confirmClearAll">
        <template #icon>
          <NIcon><TrashOutline /></NIcon>
        </template>
        清空记录
      </NButton>
    </div>

    <div v-if="records.length === 0 && !loading" class="empty-history-card">
      <div class="empty-icon-ring">
        <NIcon :size="26"><TimeOutline /></NIcon>
      </div>
      <h3>还没有观看记录</h3>
      <p>播放任意番剧或电影后，会自动在此记录你的续播进度与近 7 天观影足迹。</p>
    </div>

    <template v-else-if="records.length > 0">
      <!-- 观影统计面板 -->
      <section class="stats-overview">
        <div class="stat-tile">
          <div class="stat-label">累计观影时长</div>
          <div class="stat-value accent">{{ watchStats.totalLabel }}</div>
        </div>
        <div class="stat-tile">
          <div class="stat-label">观看作品数</div>
          <div class="stat-value">{{ watchStats.uniqueWorks }} 部</div>
        </div>
        <div class="stat-tile">
          <div class="stat-label">已完成 / 总记录</div>
          <div class="stat-value">{{ watchStats.completedCount }} / {{ watchStats.recordCount }}</div>
        </div>
        <div class="stat-tile chart-tile">
          <div class="stat-label">近 7 天活跃</div>
          <div class="mini-bars">
            <div v-for="(b, idx) in watchStats.dayBuckets" :key="b.label" class="mini-bar-col" :class="{ 'is-today': idx === watchStats.dayBuckets.length - 1 }" :title="`${b.label}：${b.count} 条`">
              <div class="mini-bar-track">
                <div
                  class="mini-bar-fill"
                  :style="{ height: `${Math.max(12, Math.round((b.count / watchStats.maxDayCount) * 100))}%`, opacity: b.count > 0 ? 1 : 0.18 }"
                />
              </div>
              <span class="mini-bar-day">{{ b.label }}</span>
            </div>
          </div>
        </div>
      </section>

      <div class="history-grid">
      <article v-for="{ key, primary: rec, entries, sourceCount } in historyCards" :key="key" class="history-card">
        <div class="thumb-box" @click="emit('open-detail', rec.item.sourceId, rec.item.id)">
          <img
            v-if="rec.item.backdropUrl || rec.item.posterUrl"
            :src="imageURL(rec.item.backdropUrl || rec.item.posterUrl)"
            :alt="rec.item.title"
            loading="lazy"
            decoding="async"
          />
          <div v-else class="thumb-fallback">{{ rec.item.title.slice(0, 2) }}</div>
          <div class="thumb-overlay">
            <button
              v-if="rec.episodeId"
              type="button"
              class="play-circle"
              title="继续播放"
              @click.stop="emit('quick-play', rec.item.sourceId, rec.item.id, rec.episodeId)"
            >
              <NIcon :size="20"><PlayOutline /></NIcon>
            </button>
          </div>
          <SourceChoicePopover
            v-if="sourceCount > 1"
            :show="visible !== false && openHistoryMenu === key"
            :options="entries.map((entry, index) => historyChoice(entry, index === 0))"
            @update:show="show => { openHistoryMenu = show ? key : '' }"
            @select="index => playHistoryEntry(entries[index])"
          >
            <template #trigger>
              <button
                type="button"
                class="history-source-badge"
                :aria-expanded="openHistoryMenu === key"
                :aria-label="`查看《${rec.item.title}》在 ${sourceCount} 个来源的记录`"
                @click.stop
              >
                <SourceTypeIcon :type="rec.item.sourceType" :size="16" :radius="8" />
                <span class="history-source-name">{{ sourceNames.get(rec.item.sourceId) || rec.item.sourceId }}</span>
                <span class="history-source-count">+{{ sourceCount - 1 }}</span>
                <NIcon :size="11" aria-hidden="true"><ChevronDownOutline /></NIcon>
              </button>
            </template>
            <template #action="{ index, option }">
              <NButton
                quaternary
                circle
                size="tiny"
                type="error"
                :title="`删除「${option.name}」的这条记录`"
                :aria-label="`删除「${option.name}」的这条记录`"
                @click.stop="handleRemove(entries[index])"
              >
                <template #icon><NIcon><TrashOutline /></NIcon></template>
              </NButton>
            </template>
          </SourceChoicePopover>
          <span v-else-if="!activeSourceId" class="history-source-badge">
            <SourceTypeIcon :type="rec.item.sourceType" :size="16" :radius="8" />
            <span class="history-source-name">{{ sourceNames.get(rec.item.sourceId) || rec.item.sourceId }}</span>
          </span>
        </div>

        <div class="card-body">
          <div class="card-head">
            <span class="title" @click="emit('open-detail', rec.item.sourceId, rec.item.id)">{{ rec.item.title }}</span>
            <NButton v-if="sourceCount === 1" size="tiny" quaternary type="error" aria-label="删除这条观看记录" @click="handleRemove(rec)">
              <template #icon>
                <NIcon><TrashOutline /></NIcon>
              </template>
            </NButton>
          </div>

          <div class="ep-sub">
            <template v-if="rec.item.mediaType === 'movie' || !rec.episode">
              <span>{{ rec.episodeTitle || '正片' }}</span>
            </template>
            <template v-else>
              <span>第 {{ rec.episode }} 集</span>
              <span v-if="rec.episodeTitle">· {{ rec.episodeTitle }}</span>
            </template>
          </div>

          <div class="progress-row">
            <NProgress
              type="line"
              :percentage="rec.progressPct"
              :show-indicator="false"
              :height="5"
            />
            <div class="time-line">
              <span>{{ formatClock(rec.positionSec) }} / {{ formatClock(rec.durationSec) }}</span>
              <NTag size="tiny" :bordered="false" :type="rec.completed ? 'success' : 'info'">
                {{ rec.completed ? '已看完' : `${rec.progressPct}%` }}
              </NTag>
            </div>
          </div>
        </div>
      </article>
      </div>
      <div v-if="hasMore" style="display: flex; justify-content: center; padding: 18px">
        <NButton secondary round :loading="loading" @click="emit('load-more')">加载更早的观看记录</NButton>
      </div>
    </template>
    <PageLoadingLogo :show="loading && records.length === 0" label="正在加载观看记录" />
  </div>
</template>

<style scoped>
.history-page {
  position: relative;
  height: 100%;
  overflow-y: auto;
  padding: 76px 42px 48px;
}

.page-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 22px;
}

.page-header h2 {
  margin: 0 0 6px;
  font-size: 22px;
  font-weight: 700;
}

.page-header p {
  margin: 0;
  font-size: 13px;
  color: var(--ink-muted);
}

.empty-history-card {
  margin-top: 28px;
  padding: 52px 28px;
  border-radius: 20px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(20px);
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
}

.empty-icon-ring {
  width: 58px;
  height: 58px;
  border-radius: 18px;
  background: var(--accent-soft);
  color: var(--accent);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  margin-bottom: 14px;
}

.empty-history-card h3 {
  margin: 0;
  font-size: 17px;
  font-weight: 700;
  color: var(--ink-primary);
}

.empty-history-card p {
  margin: 8px 0 0;
  max-width: 380px;
  font-size: 13px;
  line-height: 1.6;
  color: var(--ink-muted);
}

.history-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
  gap: 18px;
}

/* 记录卡片与上方统计面板使用同一主题底色。 */
.history-card {
  border-radius: 16px;
  overflow: hidden;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(18px);
  transition: transform 0.2s cubic-bezier(0.22, 1, 0.36, 1), border-color 0.2s ease, box-shadow 0.2s ease;
}

.history-card:hover {
  transform: translateY(-3px);
  border-color: var(--accent-border);
  box-shadow: 0 12px 28px rgba(15, 23, 42, 0.12);
}

:root[data-appearance="dark"] .history-card:hover {
  box-shadow: 0 14px 32px rgba(0, 0, 0, 0.36);
}

.thumb-box {
  position: relative;
  aspect-ratio: 16 / 9;
  background: linear-gradient(145deg, var(--bg-surface-strong), var(--bg-canvas));
  cursor: pointer;
  overflow: hidden;
}

.thumb-box > img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
  transition: transform 0.35s cubic-bezier(0.22, 1, 0.36, 1);
}

.history-card:hover .thumb-box > img {
  transform: scale(1.045);
}

.history-source-badge {
  position: absolute;
  top: 8px;
  left: 8px;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  max-width: calc(100% - 16px);
  min-height: 24px;
  padding: 2px 6px;
  border: 1px solid rgba(255, 255, 255, 0.18);
  border-radius: 999px;
  background: rgba(15, 23, 42, 0.86);
  color: #f1f5f9;
  font-size: 11px;
}

button.history-source-badge {
  cursor: pointer;
}

button.history-source-badge:hover,
button.history-source-badge[aria-expanded="true"] {
  background: #0f172a;
}

.history-source-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.history-source-count {
  flex: none;
  color: #cbd5e1;
}

.thumb-fallback {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 24px;
  font-weight: 800;
  color: var(--ink-secondary);
}

.thumb-overlay {
  position: absolute;
  inset: 0;
  background: rgba(11, 14, 20, 0.35);
  display: flex;
  align-items: center;
  justify-content: center;
  opacity: 0;
  transition: opacity 0.18s ease;
}

.thumb-box:hover .thumb-overlay {
  opacity: 1;
}

.play-circle {
  width: 48px;
  height: 48px;
  border-radius: 999px;
  border: none;
  background: rgba(255, 255, 255, 0.94);
  color: #0f172a;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.32);
  transform: scale(0.92);
  transition: transform 0.2s cubic-bezier(0.22, 1, 0.36, 1), background-color 0.16s ease;
}

.thumb-box:hover .play-circle {
  transform: scale(1);
}

.play-circle:hover {
  transform: scale(1.08) !important;
  background: #ffffff;
}

.card-body {
  padding: 12px 14px 14px;
}

.card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.title {
  font-size: 14px;
  font-weight: 700;
  color: var(--ink-primary);
  cursor: pointer;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ep-sub {
  margin-top: 3px;
  font-size: 12px;
  color: var(--ink-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.progress-row {
  margin-top: 10px;
}

.time-line {
  margin-top: 6px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 11.5px;
  color: var(--ink-secondary);
}

.stats-overview {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 14px;
  margin-bottom: 22px;
}

@media (max-width: 960px) {
  .stats-overview {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

.stat-tile {
  padding: 16px 18px;
  border-radius: 16px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(18px);
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  gap: 8px;
  transition: border-color 0.18s ease, transform 0.18s ease;
}

.stat-tile:hover {
  border-color: var(--border-strong);
}

.stat-label {
  font-size: 12px;
  font-weight: 500;
  color: var(--ink-muted);
}

.stat-value {
  font-size: 22px;
  font-weight: 700;
  color: var(--ink-primary);
  letter-spacing: -0.02em;
  font-variant-numeric: tabular-nums;
}

.stat-value.accent {
  color: var(--accent);
}

.mini-bars {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 6px;
  height: 44px;
}

.mini-bar-col {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
  height: 100%;
}

.mini-bar-track {
  flex: 1;
  width: 100%;
  max-width: 14px;
  display: flex;
  align-items: flex-end;
}

.mini-bar-fill {
  width: 100%;
  border-radius: 4px;
  background: var(--accent);
  transition: height 0.25s ease, opacity 0.2s ease;
}

.mini-bar-col.is-today .mini-bar-fill {
  box-shadow: 0 0 10px color-mix(in srgb, var(--accent) 45%, transparent);
}

.mini-bar-day {
  font-size: 10px;
  color: var(--ink-muted);
}

.mini-bar-col.is-today .mini-bar-day {
  color: var(--accent);
  font-weight: 600;
}
</style>
