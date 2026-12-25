<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { NIcon, NPopover, NTooltip } from 'naive-ui'
import {
  AddCircleOutline,
  AppsOutline,
  ArrowBackOutline,
  CheckmarkOutline,
  ChevronDownOutline,
  CloseOutline,
  HeartOutline,
  HomeOutline,
  RefreshOutline,
  SearchOutline,
  ServerOutline,
  SettingsOutline,
  TimeOutline,
} from '@vicons/ionicons5'
import type { MediaSource, PlayerRuntimeStatus } from '../mygo'
import WinControlsCapsule from './WinControlsCapsule.vue'

export type NavTab = 'home' | 'library' | 'favorites' | 'history' | 'sources' | 'settings'
export type ShelfSubTab = 'all' | 'continue' | 'favorites' | 'genres' | 'collections'

const props = defineProps<{
  immersiveWindow: boolean
  windowsImmersive?: boolean
  isDark: boolean
  activeTab: NavTab
  activeSourceId: string
  inDetail: boolean
  shelfTitle?: string
  shelfSubTab?: ShelfSubTab
  canGoBack: boolean
  backLabel?: string
  sources: MediaSource[]
  searchKeyword: string
  playerStatus: PlayerRuntimeStatus | null
  refreshing?: boolean
}>()

const emit = defineEmits<{
  'select-tab': [tab: NavTab]
  'select-source': [sourceId: string]
  'update:shelfSubTab': [tab: ShelfSubTab]
  'add-source': []
  'update:searchKeyword': [val: string]
  'back-detail': []
  refresh: []
}>()

const searchOpen = ref(false)
const sourceMenuOpen = ref(false)
const searchInputRef = ref<HTMLInputElement | null>(null)

const centerTabs: { id: NavTab; label: string; icon: any }[] = [
  { id: 'home', label: '首页', icon: HomeOutline },
  { id: 'favorites', label: '收藏', icon: HeartOutline },
  { id: 'history', label: '记录', icon: TimeOutline },
]

const shelfSubTabs: { id: ShelfSubTab; label: string }[] = [
  { id: 'all', label: '全部' },
  { id: 'continue', label: '继续观看' },
  { id: 'favorites', label: '收藏' },
  { id: 'genres', label: '类型' },
  { id: 'collections', label: '合集' },
]

const inShelfView = computed(() => !props.inDetail && !!props.shelfTitle)

const currentSource = computed(() =>
  props.sources.find((s) => s.id === props.activeSourceId) ??
  (props.sources.length === 1 ? props.sources[0] : null),
)

const avatarFailed = ref(false)
const listAvatarFailed = ref<Record<string, boolean>>({})
watch(
  () => currentSource.value?.avatarUrl,
  () => {
    avatarFailed.value = false
  },
)
watch(
  () => props.sources.map((s) => `${s.id}:${s.avatarUrl || ''}`).join('|'),
  () => {
    listAvatarFailed.value = {}
  },
)

function sourceBadgeMeta(type: string) {
  switch (type) {
    case 'emby':
      return { label: 'EM', typeName: 'Emby', color: '#52b54b' }
    case 'jellyfin':
      return { label: 'JF', typeName: 'Jellyfin', color: '#aa5cc3' }
    case 'plex':
      return { label: 'PX', typeName: 'Plex', color: '#e5a00d' }
    case 'anirss':
      return { label: 'AR', typeName: 'ANI-RSS', color: '#6366f1' }
    default:
      return { label: '本', typeName: '本地', color: '#38bdf8' }
  }
}

const currentSourceBadge = computed(() => {
  if (!currentSource.value) return { label: '全', typeName: '全部', color: '#818cf8' }
  return sourceBadgeMeta(currentSource.value.type)
})

function handlePickSource(sourceId: string) {
  sourceMenuOpen.value = false
  emit('select-source', sourceId)
}

function handleManageSources() {
  sourceMenuOpen.value = false
  emit('select-tab', 'sources')
}

function handleAddSource() {
  sourceMenuOpen.value = false
  emit('add-source')
}

async function openSearch() {
  searchOpen.value = true
  await nextTick()
  searchInputRef.value?.focus()
}

function closeSearch() {
  emit('update:searchKeyword', '')
  searchOpen.value = false
}

function handleGlobalKeydown(e: KeyboardEvent) {
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
    e.preventDefault()
    openSearch()
  }
}

onMounted(() => window.addEventListener('keydown', handleGlobalKeydown))
onBeforeUnmount(() => window.removeEventListener('keydown', handleGlobalKeydown))
</script>

<template>
  <header
    class="top-nav-shell"
    :class="{ 'mac-immersive': immersiveWindow, 'win-immersive': windowsImmersive, 'is-dark': isDark }"
  >
    <!-- 左侧：具体媒体库态（圆返回钮 + 库名）/ 详情页返回胶囊 / 播放源下拉胶囊 -->
    <div class="nav-left">
      <template v-if="inShelfView">
        <button type="button" class="circle-capsule" aria-label="返回" @click="emit('back-detail')">
          <NIcon :size="15"><ArrowBackOutline /></NIcon>
        </button>
        <span class="shelf-top-title">{{ shelfTitle }}</span>
      </template>

      <button
        v-else-if="canGoBack"
        type="button"
        class="glass-capsule back-capsule"
        @click="emit('back-detail')"
      >
        <NIcon :size="15"><ArrowBackOutline /></NIcon>
        <span>{{ backLabel || '返回' }}</span>
      </button>

      <NPopover
        v-else
        v-model:show="sourceMenuOpen"
        raw
        trigger="click"
        placement="bottom-start"
        :show-arrow="false"
        :offset="8"
      >
        <template #trigger>
          <button type="button" class="glass-capsule source-capsule" :class="{ open: sourceMenuOpen }">
            <img
              v-if="currentSource?.avatarUrl && !avatarFailed"
              :src="currentSource.avatarUrl"
              :alt="currentSource.name"
              class="src-avatar"
              @error="avatarFailed = true"
            />
            <span
              v-else
              class="src-dot-badge"
              :style="{ '--badge-color': currentSourceBadge.color }"
            >
              {{ currentSourceBadge.label }}
            </span>
            <span class="src-label">
              {{ currentSource ? currentSource.name : 'AniKino' }}
            </span>
            <NIcon :size="13" class="src-arrow" :class="{ rotated: sourceMenuOpen }">
              <ChevronDownOutline />
            </NIcon>
          </button>
        </template>

        <div class="source-popover" :class="isDark ? 'is-dark' : 'is-light'">
          <div class="pop-section-label">播放源</div>

          <button
            type="button"
            class="pop-source-item"
            :class="{ active: !activeSourceId }"
            @click="handlePickSource('')"
          >
            <span class="pop-icon-box all">
              <NIcon :size="14"><AppsOutline /></NIcon>
            </span>
            <div class="pop-item-info">
              <span class="pop-item-name">全部播放源</span>
              <span class="pop-item-sub">聚合全部已连接媒体</span>
            </div>
            <NIcon v-if="!activeSourceId" class="pop-check" :size="15"><CheckmarkOutline /></NIcon>
          </button>

          <button
            v-for="src in sources"
            :key="src.id"
            type="button"
            class="pop-source-item"
            :class="{ active: activeSourceId === src.id }"
            @click="handlePickSource(src.id)"
          >
            <img
              v-if="src.avatarUrl && !listAvatarFailed[src.id]"
              :src="src.avatarUrl"
              :alt="src.name"
              class="pop-avatar"
              @error="listAvatarFailed[src.id] = true"
            />
            <span
              v-else
              class="pop-icon-box"
              :style="{ '--badge-color': sourceBadgeMeta(src.type).color }"
            >
              {{ sourceBadgeMeta(src.type).label }}
            </span>
            <div class="pop-item-info">
              <span class="pop-item-name">{{ src.name }}</span>
              <span class="pop-item-sub">
                {{ sourceBadgeMeta(src.type).typeName }} · {{ src.itemCount }} 部
              </span>
            </div>
            <NIcon v-if="activeSourceId === src.id" class="pop-check" :size="15">
              <CheckmarkOutline />
            </NIcon>
          </button>

          <div class="pop-divider" />

          <button type="button" class="pop-action-item" @click="handleManageSources">
            <NIcon :size="15"><ServerOutline /></NIcon>
            <span>管理播放源</span>
          </button>
          <button type="button" class="pop-action-item" @click="handleAddSource">
            <NIcon :size="15"><AddCircleOutline /></NIcon>
            <span>添加播放源</span>
          </button>
        </div>
      </NPopover>
    </div>

    <!-- 中间分段浮岛胶囊：媒体库子视角 / 全局主导航 -->
    <nav v-if="inShelfView" class="glass-capsule center-capsule" aria-label="媒体库分类">
      <button
        v-for="st in shelfSubTabs"
        :key="st.id"
        type="button"
        class="seg-item text-only"
        :class="{ active: (shelfSubTab || 'all') === st.id }"
        @click="emit('update:shelfSubTab', st.id)"
      >
        <span>{{ st.label }}</span>
      </button>
    </nav>

    <nav v-else class="glass-capsule center-capsule" aria-label="主导航">
      <button
        v-for="tab in centerTabs"
        :key="tab.id"
        type="button"
        class="seg-item"
        :class="{ active: !canGoBack && activeTab === tab.id }"
        @click="emit('select-tab', tab.id)"
      >
        <NIcon :size="15"><component :is="tab.icon" /></NIcon>
        <span>{{ tab.label }}</span>
      </button>
    </nav>

    <!-- 右侧圆形工具胶囊组：媒体库态仅留搜索，全局态保留搜索/刷新/设置 -->
    <div class="nav-right">
      <div v-if="searchOpen || searchKeyword" class="glass-capsule inline-search">
        <NIcon :size="14" class="inline-search-icon"><SearchOutline /></NIcon>
        <input
          ref="searchInputRef"
          :value="searchKeyword"
          type="text"
          class="inline-search-input"
          placeholder="搜索番剧、声优或拼音..."
          @input="emit('update:searchKeyword', ($event.target as HTMLInputElement).value)"
          @keydown.esc="closeSearch"
        />
        <button type="button" class="inline-clear" title="关闭搜索" @click="closeSearch">
          <NIcon :size="13"><CloseOutline /></NIcon>
        </button>
      </div>

      <NTooltip v-else placement="bottom">
        <template #trigger>
          <button type="button" class="circle-capsule" aria-label="搜索" @click="openSearch">
            <NIcon :size="15"><SearchOutline /></NIcon>
          </button>
        </template>
        搜索（⌘K）
      </NTooltip>

      <template v-if="!inShelfView">
        <NTooltip placement="bottom">
          <template #trigger>
            <button
              type="button"
              class="circle-capsule"
              :class="{ loading: refreshing }"
              :disabled="refreshing"
              aria-label="刷新"
              @click="emit('refresh')"
            >
              <NIcon :size="15" :class="{ 'spin-icon': refreshing }"><RefreshOutline /></NIcon>
            </button>
          </template>
          {{ refreshing ? '正在刷新...' : '刷新媒体库' }}
        </NTooltip>

        <NTooltip placement="bottom">
          <template #trigger>
            <button
              type="button"
              class="circle-capsule"
              :class="{ active: !canGoBack && activeTab === 'settings' }"
              aria-label="设置"
              @click="emit('select-tab', 'settings')"
            >
              <NIcon :size="15"><SettingsOutline /></NIcon>
            </button>
          </template>
          设置（{{ playerStatus?.libmpvReady ? 'libmpv 已就绪' : '配置 libmpv' }}）
        </NTooltip>
      </template>

      <WinControlsCapsule v-if="windowsImmersive" :dark="isDark" />
    </div>
  </header>
</template>

<style scoped>
.top-nav-shell {
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  z-index: 60;
  height: 56px;
  padding: 12px 22px 0;
  display: grid;
  grid-template-columns: 1fr auto 1fr;
  align-items: center;
  gap: 12px;
  pointer-events: none;
  --app-region: drag;
}

/* macOS 原生红绿灯位于 X=18..70，左侧胶囊从 88px 处自然排布 */
.top-nav-shell.mac-immersive {
  padding-left: 90px;
}

.nav-left,
.center-capsule,
.nav-right {
  pointer-events: auto;
  --app-region: no-drag;
}

.nav-left {
  justify-self: start;
  display: flex;
  align-items: center;
  gap: 10px;
}

.shelf-top-title {
  font-size: 14.5px;
  font-weight: 600;
  color: var(--ink-primary);
  letter-spacing: -0.01em;
}

.seg-item.text-only {
  padding: 0 15px;
  font-size: 12.5px;
}

.nav-right {
  justify-self: end;
  display: flex;
  align-items: center;
  gap: 8px;
}

/* 浅色模式：通透亮白毛玻璃胶囊 + 深色文字（与参考图一致） */
.glass-capsule {
  height: 36px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.62);
  background: rgba(255, 255, 255, 0.56);
  backdrop-filter: blur(22px) saturate(160%);
  -webkit-backdrop-filter: blur(22px) saturate(160%);
  color: #1e293b;
  box-shadow: 0 6px 20px rgba(15, 23, 42, 0.08);
  transition: all 0.2s ease;
}

.top-nav-shell.is-dark .glass-capsule {
  border-color: rgba(255, 255, 255, 0.14);
  background: rgba(15, 20, 30, 0.44);
  color: #f8fafc;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.2);
}

.source-capsule,
.back-capsule {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 0 13px 0 8px;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
}

.back-capsule {
  padding: 0 14px;
}

.source-capsule:hover,
.back-capsule:hover {
  background: rgba(255, 255, 255, 0.78);
}

.top-nav-shell.is-dark .source-capsule:hover,
.top-nav-shell.is-dark .back-capsule:hover {
  background: rgba(15, 20, 30, 0.66);
  border-color: rgba(255, 255, 255, 0.24);
}

.src-avatar {
  width: 22px;
  height: 22px;
  border-radius: 999px;
  object-fit: cover;
  flex-shrink: 0;
  border: 1px solid rgba(255, 255, 255, 0.35);
}

.src-dot-badge {
  width: 22px;
  height: 22px;
  border-radius: 999px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 10px;
  font-weight: 800;
  color: #fff;
  background: var(--badge-color);
}

.src-label {
  max-width: 140px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.src-arrow {
  opacity: 0.72;
  transition: transform 0.2s ease;
}

.src-arrow.rotated {
  transform: rotate(180deg);
}

/* 自定义毛玻璃播放源下拉面板（深浅模式自适应） */
.source-popover {
  width: 236px;
  padding: 8px;
  border-radius: 16px;
  backdrop-filter: blur(28px) saturate(165%);
  -webkit-backdrop-filter: blur(28px) saturate(165%);
  display: flex;
  flex-direction: column;
  gap: 2px;
  user-select: none;
}

.source-popover.is-dark {
  background: rgba(18, 23, 34, 0.78);
  border: 1px solid rgba(255, 255, 255, 0.12);
  box-shadow: 0 18px 42px rgba(0, 0, 0, 0.45);
  color: #f1f5f9;
}

.source-popover.is-light {
  background: rgba(255, 255, 255, 0.84);
  border: 1px solid rgba(15, 23, 42, 0.08);
  box-shadow: 0 16px 38px rgba(15, 23, 42, 0.12);
  color: #1e293b;
}

.pop-section-label {
  padding: 4px 10px 6px;
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.05em;
  opacity: 0.55;
}

.pop-source-item,
.pop-action-item {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 10px;
  border-radius: 10px;
  border: none;
  background: transparent;
  color: inherit;
  text-align: left;
  cursor: pointer;
  transition: background 0.15s ease;
}

.source-popover.is-dark .pop-source-item:hover,
.source-popover.is-dark .pop-action-item:hover {
  background: rgba(255, 255, 255, 0.08);
}

.source-popover.is-light .pop-source-item:hover,
.source-popover.is-light .pop-action-item:hover {
  background: rgba(15, 23, 42, 0.055);
}

.pop-source-item.active {
  background: var(--accent-soft);
}

.pop-avatar {
  width: 28px;
  height: 28px;
  border-radius: 999px;
  object-fit: cover;
  flex-shrink: 0;
}

.pop-icon-box {
  width: 28px;
  height: 28px;
  border-radius: 999px;
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 11px;
  font-weight: 700;
  color: #fff;
  background: var(--badge-color, #6366f1);
}

.pop-icon-box.all {
  background: var(--accent-soft);
  color: var(--accent);
}

.pop-item-info {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  line-height: 1.2;
}

.pop-item-name {
  font-size: 13px;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.pop-item-sub {
  margin-top: 2px;
  font-size: 11px;
  opacity: 0.6;
}

.pop-check {
  color: var(--accent);
  flex-shrink: 0;
}

.pop-divider {
  height: 1px;
  margin: 5px 8px;
  background: currentColor;
  opacity: 0.08;
}

.pop-action-item {
  padding: 7px 10px;
  font-size: 12.5px;
  font-weight: 500;
  opacity: 0.86;
}

.pop-action-item:hover {
  opacity: 1;
}

.center-capsule {
  padding: 3px;
  display: inline-flex;
  align-items: center;
  gap: 2px;
}

.seg-item {
  height: 28px;
  padding: 0 14px;
  border-radius: 999px;
  border: none;
  background: transparent;
  color: rgba(30, 41, 59, 0.76);
  font-size: 13px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  cursor: pointer;
  transition: all 0.18s ease;
}

.seg-item:hover {
  color: #0f172a;
  background: rgba(15, 23, 42, 0.06);
}

.seg-item.active {
  color: #0f172a;
  font-weight: 600;
  background: rgba(255, 255, 255, 0.85);
  box-shadow: 0 2px 8px rgba(15, 23, 42, 0.08);
}

.top-nav-shell.is-dark .seg-item {
  color: rgba(241, 245, 249, 0.78);
}

.top-nav-shell.is-dark .seg-item:hover {
  color: #ffffff;
  background: rgba(255, 255, 255, 0.08);
}

.top-nav-shell.is-dark .seg-item.active {
  color: #ffffff;
  background: rgba(255, 255, 255, 0.2);
  box-shadow: none;
}

.circle-capsule {
  position: relative;
  width: 36px;
  height: 36px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.62);
  background: rgba(255, 255, 255, 0.56);
  backdrop-filter: blur(22px) saturate(160%);
  -webkit-backdrop-filter: blur(22px) saturate(160%);
  color: #1e293b;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  box-shadow: 0 6px 20px rgba(15, 23, 42, 0.08);
  transition: all 0.18s ease;
}

.circle-capsule:hover,
.circle-capsule.active,
.circle-capsule.loading {
  color: #0f172a;
  background: rgba(255, 255, 255, 0.82);
  border-color: var(--accent-border);
}

.top-nav-shell.is-dark .circle-capsule {
  border-color: rgba(255, 255, 255, 0.14);
  background: rgba(15, 20, 30, 0.44);
  color: rgba(248, 250, 252, 0.9);
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.2);
}

.top-nav-shell.is-dark .circle-capsule:hover,
.top-nav-shell.is-dark .circle-capsule.active,
.top-nav-shell.is-dark .circle-capsule.loading {
  color: #ffffff;
  background: rgba(15, 20, 30, 0.68);
  border-color: rgba(255, 255, 255, 0.28);
}

.spin-icon {
  animation: nav-spin 0.85s linear infinite;
}

@keyframes nav-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

.inline-search {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  width: min(240px, 30vw);
  padding: 0 10px 0 12px;
  border-color: var(--accent-border);
}

.inline-search-icon {
  opacity: 0.72;
  flex-shrink: 0;
}

.inline-search-input {
  flex: 1;
  min-width: 0;
  height: 100%;
  border: none;
  outline: none;
  background: transparent;
  color: inherit;
  font-size: 12.5px;
  font-family: inherit;
}

.inline-search-input::placeholder {
  color: inherit;
  opacity: 0.6;
}

.inline-clear {
  width: 18px;
  height: 18px;
  border-radius: 999px;
  border: none;
  background: rgba(148, 163, 184, 0.25);
  color: inherit;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}
</style>
