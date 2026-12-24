<script setup lang="ts">
import { computed } from 'vue'
import { NIcon, NTooltip } from 'naive-ui'
import {
  AddOutline,
  ContrastOutline,
  FilmOutline,
  FolderOpenOutline,
  HeartOutline,
  HomeOutline,
  MoonOutline,
  PlayCircleOutline,
  RefreshOutline,
  ServerOutline,
  SettingsOutline,
  SparklesOutline,
  SunnyOutline,
  TimeOutline,
} from '@vicons/ionicons5'
import type { MediaSource, PlayerRuntimeStatus } from '../mygo'
import type { ThemeMode } from '../composables/useTheme'

export type NavTab = 'home' | 'library' | 'favorites' | 'history' | 'sources' | 'settings'

const props = defineProps<{
  collapsed: boolean
  activeTab: NavTab
  activeSourceId: string
  sources: MediaSource[]
  themeMode: ThemeMode
  playerStatus: PlayerRuntimeStatus | null
}>()

const emit = defineEmits<{
  'update:collapsed': [value: boolean]
  'select-tab': [tab: NavTab]
  'select-source': [sourceId: string]
  'add-source': []
  'scan-source': [sourceId: string]
  'cycle-theme': []
}>()

const navItems: { id: NavTab; label: string; icon: any }[] = [
  { id: 'home', label: '首页', icon: HomeOutline },
  { id: 'library', label: '媒体库', icon: FilmOutline },
  { id: 'favorites', label: '收藏', icon: HeartOutline },
  { id: 'history', label: '观看记录', icon: TimeOutline },
  { id: 'sources', label: '播放源', icon: ServerOutline },
]

const themeMeta = computed(() => {
  if (props.themeMode === 'dark') return { label: '深色主题', icon: MoonOutline }
  if (props.themeMode === 'light') return { label: '浅色主题', icon: SunnyOutline }
  return { label: '跟随系统', icon: ContrastOutline }
})

function sourceBadge(type: string): { label: string; color: string } {
  switch (type) {
    case 'emby':
      return { label: 'EM', color: '#52b54b' }
    case 'jellyfin':
      return { label: 'JF', color: '#aa5cc3' }
    case 'plex':
      return { label: 'PX', color: '#e5a00d' }
    default:
      return { label: '本', color: '#38bdf8' }
  }
}
</script>

<template>
  <aside class="kino-sidebar" :class="{ collapsed }">
    <!-- macOS 原生红绿灯安全区（仅在沉浸式窗口下有高度） -->
    <div class="sidebar-traffic-safe" />

    <!-- 顶部品牌（点击 Logo 展开/收起侧栏） -->
    <div class="sidebar-brand">
      <div
        class="brand-mark"
        :title="collapsed ? '点击展开侧栏' : '点击收起侧栏'"
        @click="emit('update:collapsed', !collapsed)"
      >
        <span class="brand-glyph">
          <NIcon :size="18"><SparklesOutline /></NIcon>
        </span>
        <div v-if="!collapsed" class="brand-text">
          <span class="brand-title">AniKino</span>
          <span class="brand-sub">CINEMA</span>
        </div>
      </div>
    </div>

    <!-- 主导航区 -->
    <nav class="nav-group" aria-label="主导航">
      <NTooltip
        v-for="item in navItems"
        :key="item.id"
        placement="right"
        :disabled="!collapsed"
      >
        <template #trigger>
          <button
            type="button"
            class="nav-pill"
            :class="{ active: activeTab === item.id && !activeSourceId }"
            @click="emit('select-tab', item.id)"
          >
            <span class="nav-indicator" />
            <NIcon class="nav-icon" :size="18"><component :is="item.icon" /></NIcon>
            <span v-if="!collapsed" class="nav-label">{{ item.label }}</span>
          </button>
        </template>
        {{ item.label }}
      </NTooltip>
    </nav>

    <!-- 播放源分组区（替代原「服务器」） -->
    <div class="sources-section">
      <div class="section-header">
        <span v-if="!collapsed" class="section-title">播放源</span>
        <button
          type="button"
          class="section-add-btn"
          title="添加播放源"
          @click="emit('add-source')"
        >
          <NIcon :size="15"><AddOutline /></NIcon>
        </button>
      </div>

      <div class="source-list">
        <div v-if="sources.length === 0 && !collapsed" class="source-empty" @click="emit('add-source')">
          <NIcon :size="16"><FolderOpenOutline /></NIcon>
          <span>点击添加本地或远端播放源</span>
        </div>

        <NTooltip
          v-for="src in sources"
          :key="src.id"
          placement="right"
          :disabled="!collapsed"
        >
          <template #trigger>
            <div
              class="source-row"
              :class="{ active: activeSourceId === src.id }"
              @click="emit('select-source', src.id)"
            >
              <span class="nav-indicator" />
              <span
                class="source-badge"
                :style="{ '--badge-color': sourceBadge(src.type).color }"
              >
                {{ sourceBadge(src.type).label }}
              </span>

              <template v-if="!collapsed">
                <div class="source-meta">
                  <span class="source-name">{{ src.name }}</span>
                  <span class="source-count">{{ src.itemCount }} 部</span>
                </div>

                <button
                  v-if="src.type === 'local'"
                  type="button"
                  class="source-scan-btn"
                  :class="{ spinning: src.scanning }"
                  title="扫描本地目录"
                  @click.stop="emit('scan-source', src.id)"
                >
                  <NIcon :size="14"><RefreshOutline /></NIcon>
                </button>
                <span class="status-dot" :class="{ online: src.online }" />
              </template>
            </div>
          </template>
          {{ src.name }}（{{ src.itemCount }} 部）
        </NTooltip>
      </div>
    </div>

    <!-- 底部固定区：内核状态 + 主题切换 + 设置 -->
    <div class="sidebar-footer">
      <NTooltip placement="right" :disabled="!collapsed">
        <template #trigger>
          <button
            type="button"
            class="nav-pill compact"
            :class="{ active: activeTab === 'settings' }"
            @click="emit('select-tab', 'settings')"
          >
            <span class="nav-indicator" />
            <NIcon class="nav-icon" :size="17"><SettingsOutline /></NIcon>
            <span v-if="!collapsed" class="nav-label">设置</span>
            <span
              v-if="!collapsed"
              class="mpv-chip"
              :class="{ ready: playerStatus?.libmpvReady }"
              :title="playerStatus?.libmpvReady ? 'libmpv 内核已就绪' : '尚未检测到 libmpv'"
            >
              <NIcon :size="12"><PlayCircleOutline /></NIcon>
              {{ playerStatus?.libmpvReady ? 'mpv' : '未就绪' }}
            </span>
          </button>
        </template>
        设置
      </NTooltip>

      <NTooltip placement="right" :disabled="!collapsed">
        <template #trigger>
          <button
            type="button"
            class="nav-pill compact"
            :title="themeMeta.label"
            @click="emit('cycle-theme')"
          >
            <NIcon class="nav-icon" :size="17"><component :is="themeMeta.icon" /></NIcon>
            <span v-if="!collapsed" class="nav-label">{{ themeMeta.label }}</span>
          </button>
        </template>
        {{ themeMeta.label }}
      </NTooltip>
    </div>
  </aside>
</template>

<style scoped>
.kino-sidebar {
  position: absolute;
  top: 0;
  left: 0;
  bottom: 0;
  z-index: 40;
  width: var(--sidebar-width);
  min-width: var(--sidebar-width);
  height: 100%;
  display: flex;
  flex-direction: column;
  padding: 12px 12px 14px;
  background: transparent;
  border-right: none;
  transition: width 0.24s cubic-bezier(0.22, 1, 0.36, 1), min-width 0.24s cubic-bezier(0.22, 1, 0.36, 1);
  user-select: none;
}

/* 用伪元素承载莫奈主色染色的羽化毛玻璃，彻底消除侧栏右边缘的垂直切线 */
.kino-sidebar::before {
  content: '';
  position: absolute;
  top: 0;
  left: 0;
  bottom: 0;
  width: calc(100% + 34px);
  z-index: -1;
  pointer-events: none;
  background: linear-gradient(
    90deg,
    color-mix(in srgb, rgba(var(--monet-rgb), 0.28) 42%, color-mix(in srgb, var(--bg-canvas) 54%, transparent)) 0%,
    color-mix(in srgb, rgba(var(--monet-rgb), 0.18) 38%, color-mix(in srgb, var(--bg-canvas) 28%, transparent)) 64%,
    transparent 100%
  );
  backdrop-filter: blur(18px) saturate(145%);
  -webkit-backdrop-filter: blur(18px) saturate(145%);
  -webkit-mask-image: linear-gradient(90deg, #000 0%, #000 66%, transparent 100%);
  mask-image: linear-gradient(90deg, #000 0%, #000 66%, transparent 100%);
  transition: background 0.65s ease;
}

.kino-sidebar.collapsed {
  width: var(--sidebar-collapsed-width);
  min-width: var(--sidebar-collapsed-width);
  padding: 12px 10px 14px;
}

.sidebar-traffic-safe {
  height: var(--desktop-titlebar-height);
  flex-shrink: 0;
  --app-region: drag;
}

.sidebar-brand {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 4px 4px 14px;
}

.collapsed .sidebar-brand {
  justify-content: center;
  padding: 4px 0 14px;
}

.brand-mark {
  display: flex;
  align-items: center;
  gap: 10px;
  cursor: pointer;
}

.brand-glyph {
  width: 34px;
  height: 34px;
  border-radius: 10px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: #fff;
  background: linear-gradient(135deg, #6366f1 0%, #38bdf8 100%);
  box-shadow: 0 6px 16px rgba(99, 102, 241, 0.28);
  transition: transform 0.18s ease;
}

.brand-mark:hover .brand-glyph {
  transform: scale(1.04);
}

.brand-text {
  display: flex;
  flex-direction: column;
  line-height: 1.05;
}

.brand-title {
  font-size: 16px;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: var(--ink-primary);
}

.brand-sub {
  font-size: 9.5px;
  letter-spacing: 0.22em;
  color: var(--ink-muted);
  margin-top: 2px;
}

.collapse-btn {
  width: 28px;
  height: 28px;
  border-radius: 8px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: all 0.18s ease;
}

.collapse-btn:hover {
  color: var(--ink-primary);
  background: var(--bg-nav-hover);
  border-color: var(--border-subtle);
}

.nav-group {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.nav-pill,
.source-row {
  position: relative;
  width: 100%;
  display: flex;
  align-items: center;
  gap: 11px;
  padding: 9px 12px;
  border-radius: 11px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 13.5px;
  font-weight: 500;
  cursor: pointer;
  text-align: left;
  transition: all 0.18s ease;
}

.nav-pill.compact {
  padding: 8px 12px;
  font-size: 13px;
}

.collapsed .nav-pill,
.collapsed .source-row {
  justify-content: center;
  padding: 9px 0;
}

.nav-pill:hover,
.source-row:hover {
  color: var(--ink-primary);
  background: var(--bg-nav-hover);
}

.nav-pill.active,
.source-row.active {
  color: var(--ink-primary);
  background: rgba(var(--monet-rgb), 0.14);
  border-color: transparent;
  box-shadow: none;
}

.nav-indicator {
  position: absolute;
  left: 0;
  top: 50%;
  transform: translateY(-50%) scaleY(0);
  width: 3px;
  height: 16px;
  border-radius: 0 3px 3px 0;
  background: linear-gradient(180deg, rgb(var(--monet-rgb)), rgba(var(--monet-rgb), 0.65));
  transition: transform 0.2s cubic-bezier(0.22, 1, 0.36, 1), background 0.5s ease;
}

.nav-pill.active .nav-indicator,
.source-row.active .nav-indicator {
  transform: translateY(-50%) scaleY(1);
}

.nav-icon {
  flex-shrink: 0;
  opacity: 0.88;
}

.nav-label {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sources-section {
  margin-top: 18px;
  padding-top: 14px;
  border-top: 1px solid var(--border-subtle);
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.section-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 8px 8px;
}

.collapsed .section-header {
  justify-content: center;
  padding: 0 0 8px;
}

.section-title {
  font-size: 11.5px;
  font-weight: 600;
  letter-spacing: 0.06em;
  color: var(--ink-muted);
}

.section-add-btn {
  width: 24px;
  height: 24px;
  border-radius: 7px;
  border: 1px solid var(--border-subtle);
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: all 0.18s ease;
}

.section-add-btn:hover {
  color: var(--ink-primary);
  background: var(--bg-nav-hover);
  border-color: var(--border-strong);
}

.source-list {
  flex: 1;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.source-empty {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 12px;
  border-radius: 10px;
  border: 1px dashed var(--border-strong);
  color: var(--ink-muted);
  font-size: 12px;
  cursor: pointer;
  transition: all 0.18s ease;
}

.source-empty:hover {
  color: var(--ink-primary);
  border-color: var(--accent-border);
  background: var(--bg-nav-hover);
}

.source-badge {
  width: 24px;
  height: 24px;
  border-radius: 7px;
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 11px;
  font-weight: 700;
  color: var(--badge-color);
  background: color-mix(in srgb, var(--badge-color) 16%, transparent);
  border: 1px solid color-mix(in srgb, var(--badge-color) 32%, transparent);
}

.source-meta {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  line-height: 1.2;
}

.source-name {
  font-size: 13px;
  font-weight: 500;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.source-count {
  font-size: 11px;
  color: var(--ink-muted);
  margin-top: 2px;
}

.source-scan-btn {
  width: 24px;
  height: 24px;
  border-radius: 6px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  opacity: 0;
  transition: all 0.18s ease;
}

.source-row:hover .source-scan-btn,
.source-scan-btn.spinning {
  opacity: 1;
}

.source-scan-btn:hover {
  color: var(--ink-primary);
  background: var(--bg-nav-hover);
}

.source-scan-btn.spinning {
  animation: spin 1s linear infinite;
  color: var(--accent);
}

.status-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: var(--status-offline);
  flex-shrink: 0;
}

.status-dot.online {
  background: var(--status-online);
  box-shadow: 0 0 8px color-mix(in srgb, var(--status-online) 60%, transparent);
}

.sidebar-footer {
  margin-top: 10px;
  padding-top: 10px;
  border-top: 1px solid var(--border-subtle);
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.mpv-chip {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 10.5px;
  font-weight: 600;
  color: var(--ink-muted);
  background: var(--bg-nav-hover);
}

.mpv-chip.ready {
  color: var(--status-online);
  background: color-mix(in srgb, var(--status-online) 14%, transparent);
}

@keyframes spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}
</style>
