<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { useEventListener } from '@vueuse/core'
import { NIcon, NTooltip } from 'naive-ui'
import {
  ArrowBackOutline,
  CloseOutline,
  CloudDownloadOutline,
  HeartOutline,
  HomeOutline,
  LockOpenOutline,
  RefreshOutline,
  SearchOutline,
  SettingsOutline,
  TimeOutline,
} from '@vicons/ionicons5'
import type { MediaSource, PlayerRuntimeStatus, ScanProgress } from '../../mygo'
import GlobalScanCapsule from './GlobalScanCapsule.vue'
import SourceSwitcherCapsule from './SourceSwitcherCapsule.vue'
import WinControlsCapsule from './WinControlsCapsule.vue'

export type NavTab = 'home' | 'library' | 'favorites' | 'history' | 'sources' | 'settings'
export type ShelfSubTab = 'all' | 'continue' | 'favorites' | 'genres' | 'collections' | 'folders'

const props = defineProps<{
  immersiveWindow: boolean
  windowsImmersive?: boolean
  isDark: boolean
  activeTab: NavTab
  activeSourceId: string
  inDetail: boolean
  inSettings?: boolean
  shelfTitle?: string
  shelfSubTab?: ShelfSubTab
  canGoBack: boolean
  backLabel?: string
  sources: MediaSource[]
  searchKeyword: string
  searchScope: string
  canSwitchSearchScope?: boolean
  playerStatus: PlayerRuntimeStatus | null
  refreshing?: boolean
  scanTasks?: ScanProgress[]
  privacyUnlocked?: boolean
  downloadActiveCount?: number
  downloadTotalSpeed?: number
  downloadTaskCount?: number
}>()

const emit = defineEmits<{
  'select-tab': [tab: NavTab]
  'select-source': [sourceId: string]
  'update:shelfSubTab': [tab: ShelfSubTab]
  'add-source': []
  'update:searchKeyword': [val: string]
  'submit-search': []
  'toggle-search-scope': []
  'back-detail': []
  refresh: []
  'cancel-scan': [sourceId: string]
  'clear-finished-scans': []
  'lock-privacy': []
  'open-downloads': []
  'sources-updated': []
}>()

const searchOpen = ref(false)
const searchInputRef = ref<HTMLInputElement | null>(null)

const downloadSpeedText = computed(() => {
  const bps = props.downloadTotalSpeed || 0
  if (bps <= 0) return '0 KB/s'
  if (bps >= 100 * 1024 * 1024) return `${Math.round(bps / (1024 * 1024))} MB/s`
  if (bps >= 1024 * 1024) return `${(bps / (1024 * 1024)).toFixed(1)} MB/s`
  return `${Math.max(1, Math.round(bps / 1024))} KB/s`
})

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
  { id: 'folders', label: '文件夹' },
]

const inShelfView = computed(() => !props.inSettings && !props.inDetail && !!props.shelfTitle)

// macOS 沉浸模式下，所有视图统一将播放源/返回按钮并入中间毛玻璃大胶囊，左上角仅留红绿灯
const centerLeadingCapsule = computed(() => props.immersiveWindow)

async function openSearch() {
  searchOpen.value = true
  await nextTick()
  searchInputRef.value?.focus()
}

function closeSearch() {
  emit('update:searchKeyword', '')
  searchOpen.value = false
}

useEventListener(window, 'keydown', (e: KeyboardEvent) => {
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
    e.preventDefault()
    openSearch()
  }
})
</script>

<template>
  <header
    class="top-nav-shell"
    :class="{ 'mac-immersive': immersiveWindow, 'win-immersive': windowsImmersive, 'is-dark': isDark }"
  >
    <!-- 独立底层拖动区域：避免把 app-region: drag 设在毛玻璃胶囊祖先上导致 Windows WebView2 backdrop-filter 失效 -->
    <div class="nav-drag-bg" aria-hidden="true" />

    <!-- 左侧：非 macOS 媒体库态（圆返回钮 + 库名）与返回/播放源胶囊；macOS 沉浸态统一并入中间胶囊，左上角仅留红绿灯 -->
    <div class="nav-left">
      <template v-if="inShelfView && !immersiveWindow">
        <button type="button" class="circle-capsule" aria-label="返回" @click="emit('back-detail')">
          <NIcon :size="15"><ArrowBackOutline /></NIcon>
        </button>
        <span class="shelf-top-title">{{ shelfTitle }}</span>
      </template>

      <template v-else-if="!centerLeadingCapsule">
        <button
          v-if="canGoBack"
          type="button"
          class="glass-capsule back-capsule"
          @click="emit('back-detail')"
        >
          <NIcon :size="15"><ArrowBackOutline /></NIcon>
          <span>{{ backLabel || '返回' }}</span>
        </button>

        <SourceSwitcherCapsule
          v-else
          :is-dark="isDark"
          :active-source-id="activeSourceId"
          :sources="sources"
          @select-source="(id) => emit('select-source', id)"
          @manage-sources="emit('select-tab', 'sources')"
          @add-source="emit('add-source')"
          @sources-updated="emit('sources-updated')"
        />
      </template>
    </div>

    <!-- 中间浮岛胶囊区：macOS 所有视图统一将播放源或返回按钮融合进同一毛玻璃大胶囊 -->
    <div class="nav-center">
      <nav v-if="inShelfView" class="glass-capsule center-capsule" aria-label="媒体库分类">
        <button
          v-if="immersiveWindow"
          type="button"
          class="seg-item seg-back"
          :title="`返回首页（当前：${shelfTitle}）`"
          @click="emit('back-detail')"
        >
          <NIcon :size="15"><ArrowBackOutline /></NIcon>
          <span class="seg-back-title">{{ shelfTitle || '返回' }}</span>
        </button>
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
        <template v-if="centerLeadingCapsule">
          <button
            v-if="canGoBack"
            type="button"
            class="seg-item seg-back"
            @click="emit('back-detail')"
          >
            <NIcon :size="15"><ArrowBackOutline /></NIcon>
            <span>{{ backLabel || '返回' }}</span>
          </button>

          <SourceSwitcherCapsule
            v-else
            embedded
            :is-dark="isDark"
            :active-source-id="activeSourceId"
            :sources="sources"
            @select-source="(id) => emit('select-source', id)"
            @manage-sources="emit('select-tab', 'sources')"
            @add-source="emit('add-source')"
            @sources-updated="emit('sources-updated')"
          />
        </template>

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
    </div>

    <!-- 右侧圆形工具胶囊组：全页面可见刮削进度胶囊 + 搜索/刷新/设置 -->
    <div class="nav-right">
      <GlobalScanCapsule
        :tasks="scanTasks || []"
        :is-dark="isDark"
        @cancel="(id) => emit('cancel-scan', id)"
        @clear-finished="emit('clear-finished-scans')"
      />

      <div v-if="searchOpen || searchKeyword" class="glass-capsule inline-search">
        <NIcon :size="14" class="inline-search-icon"><SearchOutline /></NIcon>
        <input
          ref="searchInputRef"
          :value="searchKeyword"
          type="text"
          class="inline-search-input"
          placeholder="搜索番剧、声优或拼音..."
          @input="emit('update:searchKeyword', ($event.target as HTMLInputElement).value)"
          @keydown.enter="emit('submit-search')"
          @keydown.esc="closeSearch"
        />
        <button
          v-if="canSwitchSearchScope"
          type="button"
          class="inline-search-scope"
          :aria-label="`搜索范围：${searchScope}，点击切换`"
          @click="emit('toggle-search-scope')"
        >{{ searchScope }}</button>
        <span v-else class="inline-search-scope">{{ searchScope }}</span>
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

      <NTooltip placement="bottom">
        <template #trigger>
          <button
            v-if="(downloadActiveCount || 0) > 0"
            type="button"
            class="download-pill-capsule"
            aria-label="打开下载管理"
            @click="emit('open-downloads')"
          >
            <NIcon :size="14" class="dl-pulse-icon"><CloudDownloadOutline /></NIcon>
            <span class="dl-pill-count">{{ downloadActiveCount }}</span>
            <span class="dl-pill-speed">{{ downloadSpeedText }}</span>
          </button>
          <button
            v-else
            type="button"
            class="circle-capsule"
            aria-label="打开下载管理"
            @click="emit('open-downloads')"
          >
            <NIcon :size="15"><CloudDownloadOutline /></NIcon>
          </button>
        </template>
        {{
          (downloadActiveCount || 0) > 0
            ? `正在下载 ${downloadActiveCount} 项任务 · 点击管理`
            : (downloadTaskCount || 0) > 0
              ? `下载管理（共 ${downloadTaskCount} 项记录）`
              : '下载管理'
        }}
      </NTooltip>

      <template v-if="!inShelfView">
        <NTooltip v-if="privacyUnlocked" placement="bottom">
          <template #trigger>
            <button
              type="button"
              class="circle-capsule privacy-unlocked-btn"
              aria-label="重新锁定隐私播放源"
              @click="emit('lock-privacy')"
            >
              <NIcon :size="15"><LockOpenOutline /></NIcon>
            </button>
          </template>
          隐私已解锁 · 点击立即锁定（⌘⇧P / Ctrl+Shift+P）
        </NTooltip>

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
              :class="{ active: inSettings }"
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
}

.nav-drag-bg {
  position: absolute;
  inset: 0;
  z-index: 0;
  pointer-events: auto;
  --app-region: drag;
  -webkit-app-region: drag;
}

/* macOS 原生红绿灯位于 X=18..70，仅对左侧槽位避让，确保中间胶囊组相对整窗严格水平居中 */
.top-nav-shell.mac-immersive .nav-left {
  padding-left: 68px;
}

.nav-left,
.nav-center,
.nav-right {
  position: relative;
  z-index: 1;
  pointer-events: none;
}

.nav-center {
  justify-self: center;
  display: inline-flex;
  align-items: center;
  gap: 10px;
}

.nav-left > *,
.nav-center > *,
.nav-right > * {
  pointer-events: auto;
  --app-region: no-drag;
  -webkit-app-region: no-drag;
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
  background: var(--bg-capsule, rgba(255, 255, 255, 0.56));
  backdrop-filter: blur(22px) saturate(160%);
  -webkit-backdrop-filter: blur(22px) saturate(160%);
  color: #1e293b;
  box-shadow: 0 6px 20px rgba(15, 23, 42, 0.08);
  transition: all 0.2s ease;
}

.top-nav-shell.is-dark .glass-capsule {
  border-color: rgba(255, 255, 255, 0.14);
  background: var(--bg-capsule, rgba(15, 20, 30, 0.44));
  color: #f8fafc;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.2);
}

.back-capsule {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 0 14px;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
}

.back-capsule:hover {
  background: rgba(255, 255, 255, 0.78);
}

.top-nav-shell.is-dark .back-capsule:hover {
  background: rgba(15, 20, 30, 0.66);
  border-color: rgba(255, 255, 255, 0.24);
}

.center-capsule {
  padding: 3px;
  display: inline-flex;
  align-items: center;
  gap: 2px;
}

.seg-back {
  padding: 0 12px 0 10px;
  font-weight: 600;
}

.seg-back-title {
  max-width: 140px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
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
  background: var(--bg-capsule, rgba(255, 255, 255, 0.56));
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
  background: var(--bg-capsule, rgba(15, 20, 30, 0.44));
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

.circle-capsule.privacy-unlocked-btn {
  color: var(--accent, #6366f1);
  border-color: var(--accent-border, rgba(99, 102, 241, 0.45));
  background: var(--accent-soft, rgba(99, 102, 241, 0.14));
}

.top-nav-shell.is-dark .circle-capsule.privacy-unlocked-btn {
  color: var(--accent, #818cf8);
  border-color: var(--accent-border, rgba(129, 140, 248, 0.45));
  background: var(--accent-soft, rgba(129, 140, 248, 0.18));
}

.download-pill-capsule {
  height: 36px;
  padding: 0 12px;
  border-radius: 999px;
  border: 1px solid var(--accent-border, rgba(99, 102, 241, 0.4));
  background: var(--accent-soft, rgba(99, 102, 241, 0.16));
  color: var(--accent, #6366f1);
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  cursor: pointer;
  backdrop-filter: blur(18px) saturate(160%);
  -webkit-backdrop-filter: blur(18px) saturate(160%);
  transition: all 0.18s ease;
}

.top-nav-shell.is-dark .download-pill-capsule {
  color: var(--accent, #a5b4fc);
  background: var(--accent-soft, rgba(99, 102, 241, 0.22));
}

.download-pill-capsule:hover {
  transform: translateY(-0.5px);
  filter: brightness(1.08);
}

.dl-pill-count {
  min-width: 14px;
  text-align: center;
  flex-shrink: 0;
}

.dl-pill-speed {
  width: 60px;
  text-align: right;
  white-space: nowrap;
  flex-shrink: 0;
  opacity: 0.9;
  font-size: 11.5px;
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

.inline-search-scope {
  flex-shrink: 0;
  padding: 2px 6px;
  border: 0;
  border-radius: 6px;
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  font-size: 11px;
  white-space: nowrap;
}

button.inline-search-scope {
  cursor: pointer;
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
