<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { NIcon, useMessage } from 'naive-ui'
import AppPopover from '../common/AppPopover.vue'
import {
  AddCircleOutline,
  AppsOutline,
  CheckmarkOutline,
  ChevronDownOutline,
  ServerOutline,
} from '@vicons/ionicons5'
import { App, type MediaSource, type SourceLine } from '../../mygo'
import SourceTypeIcon from '../common/SourceTypeIcon.vue'

const props = defineProps<{
  isDark: boolean
  activeSourceId: string
  sources: MediaSource[]
  embedded?: boolean
}>()

const emit = defineEmits<{
  'select-source': [sourceId: string]
  'manage-sources': []
  'add-source': []
  'sources-updated': []
}>()

const message = useMessage()
const switchingLineKey = ref('')
// 本地乐观映射：切线成功瞬间立即高亮新线路，避免等待父组件 refreshSources 返回时出现视觉延迟
const optimisticActiveLineMap = ref<Record<string, string>>({})

watch(
  () => props.sources,
  () => {
    optimisticActiveLineMap.value = {}
  },
)

function effectiveActiveLineId(src: MediaSource): string {
  return optimisticActiveLineMap.value[src.id] || src.activeLineId || ''
}

// 多线路源在副标题展示当前线路名，一眼看出跑在哪条线路
function activeLineLabel(src: MediaSource): string {
  if (!src.lines || src.lines.length < 2) return ''
  const id = effectiveActiveLineId(src)
  return src.lines.find((l) => l.id === id)?.name || ''
}

async function handleSwitchLine(src: MediaSource, line: SourceLine) {
  if (switchingLineKey.value || effectiveActiveLineId(src) === line.id) return
  switchingLineKey.value = `${src.id}:${line.id}`
  optimisticActiveLineMap.value = { ...optimisticActiveLineMap.value, [src.id]: line.id }
  try {
    await App.switchSourceLine(src.id, line.id)
    message.success(`「${src.name}」已切换至线路「${line.name}」`)
    emit('sources-updated')
  } catch (err: any) {
    const next = { ...optimisticActiveLineMap.value }
    delete next[src.id]
    optimisticActiveLineMap.value = next
    message.error(err?.message || '切换线路失败')
  } finally {
    switchingLineKey.value = ''
  }
}

const sourceMenuOpen = ref(false)
const avatarFailed = ref(false)
const listAvatarFailed = ref<Record<string, boolean>>({})

const currentSource = computed(
  () =>
    props.sources.find((s) => s.id === props.activeSourceId) ??
    (props.sources.length === 1 ? props.sources[0] : null),
)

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
    case 'webdav':
      return { label: 'WD', typeName: 'WebDAV', color: '#0ea5e9' }
    case 'openlist':
      return { label: 'OL', typeName: 'OpenList', color: '#06b6d4' }
    case 'smb':
      return { label: 'SM', typeName: 'SMB', color: '#14b8a6' }
    case 'nfs':
      return { label: 'NF', typeName: 'NFS', color: '#f97316' }
    default:
      return { label: '本', typeName: '本地', color: '#38bdf8' }
  }
}

function handlePickSource(sourceId: string) {
  sourceMenuOpen.value = false
  emit('select-source', sourceId)
}

function handleManageSources() {
  sourceMenuOpen.value = false
  emit('manage-sources')
}

function handleAddSource() {
  sourceMenuOpen.value = false
  emit('add-source')
}
</script>

<template>
  <AppPopover
    v-model:show="sourceMenuOpen"
    raw
    trigger="click"
    placement="bottom-start"
    :show-arrow="false"
    :offset="8"
    :style="{ padding: 0, background: 'transparent', boxShadow: 'none' }"
  >
    <template #trigger>
      <button
        type="button"
        class="source-capsule"
        :class="{ open: sourceMenuOpen, 'is-dark': isDark, embedded }"
      >
        <img
          v-if="currentSource?.avatarUrl && !avatarFailed"
          :src="currentSource.avatarUrl"
          :alt="currentSource.name"
          class="src-avatar"
          @error="avatarFailed = true"
        />
        <SourceTypeIcon
          v-else
          :type="currentSource ? currentSource.type : 'all'"
          :size="22"
          :radius="7"
        />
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

      <div
        v-for="src in sources"
        :key="src.id"
        class="pop-source-group"
        :class="{
          active: activeSourceId === src.id,
          'has-lines': Boolean(src.lines && src.lines.length > 1),
        }"
      >
        <button
          type="button"
          class="pop-source-item"
          :class="{ active: activeSourceId === src.id && !(src.lines && src.lines.length > 1) }"
          @click="handlePickSource(src.id)"
        >
          <img
            v-if="src.avatarUrl && !listAvatarFailed[src.id]"
            :src="src.avatarUrl"
            :alt="src.name"
            class="pop-avatar"
            @error="listAvatarFailed[src.id] = true"
          />
          <SourceTypeIcon v-else :type="src.type" :size="30" :radius="9" />
          <div class="pop-item-info">
            <span class="pop-item-name">{{ src.name }}</span>
            <span class="pop-item-sub">
              {{ sourceBadgeMeta(src.type).typeName }}<template v-if="activeLineLabel(src)"> · {{ activeLineLabel(src) }}</template> · {{ src.itemCount }} 部
            </span>
          </div>
          <NIcon v-if="activeSourceId === src.id" class="pop-check" :size="15">
            <CheckmarkOutline />
          </NIcon>
        </button>

        <!-- 配置了多线路时收在同一圆角卡片内，归属感清晰不割裂 -->
        <div v-if="src.lines && src.lines.length > 1" class="pop-line-bar">
          <button
            v-for="line in src.lines"
            :key="line.id"
            type="button"
            class="pop-line-chip"
            :class="{
              active: effectiveActiveLineId(src) === line.id,
              'is-switching': switchingLineKey === `${src.id}:${line.id}`,
            }"
            :disabled="Boolean(switchingLineKey)"
            :title="line.url"
            @click.stop="handleSwitchLine(src, line)"
          >
            <span class="pop-line-dot" />
            <span class="pop-line-label">{{ line.name }}</span>
          </button>
        </div>
      </div>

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
  </AppPopover>
</template>

<style scoped>
.source-capsule {
  height: 36px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.62);
  background: var(--bg-capsule, rgba(255, 255, 255, 0.56));
  backdrop-filter: blur(22px) saturate(160%);
  -webkit-backdrop-filter: blur(22px) saturate(160%);
  color: #1e293b;
  box-shadow: 0 6px 20px rgba(15, 23, 42, 0.08);
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 0 13px 0 7px;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  pointer-events: auto;
  --app-region: no-drag;
  transition: all 0.2s ease;
}

.source-capsule:hover {
  background: rgba(255, 255, 255, 0.78);
}

.source-capsule.is-dark {
  border-color: rgba(255, 255, 255, 0.14);
  background: var(--bg-capsule, rgba(15, 20, 30, 0.44));
  color: #f8fafc;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.2);
}

.source-capsule.is-dark:hover {
  background: rgba(15, 20, 30, 0.66);
  border-color: rgba(255, 255, 255, 0.24);
}

/* 融合嵌入中间导航大胶囊时的无边框分段样式 */
.source-capsule.embedded {
  height: 28px;
  padding: 0 10px 0 4px;
  gap: 6px;
  border: none;
  background: transparent;
  backdrop-filter: none;
  -webkit-backdrop-filter: none;
  box-shadow: none;
  color: rgba(30, 41, 59, 0.88);
}

.source-capsule.embedded:hover,
.source-capsule.embedded.open {
  color: #0f172a;
  background: rgba(15, 23, 42, 0.06);
}

.source-capsule.embedded.is-dark {
  color: rgba(248, 250, 252, 0.92);
}

.source-capsule.embedded.is-dark:hover,
.source-capsule.embedded.is-dark.open {
  color: #ffffff;
  background: rgba(255, 255, 255, 0.1);
}

.source-capsule.embedded .src-avatar,
.source-capsule.embedded .src-dot-badge {
  width: 20px;
  height: 20px;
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
  flex-shrink: 0;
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

.source-popover {
  position: relative;
  width: 236px;
  padding: 8px;
  border-radius: 16px;
  isolation: isolate;
  display: flex;
  flex-direction: column;
  gap: 2px;
  user-select: none;
}

/* 将毛玻璃与背景隔离在独立伪层并用 clip-path 精确裁圆角，根治 macOS WKWebView 四角直角模糊溢出 */
.source-popover::before {
  content: '';
  position: absolute;
  inset: 0;
  z-index: -1;
  border-radius: 16px;
  clip-path: inset(0 round 16px);
  backdrop-filter: blur(28px) saturate(165%);
  -webkit-backdrop-filter: blur(28px) saturate(165%);
  pointer-events: none;
}

.source-popover.is-dark {
  box-shadow: 0 18px 42px rgba(0, 0, 0, 0.45);
  color: #f1f5f9;
}

.source-popover.is-dark::before {
  background: var(--bg-floating-popover, rgba(18, 23, 34, 0.8));
  border: 1px solid rgba(255, 255, 255, 0.12);
}

.source-popover.is-light {
  box-shadow: 0 16px 38px rgba(15, 23, 42, 0.12);
  color: #1e293b;
}

.source-popover.is-light::before {
  background: var(--bg-floating-popover, rgba(255, 255, 255, 0.86));
  border: 1px solid rgba(15, 23, 42, 0.08);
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

.pop-source-group {
  display: flex;
  flex-direction: column;
  border-radius: 12px;
  transition: background-color 0.14s ease;
}

.pop-source-group.has-lines.active {
  background: color-mix(in srgb, var(--accent, #6366f1) 14%, transparent);
}

.pop-source-group.has-lines:not(.active) {
  background: rgba(148, 163, 184, 0.06);
}

.pop-line-bar {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 5px;
  margin: 0 8px 8px;
  padding-top: 7px;
  border-top: 1px solid rgba(148, 163, 184, 0.14);
}

.pop-line-chip {
  height: 24px;
  min-width: 0;
  padding: 0 8px;
  border-radius: 7px;
  border: 1px solid rgba(148, 163, 184, 0.16);
  background: rgba(148, 163, 184, 0.07);
  color: inherit;
  opacity: 0.8;
  font-size: 11px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
  transition: all 0.14s ease;
}

.pop-line-label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.pop-line-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: currentColor;
  opacity: 0.45;
  flex-shrink: 0;
}

.pop-line-chip:hover:not(:disabled) {
  opacity: 1;
  border-color: color-mix(in srgb, var(--accent, #6366f1) 50%, transparent);
  background: color-mix(in srgb, var(--accent, #6366f1) 12%, transparent);
}

.pop-line-chip.active {
  opacity: 1;
  border-color: color-mix(in srgb, var(--accent, #6366f1) 60%, transparent);
  background: color-mix(in srgb, var(--accent, #6366f1) 20%, transparent);
  color: var(--accent, #818cf8);
  font-weight: 600;
}

.pop-line-chip.active .pop-line-dot {
  background: #34d399;
  opacity: 1;
}

.pop-line-chip.is-switching .pop-line-dot {
  animation: pop-line-pulse 0.8s ease-in-out infinite;
}

@keyframes pop-line-pulse {
  0%, 100% { opacity: 1; transform: scale(1); }
  50% { opacity: 0.3; transform: scale(0.72); }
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
</style>
