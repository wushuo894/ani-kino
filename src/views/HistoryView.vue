<script setup lang="ts">
import { computed } from 'vue'
import { NButton, NIcon, NProgress, NTag, useMessage } from 'naive-ui'
import { PlayOutline, TrashOutline } from '@vicons/ionicons5'
import { App, type ContinueWatchingItem, type MediaSource } from '../mygo'
import { confirmAction, confirmWithCheckbox } from '../composables/useConfirmDialog'

const props = defineProps<{
  records: ContinueWatchingItem[]
  activeSourceId?: string
  sources?: MediaSource[]
}>()

const currentSource = computed(() =>
  (props.sources || []).find((s) => s.id === props.activeSourceId) ?? null,
)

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
  const itemSet = new Set<string>()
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
    itemSet.add(`${r.item.sourceId}:${r.item.id}`)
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
}>()

const message = useMessage()

function formatDuration(sec: number): string {
  if (!sec || sec <= 0) return '00:00'
  const total = Math.floor(sec)
  const m = Math.floor(total / 60)
  const s = total % 60
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
}

async function doRemove(rec: ContinueWatchingItem, wholeSeries = false) {
  try {
    if (wholeSeries) {
      await App.deleteMediaWatchHistory(rec.item.sourceId, rec.item.id, '')
      message.success(isRemoteSourceType(rec.item.sourceType) ? '已同步清除整部剧集的服务端观看记录' : '已删除整部剧集的播放记录')
    } else {
      await App.deleteWatchHistory(rec.historyId)
      message.success(isRemoteSourceType(rec.item.sourceType) ? '已同步清除服务端观看记录' : '已移除记录')
    }
    emit('updated')
  } catch (err: any) {
    message.error(err?.message || '移除记录失败')
    if (wholeSeries) emit('updated')
  }
}

async function handleRemove(rec: ContinueWatchingItem) {
  const isRemote = isRemoteSourceType(rec.item.sourceType)
  if (rec.item.mediaType === 'series' && rec.episodeId) {
    const { confirmed, checked } = await confirmWithCheckbox({
      title: `删除「${rec.item.title}」的观看记录？`,
      content: isRemote
        ? '默认仅清除当前分集在服务端的续播进度与已看状态；若前面仍有已看分集，剧集可能继续显示在「继续观看」中。'
        : '默认仅移除当前分集的播放记录；勾选下方选项可清除整部剧集并从「继续观看」移除。',
      tone: 'warning',
      confirmText: '确认删除',
      checkboxLabel: '同时删除整部剧集的所有播放记录（从继续观看移除）',
      checkboxDefaultChecked: false,
    })
    if (confirmed) {
      await doRemove(rec, checked)
    }
    return
  }
  if (isRemote) {
    const ok = await confirmAction({
      title: '清除服务端观看记录',
      content: `确定移除《${rec.item.title}》的观看记录？此操作将同步清除服务端该条目的观看进度与已看状态。`,
      tone: 'warning',
      confirmText: '确认清除',
    })
    if (ok) {
      await doRemove(rec)
    }
    return
  }
  void doRemove(rec)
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

    <div v-if="records.length === 0" class="empty-tip">
      暂无观看记录，播放任意番剧或电影后会自动在此显示续播进度。
    </div>

    <template v-else>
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
            <div v-for="b in watchStats.dayBuckets" :key="b.label" class="mini-bar-col" :title="`${b.label}：${b.count} 条`">
              <div class="mini-bar-track">
                <div
                  class="mini-bar-fill"
                  :style="{ height: `${Math.max(10, Math.round((b.count / watchStats.maxDayCount) * 100))}%`, opacity: b.count > 0 ? 1 : 0.2 }"
                />
              </div>
              <span class="mini-bar-day">{{ b.label }}</span>
            </div>
          </div>
        </div>
      </section>

      <div class="history-grid">
      <article v-for="rec in records" :key="rec.historyId" class="history-card">
        <div class="thumb-box" @click="emit('open-detail', rec.item.sourceId, rec.item.id)">
          <img
            v-if="rec.item.backdropUrl || rec.item.posterUrl"
            :src="rec.item.backdropUrl || rec.item.posterUrl"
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
        </div>

        <div class="card-body">
          <div class="card-head">
            <span class="title" @click="emit('open-detail', rec.item.sourceId, rec.item.id)">{{ rec.item.title }}</span>
            <NButton size="tiny" quaternary type="error" @click="handleRemove(rec)">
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
              <span>{{ formatDuration(rec.positionSec) }} / {{ formatDuration(rec.durationSec) }}</span>
              <NTag size="tiny" :bordered="false" :type="rec.completed ? 'success' : 'info'">
                {{ rec.completed ? '已看完' : `${rec.progressPct}%` }}
              </NTag>
            </div>
          </div>
        </div>
      </article>
      </div>
    </template>
  </div>
</template>

<style scoped>
.history-page {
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

.empty-tip {
  padding: 56px 24px;
  text-align: center;
  border-radius: 16px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  color: var(--ink-muted);
  font-size: 13.5px;
}

.history-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
  gap: 18px;
}

.history-card {
  border-radius: 15px;
  overflow: hidden;
  background: rgba(18, 22, 34, 0.86);
  border: 1px solid var(--border-subtle);
  transition: transform 0.18s ease, border-color 0.18s ease;
}

.history-card:hover {
  transform: translateY(-2px);
  border-color: var(--border-strong);
}

.thumb-box {
  position: relative;
  aspect-ratio: 16 / 9;
  background: rgba(15, 23, 42, 0.5);
  cursor: pointer;
  overflow: hidden;
}

.thumb-box img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.thumb-fallback {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 24px;
  font-weight: 800;
  color: var(--ink-muted);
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
  width: 46px;
  height: 46px;
  border-radius: 999px;
  border: none;
  background: rgba(255, 255, 255, 0.92);
  color: #0f172a;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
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
  color: var(--ink-muted);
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
  color: var(--ink-muted);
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
  border-radius: 14px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  gap: 8px;
}

.stat-label {
  font-size: 12px;
  color: var(--ink-muted);
}

.stat-value {
  font-size: 22px;
  font-weight: 700;
  color: var(--ink-primary);
  letter-spacing: -0.02em;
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
}

.mini-bar-day {
  font-size: 10px;
  color: var(--ink-muted);
}
</style>
