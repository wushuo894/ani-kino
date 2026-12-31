<script setup lang="ts">
import { imageURL } from '../../utils/imageURL'
import { computed, ref, watch } from 'vue'
import { NIcon } from 'naive-ui'
import {
  AlbumsOutline,
  ArrowBackOutline,
  RefreshOutline,
} from '@vicons/ionicons5'
import { App, type FolderEntry, type MediaItem } from '../../mygo'
import { usePagedRequest } from '../../composables/usePagedRequest'
import ShelfPageControls from './ShelfPageControls.vue'
import PageLoadingLogo from '../common/PageLoadingLogo.vue'
import PosterCard from '../common/PosterCard.vue'

const props = defineProps<{
  sourceId: string
  shelfId: string
  sourceType?: string
  keyword?: string
  gridDensityClass?: Record<string, boolean> | string
  showPosterBadges?: boolean
  showRatingBadge?: boolean
  showOriginalTitle?: boolean
}>()

const emit = defineEmits<{
  'open-detail': [sourceId: string, itemId: string]
  'item-contextmenu': [ev: MouseEvent, item: MediaItem]
}>()

const collections = ref<FolderEntry[]>([])
const activeCollection = ref<FolderEntry | null>(null)
const collectionItems = ref<MediaItem[]>([])
const { loading, loadErr, load, invalidate } = usePagedRequest()
const showLoadingLogo = computed(() => loading.value &&
  (activeCollection.value ? collectionItems.value.length === 0 : collections.value.length === 0))
const collectionStart = ref(0)
const collectionNext = ref(0)
const collectionPrevious = ref<number[]>([])
const collectionTotal = ref(0)
const directoryStart = ref(0)
const directoryNext = ref(0)
const directoryPrevious = ref<number[]>([])

// 首次读取和翻页加载对应目录，刷新当前页时保留已显示的合集。
async function loadCollections(start = 0, keepCurrentPage = false) {
  directoryStart.value = start
  if (!keepCurrentPage) {
    directoryNext.value = 0
    collections.value = []
  }
  await load(
    (signal) => App.listShelfCollections.with({ signal })(props.sourceId, props.shelfId, start, props.keyword?.trim() || ''),
    (page) => {
      collections.value = page.entries ?? []
      directoryNext.value = page.nextStart ?? 0
    },
    '读取合集列表失败',
  )
}

// 合集目录可能过滤掉整批远端记录，返回时使用实际走过的分页位置。
function advanceDirectory() {
  if (!directoryNext.value) return
  directoryPrevious.value.push(directoryStart.value)
  void loadCollections(directoryNext.value)
}

function rewindDirectory() {
  const previous = directoryPrevious.value.pop()
  if (previous !== undefined) void loadCollections(previous)
}

// 切换合集或翻页时保留同一个请求序号，迟到的结果不会覆盖当前页面。
async function openCollection(col: FolderEntry, start = 0, keepCurrentPage = false) {
  if (activeCollection.value?.id !== col.id) collectionPrevious.value = []
  activeCollection.value = col
  collectionStart.value = start
  if (!keepCurrentPage) {
    collectionNext.value = 0
    collectionItems.value = []
    collectionTotal.value = 0
  }
  await load(
    (signal) => App.listCollectionPage.with({ signal })(props.sourceId, props.shelfId, col.id, start, props.keyword?.trim() || ''),
    (page) => {
      collectionItems.value = page.items ?? []
      collectionTotal.value = page.total
      collectionNext.value = page.nextStart
    },
    '读取合集内容失败',
  )
}

// Plex can skip unmatched groups of results. Keep their real offsets for back navigation.
function advanceCollection() {
  const selected = activeCollection.value
  if (!selected || !collectionNext.value) return
  const next = collectionNext.value
  collectionPrevious.value.push(collectionStart.value)
  void openCollection(selected, next)
}

function rewindCollection() {
  const selected = activeCollection.value
  const previous = collectionPrevious.value.pop()
  if (selected && previous !== undefined) void openCollection(selected, previous)
}

function backToCollections() {
  invalidate()
  activeCollection.value = null
  if (!collections.value.length) void loadCollections(directoryStart.value)
}

function handleRefresh() {
  if (activeCollection.value) {
    void openCollection(activeCollection.value, collectionStart.value, true)
  } else {
    void loadCollections(directoryStart.value, true)
  }
}

watch(
  () => [props.sourceId, props.shelfId] as const,
  () => {
    activeCollection.value = null
    collectionItems.value = []
    directoryPrevious.value = []
    void loadCollections()
  },
  { immediate: true },
)

watch(() => props.keyword, () => {
  if (activeCollection.value) {
    collectionPrevious.value = []
    void openCollection(activeCollection.value)
  } else if (props.sourceType !== 'plex') {
    directoryPrevious.value = []
    void loadCollections()
  }
})

const filteredCollections = computed(() => {
  const kw = (props.keyword || '').trim().toLowerCase()
  if (!kw) return collections.value
  return collections.value.filter((c) => c.name.toLowerCase().includes(kw))
})

const filteredItems = computed(() => {
  const kw = (props.keyword || '').trim().toLowerCase()
  if (!kw) return collectionItems.value
  return collectionItems.value.filter(
    (it) =>
      it.title.toLowerCase().includes(kw) ||
      (it.originalTitle || '').toLowerCase().includes(kw),
  )
})
</script>

<template>
  <section class="col-browser">
    <!-- 顶部栏 -->
    <div class="cb-bar">
      <div class="cb-left">
        <button
          v-if="activeCollection"
          type="button"
          class="cb-back-btn"
          @click="backToCollections"
        >
          <NIcon :size="15"><ArrowBackOutline /></NIcon>
          <span>全部合集</span>
        </button>
        <div class="cb-title-wrap">
          <NIcon :size="16" class="cb-icon"><AlbumsOutline /></NIcon>
          <span class="cb-title">{{ activeCollection ? activeCollection.name : '合集' }}</span>
        </div>
      </div>

      <div class="cb-right">
        <span v-if="sourceType === 'plex' && !activeCollection && keyword?.trim()" class="cb-count">筛选当前页</span>
        <span class="cb-count">
          <template v-if="activeCollection">{{ collectionTotal || filteredItems.length }} 部作品</template>
          <template v-else>{{ filteredCollections.length }} 个合集</template>
        </span>
        <button
          type="button"
          class="cb-refresh-btn"
          :disabled="loading"
          title="刷新"
          @click="handleRefresh"
        >
          <NIcon :size="14" :class="{ 'spin-icon': loading }"><RefreshOutline /></NIcon>
        </button>
      </div>
    </div>

    <div v-if="loadErr" class="cb-state err">{{ loadErr }}</div>

    <!-- 合集海报网格 -->
    <template v-else-if="!showLoadingLogo && !activeCollection">
      <div v-if="filteredCollections.length === 0" class="cb-state">
        {{ directoryNext ? '这批没有本库合集，可继续浏览' : '当前媒体库暂无合集' }}
      </div>
      <div v-else class="col-poster-grid" :class="gridDensityClass">
        <button
          v-for="c in filteredCollections"
          :key="c.id"
          type="button"
          class="col-card"
          @click="openCollection(c)"
        >
          <div class="col-poster-frame">
            <img v-if="c.posterUrl" :src="imageURL(c.posterUrl)" :alt="c.name" loading="lazy" />
            <div v-else class="col-poster-fallback">
              <NIcon :size="30"><AlbumsOutline /></NIcon>
            </div>
            <span v-if="c.itemCount > 0" class="col-count-badge">{{ c.itemCount }} 部</span>
          </div>
          <div class="col-card-info">
            <span class="col-card-name" :title="c.name">{{ c.name }}</span>
          </div>
        </button>
      </div>
      <ShelfPageControls
        :has-previous="directoryPrevious.length > 0"
        :has-next="directoryNext > 0"
        :loading="loading"
        @previous="rewindDirectory"
        @next="advanceDirectory"
      />
    </template>

    <!-- 单个合集内部作品网格 -->
    <template v-else-if="!showLoadingLogo">
      <div v-if="filteredItems.length === 0" class="cb-state">
        {{ collectionNext ? '这批没有本库匹配的作品，可继续浏览' : '该合集下暂无本库作品' }}
      </div>
      <div v-else class="poster-grid" :class="gridDensityClass">
        <PosterCard
          v-for="item in filteredItems"
          :key="item.id"
          :item="item"
          variant="grid"
          :show-poster-badges="showPosterBadges"
          :show-rating-badge="showRatingBadge"
          :show-original-title="showOriginalTitle"
          @select="(it) => emit('open-detail', it.sourceId, it.id)"
          @contextmenu="(e, it) => emit('item-contextmenu', e, it)"
        />
      </div>
      <ShelfPageControls
        :has-previous="collectionPrevious.length > 0"
        :has-next="collectionNext > 0"
        :loading="loading"
        :next-label="keyword?.trim() ? '继续搜索' : '下一页'"
        @previous="rewindCollection"
        @next="advanceCollection"
      />
    </template>
    <PageLoadingLogo :show="showLoadingLogo" :label="activeCollection ? '正在加载合集内作品' : '正在加载合集列表'" />
  </section>
</template>

<style scoped>
.col-browser {
  padding: 80px 36px 56px;
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.cb-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 14px;
  border-radius: 13px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
}

.cb-left {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.cb-back-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 28px;
  padding: 0 10px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
}

.cb-back-btn:hover {
  border-color: var(--accent);
  color: var(--accent);
}

.cb-title-wrap {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}

.cb-icon {
  color: var(--accent);
  flex-shrink: 0;
}

.cb-title {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.cb-right {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-shrink: 0;
}

.cb-count {
  font-size: 12px;
  color: var(--ink-muted);
  font-variant-numeric: tabular-nums;
}

.cb-refresh-btn {
  width: 28px;
  height: 28px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.cb-refresh-btn:hover:not(:disabled) {
  border-color: var(--accent);
  color: var(--accent);
}

.spin-icon {
  animation: cb-spin 0.9s linear infinite;
}

@keyframes cb-spin {
  to {
    transform: rotate(360deg);
  }
}

.cb-state {
  padding: 56px 20px;
  text-align: center;
  border-radius: 14px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  font-size: 13px;
  color: var(--ink-muted);
}

.cb-state.err {
  color: #f87171;
}

.col-poster-grid,
.poster-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(156px, 1fr));
  gap: 18px 16px;
}

.col-poster-grid.density-compact,
.poster-grid.density-compact {
  grid-template-columns: repeat(auto-fill, minmax(134px, 1fr));
  gap: 14px 12px;
}

.col-poster-grid.density-large,
.poster-grid.density-large {
  grid-template-columns: repeat(auto-fill, minmax(186px, 1fr));
  gap: 22px 18px;
}

.col-card {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 0;
  border: none;
  background: transparent;
  text-align: left;
  cursor: pointer;
}

.col-poster-frame {
  position: relative;
  width: 100%;
  aspect-ratio: 2 / 3;
  border-radius: 12px;
  overflow: hidden;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  transition: transform 0.18s ease, border-color 0.18s ease, box-shadow 0.18s ease;
}

.col-card:hover .col-poster-frame {
  transform: translateY(-3px);
  border-color: var(--accent);
  box-shadow: 0 12px 26px rgba(0, 0, 0, 0.28);
}

.col-poster-frame img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.col-poster-fallback {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  background: linear-gradient(135deg, var(--accent-soft), var(--bg-surface));
  color: var(--accent);
}

.col-count-badge {
  position: absolute;
  top: 8px;
  right: 8px;
  padding: 2px 7px;
  border-radius: 999px;
  background: rgba(15, 23, 42, 0.78);
  backdrop-filter: blur(6px);
  color: #f8fafc;
  font-size: 11px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.col-card-info {
  padding: 0 2px;
}

.col-card-name {
  display: block;
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
