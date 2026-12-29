<script setup lang="ts">
import { applySortMove, useSortableList } from '../../composables/useSortableList'
import { computed, ref, watch } from 'vue'
import { NButton, NIcon, NInput, NModal, NSelect, NSwitch } from 'naive-ui'
import { ReorderTwoOutline } from '@vicons/ionicons5'
import SourceTypeIcon from '../common/SourceTypeIcon.vue'
import type { AppSettings, MediaShelf, MediaSource } from '../../mygo'
import { homeShelfKey as shelfUniqueKey } from '../../utils/homeShelves'

const homeVisibilityColumns = [
  { key: 'homeHiddenShelves', label: '海报行' },
  { key: 'homeHiddenMediaShelves', label: '媒体库' },
] as const
const browseVisibilityColumns = [
  ...homeVisibilityColumns,
  { key: 'historyHiddenShelves', label: '观看记录' },
  { key: 'heroExcludedShelves', label: '轮播图' },
] as const
const discoveryVisibilityColumns = [
  { key: 'continueHiddenShelves', label: '继续观看' },
  { key: 'searchHiddenShelves', label: '搜索结果' },
  { key: 'relatedHiddenShelves', label: '详情推荐' },
] as const
const visibilityColumns = [...browseVisibilityColumns, ...discoveryVisibilityColumns] as const
type VisibilityKey = typeof visibilityColumns[number]['key']

const props = defineProps<{
  show: boolean
  mode: 'sort' | 'visibility'
  shelves: MediaShelf[]
  sources: MediaSource[]
  loading: boolean
  shelfOrder: string[]
  hiddenShelves: Pick<AppSettings, VisibilityKey>
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  'update:shelfOrder': [value: string[]]
  'update:hiddenShelves': [key: VisibilityKey, value: string[]]
  done: []
}>()

const isVisibilityMode = computed(() => props.mode === 'visibility')
const visibilityGroups = [
  { key: 'browse', label: '首页与记录' },
  { key: 'discovery', label: '续播、搜索与推荐' },
] as const
const visibilityGroup = ref<typeof visibilityGroups[number]['key']>('browse')
// 按区域分页展示开关，较窄的窗口也能保留媒体库名称。
const activeVisibilityColumns = computed(() => {
  if (!isVisibilityMode.value) return homeVisibilityColumns
  return visibilityGroup.value === 'browse' ? browseVisibilityColumns : discoveryVisibilityColumns
})
const title = computed(() => isVisibilityMode.value ? '媒体库隐藏管理' : '首页媒体库排序')
const hiddenSourceIds = computed(() => new Set(props.sources.filter(source => source.hidden).map(source => source.id)))
const shelfFilterSourceId = ref('')
const shelfSearchQuery = ref('')
watch(
  [() => props.show, () => props.mode],
  ([show]) => {
    if (!show) return
    shelfFilterSourceId.value = ''
    shelfSearchQuery.value = ''
    visibilityGroup.value = 'browse'
  },
)

function sourceNameById(sourceId: string): string {
  return props.sources.find((s) => s.id === sourceId)?.name || sourceId
}

function sourceTypeById(sourceId: string): string {
  return props.sources.find((s) => s.id === sourceId)?.type || 'local'
}

const orderedHomeShelves = computed<MediaShelf[]>(() => {
  const orderList = props.shelfOrder || []
  const orderIdx = new Map<string, number>()
  orderList.forEach((k, idx) => orderIdx.set(k, idx))
  return props.shelves
    .map((sh, origIdx) => ({ sh, origIdx, key: shelfUniqueKey(sh) }))
    .sort((a, b) => {
      const ia = orderIdx.has(a.key) ? (orderIdx.get(a.key) as number) : Number.MAX_SAFE_INTEGER
      const ib = orderIdx.has(b.key) ? (orderIdx.get(b.key) as number) : Number.MAX_SAFE_INTEGER
      if (ia !== ib) return ia - ib
      return a.origIdx - b.origIdx
    })
    .map((e) => e.sh)
})

const shelfSourceFilterOptions = computed(() => {
  const counts = new Map<string, number>()
  for (const sh of props.shelves) {
    counts.set(sh.sourceId, (counts.get(sh.sourceId) || 0) + 1)
  }
  const opts: { label: string; value: string }[] = [
    { label: `全部播放源（${props.shelves.length}）`, value: '' },
  ]
  for (const [sid, cnt] of counts.entries()) {
    opts.push({ label: `${sourceNameById(sid)}（${cnt}）`, value: sid })
  }
  return opts
})

const filteredOrderedHomeShelves = computed<MediaShelf[]>(() => {
  const sid = shelfFilterSourceId.value
  const kw = shelfSearchQuery.value.trim().toLowerCase()
  return orderedHomeShelves.value.filter((sh) => {
    if (sid && sh.sourceId !== sid) return false
    if (kw) {
      const titleHit = (sh.title || '').toLowerCase().includes(kw)
      const srcHit = sourceNameById(sh.sourceId).toLowerCase().includes(kw)
      if (!titleHit && !srcHit) return false
    }
    return true
  })
})

// 隐藏播放源已由轮播统一过滤，该列保留用户的原有选择供来源恢复后使用。
function isVisibilityLocked(shelf: MediaShelf, key: VisibilityKey): boolean {
  return key === 'heroExcludedShelves' && hiddenSourceIds.value.has(shelf.sourceId)
}

// 单项开关和一键操作共用当前显隐状态。
function isShelfVisible(shelf: MediaShelf, key: VisibilityKey): boolean {
  return !isVisibilityLocked(shelf, key) && !(props.hiddenShelves[key] ?? []).includes(shelfUniqueKey(shelf))
}

// 只修改指定媒体库和展示区域，保留其他区域及暂时离线的媒体库设置。
function setShelfVisible(shelf: MediaShelf, key: VisibilityKey, visible: boolean) {
  if (isVisibilityLocked(shelf, key) || isShelfVisible(shelf, key) === visible) return
  const next = new Set(props.hiddenShelves[key] ?? [])
  const shelfID = shelfUniqueKey(shelf)
  if (visible) next.delete(shelfID)
  else next.add(shelfID)
  emit('update:hiddenShelves', key, [...next])
}

// 批量操作覆盖两个分类，只计算当前来源允许编辑的展示位置。
function hasShelfVisibility(shelf: MediaShelf, visible: boolean): boolean {
  return visibilityColumns.every(({ key }) => isVisibilityLocked(shelf, key) || isShelfVisible(shelf, key) === visible)
}

// 逐个更新展示设置，让一键操作与手动切换使用同一保存流程。
function setAllShelfVisibility(shelf: MediaShelf, visible: boolean) {
  for (const { key } of visibilityColumns) setShelfVisible(shelf, key, visible)
}

const shelfListRef = ref<HTMLElement | null>(null)
// 即使只显示筛选后的卡片，保存的也是完整顺序。
useSortableList(shelfListRef, { item: '.shelf-modal-row', disabled: isVisibilityMode, ghostClass: 'dragging' }, move => {
  const next = applySortMove(orderedHomeShelves.value, shelfUniqueKey, move)
  if (next) emit('update:shelfOrder', next.map(shelfUniqueKey))
})

// 排序和隐藏是独立设置，按当前弹窗重置。
function resetShelfSettings() {
  if (!isVisibilityMode.value) {
    emit('update:shelfOrder', [])
    return
  }
  for (const { key } of visibilityColumns) emit('update:hiddenShelves', key, [])
}
</script>

<template>
  <NModal
    :show="show"
    :auto-focus="false"
    transform-origin="center"
    @update:show="(v) => emit('update:show', v)"
  >
    <div
      class="shelf-sort-modal"
      :class="{ 'visibility-modal': isVisibilityMode }"
      :style="{ '--shelf-visibility-columns': activeVisibilityColumns.length }"
      role="dialog"
      aria-modal="true"
      :aria-label="title"
    >
      <div class="shelf-modal-head">
        <div>
          <h3>{{ title }}</h3>
          <p v-if="isVisibilityMode">可逐项调整显示，「全隐藏」和「全显示」适用于两个分类。</p>
          <p v-else>拖拽调整展示顺序，关闭开关可在海报行或「我的媒体」中隐藏该媒体库。</p>
        </div>
        <NButton size="small" quaternary @click="resetShelfSettings">
          {{ isVisibilityMode ? '重置默认' : '重置排序' }}
        </NButton>
      </div>

      <div v-if="isVisibilityMode" class="shelf-visibility-tabs">
        <div class="lang-segment" role="group" aria-label="显示区域">
          <button
            v-for="group in visibilityGroups"
            :key="group.key"
            type="button"
            class="lang-seg-btn"
            :class="{ active: visibilityGroup === group.key }"
            :aria-pressed="visibilityGroup === group.key"
            @click="visibilityGroup = group.key"
          >
            {{ group.label }}
          </button>
        </div>
      </div>

      <div v-if="orderedHomeShelves.length > 0" class="shelf-modal-toolbar">
        <NSelect
          v-if="shelfSourceFilterOptions.length > 2"
          v-model:value="shelfFilterSourceId"
          size="small"
          aria-label="筛选播放源"
          :options="shelfSourceFilterOptions"
          style="width: 190px; flex-shrink: 0"
        />
        <NInput
          v-model:value="shelfSearchQuery"
          size="small"
          clearable
          aria-label="搜索媒体库或播放源"
          placeholder="搜索媒体库或播放源名称..."
          style="flex: 1"
        />
      </div>

      <!-- 表头固定在滚动区域外，列表行滚动到上缘时由列表自身裁切。 -->
      <div v-if="filteredOrderedHomeShelves.length" class="shelf-visibility-grid shelf-visibility-head" aria-hidden="true">
        <span>媒体库名称</span>
        <span v-for="column in activeVisibilityColumns" :key="column.key">{{ column.label }}</span>
      </div>

      <div class="shelf-modal-list">
        <div v-if="loading && orderedHomeShelves.length === 0" class="shelf-modal-empty">
          正在读取全部播放源的媒体库列表...
        </div>
        <div v-else-if="filteredOrderedHomeShelves.length === 0" class="shelf-modal-empty">
          {{ orderedHomeShelves.length === 0 ? '暂无可配置的媒体库，请先添加并连接播放源' : '未匹配到符合条件的媒体库' }}
        </div>
        <div v-else ref="shelfListRef" class="shelf-modal-rows">
          <div
            v-for="sh in filteredOrderedHomeShelves"
            :key="shelfUniqueKey(sh)"
            class="shelf-modal-row shelf-visibility-grid"
            :data-id="shelfUniqueKey(sh)"
          >
            <div class="sortable-left">
              <span v-if="!isVisibilityMode" class="drag-handle" title="拖拽调整媒体库顺序">
                <NIcon :size="15"><ReorderTwoOutline /></NIcon>
              </span>
              <SourceTypeIcon :type="sourceTypeById(sh.sourceId)" :size="28" :radius="8" />
              <div class="row-text">
                <div class="row-title">{{ sh.title }}</div>
                <div class="row-sub">{{ sourceNameById(sh.sourceId) }}</div>
                <div v-if="isVisibilityMode" class="shelf-row-actions">
                  <NButton size="small" :disabled="hasShelfVisibility(sh, false)"
                    :aria-label="`${sh.title} · ${sourceNameById(sh.sourceId)} · 全隐藏`"
                    @click="setAllShelfVisibility(sh, false)">全隐藏</NButton>
                  <NButton size="small" type="primary" ghost :disabled="hasShelfVisibility(sh, true)"
                    :aria-label="`${sh.title} · ${sourceNameById(sh.sourceId)} · 全显示`"
                    @click="setAllShelfVisibility(sh, true)">全显示</NButton>
                </div>
              </div>
            </div>
            <div v-for="column in activeVisibilityColumns" :key="column.key" class="shelf-visibility-control"
              :title="isVisibilityLocked(sh, column.key) ? '隐藏播放源自动从轮播图排除' : undefined">
              <NSwitch
                size="small"
                :disabled="isVisibilityLocked(sh, column.key)"
                :value="isShelfVisible(sh, column.key)"
                :aria-label="`${sh.title} · ${sourceNameById(sh.sourceId)} · ${column.label}显示`"
                @update:value="(v) => setShelfVisible(sh, column.key, v)"
              />
            </div>
          </div>
        </div>
      </div>

      <div class="shelf-modal-foot">
        <span class="shelf-modal-stat">共 {{ orderedHomeShelves.length }} 个媒体库</span>
        <NButton type="primary" size="small" @click="emit('done')">完成</NButton>
      </div>
    </div>
  </NModal>
</template>

<style scoped src="./pane-common.css"></style>
<style scoped>
.shelf-sort-modal {
  --shelf-list-inline-padding: 14px;
  --shelf-row-inline-padding: 10px;
  width: min(560px, calc(100vw - 48px));
  max-height: min(640px, calc(100vh - 80px));
  display: flex;
  flex-direction: column;
  border-radius: 20px;
  overflow: hidden;
  background: var(--bg-modal-surface, rgba(255, 255, 255, 0.92));
  border: 1px solid var(--border-subtle);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.36);
  backdrop-filter: blur(28px) saturate(160%);
  -webkit-backdrop-filter: blur(28px) saturate(160%);
}

.shelf-sort-modal.visibility-modal {
  width: min(720px, calc(100vw - 32px));
}

.shelf-visibility-tabs {
  flex-shrink: 0;
  padding: 10px 22px 0;
}

.shelf-modal-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  padding: 20px 22px 14px;
  border-bottom: 1px solid var(--border-subtle);
}

.shelf-modal-head h3 {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
  color: var(--ink-primary);
}

.shelf-modal-head p {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--ink-muted);
}

.shelf-modal-toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 12px 22px;
  border-bottom: 1px solid var(--border-subtle);
}

.shelf-modal-list {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  padding: 4px var(--shelf-list-inline-padding) 8px;
}

.shelf-modal-rows {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.shelf-modal-row {
  position: relative;
  padding: 10px var(--shelf-row-inline-padding);
  border-radius: 12px;
  transition: background 0.15s ease, opacity 0.15s ease;
}

.shelf-modal-row:hover {
  background: var(--bg-nav-hover);
}

.shelf-modal-row.dragging {
  opacity: 0.42;
  background: var(--accent-soft);
  outline: 1.5px dashed var(--accent-border);
  outline-offset: -2px;
}

.shelf-visibility-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr) repeat(var(--shelf-visibility-columns, 2), minmax(40px, 72px));
  gap: clamp(4px, 1vw, 12px);
  align-items: center;
}

.shelf-visibility-head {
  flex-shrink: 0;
  /* 表头列的左右留白与滚动列表加行内留白一致。 */
  padding: 8px calc(var(--shelf-list-inline-padding) + var(--shelf-row-inline-padding));
  border-bottom: 1px solid var(--border-subtle);
  color: var(--ink-muted);
  font-size: 11px;
}

.shelf-visibility-head span:not(:first-child),
.shelf-visibility-control {
  display: flex;
  justify-content: center;
  text-align: center;
}

.shelf-row-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 6px;
  margin-top: 5px;
}

.sortable-left {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  flex: 1;
}

.drag-handle {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--ink-muted);
  cursor: grab;
  flex-shrink: 0;
}

.row-text {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.row-title {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.row-sub {
  font-size: 11.5px;
  color: var(--ink-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.shelf-modal-empty {
  padding: 40px 16px;
  text-align: center;
  font-size: 13px;
  color: var(--ink-muted);
}

.shelf-modal-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 22px;
  border-top: 1px solid var(--border-subtle);
  background: var(--bg-surface);
}

.shelf-modal-stat {
  font-size: 12px;
  color: var(--ink-muted);
}
</style>
