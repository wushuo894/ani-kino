<script setup lang="ts">
import { computed, ref } from 'vue'
import { NButton, NIcon, NInput, NSlider, NSwitch } from 'naive-ui'
import {
  ChevronDownOutline,
  FolderOpenOutline,
  RefreshOutline,
  SearchOutline,
  SwapVerticalOutline,
  SyncOutline,
} from '@vicons/ionicons5'
import type { DanmakuMatchInfo, DanmakuSearchEpisode } from '../../mygo'
import { danmakuRendererOptions, type DanmakuBackend } from '../../utils/danmakuRenderer'
import {
  danmakuAreaOptions,
  DEFAULT_DANMAKU_STYLE,
  type DanmakuAnimeGroup,
  type DanmakuStyleState,
} from '../../composables/usePlayerDanmaku'

const props = defineProps<{
  danmakuLoaded: boolean
  danmakuVisible: boolean
  danmakuBusy: boolean
  danmakuUiState: string
  danmakuBadgeText: string
  danmakuMatchInfo: DanmakuMatchInfo | null
  danmakuMatchSummary: string
  danmakuMatchModeLabel: string
  danmakuOffset: number
  danmakuKeyword: string
  danmakuSearching: boolean
  danmakuApplying: boolean
  danmakuApplyingKey: string
  danmakuGroups: DanmakuAnimeGroup[]
  expandedDanmakuGroups: Record<string, boolean>
  selectedDanmakuKey: string
  danmakuReverseOrder: boolean
  danmakuHeatmapEnabled: boolean
  styleState: DanmakuStyleState
  activeRenderer?: DanmakuBackend | null
}>()

const emit = defineEmits<{
  'update:danmakuKeyword': [value: string]
  'toggle-danmaku': [visible: boolean]
  'offset-change': [delta: number]
  'search-danmaku': []
  'toggle-group': [key: string]
  'toggle-order': []
  'pick-remote': [ep: DanmakuSearchEpisode]
  'load-local': []
  'toggle-heatmap': [enabled: boolean]
  'update-style': [patch: Partial<DanmakuStyleState>, toast?: string]
  'reset-style': []
}>()

const activeTab = ref<'source' | 'style'>('source')

const isDefaultStyle = computed(() => {
  const s = props.styleState
  return (
    s.opacity === DEFAULT_DANMAKU_STYLE.opacity &&
    s.fontSize === DEFAULT_DANMAKU_STYLE.fontSize &&
    s.areaPct === DEFAULT_DANMAKU_STYLE.areaPct &&
    Math.abs(s.speed - DEFAULT_DANMAKU_STYLE.speed) < 0.01 &&
    s.blockTop === DEFAULT_DANMAKU_STYLE.blockTop &&
    s.blockBottom === DEFAULT_DANMAKU_STYLE.blockBottom &&
    s.blockScroll === DEFAULT_DANMAKU_STYLE.blockScroll
  )
})

const blockToggleOptions = computed(() => [
  {
    key: 'blockScroll' as const,
    label: '屏蔽滚动',
    active: props.styleState.blockScroll,
  },
  {
    key: 'blockTop' as const,
    label: '屏蔽顶部',
    active: props.styleState.blockTop,
  },
  {
    key: 'blockBottom' as const,
    label: '屏蔽底部',
    active: props.styleState.blockBottom,
  },
])

function toggleBlockType(key: 'blockScroll' | 'blockTop' | 'blockBottom', label: string, current: boolean) {
  const next = !current
  emit('update-style', { [key]: next }, next ? `已${label}` : `已取消${label}`)
}
</script>

<template>
  <div class="dm-panel" role="dialog" aria-label="弹幕设置">
    <!-- 顶部弹幕总开关与状态 -->
    <div class="dp-row">
      <div class="dm-head-info">
        <span class="dp-head-title">弹幕</span>
        <span class="dm-status-badge" :class="`state-${danmakuUiState}`">
          <NIcon v-if="danmakuUiState === 'loading'" :size="11" class="dm-spin">
            <SyncOutline />
          </NIcon>
          <span v-else class="dm-status-dot" />
          <span>{{ danmakuBadgeText }}</span>
        </span>
      </div>
      <NSwitch
        size="small"
        :loading="danmakuBusy"
        :disabled="!danmakuLoaded || danmakuBusy"
        :value="danmakuVisible"
        @update:value="(v: boolean) => emit('toggle-danmaku', v)"
      />
    </div>

    <!-- 双标签切换：弹幕源 / 样式设置 -->
    <div class="dp-tabs" role="tablist">
      <button
        type="button"
        role="tab"
        class="dp-tab-btn"
        :class="{ active: activeTab === 'source' }"
        :aria-selected="activeTab === 'source'"
        @click="activeTab = 'source'"
      >
        弹幕源
      </button>
      <button
        type="button"
        role="tab"
        class="dp-tab-btn"
        :class="{ active: activeTab === 'style' }"
        :aria-selected="activeTab === 'style'"
        @click="activeTab = 'style'"
      >
        样式与屏蔽
      </button>
    </div>

    <!-- Tab 1：弹幕源与时间偏移 -->
    <template v-if="activeTab === 'source'">
      <div
        v-if="danmakuLoaded && danmakuMatchInfo"
        class="dm-match-card"
        :title="[danmakuMatchSummary, danmakuMatchInfo.sourceName, danmakuMatchInfo.episodeId ? `#${danmakuMatchInfo.episodeId}` : ''].filter(Boolean).join(' · ')"
      >
        <div class="dm-match-title">
          {{ danmakuMatchSummary || '已加载弹幕' }}
        </div>
        <div class="dm-match-meta">
          <span v-if="danmakuMatchInfo.sourceName" class="dm-match-tag is-source">
            {{ danmakuMatchInfo.sourceName }}
          </span>
          <span v-if="danmakuMatchModeLabel" class="dm-match-tag">
            {{ danmakuMatchModeLabel }}
          </span>
          <span v-if="danmakuMatchInfo.episodeId" class="dm-match-id">
            #{{ danmakuMatchInfo.episodeId }}
          </span>
        </div>
      </div>

      <div class="dp-row">
        <span class="dp-label">
          时间偏移
          <span class="dp-offset-val">{{ danmakuOffset >= 0 ? '+' : '' }}{{ danmakuOffset.toFixed(1) }}s</span>
        </span>
        <div class="dp-mini-group">
          <button type="button" class="dp-mini-btn" @click="emit('offset-change', -0.5)">-0.5s</button>
          <button type="button" class="dp-mini-btn" @click="emit('offset-change', 0)">归零</button>
          <button type="button" class="dp-mini-btn" @click="emit('offset-change', 0.5)">+0.5s</button>
        </div>
      </div>

      <div class="dp-divider" />

      <div class="dp-search-row">
        <NInput
          :value="danmakuKeyword"
          size="tiny"
          placeholder="搜番名手动换弹幕"
          @update:value="(v: string) => emit('update:danmakuKeyword', v)"
          @keyup.enter="emit('search-danmaku')"
        />
        <NButton size="tiny" type="primary" :loading="danmakuSearching" @click="emit('search-danmaku')">
          <template #icon><NIcon :size="13"><SearchOutline /></NIcon></template>
        </NButton>
      </div>

      <div v-if="danmakuGroups.length > 0" class="dm-group-list">
        <div v-for="grp in danmakuGroups" :key="grp.key" class="dm-group">
          <div
            role="button"
            tabindex="0"
            class="dm-group-head"
            :class="{ expanded: !!expandedDanmakuGroups[grp.key] }"
            @click="emit('toggle-group', grp.key)"
            @keydown.enter.prevent="emit('toggle-group', grp.key)"
            @keydown.space.prevent="emit('toggle-group', grp.key)"
          >
            <div class="dm-group-title-wrap">
              <span class="dm-group-title">{{ grp.animeTitle }}</span>
              <span class="dm-group-meta">
                <span v-if="grp.sourceName" class="dm-source-badge">{{ grp.sourceName }}</span>
                <span class="dm-count-text">{{ grp.episodes.length }} 集</span>
              </span>
            </div>
            <div class="dm-group-actions">
              <button
                v-if="grp.episodes.length > 1"
                type="button"
                class="dm-sort-btn"
                :class="{ active: danmakuReverseOrder }"
                :title="danmakuReverseOrder ? '当前倒序，点击切换为正序' : '切换为倒序'"
                @click.stop="emit('toggle-order')"
              >
                <NIcon :size="12"><SwapVerticalOutline /></NIcon>
                <span>{{ danmakuReverseOrder ? '倒序' : '正序' }}</span>
              </button>
              <NIcon :size="14" class="dm-group-chevron"><ChevronDownOutline /></NIcon>
            </div>
          </div>

          <div v-if="expandedDanmakuGroups[grp.key]" class="dm-group-eps">
            <button
              v-for="ep in grp.episodes"
              :key="ep.sourceUrl + ':' + ep.episodeId"
              type="button"
              class="dm-ep-btn"
              :class="{
                active: selectedDanmakuKey === ep.sourceUrl + ':' + ep.episodeId,
                loading: danmakuApplyingKey === ep.sourceUrl + ':' + ep.episodeId,
              }"
              :disabled="danmakuApplying"
              :title="`${ep.animeTitle} · ${ep.episodeTitle}`"
              @click="emit('pick-remote', ep)"
            >
              {{
                danmakuApplyingKey === ep.sourceUrl + ':' + ep.episodeId
                  ? '加载中...'
                  : ep.episodeTitle || `第 ${ep.episodeId} 集`
              }}
            </button>
          </div>
        </div>
      </div>

      <div class="dp-divider" />

      <button type="button" class="dp-action-btn" @click="emit('load-local')">
        <NIcon :size="14"><FolderOpenOutline /></NIcon>
        <span>加载本地弹幕（.xml）</span>
      </button>
    </template>

    <!-- Tab 2：样式、显示区域与类型屏蔽 -->
    <template v-else>
      <div class="dp-slider-row">
        <div class="dp-slider-head">
          <span class="dp-label">不透明度</span>
          <button
            type="button"
            class="dp-val-btn"
            :title="`点击恢复默认 ${DEFAULT_DANMAKU_STYLE.opacity}%`"
            @click="emit('update-style', { opacity: DEFAULT_DANMAKU_STYLE.opacity }, '不透明度已恢复默认')"
          >
            {{ styleState.opacity }}%
          </button>
        </div>
        <NSlider
          :value="styleState.opacity"
          :min="20"
          :max="100"
          :step="5"
          :tooltip="false"
          @update:value="(v: number) => emit('update-style', { opacity: v })"
        />
      </div>

      <div class="dp-slider-row">
        <div class="dp-slider-head">
          <span class="dp-label">弹幕字号</span>
          <button
            type="button"
            class="dp-val-btn"
            :title="`点击恢复默认 ${DEFAULT_DANMAKU_STYLE.fontSize}px`"
            @click="emit('update-style', { fontSize: DEFAULT_DANMAKU_STYLE.fontSize }, '弹幕字号已恢复默认')"
          >
            {{ styleState.fontSize }}px
          </button>
        </div>
        <NSlider
          :value="styleState.fontSize"
          :min="18"
          :max="60"
          :step="2"
          :tooltip="false"
          @update:value="(v: number) => emit('update-style', { fontSize: v })"
        />
      </div>

      <div class="dp-slider-row">
        <div class="dp-slider-head">
          <span class="dp-label">滚动速度</span>
          <button
            type="button"
            class="dp-val-btn"
            :title="`点击恢复默认 ${DEFAULT_DANMAKU_STYLE.speed.toFixed(1)}x`"
            @click="emit('update-style', { speed: DEFAULT_DANMAKU_STYLE.speed }, '滚动速度已恢复默认')"
          >
            {{ styleState.speed.toFixed(1) }}x
          </button>
        </div>
        <NSlider
          :value="styleState.speed"
          :min="0.5"
          :max="2.0"
          :step="0.1"
          :tooltip="false"
          @update:value="(v: number) => emit('update-style', { speed: Math.round(v * 10) / 10 })"
        />
      </div>

      <div class="dp-divider" />

      <div class="dp-row col">
        <div class="dp-slider-head">
          <span class="dp-label">弹幕渲染器</span>
          <span v-if="activeRenderer" class="dp-label">
            {{ activeRenderer === 'webgl2' ? '当前使用 WebGL 2' : '当前使用 Canvas 2D' }}
          </span>
        </div>
        <div class="dp-segment cols-3" role="group" aria-label="弹幕渲染器">
          <button
            v-for="opt in danmakuRendererOptions"
            :key="opt.id"
            type="button"
            class="dp-seg-btn"
            :aria-pressed="styleState.renderer === opt.id"
            :class="{ active: styleState.renderer === opt.id }"
            @click="emit('update-style', { renderer: opt.id })"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div class="dp-row col">
        <span class="dp-label">显示区域</span>
        <div class="dp-segment cols-4">
          <button
            v-for="opt in danmakuAreaOptions"
            :key="opt.id"
            type="button"
            class="dp-seg-btn"
            :class="{ active: styleState.areaPct === opt.id }"
            @click="emit('update-style', { areaPct: opt.id })"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div class="dp-row col">
        <span class="dp-label">快捷屏蔽</span>
        <div class="dp-segment cols-3">
          <button
            v-for="opt in blockToggleOptions"
            :key="opt.key"
            type="button"
            class="dp-seg-btn is-block"
            :class="{ active: opt.active }"
            @click="toggleBlockType(opt.key, opt.label, opt.active)"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div class="dp-row">
        <span class="dp-label">弹幕热力图</span>
        <NSwitch
          size="small"
          :value="danmakuHeatmapEnabled"
          @update:value="(v: boolean) => emit('toggle-heatmap', v)"
        />
      </div>

      <div class="dp-divider" />

      <button
        type="button"
        class="dp-action-btn"
        :disabled="isDefaultStyle"
        @click="emit('reset-style')"
      >
        <NIcon :size="14"><RefreshOutline /></NIcon>
        <span>恢复默认样式</span>
      </button>
    </template>
  </div>
</template>

<style scoped>
.dm-panel {
  width: min(312px, calc(100vw - 36px));
  max-height: min(460px, calc(100vh - 130px));
  padding: 12px;
  box-sizing: border-box;
  border-radius: 12px;
  background: rgba(15, 23, 42, 0.94);
  border: 1px solid rgba(255, 255, 255, 0.12);
  backdrop-filter: blur(16px);
  -webkit-backdrop-filter: blur(16px);
  box-shadow: 0 12px 32px rgba(0, 0, 0, 0.45);
  display: flex;
  flex-direction: column;
  gap: 10px;
  overflow-y: auto;
  overscroll-behavior: contain;
}

/* 只在弹幕面板恢复滚动条，覆盖主题对标准和 WebKit 滚动条的隐藏规则。 */
.dm-panel {
  scrollbar-width: thin;
  scrollbar-color: rgba(255, 255, 255, 0.38) transparent;
}

.dm-panel::-webkit-scrollbar {
  display: block;
  width: 6px;
}

.dm-panel::-webkit-scrollbar-thumb {
  border-radius: 6px;
  background: rgba(255, 255, 255, 0.38);
}

.dm-panel > * {
  flex-shrink: 0;
}

.dp-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.dp-row.col {
  flex-direction: column;
  align-items: stretch;
  gap: 6px;
}

.dp-head-title {
  font-size: 13px;
  font-weight: 600;
  color: #f8fafc;
}

.dm-head-info {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.dm-status-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11px;
  line-height: 1.4;
  white-space: nowrap;
  background: rgba(255, 255, 255, 0.08);
  color: rgba(226, 232, 240, 0.85);
}

.dm-status-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}

.dm-status-badge.state-on {
  background: rgba(99, 102, 241, 0.22);
  color: #a5b4fc;
}

.dm-status-badge.state-off {
  background: rgba(148, 163, 184, 0.16);
  color: #cbd5e1;
}

.dm-status-badge.state-loading {
  background: rgba(56, 189, 248, 0.18);
  color: #7dd3fc;
}

.dm-status-badge.state-empty,
.dm-status-badge.state-disabled {
  background: rgba(245, 158, 11, 0.16);
  color: #fcd34d;
}

.dm-spin {
  animation: dp-spin 1s linear infinite;
}

@keyframes dp-spin {
  to {
    transform: rotate(360deg);
  }
}

.dp-tabs {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 4px;
  padding: 3px;
  border-radius: 9px;
  background: rgba(255, 255, 255, 0.06);
}

.dp-tab-btn {
  height: 28px;
  border: none;
  border-radius: 7px;
  background: transparent;
  color: #cbd5e1;
  font-size: 12px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.dp-tab-btn:hover:not(.active) {
  background: rgba(255, 255, 255, 0.08);
  color: #ffffff;
}

.dp-tab-btn.active {
  background: #4f46e5;
  color: #ffffff;
  font-weight: 600;
}

.dm-match-card {
  padding: 8px 10px;
  border-radius: 9px;
  background: rgba(255, 255, 255, 0.05);
  border: 1px solid rgba(255, 255, 255, 0.08);
  display: flex;
  flex-direction: column;
  gap: 5px;
}

.dm-match-title {
  font-size: 12px;
  font-weight: 600;
  color: #f1f5f9;
  line-height: 1.35;
  white-space: normal;
  overflow-wrap: anywhere;
}

.dm-match-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
}

.dm-match-tag {
  font-size: 10.5px;
  padding: 1px 6px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.08);
  color: #cbd5e1;
}

.dm-match-tag.is-source {
  background: rgba(99, 102, 241, 0.22);
  color: #c7d2fe;
}

.dm-match-id {
  font-size: 10.5px;
  color: #94a3b8;
  font-variant-numeric: tabular-nums;
}

.dp-label {
  font-size: 12px;
  color: #cbd5e1;
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.dp-offset-val {
  font-size: 11.5px;
  color: #a5b4fc;
  font-variant-numeric: tabular-nums;
}

.dp-mini-group {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.dp-mini-btn {
  height: 24px;
  padding: 0 8px;
  border-radius: 6px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: rgba(255, 255, 255, 0.06);
  color: #e2e8f0;
  font-size: 11.5px;
  cursor: pointer;
  transition: background-color 0.14s ease, border-color 0.14s ease;
}

.dp-mini-btn:hover {
  background: rgba(255, 255, 255, 0.14);
  border-color: rgba(255, 255, 255, 0.22);
}

.dp-divider {
  height: 1px;
  background: rgba(255, 255, 255, 0.08);
}

.dp-search-row {
  display: flex;
  align-items: center;
  gap: 6px;
}

.dm-group-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
  /* 结果随内容展开，统一由外层面板滚动。 */
}

.dm-group {
  border-radius: 8px;
  background: rgba(255, 255, 255, 0.04);
  border: 1px solid rgba(255, 255, 255, 0.07);
  overflow: hidden;
}

.dm-group-head {
  padding: 7px 9px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  cursor: pointer;
  transition: background-color 0.14s ease;
}

.dm-group-head:hover {
  background: rgba(255, 255, 255, 0.06);
}

.dm-group-title-wrap {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.dm-group-title {
  font-size: 12px;
  font-weight: 600;
  color: #f1f5f9;
  white-space: normal;
  overflow-wrap: anywhere;
}

.dm-group-meta {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 10.5px;
  color: #94a3b8;
}

.dm-source-badge {
  padding: 0 5px;
  border-radius: 4px;
  background: rgba(99, 102, 241, 0.2);
  color: #c7d2fe;
}

.dm-group-actions {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.dm-sort-btn {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  height: 20px;
  padding: 0 6px;
  border-radius: 5px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: rgba(255, 255, 255, 0.05);
  color: #cbd5e1;
  font-size: 10.5px;
  cursor: pointer;
}

.dm-sort-btn.active {
  border-color: rgba(129, 140, 248, 0.5);
  background: rgba(99, 102, 241, 0.2);
  color: #c7d2fe;
}

.dm-group-chevron {
  color: #94a3b8;
  transition: transform 0.16s ease;
}

.dm-group-head.expanded .dm-group-chevron {
  transform: rotate(180deg);
}

.dm-group-eps {
  padding: 4px 8px 8px;
  display: flex;
  flex-direction: column;
  gap: 4px;
  border-top: 1px solid rgba(255, 255, 255, 0.06);
}

.dm-ep-btn {
  width: 100%;
  text-align: left;
  padding: 5px 8px;
  border-radius: 6px;
  border: 1px solid transparent;
  background: rgba(255, 255, 255, 0.04);
  color: #e2e8f0;
  font-size: 11.5px;
  line-height: 1.35;
  white-space: normal;
  overflow-wrap: anywhere;
  cursor: pointer;
  transition: background-color 0.14s ease, border-color 0.14s ease;
}

.dm-ep-btn:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.1);
}

.dm-ep-btn.active {
  background: rgba(99, 102, 241, 0.24);
  border-color: rgba(129, 140, 248, 0.5);
  color: #ffffff;
  font-weight: 600;
}

.dm-ep-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.dp-slider-row {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.dp-slider-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.dp-val-btn {
  padding: 1px 7px;
  border-radius: 6px;
  border: 1px solid rgba(255, 255, 255, 0.1);
  background: rgba(255, 255, 255, 0.06);
  color: #e2e8f0;
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
  cursor: pointer;
  transition: background-color 0.14s ease, color 0.14s ease;
}

.dp-val-btn:hover {
  background: rgba(99, 102, 241, 0.25);
  color: #ffffff;
}

.dp-segment {
  display: grid;
  gap: 4px;
  padding: 3px;
  border-radius: 8px;
  background: rgba(255, 255, 255, 0.06);
}

.dp-segment.cols-4 {
  grid-template-columns: repeat(4, 1fr);
}

.dp-segment.cols-3 {
  grid-template-columns: repeat(3, 1fr);
}

.dp-seg-btn {
  height: 26px;
  padding: 0 4px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: #cbd5e1;
  font-size: 11.5px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.14s ease, color 0.14s ease;
}

.dp-seg-btn:hover:not(.active) {
  background: rgba(255, 255, 255, 0.08);
  color: #ffffff;
}

.dp-seg-btn.active {
  background: #4f46e5;
  color: #ffffff;
  font-weight: 600;
}

.dp-seg-btn.is-block.active {
  background: rgba(239, 68, 68, 0.26);
  color: #fca5a5;
}

.dp-action-btn {
  width: 100%;
  height: 32px;
  border-radius: 8px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: rgba(255, 255, 255, 0.06);
  color: #e2e8f0;
  font-size: 12px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  cursor: pointer;
  transition: background-color 0.14s ease, border-color 0.14s ease, opacity 0.14s ease;
}

.dp-action-btn:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.12);
  border-color: rgba(255, 255, 255, 0.22);
  color: #ffffff;
}

.dp-action-btn:disabled {
  opacity: 0.42;
  cursor: not-allowed;
}
</style>
