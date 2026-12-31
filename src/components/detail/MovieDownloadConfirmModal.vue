<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useEventListener } from '@vueuse/core'
import { NIcon } from 'naive-ui'
import {
  ArchiveOutline,
  CloseOutline,
  CloudDownloadOutline,
  DocumentOutline,
  FilmOutline,
  LayersOutline,
} from '@vicons/ionicons5'
import type { EpisodeItem, MediaItem } from '../../mygo'
import { formatEpisodeNumber } from '../../utils/episodes'
import { formatFileSize } from '../../utils/format'
import { imageURL } from '../../utils/imageURL'
import { isComposingKey } from '../../utils/keyboard'

type DownloadConfirmMedia = Pick<MediaItem, 'title'> &
  Partial<Pick<MediaItem, 'posterUrl' | 'year' | 'originalTitle' | 'mediaType'>>

const props = defineProps<{
  show: boolean
  item: DownloadConfirmMedia | null
  episode?: EpisodeItem | null
  /** 批量下载模式时传入已选中的剧集列表 */
  episodes?: EpisodeItem[]
  loading?: boolean
  resolvingMeta?: boolean
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  confirm: [episode: EpisodeItem | null]
}>()

const cancelButton = ref<HTMLButtonElement | null>(null)
const posterFailed = ref(false)

watch(
  () => [props.show, props.item?.posterUrl],
  async ([visible]) => {
    posterFailed.value = false
    if (!visible) return
    await nextTick()
    if (props.show) cancelButton.value?.focus({ preventScroll: true })
  },
  // 异步组件首次挂载时弹窗已经打开。
  { immediate: true },
)

const posterSrc = computed(() => {
  if (posterFailed.value || !props.item?.posterUrl) return ''
  return imageURL(props.item.posterUrl)
})

const batchList = computed(() => props.episodes ?? [])
const isBatchMode = computed(() => batchList.value.length > 0)
const isSeriesEpisode = computed(() => Boolean(!isBatchMode.value && props.item && props.item.mediaType !== 'movie' && props.episode))

const modalEyebrow = computed(() => {
  if (isBatchMode.value) return '确认批量下载'
  return isSeriesEpisode.value ? '确认下载剧集' : '确认下载影片'
})

const batchTotalSize = computed(() =>
  batchList.value.reduce((sum, ep) => sum + (ep.fileSize > 0 ? ep.fileSize : 0), 0),
)

const batchSummaryText = computed(() => {
  if (!isBatchMode.value) return ''
  const labels = batchList.value
    .slice(0, 4)
    .map((ep) => (ep.episode > 0 ? `EP ${formatEpisodeNumber(ep)}` : ep.episodeTitle || ep.fileName))
    .filter(Boolean)
  if (batchList.value.length <= 4) return labels.join('、')
  const last = batchList.value[batchList.value.length - 1]
  const lastLabel = last.episode > 0 ? `EP ${formatEpisodeNumber(last)}` : ''
  if (labels[0] && lastLabel && labels[0] !== lastLabel) {
    return `${labels[0]} ～ ${lastLabel}（共 ${batchList.value.length} 集）`
  }
  return `${labels.slice(0, 3).join('、')} 等 ${batchList.value.length} 集`
})

const activeTargetEp = computed(() => (isBatchMode.value ? batchList.value[0] ?? null : props.episode ?? null))

const rangeBadge = computed(() => {
  const raw = (activeTargetEp.value?.videoRange || '').trim()
  if (!raw || raw.toUpperCase() === 'SDR') return null
  if (raw === 'DV') return { label: '杜比视界', tone: 'dv' }
  if (raw.toUpperCase().includes('HDR')) return { label: raw, tone: 'hdr' }
  return { label: raw, tone: 'hdr' }
})

const codecLabel = computed(() => {
  const raw = (activeTargetEp.value?.videoCodec || '').trim().toUpperCase()
  if (!raw) return ''
  if (raw === 'H265') return 'HEVC'
  return raw
})

const fileSizeText = computed(() => {
  const size = isBatchMode.value ? batchTotalSize.value : props.episode?.fileSize || 0
  return size > 0 ? formatFileSize(size) : '未知大小'
})

const isLargeFile = computed(() => {
  const size = isBatchMode.value ? batchTotalSize.value : props.episode?.fileSize || 0
  return size >= 10 * 1024 * 1024 * 1024
})

const episodeSubtitle = computed(() => {
  if (isBatchMode.value) return `已选择 ${batchList.value.length} 集加入下载队列`
  if (!isSeriesEpisode.value || !props.episode) return ''
  const ep = props.episode
  const parts: string[] = []
  if (ep.seasonTitle) parts.push(ep.seasonTitle)
  else if (ep.season > 0) parts.push(`第 ${ep.season} 季`)
  if (ep.episode > 0) parts.push(`EP ${formatEpisodeNumber(ep)}`)
  if (ep.episodeTitle && ep.episodeTitle !== props.item?.title) parts.push(ep.episodeTitle)
  return parts.join(' · ')
})

const fileNameText = computed(() => {
  const ep = props.episode
  if (!ep) return ''
  return ep.fileName || ep.filePath?.split(/[/\\]/).pop() || ''
})

function handleClose() {
  if (props.loading) return
  emit('update:show', false)
}

function handleConfirm() {
  if (!props.item || props.loading) return
  emit('confirm', props.episode ?? null)
}

useEventListener(window, 'keydown', (e: KeyboardEvent) => {
  if (!props.show || e.defaultPrevented || isComposingKey(e)) return
  if (e.key === 'Escape') {
    e.preventDefault()
    handleClose()
  }
})
</script>

<template>
  <Teleport to="body">
    <Transition name="ak-dl-modal-fade" :duration="180">
      <div
        v-if="show && item"
        class="ak-dl-layer"
      >
        <div
          class="ak-dl-mask"
          @mousedown="handleClose"
        />
        <div
          class="ak-dl-card"
          role="dialog"
          aria-modal="true"
          :aria-label="modalEyebrow"
        >
          <button
            type="button"
            class="ak-dl-close"
            :disabled="loading"
            aria-label="关闭"
            @click="handleClose"
          >
            <NIcon :size="15"><CloseOutline /></NIcon>
          </button>

          <!-- 顶部影片海报与画质规格 -->
          <div class="ak-dl-head">
            <div class="ak-dl-poster">
              <img
                v-if="posterSrc"
                :src="posterSrc"
                :alt="item.title"
                class="ak-dl-poster-img"
                @error="posterFailed = true"
              />
              <div v-else class="ak-dl-poster-fallback">
                <NIcon :size="24"><FilmOutline /></NIcon>
              </div>
            </div>

            <div class="ak-dl-title-col">
              <div class="ak-dl-eyebrow">{{ modalEyebrow }}</div>
              <h3 class="ak-dl-title" :title="item.title">{{ item.title }}</h3>
              <div v-if="episodeSubtitle" class="ak-dl-sub">
                <span class="ak-dl-orig" :title="episodeSubtitle">{{ episodeSubtitle }}</span>
              </div>
              <div v-else-if="item.year || item.originalTitle" class="ak-dl-sub">
                <span v-if="item.year">{{ item.year }}</span>
                <span v-if="item.year && item.originalTitle && item.originalTitle !== item.title">·</span>
                <span
                  v-if="item.originalTitle && item.originalTitle !== item.title"
                  class="ak-dl-orig"
                  :title="item.originalTitle"
                >
                  {{ item.originalTitle }}
                </span>
              </div>

              <div v-if="activeTargetEp" class="ak-dl-badges">
                <span v-if="activeTargetEp.videoResolution" class="ak-dl-badge res">
                  {{ activeTargetEp.videoResolution }}
                </span>
                <span v-if="rangeBadge" class="ak-dl-badge" :class="rangeBadge.tone">
                  {{ rangeBadge.label }}
                </span>
                <span v-if="codecLabel" class="ak-dl-badge tech">
                  {{ codecLabel }}
                </span>
                <span v-if="activeTargetEp.extName" class="ak-dl-badge tech">
                  {{ activeTargetEp.extName.toUpperCase() }}
                </span>
              </div>
            </div>
          </div>

          <!-- 文件详情卡片 -->
          <div v-if="isBatchMode || episode || resolvingMeta" class="ak-dl-meta-box">
            <template v-if="isBatchMode">
              <div class="ak-dl-meta-row">
                <span class="ak-dl-meta-label">
                  <NIcon :size="13"><LayersOutline /></NIcon>
                  下载数量
                </span>
                <span class="ak-dl-meta-size">{{ batchList.length }} 集</span>
              </div>
              <div class="ak-dl-meta-row">
                <span class="ak-dl-meta-label">
                  <NIcon :size="13"><ArchiveOutline /></NIcon>
                  预计总大小
                </span>
                <span class="ak-dl-meta-size" :class="{ large: isLargeFile }">
                  {{ fileSizeText }}
                </span>
              </div>
              <div v-if="batchSummaryText" class="ak-dl-meta-row">
                <span class="ak-dl-meta-label">
                  <NIcon :size="13"><DocumentOutline /></NIcon>
                  包含剧集
                </span>
                <span class="ak-dl-meta-val" :title="batchSummaryText">{{ batchSummaryText }}</span>
              </div>
            </template>
            <div v-else-if="resolvingMeta && !episode" class="ak-dl-meta-row">
              <span class="ak-dl-meta-label">
                <NIcon :size="13"><ArchiveOutline /></NIcon>
                文件信息
              </span>
              <span class="ak-dl-meta-code">正在获取画质与体积…</span>
            </div>
            <template v-else-if="episode">
              <div class="ak-dl-meta-row">
                <span class="ak-dl-meta-label">
                  <NIcon :size="13"><ArchiveOutline /></NIcon>
                  文件大小
                </span>
                <span class="ak-dl-meta-size" :class="{ large: isLargeFile }">
                  {{ fileSizeText }}
                </span>
              </div>
              <div v-if="episode.versionLabel" class="ak-dl-meta-row">
                <span class="ak-dl-meta-label">
                  <NIcon :size="13"><LayersOutline /></NIcon>
                  所选版本
                </span>
                <span class="ak-dl-meta-val" :title="episode.versionLabel">
                  {{ episode.versionLabel }}
                </span>
              </div>
              <div v-if="fileNameText" class="ak-dl-meta-row">
                <span class="ak-dl-meta-label">
                  <NIcon :size="13"><DocumentOutline /></NIcon>
                  文件名
                </span>
                <code class="ak-dl-meta-code" :title="fileNameText">{{ fileNameText }}</code>
              </div>
            </template>
          </div>

          <!-- 底部操作栏 -->
          <div class="ak-dl-actions">
            <button
              ref="cancelButton"
              type="button"
              class="ak-dl-btn secondary"
              :disabled="loading"
              @click="handleClose"
            >
              取消
            </button>
            <button
              type="button"
              class="ak-dl-btn primary"
              :disabled="loading"
              @click="handleConfirm"
            >
              <NIcon :size="15"><CloudDownloadOutline /></NIcon>
              <span>{{ loading ? '正在加入队列…' : isBatchMode ? `开始下载（${batchList.length} 集）` : '开始下载' }}</span>
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.ak-dl-layer {
  position: fixed;
  inset: 0;
  z-index: 3400;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.ak-dl-mask {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.32);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
}

:root[data-appearance="dark"] .ak-dl-mask {
  background: rgba(6, 10, 18, 0.56);
}

.ak-dl-card {
  position: relative;
  z-index: 1;
  width: 440px;
  max-width: 92vw;
  border-radius: 20px;
  padding: 22px 22px 18px;
  color: var(--ink-primary);
  background: var(--bg-modal-surface, rgba(255, 255, 255, 0.92));
  border: 1px solid var(--border-subtle, rgba(15, 23, 42, 0.08));
  backdrop-filter: blur(28px) saturate(170%);
  -webkit-backdrop-filter: blur(28px) saturate(170%);
  box-shadow: 0 24px 60px rgba(15, 23, 42, 0.16);
  display: flex;
  flex-direction: column;
  gap: 16px;
}

:root[data-appearance="dark"] .ak-dl-card {
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.48);
}

.ak-dl-close {
  position: absolute;
  top: 14px;
  right: 14px;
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
  transition: background-color 0.15s ease, color 0.15s ease;
}

.ak-dl-close:hover:not(:disabled) {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.ak-dl-head {
  display: flex;
  align-items: center;
  gap: 14px;
  padding-right: 24px;
}

.ak-dl-poster {
  width: 56px;
  height: 82px;
  border-radius: 10px;
  overflow: hidden;
  flex-shrink: 0;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  box-shadow: 0 8px 20px rgba(15, 23, 42, 0.22);
}

.ak-dl-poster-img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.ak-dl-poster-fallback {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--accent, #818cf8);
  background: radial-gradient(circle at 30% 30%, var(--accent-soft, rgba(99, 102, 241, 0.2)), rgba(99, 102, 241, 0.05));
}

.ak-dl-title-col {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.ak-dl-eyebrow {
  font-size: 11px;
  font-weight: 600;
  color: var(--accent, #818cf8);
  letter-spacing: 0.02em;
}

.ak-dl-title {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
  line-height: 1.3;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ak-dl-sub {
  display: flex;
  align-items: center;
  gap: 5px;
  font-size: 12px;
  color: var(--ink-muted);
  min-width: 0;
}

.ak-dl-orig {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ak-dl-badges {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-top: 4px;
}

.ak-dl-badge {
  display: inline-flex;
  align-items: center;
  padding: 2px 7px;
  border-radius: 6px;
  font-size: 11px;
  font-weight: 600;
  line-height: 1.45;
}

.ak-dl-badge.res {
  background: var(--accent-soft);
  color: var(--accent);
}

.ak-dl-badge.dv {
  background: rgba(245, 158, 11, 0.16);
  color: #d97706;
}

:root[data-appearance="dark"] .ak-dl-badge.dv {
  color: #fbbf24;
}

.ak-dl-badge.hdr {
  background: rgba(249, 115, 22, 0.15);
  color: #ea580c;
}

:root[data-appearance="dark"] .ak-dl-badge.hdr {
  color: #fb923c;
}

.ak-dl-badge.tech {
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.ak-dl-meta-box {
  display: flex;
  flex-direction: column;
  gap: 9px;
  padding: 12px 14px;
  border-radius: 12px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
}

.ak-dl-meta-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  font-size: 12.5px;
}

.ak-dl-meta-label {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: var(--ink-muted);
  flex-shrink: 0;
}

.ak-dl-meta-size {
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  color: var(--ink-primary);
}

.ak-dl-meta-size.large {
  color: var(--accent, #818cf8);
}

.ak-dl-meta-val,
.ak-dl-meta-code {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--ink-primary);
  font-weight: 500;
}

.ak-dl-meta-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11.5px;
  color: var(--ink-secondary);
}

.ak-dl-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
}

.ak-dl-btn {
  height: 36px;
  padding: 0 16px;
  border-radius: 11px;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  border: 1px solid transparent;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  transition: transform 0.12s ease, background-color 0.15s ease, border-color 0.15s ease, filter 0.15s ease;
}

.ak-dl-btn:active:not(:disabled) {
  transform: scale(0.98);
}

.ak-dl-btn:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.ak-dl-btn.secondary {
  background: var(--bg-nav-hover);
  border-color: var(--border-subtle);
  color: var(--ink-secondary);
}

.ak-dl-btn.secondary:hover:not(:disabled) {
  color: var(--ink-primary);
  border-color: var(--border-strong);
}

.ak-dl-btn.primary {
  background: var(--accent, #6366f1);
  color: #fff;
  box-shadow: 0 8px 20px rgba(99, 102, 241, 0.3);
}

.ak-dl-btn.primary:hover:not(:disabled) {
  filter: brightness(1.06);
}

.ak-dl-modal-fade-enter-active .ak-dl-mask,
.ak-dl-modal-fade-leave-active .ak-dl-mask {
  transition: opacity 0.18s ease;
}
.ak-dl-modal-fade-enter-active .ak-dl-card,
.ak-dl-modal-fade-leave-active .ak-dl-card {
  transition: transform 0.18s cubic-bezier(0.16, 1, 0.3, 1), opacity 0.18s ease;
}
.ak-dl-modal-fade-enter-from .ak-dl-mask,
.ak-dl-modal-fade-leave-to .ak-dl-mask {
  opacity: 0;
}
.ak-dl-modal-fade-enter-from .ak-dl-card,
.ak-dl-modal-fade-leave-to .ak-dl-card {
  transform: scale(0.96) translateY(6px);
  opacity: 0;
}
</style>
