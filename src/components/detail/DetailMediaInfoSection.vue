<script setup lang="ts">
import type { Component } from 'vue'
import { NIcon } from 'naive-ui'
import { CopyOutline, OpenOutline } from '@vicons/ionicons5'
import HorizontalShelf from '../common/HorizontalShelf.vue'
import { App, type EpisodeItem, type MediaItem } from '../../mygo'
import { formatFileSize } from '../../utils/format'
import { formatBitrate } from '../../utils/mediaTrackFormat'

export interface DetailMediaTrackCard {
  type: string
  label: string
  icon: Component
  rows: { label: string; value?: string }[]
}

defineProps<{
  item: MediaItem
  selectedEpisode: EpisodeItem
  selectedRuntimeLabel: string
  selectedGroupVersions: EpisodeItem[]
  mediaTrackCards: DetailMediaTrackCard[]
}>()

const emit = defineEmits<{
  'open-tmdb': []
  copy: [text: string, label: string]
  'select-version': [episodeId: string]
}>()
</script>

<template>
  <!-- 页底常驻信息，文件摘要在前，轨道卡片沿用详情页横向列表。 -->
  <section class="media-info" aria-label="其他信息">
    <h2 class="media-info-title">其他信息</h2>

    <dl v-if="item.genres?.length || item.tmdbId || item.bangumiId" class="media-info-overview">
      <div v-if="item.genres?.length">
        <dt>类型</dt>
        <dd>{{ item.genres.join('、') }}</dd>
      </div>
      <div v-if="item.tmdbId || item.bangumiId">
        <dt>数据库链接</dt>
        <dd class="media-info-row">
          <button v-if="item.tmdbId" type="button" class="media-info-link" @click="emit('open-tmdb')">
            TMDB <NIcon :size="12" aria-hidden="true"><OpenOutline /></NIcon>
          </button>
          <button
            v-if="item.bangumiId"
            type="button"
            class="media-info-link"
            @click="App.openExternalURL(`https://bgm.tv/subject/${item.bangumiId}`)"
          >
            Bangumi <NIcon :size="12" aria-hidden="true"><OpenOutline /></NIcon>
          </button>
        </dd>
      </div>
    </dl>

    <div class="media-info-summary">
      <div class="media-info-file">
        <h3>媒体信息</h3>
        <p v-if="item.mediaType !== 'movie'" class="media-info-episode">
          第 {{ selectedEpisode.episode }} 集<span v-if="selectedEpisode.episodeTitle"> · {{ selectedEpisode.episodeTitle }}</span>
        </p>
        <p v-if="selectedEpisode.filePath || selectedEpisode.fileName" class="media-info-path selectable-text">
          {{ selectedEpisode.filePath || selectedEpisode.fileName }}
        </p>
        <p
          v-if="selectedEpisode.extName || selectedEpisode.fileSize || selectedRuntimeLabel
            || selectedEpisode.bitrate || selectedEpisode.danmakuPath || (item.mediaType === 'movie' && item.dateAdded)"
          class="media-info-row media-info-facts"
        >
          <span v-if="selectedEpisode.extName" class="media-info-format">{{ selectedEpisode.extName }}</span>
          <span v-if="selectedEpisode.fileSize">{{ formatFileSize(selectedEpisode.fileSize) }}</span>
          <span v-if="selectedRuntimeLabel">{{ selectedRuntimeLabel }}</span>
          <span v-if="selectedEpisode.bitrate">{{ formatBitrate(selectedEpisode.bitrate) }}</span>
          <span v-if="item.mediaType === 'movie' && item.dateAdded">
            添加于 {{ new Date(item.dateAdded).toLocaleString('zh-CN', { hour12: false }) }}
          </span>
          <span v-if="selectedEpisode.danmakuPath" class="media-info-danmaku">已匹配本地 XML 弹幕</span>
        </p>
      </div>
      <div v-if="selectedEpisode.filePath || selectedEpisode.streamUrl" class="media-info-row">
        <button
          v-if="selectedEpisode.filePath"
          type="button"
          class="media-info-button"
          @click="emit('copy', selectedEpisode.filePath, '本地路径')"
        >
          <NIcon :size="14" aria-hidden="true"><CopyOutline /></NIcon>
          复制路径
        </button>
        <button
          v-if="selectedEpisode.streamUrl"
          type="button"
          class="media-info-button"
          @click="emit('copy', selectedEpisode.streamUrl, '播放链接')"
        >
          <NIcon :size="14" aria-hidden="true"><CopyOutline /></NIcon>
          复制直链
        </button>
      </div>
    </div>

    <!-- 多版本切换与当前分集共享选中状态。 -->
    <div v-if="selectedGroupVersions.length > 1" class="media-info-row" role="group" aria-label="版本切换">
      <span class="media-info-muted" aria-hidden="true">版本切换</span>
      <button
        v-for="ver in selectedGroupVersions"
        :key="ver.id"
        type="button"
        class="media-info-button"
        :aria-pressed="ver.id === (selectedEpisode.partGroupId || selectedEpisode.id)"
        @click="emit('select-version', ver.id)"
      >
        {{ ver.versionLabel || ver.extName || '默认版本' }}
        <span v-if="ver.fileSize" class="media-info-muted">· {{ formatFileSize(ver.fileSize) }}</span>
      </button>
    </div>
    <p v-else-if="selectedEpisode.versionLabel && selectedEpisode.versionLabel !== selectedEpisode.fileName" class="media-info-muted">
      {{ selectedEpisode.versionLabel }}
    </p>

    <HorizontalShelf
      v-if="mediaTrackCards.length"
      :key="selectedEpisode.id"
      :item-count="mediaTrackCards.length"
      class="media-track-shelf"
    >
      <article
        v-for="(card, index) in mediaTrackCards"
        :key="index"
        class="media-track-card"
        :data-track-type="card.type"
      >
        <h4>
          <span class="media-track-icon">
            <NIcon :size="18" aria-hidden="true"><component :is="card.icon" /></NIcon>
          </span>
          {{ card.label }}
        </h4>
        <dl class="media-track-rows">
          <div v-for="row in card.rows" :key="row.label">
            <dt>{{ row.label }}</dt>
            <dd class="selectable-text">{{ row.value }}</dd>
          </div>
        </dl>
      </article>
    </HorizontalShelf>
  </section>
</template>

<style scoped>
/* 信息区靠留白和背景区分内容，操作控件用底色反馈状态。 */
.media-info {
  display: grid;
  gap: 20px;
  min-width: 0;
  margin-top: 36px;
  color: var(--ink-primary);
  font-size: 13px;
  line-height: 1.55;
}

.media-info-title {
  margin: 0;
  font-size: 21px;
  font-weight: 700;
  line-height: 1.3;
}

.media-info-overview {
  display: grid;
  gap: 14px;
  margin: 0;
}

.media-info-overview dt {
  margin-bottom: 4px;
  color: var(--ink-muted);
  font-size: 12px;
  font-weight: 600;
}

.media-info-summary h3 {
  margin: 0;
  font-size: 15px;
  font-weight: 650;
}

.media-info-overview dd,
.media-info p,
.media-track-rows dd {
  margin: 0;
  color: var(--ink-secondary);
  overflow-wrap: anywhere;
}

.media-info-link {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border: 0;
  border-radius: 6px;
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}

.media-info-link:hover {
  background: var(--accent-soft);
  color: var(--ink-primary);
}

.media-info-summary {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px 24px;
  padding: 16px 18px;
  border-radius: 14px;
  background: var(--bg-surface-strong);
  border: 1px solid var(--border-subtle);
}

.media-info-file {
  display: grid;
  flex: 1 1 320px;
  gap: 5px;
  min-width: 0;
}

.media-info .media-info-episode {
  color: var(--ink-primary);
  font-weight: 550;
}

.media-info .media-info-path {
  color: var(--ink-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 12px;
  line-height: 1.6;
}

.media-info-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 10px;
  min-width: 0;
}

.media-info .media-info-facts {
  margin-top: 4px;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.media-info-format {
  padding: 1px 6px;
  border-radius: 4px;
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
  font-weight: 650;
}

.media-info .media-info-muted {
  color: var(--ink-muted);
  font-size: 12px;
}

.media-info-danmaku {
  color: #a7f3d0;
}

:root[data-appearance="light"] .media-info-danmaku {
  color: #047857;
}

.media-info-button {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  padding: 5px 10px;
  border: 0;
  border-radius: 8px;
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
  font: inherit;
  font-size: 12px;
  overflow-wrap: anywhere;
  cursor: pointer;
}

.media-info-button:hover,
.media-info-button[aria-pressed="true"] {
  background: var(--accent-soft);
}

.media-info-button:focus-visible,
.media-info-link:focus-visible {
  outline: 2px solid var(--ink-primary);
  outline-offset: 2px;
}

/* 用图标色调区分视频、音频和字幕，参数继续采用标签和值两列。 */
.media-track-shelf {
  min-width: 0;
}

.media-track-shelf :deep(.shelf-nav-btn) {
  border: 0;
  box-shadow: 0 6px 20px rgba(0, 0, 0, 0.28);
}

.media-track-card {
  --track-tint: #a5b4fc;
  box-sizing: border-box;
  flex: 0 0 min(288px, 100%);
  align-self: stretch;
  min-width: 0;
  padding: 15px 16px 16px;
  border-radius: 14px;
  background: var(--bg-surface-strong);
  border: 1px solid var(--border-subtle);
}

.media-track-card[data-track-type="audio"] {
  --track-tint: #99e2cc;
}

.media-track-card[data-track-type="subtitle"] {
  --track-tint: #f0c995;
}

/* 浅色卡片使用更深的轨道图标色，与浅色底保持对比度。 */
:root[data-appearance="light"] .media-track-card[data-track-type="video"] {
  --track-tint: #4338ca;
}

:root[data-appearance="light"] .media-track-card[data-track-type="audio"] {
  --track-tint: #047857;
}

:root[data-appearance="light"] .media-track-card[data-track-type="subtitle"] {
  --track-tint: #92400e;
}

.media-track-card h4 {
  display: flex;
  align-items: center;
  gap: 9px;
  margin: 0 0 14px;
  font-size: 15px;
  font-weight: 650;
}

.media-track-icon {
  display: grid;
  flex: 0 0 32px;
  place-items: center;
  height: 32px;
  border-radius: 8px;
  background: color-mix(in srgb, var(--track-tint) 14%, transparent);
  color: var(--track-tint);
}

.media-track-rows {
  display: grid;
  row-gap: 8px;
  margin: 0;
}

.media-track-rows > div {
  display: grid;
  grid-template-columns: 5em minmax(0, 1fr);
  gap: 8px;
  font-size: 12px;
}

.media-track-rows dt {
  color: var(--ink-muted);
}

.media-track-rows dd {
  color: var(--ink-primary);
  font-variant-numeric: tabular-nums;
}
</style>
