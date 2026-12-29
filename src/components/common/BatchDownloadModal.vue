<script setup lang="ts">
import { formatEpisodeNumber, getEpisodeSeasons, groupEpisodeVersions, type EpisodeGroup } from '../../utils/episodes'
import { computed, ref, watch } from 'vue'
import { useEventListener, useStorage } from '@vueuse/core'
import { NButton, NCheckbox, NIcon, NSpin, useMessage } from 'naive-ui'
import { CheckmarkOutline, CloseOutline, CloudDownloadOutline, GridOutline, ListOutline } from '@vicons/ionicons5'
import { App, type DownloadTask, type EpisodeItem, type MediaItem } from '../../mygo'
import { formatFileSize } from '../../utils/format'
import { isComposingKey } from '../../utils/keyboard'
import MovieDownloadConfirmModal from '../detail/MovieDownloadConfirmModal.vue'

const props = defineProps<{
  show: boolean
  sourceId: string
  itemId: string
  title: string
  posterUrl?: string
  /** 若调用方（如详情页）已加载分集列表则直接复用，免二次请求；否则弹窗打开时自动拉取 */
  episodes?: EpisodeItem[]
  initialSeason?: number
  downloadTasks?: DownloadTask[]
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
}>()

const message = useMessage()
const loading = ref(false)
const submitting = ref(false)
const fetchedEpisodes = ref<EpisodeItem[]>([])
const fetchedTitle = ref('')
const fetchedItem = ref<MediaItem | null>(null)
const canDownloadSource = ref(false)
const confirmBatchShow = ref(false)
const pendingBatchEpisodes = ref<EpisodeItem[]>([])

const confirmMediaInfo = computed(() => {
  if (fetchedItem.value) return fetchedItem.value
  return {
    title: displayTitle.value,
    posterUrl: props.posterUrl || '',
    mediaType: 'series',
  }
})

const seasonFilter = ref<number | 'all'>('all')
const viewMode = useStorage<'list' | 'grid'>('anikino:batch-download-view-mode', 'grid')
const selectedIds = ref<string[]>([])
const lastClickedId = ref('')

const effectiveEpisodes = computed<EpisodeItem[]>(() =>
  props.episodes && props.episodes.length > 0 ? props.episodes : fetchedEpisodes.value,
)

const displayTitle = computed(() => props.title || fetchedTitle.value || '批量下载')

const episodeGroups = computed(() => groupEpisodeVersions(effectiveEpisodes.value))
const seasons = computed(() => getEpisodeSeasons(episodeGroups.value.map(group => group.primary)))

const downloadedEpSet = computed(() => {
  const set = new Set<string>()
  for (const t of props.downloadTasks || []) {
    if (t.sourceId === props.sourceId && t.itemId === props.itemId && t.status === 'completed') {
      set.add(t.episodeId)
    }
  }
  return set
})

function isEpisodeDownloaded(ep: EpisodeItem): boolean {
  return downloadedEpSet.value.has(ep.id)
}

function canDownloadEpisode(ep: EpisodeItem): boolean {
  if (!canDownloadSource.value) return false
  if (ep.canDownload === false) return false
  return true
}

const visibleGroups = computed<EpisodeGroup[]>(() => {
  if (seasonFilter.value === 'all') {
    return episodeGroups.value
  }
  return episodeGroups.value.filter((g) => g.primary.season === seasonFilter.value)
})

const seasonSections = computed<
  { season: number; title: string; groups: EpisodeGroup[]; showHeader: boolean }[]
>(() => {
  if (seasonFilter.value !== 'all' || seasons.value.length <= 1) {
    return [
      {
        season: typeof seasonFilter.value === 'number' ? seasonFilter.value : 1,
        title: '',
        groups: visibleGroups.value,
        showHeader: false,
      },
    ]
  }
  return seasons.value
    .map((s) => ({
      season: s.season,
      title: s.title,
      groups: episodeGroups.value.filter((g) => g.primary.season === s.season),
      showHeader: true,
    }))
    .filter((sec) => sec.groups.length > 0)
})

const selectedTotalBytes = computed(() => {
  const idSet = new Set(selectedIds.value)
  let total = 0
  for (const g of episodeGroups.value) {
    if (idSet.has(g.primary.id) && g.primary.fileSize > 0) {
      total += g.primary.fileSize
    }
  }
  return total
})

function seasonSelectedCount(seasonNum: number): number {
  const idSet = new Set(selectedIds.value)
  let cnt = 0
  for (const g of episodeGroups.value) {
    if (g.primary.season === seasonNum && idSet.has(g.primary.id)) cnt++
  }
  return cnt
}

function initDefaultSelection() {
  lastClickedId.value = ''
  if (seasons.value.length > 1) {
    if (typeof props.initialSeason === 'number' && seasons.value.some((s) => s.season === props.initialSeason)) {
      seasonFilter.value = props.initialSeason
    } else {
      seasonFilter.value = 'all'
    }
  } else {
    seasonFilter.value = 'all'
  }
  selectedIds.value = visibleGroups.value
    .map((g) => g.primary)
    .filter((ep) => canDownloadEpisode(ep) && !isEpisodeDownloaded(ep))
    .map((ep) => ep.id)
}

watch(
  () => [props.show, props.sourceId, props.itemId] as const,
  async ([vis, sid, iid]) => {
    if (!vis || !sid || !iid) return
    fetchedEpisodes.value = []
    fetchedTitle.value = ''
    fetchedItem.value = null
    confirmBatchShow.value = false
    pendingBatchEpisodes.value = []
    selectedIds.value = []
    lastClickedId.value = ''
    canDownloadSource.value = false

    if (props.episodes && props.episodes.length > 0) {
      loading.value = true
      try {
        const allowed = await App.canDownloadSource(sid).catch(() => false)
        canDownloadSource.value = Boolean(allowed)
        initDefaultSelection()
      } finally {
        loading.value = false
      }
      return
    }

    loading.value = true
    try {
      const [detail, allowed] = await Promise.all([
        App.getPlayDetail(sid, iid),
        App.canDownloadSource(sid).catch(() => false),
      ])
      canDownloadSource.value = Boolean(allowed)
      fetchedEpisodes.value = Array.isArray(detail?.episodes) ? detail.episodes : []
      fetchedTitle.value = detail?.item?.title || ''
      fetchedItem.value = detail?.item ?? null
      initDefaultSelection()
    } catch (err: any) {
      message.error(err?.message || '加载剧集列表失败')
    } finally {
      loading.value = false
    }
  },
  { immediate: true },
)

function selectScope(onlyUnwatched: boolean) {
  const next = new Set(selectedIds.value)
  for (const g of visibleGroups.value) {
    const ep = g.primary
    if (!canDownloadEpisode(ep)) continue
    if (onlyUnwatched && ep.played) {
      next.delete(ep.id)
    } else {
      next.add(ep.id)
    }
  }
  selectedIds.value = Array.from(next)
}

function clearScope() {
  if (seasonFilter.value === 'all') {
    selectedIds.value = []
    return
  }
  const removeSet = new Set(visibleGroups.value.map((g) => g.primary.id))
  selectedIds.value = selectedIds.value.filter((id) => !removeSet.has(id))
}

function handleItemClick(ep: EpisodeItem, e?: MouseEvent) {
  if (!canDownloadEpisode(ep)) return
  const set = new Set(selectedIds.value)
  const nextChecked = !set.has(ep.id)

  if (e?.shiftKey && lastClickedId.value) {
    const list = visibleGroups.value
    const fromIdx = list.findIndex((g) => g.primary.id === lastClickedId.value)
    const toIdx = list.findIndex((g) => g.primary.id === ep.id)
    if (fromIdx >= 0 && toIdx >= 0) {
      const start = Math.min(fromIdx, toIdx)
      const end = Math.max(fromIdx, toIdx)
      for (let i = start; i <= end; i++) {
        const target = list[i].primary
        if (!canDownloadEpisode(target)) continue
        if (nextChecked) set.add(target.id)
        else set.delete(target.id)
      }
      selectedIds.value = Array.from(set)
      lastClickedId.value = ep.id
      return
    }
  }

  if (nextChecked) set.add(ep.id)
  else set.delete(ep.id)
  selectedIds.value = Array.from(set)
  lastClickedId.value = ep.id
}

function handleSubmit() {
  if (submitting.value || selectedIds.value.length === 0) return
  const idSet = new Set(selectedIds.value)
  const picked = episodeGroups.value
    .map((g) => g.primary)
    .filter((ep) => idSet.has(ep.id))
  if (picked.length === 0) return

  pendingBatchEpisodes.value = picked
  confirmBatchShow.value = true
}

async function handleConfirmBatchSubmit() {
  const picked = pendingBatchEpisodes.value
  if (submitting.value || picked.length === 0) return

  submitting.value = true
  try {
    const reqs = picked.map((ep) => ({
      sourceId: props.sourceId,
      itemId: props.itemId,
      episodeId: ep.id,
    }))
    const added = await App.enqueueDownloads(reqs)
    message.success(
      added.length === 1
        ? `已加入下载队列：${picked[0].episodeTitle || displayTitle.value}`
        : `已添加 ${added.length} 集到下载队列`,
    )
    confirmBatchShow.value = false
    emit('update:show', false)
  } catch (err: any) {
    message.error(err?.message || '添加下载任务失败')
  } finally {
    submitting.value = false
  }
}
function handleClose() {
  if (submitting.value || confirmBatchShow.value) return
  emit('update:show', false)
}

useEventListener(window, 'keydown', (e: KeyboardEvent) => {
  if (!props.show || confirmBatchShow.value || e.defaultPrevented || isComposingKey(e)) return
  if (e.key === 'Escape') {
    e.preventDefault()
    handleClose()
  }
})
</script>

<template>
  <Teleport to="body">
    <Transition name="batch-modal-fade" :duration="180">
      <div
        v-if="show"
        class="batch-layer"
      >
        <div class="batch-backdrop" @mousedown="handleClose" />
        <div
          class="batch-shell"
          role="dialog"
          aria-modal="true"
          :aria-label="`批量下载 · ${displayTitle}`"
        >
          <header class="batch-head">
            <div class="batch-head-copy">
              <h3 class="batch-head-title" :title="`批量下载 · ${displayTitle}`">
                批量下载 · {{ displayTitle }}
              </h3>
            </div>
            <button
              type="button"
              class="batch-head-close"
              :disabled="submitting"
              aria-label="关闭"
              @click="handleClose"
            >
              <NIcon :size="16"><CloseOutline /></NIcon>
            </button>
          </header>

          <div class="batch-body">
    <div v-if="loading" class="batch-dl-loading">
      <NSpin size="small" />
      <span>正在加载分集列表...</span>
    </div>

    <template v-else>
      <div v-if="seasons.length > 1" class="batch-dl-seasons">
        <button
          type="button"
          class="batch-season-pill"
          :class="{ active: seasonFilter === 'all' }"
          @click="seasonFilter = 'all'"
        >
          <span>全部季</span>
          <span v-if="selectedIds.length > 0" class="batch-season-cnt">
            {{ selectedIds.length }}
          </span>
        </button>
        <button
          v-for="s in seasons"
          :key="s.season"
          type="button"
          class="batch-season-pill"
          :class="{ active: seasonFilter === s.season }"
          @click="seasonFilter = s.season"
        >
          <span>{{ s.title }}</span>
          <span v-if="seasonSelectedCount(s.season) > 0" class="batch-season-cnt">
            {{ seasonSelectedCount(s.season) }}
          </span>
        </button>
      </div>

      <div class="batch-dl-toolbar">
        <div class="batch-dl-quick">
          <NButton size="tiny" secondary @click="selectScope(false)">
            {{ seasonFilter === 'all' ? '全选全部' : '全选本季' }}
          </NButton>
          <NButton size="tiny" secondary @click="selectScope(true)">仅选未看</NButton>
          <NButton size="tiny" quaternary @click="clearScope">
            {{ seasonFilter === 'all' ? '清空全部' : '清空本季' }}
          </NButton>
        </div>
        <div class="batch-dl-right">
          <span class="batch-dl-count">
            已选 {{ selectedIds.length }} 集
            <template v-if="selectedTotalBytes > 0">
              · {{ formatFileSize(selectedTotalBytes) }}
            </template>
          </span>
          <div class="batch-view-toggle">
            <button
              type="button"
              class="batch-view-btn"
              :class="{ active: viewMode === 'list' }"
              title="列表视图"
              @click="viewMode = 'list'"
            >
              <NIcon :size="14"><ListOutline /></NIcon>
            </button>
            <button
              type="button"
              class="batch-view-btn"
              :class="{ active: viewMode === 'grid' }"
              title="表格视图"
              @click="viewMode = 'grid'"
            >
              <NIcon :size="14"><GridOutline /></NIcon>
            </button>
          </div>
        </div>
      </div>

      <div class="batch-dl-scroll">
        <div
          v-for="sec in seasonSections"
          :key="'bsec:' + sec.season"
          class="batch-dl-section"
        >
          <div v-if="sec.showHeader" class="batch-section-head">
            <span class="batch-section-title">{{ sec.title }}</span>
            <span class="batch-section-meta">
              已选 {{ seasonSelectedCount(sec.season) }} / {{ sec.groups.length }} 集
            </span>
          </div>

          <div v-if="viewMode === 'list'" class="batch-dl-list">
            <div
              v-for="grp in sec.groups"
              :key="grp.primary.id"
              class="batch-dl-row"
              :class="{ disabled: !canDownloadEpisode(grp.primary) }"
              @click.prevent="handleItemClick(grp.primary, $event)"
            >
              <NCheckbox
                :checked="selectedIds.includes(grp.primary.id)"
                :disabled="!canDownloadEpisode(grp.primary)"
                style="pointer-events: none"
              />
              <span class="batch-dl-ep">EP {{ formatEpisodeNumber(grp.primary) }}</span>
              <span class="batch-dl-title" :title="grp.primary.episodeTitle">{{ grp.primary.episodeTitle }}</span>
              <span v-if="isEpisodeDownloaded(grp.primary)" class="batch-dl-done">已下载</span>
              <span v-else-if="grp.primary.fileSize" class="batch-dl-size">{{ formatFileSize(grp.primary.fileSize) }}</span>
            </div>
          </div>

          <div v-else class="batch-dl-grid">
            <button
              v-for="grp in sec.groups"
              :key="grp.primary.id"
              type="button"
              class="batch-grid-cell"
              :class="{
                selected: selectedIds.includes(grp.primary.id),
                downloaded: isEpisodeDownloaded(grp.primary),
                disabled: !canDownloadEpisode(grp.primary),
              }"
              :disabled="!canDownloadEpisode(grp.primary)"
              :title="`${grp.primary.episodeTitle}${grp.primary.fileSize ? ' · ' + formatFileSize(grp.primary.fileSize) : ''}${isEpisodeDownloaded(grp.primary) ? '（已下载）' : ''}`"
              @click="handleItemClick(grp.primary, $event)"
            >
              <span class="batch-grid-ep">EP {{ formatEpisodeNumber(grp.primary) }}</span>
              <span v-if="isEpisodeDownloaded(grp.primary)" class="batch-grid-sub is-done">已下载</span>
              <span v-else-if="grp.primary.fileSize" class="batch-grid-sub">{{ formatFileSize(grp.primary.fileSize) }}</span>
              <span v-if="selectedIds.includes(grp.primary.id)" class="batch-grid-check">
                <NIcon :size="11"><CheckmarkOutline /></NIcon>
              </span>
            </button>
          </div>
        </div>
      </div>
    </template>

          </div>

          <footer class="batch-foot">
            <button
              type="button"
              class="batch-foot-btn secondary"
              :disabled="submitting"
              @click="handleClose"
            >
              取消
            </button>
            <button
              type="button"
              class="batch-foot-btn primary"
              :disabled="loading || selectedIds.length === 0 || submitting"
              @click="handleSubmit"
            >
              <NIcon :size="15"><CloudDownloadOutline /></NIcon>
              <span>{{ submitting ? '正在加入队列…' : `加入下载队列（${selectedIds.length} 集）` }}</span>
            </button>
          </footer>
        </div>
      </div>
    </Transition>
  </Teleport>

  <MovieDownloadConfirmModal
    v-model:show="confirmBatchShow"
    :item="confirmMediaInfo"
    :episodes="pendingBatchEpisodes"
    :loading="submitting"
    @confirm="handleConfirmBatchSubmit"
  />
</template>

<style scoped>
.batch-layer {
  position: fixed;
  inset: 0;
  z-index: 3100;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.batch-backdrop {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.32);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
}

:root[data-appearance="dark"] .batch-backdrop {
  background: rgba(6, 10, 18, 0.56);
}

.batch-shell {
  position: relative;
  z-index: 1;
  width: 600px;
  max-width: 92vw;
  max-height: 82vh;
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

:root[data-appearance="dark"] .batch-shell {
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.5);
}

.batch-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 18px 20px 14px;
  border-bottom: 1px solid var(--border-subtle);
}

.batch-head-copy {
  flex: 1;
  min-width: 0;
}

.batch-head-title {
  margin: 0;
  font-size: 15.5px;
  font-weight: 700;
  line-height: 1.35;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.batch-head-close {
  width: 28px;
  height: 28px;
  border-radius: 8px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.batch-head-close:hover:not(:disabled) {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.batch-body {
  padding: 14px 20px 12px;
  overflow: hidden;
  display: flex;
  flex-direction: column;
}

.batch-foot {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  padding: 12px 20px 16px;
  border-top: 1px solid var(--border-subtle);
}

.batch-foot-btn {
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

.batch-foot-btn:active:not(:disabled) {
  transform: scale(0.98);
}

.batch-foot-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.batch-foot-btn.secondary {
  background: var(--bg-nav-hover);
  border-color: var(--border-subtle);
  color: var(--ink-secondary);
}

.batch-foot-btn.secondary:hover:not(:disabled) {
  color: var(--ink-primary);
  border-color: var(--border-strong);
}

.batch-foot-btn.primary {
  background: var(--accent, #6366f1);
  color: #fff;
  box-shadow: 0 8px 20px rgba(99, 102, 241, 0.28);
}

.batch-foot-btn.primary:hover:not(:disabled) {
  filter: brightness(1.06);
}

.batch-modal-fade-enter-active .batch-backdrop,
.batch-modal-fade-leave-active .batch-backdrop {
  transition: opacity 0.18s ease;
}

.batch-modal-fade-enter-active .batch-shell,
.batch-modal-fade-leave-active .batch-shell {
  transition: transform 0.18s cubic-bezier(0.16, 1, 0.3, 1), opacity 0.18s ease;
}

.batch-modal-fade-enter-from .batch-backdrop,
.batch-modal-fade-leave-to .batch-backdrop {
  opacity: 0;
}

.batch-modal-fade-enter-from .batch-shell,
.batch-modal-fade-leave-to .batch-shell {
  transform: scale(0.96) translateY(6px);
  opacity: 0;
}

.batch-dl-loading {
  height: 180px;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  font-size: 13px;
  color: var(--ink-muted);
}

.batch-dl-seasons {
  display: flex;
  align-items: center;
  gap: 6px;
  overflow-x: auto;
  padding-bottom: 10px;
  margin-bottom: 10px;
  border-bottom: 1px solid rgba(148, 163, 184, 0.12);
  scrollbar-width: none;
}

.batch-dl-seasons::-webkit-scrollbar {
  display: none;
}

.batch-season-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 12px;
  border-radius: 999px;
  border: none;
  background: rgba(148, 163, 184, 0.1);
  color: var(--ink-secondary);
  font-size: 12px;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  flex-shrink: 0;
  transition: all 0.15s ease;
}

.batch-season-pill:hover:not(.active) {
  color: var(--ink-primary);
  background: rgba(148, 163, 184, 0.16);
}

.batch-season-pill.active {
  background: var(--accent, #6366f1);
  color: #ffffff;
  font-weight: 600;
}

.batch-season-cnt {
  font-size: 10.5px;
  font-weight: 700;
  padding: 0 5px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.22);
}

.batch-dl-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
}

.batch-dl-quick {
  display: flex;
  gap: 6px;
}

.batch-dl-right {
  display: inline-flex;
  align-items: center;
  gap: 10px;
}

.batch-dl-count {
  font-size: 12px;
  color: var(--ink-muted);
}

.batch-view-toggle {
  display: inline-flex;
  padding: 2px;
  border-radius: 8px;
  background: rgba(148, 163, 184, 0.12);
  gap: 2px;
}

.batch-view-btn {
  width: 24px;
  height: 24px;
  border-radius: 6px;
  border: none;
  background: transparent;
  color: var(--ink-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: all 0.15s ease;
}

.batch-view-btn.active {
  background: var(--accent, #6366f1);
  color: #ffffff;
}

.batch-dl-scroll {
  max-height: 52vh;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding-right: 2px;
}

.batch-dl-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.batch-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 2px 2px 4px;
  border-bottom: 1px solid rgba(148, 163, 184, 0.12);
}

.batch-section-title {
  font-size: 12.5px;
  font-weight: 700;
  color: var(--ink-primary);
}

.batch-section-meta {
  font-size: 11.5px;
  color: var(--ink-muted);
  font-variant-numeric: tabular-nums;
}

.batch-dl-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.batch-dl-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 7px 10px;
  border-radius: 8px;
  background: rgba(148, 163, 184, 0.08);
  cursor: pointer;
  user-select: none;
  font-size: 12.5px;
}

.batch-dl-row.disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.batch-dl-ep {
  font-weight: 700;
  color: var(--accent, #818cf8);
  min-width: 44px;
  flex-shrink: 0;
}

.batch-dl-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.batch-dl-size {
  font-size: 11.5px;
  color: var(--ink-muted);
  flex-shrink: 0;
}

.batch-dl-done {
  font-size: 11px;
  font-weight: 600;
  color: #34d399;
  flex-shrink: 0;
}

.batch-dl-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(84px, 1fr));
  gap: 8px;
  padding: 2px;
}

.batch-grid-cell {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 3px;
  padding: 10px 6px;
  border-radius: 10px;
  border: 1px solid transparent;
  background: rgba(148, 163, 184, 0.09);
  color: var(--ink-primary);
  cursor: pointer;
  user-select: none;
  transition: all 0.15s ease;
}

.batch-grid-cell:hover:not(.disabled) {
  background: rgba(148, 163, 184, 0.16);
}

.batch-grid-cell.selected {
  background: var(--accent-soft, rgba(99, 102, 241, 0.18));
  border-color: var(--accent, #6366f1);
  color: var(--accent, #a5b4fc);
}

.batch-grid-cell.downloaded:not(.selected) {
  background: rgba(16, 185, 129, 0.1);
}

.batch-grid-cell.disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.batch-grid-ep {
  font-size: 12.5px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}

.batch-grid-sub {
  font-size: 10.5px;
  color: var(--ink-muted);
  font-variant-numeric: tabular-nums;
}

.batch-grid-sub.is-done {
  color: #34d399;
  font-weight: 600;
}

.batch-grid-check {
  position: absolute;
  top: 4px;
  right: 4px;
  width: 15px;
  height: 15px;
  border-radius: 999px;
  background: var(--accent, #6366f1);
  color: #ffffff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}
</style>
