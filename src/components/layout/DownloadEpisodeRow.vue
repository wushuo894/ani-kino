<script setup lang="ts">
import { NIcon } from 'naive-ui'
import { FolderOpenOutline, PauseOutline, PlayOutline, RefreshOutline, TrashOutline } from '@vicons/ionicons5'
import type { DownloadTask } from '../../mygo'
import { formatBytes, formatETA, progressPct, statusText, videoRangeClass } from '../../utils/downloadDisplay'

const { task: t } = defineProps<{ task: DownloadTask; completedTab?: boolean }>()

const emit = defineEmits<{
  play: [task: DownloadTask]
  'open-folder': [taskId: string]
  pause: [task: DownloadTask]
  resume: [task: DownloadTask]
  remove: [task: DownloadTask]
}>()

// 保留整数集数的补零与小数集数的原样显示。
function formatEpisodeBadge(t: DownloadTask): string {
  if (!t.episode && t.episode !== 0) return 'EP'
  const e = Number.isInteger(t.episode) ? String(t.episode).padStart(2, '0') : String(t.episode)
  return `E${e}`
}
</script>

<template>
  <div class="dl-ep-row" :class="`is-${t.status}`">
    <span class="dl-ep-badge" :class="{ 'is-done': !completedTab && t.status === 'completed' }">
      {{ formatEpisodeBadge(t) }}
    </span>

    <div class="dl-ep-body">
      <div class="dl-ep-top">
        <div class="dl-title-wrap">
          <span class="dl-ep-title" :title="t.episodeTitle || t.title">
            {{ t.episodeTitle && t.episodeTitle !== t.title ? t.episodeTitle : `第 ${t.episode} 集` }}
          </span>
          <span v-if="t.videoResolution" class="dl-tag">{{ t.videoResolution }}</span>
          <span v-if="t.videoRange && t.videoRange !== 'SDR'" class="dl-tag" :class="videoRangeClass(t.videoRange)">
            {{ t.videoRange === 'DV' ? '杜比视界' : t.videoRange }}
          </span>
          <span v-if="completedTab && t.fileMissing" class="dl-tag is-missing">文件已移除</span>
        </div>
        <template v-if="!completedTab">
          <span v-if="t.status === 'completed' && t.fileMissing" class="dl-missing-label">文件已移除</span>
          <span v-else-if="t.status === 'completed'" class="dl-done-label">已完成</span>
          <span v-else class="dl-pct-text">{{ progressPct(t) }}%</span>
        </template>
      </div>

      <div v-if="t.status === 'completed'" class="dl-meta">
        <span class="dl-meta-bytes">{{ formatBytes(t.totalBytes || t.downloadedBytes) }}</span>
        <span class="dl-path-hint" :title="t.savePath">{{ t.savePath }}</span>
      </div>
      <template v-else>
        <div class="dl-bar-track is-thin">
          <div class="dl-bar-fill" :class="`is-${t.status}`" :style="{ width: `${progressPct(t)}%` }" />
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
          @click="emit('play', t)"
        >
          <NIcon :size="12"><PlayOutline /></NIcon>
          <span>播放</span>
        </button>
        <button
          v-if="!t.fileMissing"
          type="button"
          class="dl-ghost-btn is-sm"
          title="在文件夹中显示"
          @click="emit('open-folder', t.id)"
        >
          <NIcon :size="14"><FolderOpenOutline /></NIcon>
        </button>
      </template>
      <template v-else>
        <button
          v-if="t.status === 'downloading' || t.status === 'queued'"
          type="button"
          class="dl-ghost-btn is-sm"
          title="暂停"
          @click="emit('pause', t)"
        >
          <NIcon :size="15"><PauseOutline /></NIcon>
        </button>
        <button
          v-else
          type="button"
          class="dl-ghost-btn is-sm is-accent"
          :title="t.status === 'failed' ? '重试' : '继续'"
          @click="emit('resume', t)"
        >
          <NIcon :size="15">
            <RefreshOutline v-if="t.status === 'failed'" />
            <PlayOutline v-else />
          </NIcon>
        </button>
      </template>
      <button
        type="button"
        class="dl-ghost-btn is-sm is-danger"
        :title="t.status === 'completed' ? '删除' : '取消并移除'"
        @click="emit('remove', t)"
      >
        <NIcon :size="14"><TrashOutline /></NIcon>
      </button>
    </div>
  </div>
</template>
