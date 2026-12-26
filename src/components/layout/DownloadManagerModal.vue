<script setup lang="ts">
import { computed, ref } from 'vue'
import { NIcon, NModal, useMessage } from 'naive-ui'
import {
  CheckmarkCircleOutline,
  CloseOutline,
  CloudDownloadOutline,
  FolderOpenOutline,
  PauseOutline,
  PlayOutline,
  RefreshOutline,
  TrashOutline,
} from '@vicons/ionicons5'
import { App, type DownloadTask } from '../../mygo'
import { confirmAction, confirmDialog } from '../../composables/useConfirmDialog'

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

const activeTasks = computed(() =>
  props.tasks.filter((t) => t.status !== 'completed'),
)

const completedTasks = computed(() =>
  props.tasks.filter((t) => t.status === 'completed'),
)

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
      return formatSpeed(t.speedBps)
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
    const res = await confirmDialog({
      title: '删除下载记录',
      content: `确定要删除「${t.title}」的下载记录吗？`,
      tone: 'warning',
      confirmText: '仅删记录',
      secondaryText: '连同文件删除',
      secondaryTone: 'danger',
    })
    if (res === 'confirm') {
      await App.deleteDownload(t.id, false)
      emit('refresh')
    } else if (res === 'secondary') {
      await App.deleteDownload(t.id, true)
      emit('refresh')
      message.success('已删除记录与本地文件')
    }
    return
  }
  void App.deleteDownload(t.id, false).then(() => emit('refresh'))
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
    await App.clearCompletedDownloads(false)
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
            <article
              v-for="t in activeTasks"
              :key="t.id"
              class="dl-row"
              :class="`is-${t.status}`"
            >
              <div class="dl-thumb">
                <img v-if="t.posterUrl" :src="t.posterUrl" :alt="t.title" />
                <div v-else class="dl-thumb-fallback">
                  <NIcon :size="18"><CloudDownloadOutline /></NIcon>
                </div>
              </div>

              <div class="dl-row-body">
                <div class="dl-row-top">
                  <div class="dl-title-wrap">
                    <span class="dl-title" :title="t.title">{{ t.title }}</span>
                    <span v-if="t.videoResolution" class="dl-tag">{{ t.videoResolution }}</span>
                    <span
                      v-if="t.videoRange && t.videoRange !== 'SDR'"
                      class="dl-tag"
                      :class="videoRangeClass(t.videoRange)"
                    >
                      {{ t.videoRange === 'DV' ? '杜比视界' : t.videoRange }}
                    </span>
                  </div>
                  <span class="dl-pct-text">{{ progressPct(t) }}%</span>
                </div>

                <div class="dl-sub" :title="t.savePath">{{ taskSubtitle(t) }}</div>

                <div class="dl-bar-track">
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
              </div>

              <div class="dl-row-actions">
                <button
                  v-if="t.status === 'downloading' || t.status === 'queued'"
                  type="button"
                  class="dl-ghost-btn"
                  title="暂停"
                  @click="handlePause(t)"
                >
                  <NIcon :size="16"><PauseOutline /></NIcon>
                </button>
                <button
                  v-else
                  type="button"
                  class="dl-ghost-btn is-accent"
                  :title="t.status === 'failed' ? '重试' : '继续'"
                  @click="handleResume(t)"
                >
                  <NIcon :size="16">
                    <RefreshOutline v-if="t.status === 'failed'" />
                    <PlayOutline v-else />
                  </NIcon>
                </button>
                <button
                  type="button"
                  class="dl-ghost-btn is-danger"
                  title="取消并移除"
                  @click="confirmDelete(t)"
                >
                  <NIcon :size="15"><TrashOutline /></NIcon>
                </button>
              </div>
            </article>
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
            <article v-for="t in completedTasks" :key="t.id" class="dl-row is-completed">
              <div class="dl-thumb">
                <img v-if="t.posterUrl" :src="t.posterUrl" :alt="t.title" />
                <div v-else class="dl-thumb-fallback">
                  <NIcon :size="18"><CheckmarkCircleOutline /></NIcon>
                </div>
              </div>

              <div class="dl-row-body">
                <div class="dl-row-top">
                  <div class="dl-title-wrap">
                    <span class="dl-title" :title="t.title">{{ t.title }}</span>
                    <span v-if="t.videoResolution" class="dl-tag">{{ t.videoResolution }}</span>
                    <span
                      v-if="t.videoRange && t.videoRange !== 'SDR'"
                      class="dl-tag"
                      :class="videoRangeClass(t.videoRange)"
                    >
                      {{ t.videoRange === 'DV' ? '杜比视界' : t.videoRange }}
                    </span>
                  </div>
                </div>

                <div class="dl-sub">{{ taskSubtitle(t) }}</div>
                <div class="dl-meta">
                  <span class="dl-meta-bytes">{{ formatBytes(t.totalBytes || t.downloadedBytes) }}</span>
                  <span class="dl-path-hint" :title="t.savePath">{{ t.savePath }}</span>
                </div>
              </div>

              <div class="dl-row-actions">
                <button
                  type="button"
                  class="dl-play-btn"
                  title="直接播放"
                  @click="emit('play-local', t)"
                >
                  <NIcon :size="13"><PlayOutline /></NIcon>
                  <span>播放</span>
                </button>
                <button
                  type="button"
                  class="dl-ghost-btn"
                  title="在文件夹中显示"
                  @click="handleOpenFolder(t.id)"
                >
                  <NIcon :size="15"><FolderOpenOutline /></NIcon>
                </button>
                <button
                  type="button"
                  class="dl-ghost-btn is-danger"
                  title="删除"
                  @click="confirmDelete(t)"
                >
                  <NIcon :size="15"><TrashOutline /></NIcon>
                </button>
              </div>
            </article>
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
  color: var(--text-primary);
  background: var(--bg-elevated, rgba(20, 25, 38, 0.92));
  backdrop-filter: blur(28px) saturate(165%);
  -webkit-backdrop-filter: blur(28px) saturate(165%);
  box-shadow:
    0 28px 70px rgba(0, 0, 0, 0.45),
    inset 0 1px 0 rgba(255, 255, 255, 0.08);
}

.dl-topbar {
  display: grid;
  grid-template-columns: 1fr auto 1fr;
  align-items: center;
  padding: 16px 20px;
  border-bottom: 1px solid rgba(148, 163, 184, 0.1);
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
  color: #34d399;
  background: rgba(16, 185, 129, 0.14);
}

.dl-live-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #34d399;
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
  background: rgba(148, 163, 184, 0.12);
  gap: 2px;
}

.dl-seg-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 5px 16px;
  border-radius: 999px;
  border: none;
  background: transparent;
  color: var(--text-secondary, #94a3b8);
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.18s ease;
}

.dl-seg-btn:hover:not(.active) {
  color: var(--text-primary);
}

.dl-seg-btn.active {
  background: var(--accent, #6366f1);
  color: #ffffff;
  box-shadow: 0 2px 10px rgba(99, 102, 241, 0.35);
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
  color: var(--text-tertiary, #94a3b8);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background-color 0.16s ease, color 0.16s ease;
}

.dl-close-btn:hover {
  background: rgba(148, 163, 184, 0.16);
  color: var(--text-primary);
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
  background: radial-gradient(circle, var(--accent-soft, rgba(99, 102, 241, 0.22)) 0%, transparent 72%);
  color: var(--accent, #818cf8);
  margin-bottom: 12px;
}

.dl-empty-glow.is-done {
  background: radial-gradient(circle, rgba(16, 185, 129, 0.2) 0%, transparent 72%);
  color: #34d399;
}

.dl-empty-title {
  font-size: 14px;
  font-weight: 600;
  margin-bottom: 5px;
}

.dl-empty-desc {
  font-size: 12.5px;
  color: var(--text-tertiary, #94a3b8);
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
  background: rgba(148, 163, 184, 0.09);
}

.dl-row.is-downloading {
  background: linear-gradient(90deg, var(--accent-soft, rgba(99, 102, 241, 0.1)), transparent 85%);
}

.dl-thumb {
  width: 46px;
  height: 64px;
  border-radius: 9px;
  overflow: hidden;
  flex-shrink: 0;
  background: rgba(148, 163, 184, 0.12);
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.2);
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
  color: var(--text-tertiary, #94a3b8);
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
  background: rgba(148, 163, 184, 0.16);
}

.dl-tag.is-dv {
  color: #fde68a;
  background: linear-gradient(135deg, rgba(28, 22, 10, 0.92), rgba(56, 41, 12, 0.88));
}

.dl-tag.is-hdr {
  color: #fed7aa;
  background: rgba(154, 52, 18, 0.48);
}

.dl-pct-text {
  font-size: 12px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  color: var(--accent, #818cf8);
  flex-shrink: 0;
}

.dl-sub {
  font-size: 12px;
  color: var(--text-secondary, #94a3b8);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dl-bar-track {
  position: relative;
  height: 4px;
  border-radius: 999px;
  background: rgba(148, 163, 184, 0.16);
  overflow: hidden;
}

.dl-bar-fill {
  position: relative;
  height: 100%;
  border-radius: 999px;
  background: var(--accent, #6366f1);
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
  background: #f87171;
}

.dl-bar-fill.is-queued {
  background: rgba(148, 163, 184, 0.45);
}

.dl-meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  font-size: 11.5px;
  color: var(--text-tertiary, #94a3b8);
  font-variant-numeric: tabular-nums;
}

.dl-meta-status {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dl-meta-status.is-downloading {
  color: var(--accent, #a5b4fc);
  font-weight: 600;
}

.dl-meta-status.is-paused {
  color: #fbbf24;
}

.dl-meta-status.is-failed {
  color: #f87171;
}

.dl-path-hint {
  flex: 1;
  min-width: 0;
  text-align: right;
  font-size: 11px;
  opacity: 0.7;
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
  background: var(--accent, #6366f1);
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
  filter: brightness(1.1);
  transform: translateY(-0.5px);
}

.dl-ghost-btn {
  width: 32px;
  height: 32px;
  border-radius: 999px;
  border: none;
  background: transparent;
  color: var(--text-secondary, #94a3b8);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background-color 0.16s ease, color 0.16s ease;
}

.dl-ghost-btn:hover {
  background: rgba(148, 163, 184, 0.14);
  color: var(--text-primary);
}

.dl-ghost-btn.is-accent {
  color: var(--accent, #818cf8);
}

.dl-ghost-btn.is-accent:hover {
  background: var(--accent-soft, rgba(99, 102, 241, 0.16));
}

.dl-ghost-btn.is-danger:hover {
  background: rgba(248, 113, 113, 0.14);
  color: #f87171;
}

.dl-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 11px 20px;
  border-top: 1px solid rgba(148, 163, 184, 0.1);
  background: rgba(148, 163, 184, 0.04);
}

.dl-footer-summary {
  font-size: 12px;
  color: var(--text-tertiary, #94a3b8);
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
  color: var(--text-secondary, #94a3b8);
  font-size: 12px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.dl-text-btn:hover {
  background: rgba(148, 163, 184, 0.14);
  color: var(--text-primary);
}

.dl-text-btn.is-accent {
  color: var(--accent, #818cf8);
}

.dl-text-btn.is-accent:hover {
  background: var(--accent-soft, rgba(99, 102, 241, 0.16));
}
</style>
