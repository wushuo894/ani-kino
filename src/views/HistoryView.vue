<script setup lang="ts">
import { NButton, NIcon, NProgress, NTag, useDialog, useMessage } from 'naive-ui'
import { PlayOutline, TrashOutline } from '@vicons/ionicons5'
import { App, type ContinueWatchingItem } from '../mygo'

defineProps<{
  records: ContinueWatchingItem[]
}>()

const emit = defineEmits<{
  'open-detail': [sourceId: string, itemId: string]
  'quick-play': [sourceId: string, itemId: string, episodeId: string]
  updated: []
}>()

const message = useMessage()
const dialog = useDialog()

function formatDuration(sec: number): string {
  if (!sec || sec <= 0) return '00:00'
  const total = Math.floor(sec)
  const m = Math.floor(total / 60)
  const s = total % 60
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
}

async function handleRemove(id: string) {
  await App.deleteWatchHistory(id)
  message.success('已移除记录')
  emit('updated')
}

function confirmClearAll() {
  dialog.warning({
    title: '清空观看记录',
    content: '确定清空全部本机观看记录？此操作仅清理本机记录，不会影响 Emby / Jellyfin 服务端进度。',
    positiveText: '清空',
    negativeText: '取消',
    onPositiveClick: () => handleClearAll(),
  })
}

async function handleClearAll() {
  await App.clearWatchHistory()
  message.success('已清空全部观看记录')
  emit('updated')
}
</script>

<template>
  <div class="history-page">
    <div class="page-header">
      <div>
        <h2>观看记录</h2>
        <p>本机播放产生的观影记录，清理仅影响本机，不会改动服务端进度</p>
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

    <div v-else class="history-grid">
      <article v-for="rec in records" :key="rec.historyId" class="history-card">
        <div class="thumb-box" @click="emit('open-detail', rec.item.sourceId, rec.item.id)">
          <img
            v-if="rec.item.backdropUrl || rec.item.posterUrl"
            :src="rec.item.backdropUrl || rec.item.posterUrl"
            :alt="rec.item.title"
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
            <NButton size="tiny" quaternary type="error" @click="handleRemove(rec.historyId)">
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
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(18px);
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
</style>
