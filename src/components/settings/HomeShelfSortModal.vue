<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { NButton, NIcon, NInput, NModal, NSelect, NSwitch } from 'naive-ui'
import { ReorderTwoOutline } from '@vicons/ionicons5'
import SourceTypeIcon from '../common/SourceTypeIcon.vue'
import type { MediaShelf, MediaSource } from '../../mygo'

const props = defineProps<{
  show: boolean
  shelves: MediaShelf[]
  sources: MediaSource[]
  loading: boolean
  shelfOrder: string[]
  hiddenShelves: string[]
  summary: string
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  'update:shelfOrder': [value: string[]]
  'update:hiddenShelves': [value: string[]]
}>()

const shelfFilterSourceId = ref('')
const shelfSearchQuery = ref('')
const dragShelfKey = ref<string | null>(null)
const dragOverShelfKey = ref<string | null>(null)
const dragOverShelfPos = ref<'before' | 'after'>('before')

watch(
  () => props.show,
  (vis) => {
    if (!vis) return
    shelfFilterSourceId.value = ''
    shelfSearchQuery.value = ''
  },
)

function shelfUniqueKey(sh: Pick<MediaShelf, 'sourceId' | 'id'>): string {
  return `${sh.sourceId}:${sh.id}`
}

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

function setFilteredShelvesVisible(visible: boolean) {
  const cur = new Set(props.hiddenShelves || [])
  for (const sh of filteredOrderedHomeShelves.value) {
    const key = shelfUniqueKey(sh)
    if (visible) cur.delete(key)
    else cur.add(key)
  }
  emit('update:hiddenShelves', Array.from(cur))
}

function isShelfVisibleOnHome(sh: MediaShelf): boolean {
  const key = shelfUniqueKey(sh)
  return !(props.hiddenShelves || []).includes(key)
}

function toggleShelfVisibleOnHome(sh: MediaShelf, visible: boolean) {
  const key = shelfUniqueKey(sh)
  const cur = new Set(props.hiddenShelves || [])
  if (visible) cur.delete(key)
  else cur.add(key)
  emit('update:hiddenShelves', Array.from(cur))
}

function onShelfDragOver(e: DragEvent, targetSh: MediaShelf) {
  const targetKey = shelfUniqueKey(targetSh)
  if (!dragShelfKey.value || dragShelfKey.value === targetKey) {
    dragOverShelfKey.value = null
    return
  }
  const el = e.currentTarget as HTMLElement | null
  if (el) {
    const rect = el.getBoundingClientRect()
    dragOverShelfPos.value = e.clientY < rect.top + rect.height / 2 ? 'before' : 'after'
  }
  dragOverShelfKey.value = targetKey
}

function onShelfDrop(targetSh: MediaShelf) {
  const srcKey = dragShelfKey.value
  const targetKey = shelfUniqueKey(targetSh)
  const pos = dragOverShelfPos.value
  dragShelfKey.value = null
  dragOverShelfKey.value = null
  if (!srcKey || srcKey === targetKey) return
  const keys = orderedHomeShelves.value.map((sh) => shelfUniqueKey(sh))
  const fromIdx = keys.indexOf(srcKey)
  if (fromIdx < 0) return
  const [moved] = keys.splice(fromIdx, 1)
  const targetIdx = keys.indexOf(targetKey)
  if (targetIdx < 0) return
  const insertIdx = pos === 'after' ? targetIdx + 1 : targetIdx
  keys.splice(insertIdx, 0, moved)
  emit('update:shelfOrder', keys)
}

function onShelfDragEnd() {
  dragShelfKey.value = null
  dragOverShelfKey.value = null
}

function resetHomeShelvesConfig() {
  emit('update:shelfOrder', [])
  emit('update:hiddenShelves', [])
}
</script>

<template>
  <NModal
    :show="show"
    :auto-focus="false"
    transform-origin="center"
    @update:show="(v) => emit('update:show', v)"
  >
    <div class="shelf-sort-modal" role="dialog" aria-modal="true" aria-label="首页媒体库排序与展示">
      <div class="shelf-modal-head">
        <div>
          <h3>首页媒体库排序与展示</h3>
          <p>拖拽调整各媒体库在首页的展示顺序，关闭开关可将其从首页隐藏</p>
        </div>
        <NButton size="small" quaternary @click="resetHomeShelvesConfig">重置默认</NButton>
      </div>

      <div v-if="orderedHomeShelves.length > 0" class="shelf-modal-toolbar">
        <NSelect
          v-if="shelfSourceFilterOptions.length > 2"
          v-model:value="shelfFilterSourceId"
          size="small"
          :options="shelfSourceFilterOptions"
          style="width: 190px; flex-shrink: 0"
        />
        <NInput
          v-model:value="shelfSearchQuery"
          size="small"
          clearable
          placeholder="搜索媒体库或播放源名称..."
          style="flex: 1"
        />
        <div class="shelf-batch-btns">
          <NButton size="tiny" secondary @click="setFilteredShelvesVisible(true)">全显</NButton>
          <NButton size="tiny" quaternary @click="setFilteredShelvesVisible(false)">全隐</NButton>
        </div>
      </div>

      <div class="shelf-modal-list">
        <div v-if="loading && orderedHomeShelves.length === 0" class="shelf-modal-empty">
          正在读取全部播放源的媒体库列表...
        </div>
        <div v-else-if="filteredOrderedHomeShelves.length === 0" class="shelf-modal-empty">
          {{ orderedHomeShelves.length === 0 ? '暂无可配置的媒体库，请先添加并连接播放源' : '未匹配到符合条件的媒体库' }}
        </div>
        <div
          v-for="sh in filteredOrderedHomeShelves"
          :key="shelfUniqueKey(sh)"
          class="shelf-modal-row"
          :class="{
            dragging: dragShelfKey === shelfUniqueKey(sh),
            'is-hidden-item': !isShelfVisibleOnHome(sh),
            'drop-before': dragOverShelfKey === shelfUniqueKey(sh) && dragOverShelfPos === 'before',
            'drop-after': dragOverShelfKey === shelfUniqueKey(sh) && dragOverShelfPos === 'after',
          }"
          draggable="true"
          @dragstart="dragShelfKey = shelfUniqueKey(sh)"
          @dragover.prevent="(e) => onShelfDragOver(e, sh)"
          @drop.prevent="onShelfDrop(sh)"
          @dragend="onShelfDragEnd"
        >
          <div class="sortable-left">
            <span class="drag-handle" title="拖拽调整媒体库顺序">
              <NIcon :size="15"><ReorderTwoOutline /></NIcon>
            </span>
            <SourceTypeIcon :type="sourceTypeById(sh.sourceId)" :size="28" :radius="8" />
            <div class="row-text">
              <div class="row-title">{{ sh.title }}</div>
              <div class="row-sub">{{ sourceNameById(sh.sourceId) }}</div>
            </div>
          </div>
          <NSwitch
            :value="isShelfVisibleOnHome(sh)"
            @update:value="(v) => toggleShelfVisibleOnHome(sh, v)"
          />
        </div>
      </div>

      <div class="shelf-modal-foot">
        <span class="shelf-modal-stat">{{ summary }}</span>
        <NButton type="primary" size="small" @click="emit('update:show', false)">完成</NButton>
      </div>
    </div>
  </NModal>
</template>

<style scoped>
.shelf-sort-modal {
  width: min(560px, calc(100vw - 48px));
  max-height: min(640px, calc(100vh - 80px));
  display: flex;
  flex-direction: column;
  border-radius: 20px;
  overflow: hidden;
  background: var(--bg-surface-strong);
  border: 1px solid var(--border-subtle);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.36);
  backdrop-filter: blur(28px) saturate(160%);
  -webkit-backdrop-filter: blur(28px) saturate(160%);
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

.shelf-batch-btns {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.shelf-modal-list {
  flex: 1;
  min-height: 180px;
  overflow-y: auto;
  padding: 8px 14px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.shelf-modal-row {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 10px;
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

.shelf-modal-row.is-hidden-item .sortable-left {
  opacity: 0.5;
}

.shelf-modal-row.drop-before::before,
.shelf-modal-row.drop-after::after {
  content: '';
  position: absolute;
  left: 12px;
  right: 12px;
  height: 2.5px;
  border-radius: 999px;
  background: var(--accent);
  box-shadow: 0 0 10px var(--accent-border);
  pointer-events: none;
  z-index: 3;
}

.shelf-modal-row.drop-before::before {
  top: -1px;
}

.shelf-modal-row.drop-after::after {
  bottom: -1px;
}

.shelf-modal-row.drop-before,
.shelf-modal-row.drop-after {
  background: var(--bg-nav-hover);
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
