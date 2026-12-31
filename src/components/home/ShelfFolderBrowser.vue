<script setup lang="ts">
import { imageURL } from '../../utils/imageURL'
import { computed, ref, watch } from 'vue'
import { NButton, NButtonGroup, NIcon } from 'naive-ui'
import { useStorage } from '@vueuse/core'
import {
  ArrowBackOutline,
  ChevronForwardOutline,
  FolderOpenOutline,
  FolderOutline,
  GridOutline,
  ListOutline,
  FilmOutline,
  RefreshOutline,
} from '@vicons/ionicons5'
import { App, type FolderEntry, type MediaItem } from '../../mygo'
import { usePagedRequest } from '../../composables/usePagedRequest'
import ShelfPageControls from './ShelfPageControls.vue'
import PageLoadingLogo from '../common/PageLoadingLogo.vue'
import PosterCard from '../common/PosterCard.vue'

interface CrumbNode {
  id: string
  name: string
}

const props = defineProps<{
  sourceId: string
  shelfId: string
  shelfTitle: string
  keyword?: string
  gridDensityClass?: Record<string, boolean> | string
  showPosterBadges?: boolean
  showRatingBadge?: boolean
  showOriginalTitle?: boolean
}>()

const emit = defineEmits<{
  'open-detail': [sourceId: string, itemId: string, preview?: MediaItem]
  'item-contextmenu': [ev: MouseEvent, item: MediaItem]
}>()

const stack = ref<CrumbNode[]>([{ id: '', name: props.shelfTitle || '根目录' }])
const entries = ref<FolderEntry[]>([])
const { loading, loadErr, load } = usePagedRequest()
const showLoadingLogo = computed(() => loading.value && entries.value.length === 0)
const folderStart = ref(0)
const folderNext = ref(0)
const folderView = useStorage<'grid' | 'list'>('anikino:shelf:folder-view', 'grid')
const failedThumbnails = ref(new Set<string>())

// 两种视图共用同一结果页，切换时不重新请求目录。
const listEntries = computed(() => [
  ...folderList.value,
  ...filteredEntries.value.filter(entry => entry.kind === 'item' && entry.item),
])

function openEntry(entry: FolderEntry) {
  if (entry.kind === 'folder') {
    enterFolder(entry)
  } else if (entry.item) {
    emit('open-detail', entry.item.sourceId, entry.item.id, entry.item)
  }
}

function openEntryMenu(event: MouseEvent, entry: FolderEntry) {
  if (entry.kind !== 'item' || !entry.item) return
  event.preventDefault()
  emit('item-contextmenu', event, entry.item)
}

const currentCrumb = computed(() => stack.value[stack.value.length - 1] || { id: '', name: '根目录' })
const canGoUp = computed(() => stack.value.length > 1)

// 只请求当前目录的一页，刷新已有内容时继续显示当前页。
async function loadFolder(folderId: string, start = 0, keepCurrentPage = false) {
  folderStart.value = start
  if (!keepCurrentPage) {
    folderNext.value = 0
    entries.value = []
  }
  await load(
    (signal) => App.browseShelfFolder.with({ signal })(props.sourceId, props.shelfId, folderId, start),
    (page) => {
      entries.value = page.entries ?? []
      folderNext.value = page.nextStart ?? 0
      failedThumbnails.value = new Set()
    },
    '读取文件夹内容失败',
  )
}

watch(
  () => [props.sourceId, props.shelfId, props.shelfTitle] as const,
  ([, , title]) => {
    stack.value = [{ id: '', name: title || '根目录' }]
    void loadFolder('')
  },
  { immediate: true },
)

function enterFolder(entry: FolderEntry) {
  if (entry.kind !== 'folder') return
  stack.value = [...stack.value, { id: entry.id, name: entry.name }]
  void loadFolder(entry.id)
}

function jumpToCrumb(idx: number) {
  if (idx < 0 || idx >= stack.value.length) return
  if (idx === stack.value.length - 1) return
  stack.value = stack.value.slice(0, idx + 1)
  void loadFolder(stack.value[idx].id)
}

function goUp() {
  if (!canGoUp.value) return
  jumpToCrumb(stack.value.length - 2)
}

function refreshCurrent() {
  void loadFolder(currentCrumb.value.id, folderStart.value, true)
}

const filteredEntries = computed(() => {
  const kw = (props.keyword || '').trim().toLowerCase()
  if (!kw) return entries.value
  return entries.value.filter((e) => {
    if (e.name.toLowerCase().includes(kw)) return true
    if (e.item?.originalTitle?.toLowerCase().includes(kw)) return true
    return false
  })
})

const folderList = computed(() => filteredEntries.value.filter((e) => e.kind === 'folder'))
const itemList = computed(() =>
  filteredEntries.value
    .filter((e): e is FolderEntry & { item: MediaItem } => e.kind === 'item' && Boolean(e.item))
    .map((e) => e.item),
)
</script>

<template>
  <section class="folder-browser">
    <!-- 顶部面包屑导航栏 -->
    <div class="fb-bar">
      <div class="fb-nav">
        <button
          type="button"
          class="fb-up-btn"
          :disabled="!canGoUp"
          title="返回上一级文件夹"
          @click="goUp"
        >
          <NIcon :size="15"><ArrowBackOutline /></NIcon>
          <span>上一级</span>
        </button>

        <nav class="fb-crumbs" aria-label="当前文件夹路径">
          <template v-for="(c, idx) in stack" :key="`${idx}-${c.id}`">
            <NIcon v-if="idx > 0" :size="12" class="fb-sep"><ChevronForwardOutline /></NIcon>
            <button
              type="button"
              class="fb-crumb"
              :class="{ current: idx === stack.length - 1 }"
              @click="jumpToCrumb(idx)"
            >
              <NIcon v-if="idx === 0" :size="13"><FolderOpenOutline /></NIcon>
              <span>{{ c.name }}</span>
            </button>
          </template>
        </nav>
      </div>

      <div class="fb-right">
        <span class="fb-count">
          <template v-if="folderList.length > 0">{{ folderList.length }} 个文件夹</template>
          <template v-if="folderList.length > 0 && itemList.length > 0"> · </template>
          <template v-if="itemList.length > 0">{{ itemList.length }} 部作品</template>
          <template v-if="!loading && folderList.length === 0 && itemList.length === 0">空文件夹</template>
        </span>
        <NButtonGroup size="small" aria-label="文件夹视图">
          <NButton secondary :type="folderView === 'grid' ? 'primary' : 'default'" :aria-pressed="folderView === 'grid'" title="网格视图" @click="folderView = 'grid'">
            <template #icon><NIcon><GridOutline /></NIcon></template>
            网格
          </NButton>
          <NButton secondary :type="folderView === 'list' ? 'primary' : 'default'" :aria-pressed="folderView === 'list'" title="列表视图" @click="folderView = 'list'">
            <template #icon><NIcon><ListOutline /></NIcon></template>
            列表
          </NButton>
        </NButtonGroup>
        <button
          type="button"
          class="fb-refresh-btn"
          :disabled="loading"
          title="刷新当前文件夹"
          @click="refreshCurrent"
        >
          <NIcon :size="14" :class="{ 'spin-icon': loading }"><RefreshOutline /></NIcon>
        </button>
      </div>
    </div>

    <div v-if="loadErr" class="fb-state err">{{ loadErr }}</div>
    <div v-else-if="!showLoadingLogo && folderList.length === 0 && itemList.length === 0" class="fb-state">
      当前目录下暂无子文件夹或可播放作品
    </div>

    <ul v-else-if="!showLoadingLogo && folderView === 'list'" class="fb-list">
      <li v-for="entry in listEntries" :key="`${entry.kind}:${entry.id}`">
        <button type="button" class="fb-list-row" @click="openEntry(entry)" @contextmenu="openEntryMenu($event, entry)">
          <span class="fb-list-thumb" :class="{ 'is-folder': entry.kind === 'folder' }">
            <img
              v-if="(entry.posterUrl || entry.item?.posterUrl) && !failedThumbnails.has(entry.id)"
              :src="imageURL(entry.posterUrl || entry.item?.posterUrl)"
              alt=""
              loading="lazy"
              @error="failedThumbnails.add(entry.id)"
            />
            <NIcon v-else :size="18"><FolderOutline v-if="entry.kind === 'folder'" /><FilmOutline v-else /></NIcon>
          </span>
          <span class="fb-list-label">
            <strong :title="entry.name">{{ entry.name }}</strong>
            <small v-if="showOriginalTitle && entry.item?.originalTitle && entry.item.originalTitle !== entry.name">
              {{ entry.item.originalTitle }}
            </small>
          </span>
          <span v-if="entry.kind === 'folder'" class="fb-list-meta">{{ entry.itemCount ? `${entry.itemCount} 个项目` : '文件夹' }}</span>
          <span v-else class="fb-list-meta">{{ entry.item?.year || (entry.item?.mediaType === 'movie' ? '电影' : '剧集') }}</span>
          <NIcon :size="14" class="fb-list-arrow" aria-hidden="true"><ChevronForwardOutline /></NIcon>
        </button>
      </li>
    </ul>

    <template v-else-if="!showLoadingLogo">
      <!-- 子文件夹网格 -->
      <div v-if="folderList.length > 0" class="fb-block">
        <div v-if="itemList.length > 0" class="fb-block-head">
          <span>子文件夹</span>
          <em>{{ folderList.length }}</em>
        </div>
        <div class="folder-grid">
          <button
            v-for="f in folderList"
            :key="f.id"
            type="button"
            class="folder-card"
            @click="enterFolder(f)"
          >
            <div class="folder-thumb">
              <img v-if="f.posterUrl" :src="imageURL(f.posterUrl)" :alt="f.name" loading="lazy" />
              <div v-else class="folder-icon-wrap">
                <NIcon :size="26"><FolderOutline /></NIcon>
              </div>
              <span v-if="f.itemCount > 0" class="folder-cnt-pill">{{ f.itemCount }}</span>
            </div>
            <div class="folder-info">
              <span class="folder-name" :title="f.name">{{ f.name }}</span>
              <span class="folder-sub">
                {{ f.itemCount > 0 ? `${f.itemCount} 个项目` : '文件夹' }}
              </span>
            </div>
          </button>
        </div>
      </div>

      <!-- 当前目录下的作品海报墙 -->
      <div v-if="itemList.length > 0" class="fb-block">
        <div v-if="folderList.length > 0" class="fb-block-head">
          <span>作品</span>
          <em>{{ itemList.length }}</em>
        </div>
        <div class="poster-grid" :class="gridDensityClass">
          <PosterCard
            v-for="item in itemList"
            :key="item.id"
            :item="item"
            variant="grid"
            :show-poster-badges="showPosterBadges"
            :show-rating-badge="showRatingBadge"
            :show-original-title="showOriginalTitle"
            @select="(it) => emit('open-detail', it.sourceId, it.id, it)"
            @contextmenu="(e, it) => emit('item-contextmenu', e, it)"
          />
        </div>
      </div>
    </template>
    <ShelfPageControls
      :has-previous="folderStart > 0"
      :has-next="folderNext > 0"
      :loading="loading"
      @previous="loadFolder(currentCrumb.id, Math.max(0, folderStart - 50))"
      @next="loadFolder(currentCrumb.id, folderNext)"
    />
    <PageLoadingLogo :show="showLoadingLogo" label="正在读取文件夹内容" />
  </section>
</template>

<style scoped>
.fb-list {
  margin: 0;
  padding: 4px;
  list-style: none;
  border: 1px solid var(--border-subtle);
  border-radius: 12px;
  background: var(--bg-surface);
}

.fb-list li + li {
  border-top: 1px solid var(--border-subtle);
}

.fb-list-row {
  display: grid;
  width: 100%;
  grid-template-columns: 41px minmax(0, 1fr) auto 14px;
  align-items: center;
  gap: 12px;
  padding: 7px 10px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--ink-primary);
  text-align: left;
  cursor: pointer;
}

.fb-list-row:hover,
.fb-list-row:focus-visible {
  background: var(--bg-nav-hover);
}

.fb-list-thumb {
  display: grid;
  place-items: center;
  width: 36px;
  height: 48px;
  border-radius: 6px;
  overflow: hidden;
  color: var(--ink-muted);
  background: var(--bg-nav-hover);
}

.fb-list-thumb.is-folder {
  width: 41px;
  height: 32px;
  color: var(--accent);
  background: var(--accent-soft);
}

.fb-list-thumb img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.fb-list-label {
  display: grid;
  gap: 3px;
  min-width: 0;
}

.fb-list-label strong,
.fb-list-label small {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.fb-list-label strong {
  font-size: 13px;
  font-weight: 600;
}

.fb-list-meta,
.fb-list-label small,
.fb-list-arrow {
  color: var(--ink-muted);
  font-size: 12px;
  white-space: nowrap;
}

.folder-browser {
  padding: 80px 36px 56px;
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.fb-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  padding: 10px 14px;
  border-radius: 13px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
}

.fb-nav {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  flex: 1;
}

.fb-up-btn {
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
  flex-shrink: 0;
  transition: border-color 0.14s ease, color 0.14s ease;
}

.fb-up-btn:hover:not(:disabled) {
  border-color: var(--accent);
  color: var(--accent);
}

.fb-up-btn:disabled {
  opacity: 0.4;
  cursor: default;
}

.fb-crumbs {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
  flex-wrap: wrap;
}

.fb-sep {
  color: var(--ink-muted);
  opacity: 0.6;
  flex-shrink: 0;
}

.fb-crumb {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  font-size: 12.5px;
  padding: 4px 7px;
  border-radius: 7px;
  cursor: pointer;
  transition: background 0.14s ease, color 0.14s ease;
}

.fb-crumb:hover:not(.current) {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.fb-crumb.current {
  color: var(--ink-primary);
  font-weight: 600;
  cursor: default;
}

.fb-right {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-shrink: 0;
}

.fb-count {
  font-size: 12px;
  color: var(--ink-muted);
  font-variant-numeric: tabular-nums;
}

.fb-refresh-btn {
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

.fb-refresh-btn:hover:not(:disabled) {
  border-color: var(--accent);
  color: var(--accent);
}

.spin-icon {
  animation: fb-spin 0.9s linear infinite;
}

@keyframes fb-spin {
  to {
    transform: rotate(360deg);
  }
}

.fb-state {
  padding: 52px 20px;
  text-align: center;
  border-radius: 14px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  font-size: 13px;
  color: var(--ink-muted);
}

.fb-state.err {
  color: #f87171;
}

.fb-block {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.fb-block-head {
  display: flex;
  align-items: center;
  gap: 7px;
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
}

.fb-block-head em {
  font-style: normal;
  font-size: 11px;
  padding: 1px 7px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent);
  font-variant-numeric: tabular-nums;
}

.folder-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
  gap: 12px;
}

.folder-card {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 10px 12px;
  border-radius: 13px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  text-align: left;
  cursor: pointer;
  transition: transform 0.16s ease, border-color 0.16s ease, background 0.16s ease;
}

.folder-card:hover {
  transform: translateY(-2px);
  border-color: var(--accent);
  background: var(--bg-nav-hover);
}

.folder-thumb {
  position: relative;
  width: 54px;
  height: 54px;
  border-radius: 10px;
  overflow: hidden;
  background: var(--accent-soft);
  color: var(--accent);
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
}

.folder-thumb img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.folder-icon-wrap {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 100%;
  height: 100%;
}

.folder-cnt-pill {
  position: absolute;
  right: 3px;
  bottom: 3px;
  padding: 0 5px;
  height: 16px;
  line-height: 16px;
  border-radius: 999px;
  background: rgba(15, 23, 42, 0.78);
  color: #f8fafc;
  font-size: 10px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.folder-info {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.folder-name {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.folder-sub {
  font-size: 11.5px;
  color: var(--ink-muted);
}

.poster-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(156px, 1fr));
  gap: 18px 16px;
}

.poster-grid.density-compact {
  grid-template-columns: repeat(auto-fill, minmax(134px, 1fr));
  gap: 14px 12px;
}

.poster-grid.density-large {
  grid-template-columns: repeat(auto-fill, minmax(186px, 1fr));
  gap: 22px 18px;
}
</style>
