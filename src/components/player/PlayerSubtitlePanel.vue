<script setup lang="ts">
import { computed, ref } from 'vue'
import { NIcon, NSlider, NSwitch } from 'naive-ui'
import {
  CheckmarkOutline,
  FolderOpenOutline,
  LanguageOutline,
  SearchOutline,
  SparklesOutline,
} from '@vicons/ionicons5'
import type { PlayerPlaybackState, PlayerTrack, SubtitleStyleOptions } from '../../mygo'

const props = defineProps<{
  state: PlayerPlaybackState
  systemPlayback?: boolean
  subTracks: PlayerTrack[]
  convertingSub: boolean
  translatingSubAI: boolean
  aiTranslatePct: number
}>()

const emit = defineEmits<{
  'select-sub': [trackId: string]
  'select-secondary-sub': [trackId: number]
  'apply-style': [patch: Partial<SubtitleStyleOptions>, toast?: string]
  'sub-delay': [delta: number]
  'reset-sub-delay': []
  'audio-delay': [delta: number]
  'reset-audio-delay': []
  'convert-sc': []
  'translate-ai': []
  'open-online-search': []
  'load-local': []
}>()

// 面板主标签：轨道选择 vs 外观与延迟
const activeTab = ref<'tracks' | 'style'>('tracks')
// 轨道子标签：主字幕 vs 双语副字幕（仅在轨道数 > 1 时显示切换）
const trackSlot = ref<'primary' | 'secondary'>('primary')

const subOverrideOptions = [
  { id: 'no', label: '保留' },
  { id: 'yes', label: '温和' },
  { id: 'force', label: '强制' },
]

const hasMultipleTracks = computed(() => !props.systemPlayback && props.subTracks.length > 1)
const effectiveTrackSlot = computed<'primary' | 'secondary'>(() =>
  hasMultipleTracks.value ? trackSlot.value : 'primary',
)
const hasPrimarySelected = computed(() => props.subTracks.some((t) => t.selected))
const hasSecondarySelected = computed(() => Boolean(props.state.secondarySubId))
const audioDelayMs = computed(() => Math.round((props.state.audioDelay || 0) * 1000))

function formatTrackLabel(track: PlayerTrack): string {
  return track.title || track.lang || `字幕 ${track.id}`
}
</script>

<template>
  <div class="sub-panel">
    <!-- 顶部主分段：将轨道选择与外观/延迟分离，大幅压低面板高度 -->
    <div class="sp-tabs" role="tablist">
      <button
        type="button"
        role="tab"
        class="sp-tab-btn"
        :class="{ active: activeTab === 'tracks' }"
        @click="activeTab = 'tracks'"
      >
        <span>字幕轨</span>
        <span v-if="subTracks.length > 0" class="sp-tab-count">{{ subTracks.length }}</span>
      </button>
      <button
        type="button"
        role="tab"
        class="sp-tab-btn"
        :class="{ active: activeTab === 'style' }"
        @click="activeTab = 'style'"
      >
        <span>外观与延迟</span>
      </button>
    </div>

    <!-- 标签一：主/副字幕轨道 + 紧凑 2x2 工具栏 -->
    <template v-if="activeTab === 'tracks'">
      <div v-if="hasMultipleTracks" class="sp-slot-bar">
        <button
          type="button"
          class="sp-slot-btn"
          :class="{ active: effectiveTrackSlot === 'primary' }"
          @click="trackSlot = 'primary'"
        >
          <span>主字幕</span>
          <span v-if="hasPrimarySelected" class="sp-slot-dot" />
        </button>
        <button
          type="button"
          class="sp-slot-btn"
          :class="{ active: effectiveTrackSlot === 'secondary' }"
          @click="trackSlot = 'secondary'"
        >
          <span>双语副字幕</span>
          <span v-if="hasSecondarySelected" class="sp-slot-dot" />
        </button>
      </div>

      <!-- 主字幕列表（块级流布局，兼容 Windows WebView2 不压扁行高） -->
      <div v-if="effectiveTrackSlot === 'primary'" class="sp-track-list">
        <button
          v-if="subTracks.length > 0"
          type="button"
          class="sp-track-btn"
          :class="{ active: !hasPrimarySelected }"
          @click="emit('select-sub', '0')"
        >
          <span class="sp-track-name">关闭主字幕</span>
          <NIcon v-if="!hasPrimarySelected" :size="13" class="sp-track-check">
            <CheckmarkOutline />
          </NIcon>
        </button>
        <div v-else class="sp-track-empty">暂无可用字幕轨</div>
        <button
          v-for="t in subTracks"
          :key="'pri-' + t.id"
          type="button"
          class="sp-track-btn"
          :class="{ active: t.selected }"
          :title="formatTrackLabel(t)"
          @click="emit('select-sub', String(t.id))"
        >
          <span class="sp-track-name">{{ formatTrackLabel(t) }}</span>
          <span v-if="t.external" class="sp-ext-badge">外挂</span>
          <NIcon v-if="t.selected" :size="13" class="sp-track-check">
            <CheckmarkOutline />
          </NIcon>
        </button>
      </div>

      <!-- 双语副字幕列表 -->
      <div v-else class="sp-track-list">
        <button
          type="button"
          class="sp-track-btn"
          :class="{ active: !hasSecondarySelected }"
          @click="emit('select-secondary-sub', 0)"
        >
          <span class="sp-track-name">关闭副字幕</span>
          <NIcon v-if="!hasSecondarySelected" :size="13" class="sp-track-check">
            <CheckmarkOutline />
          </NIcon>
        </button>
        <button
          v-for="t in subTracks"
          :key="'sec-' + t.id"
          type="button"
          class="sp-track-btn"
          :class="{ active: state.secondarySubId === t.id }"
          :title="formatTrackLabel(t)"
          @click="emit('select-secondary-sub', t.id)"
        >
          <span class="sp-track-name">{{ formatTrackLabel(t) }}</span>
          <span v-if="t.external" class="sp-ext-badge">外挂</span>
          <NIcon v-if="state.secondarySubId === t.id" :size="13" class="sp-track-check">
            <CheckmarkOutline />
          </NIcon>
        </button>
      </div>

      <div class="sp-divider" />

      <!-- 2x2 快捷工具网格，高度减半且无需滚动即可触达 -->
      <div class="sp-action-grid">
        <button type="button" class="sp-action-btn" @click="emit('open-online-search')">
          <NIcon :size="14"><SearchOutline /></NIcon>
          <span>在线搜字幕</span>
        </button>
        <button type="button" class="sp-action-btn" @click="emit('load-local')">
          <NIcon :size="14"><FolderOpenOutline /></NIcon>
          <span>本地字幕</span>
        </button>
        <button
          type="button"
          class="sp-action-btn"
          :disabled="convertingSub || translatingSubAI"
          @click="emit('convert-sc')"
        >
          <NIcon :size="14"><LanguageOutline /></NIcon>
          <span>{{ convertingSub ? '繁转简中...' : '外挂繁 → 简' }}</span>
        </button>
        <button
          type="button"
          class="sp-action-btn"
          :disabled="translatingSubAI || convertingSub"
          @click="emit('translate-ai')"
        >
          <NIcon :size="14"><SparklesOutline /></NIcon>
          <span>
            {{
              translatingSubAI
                ? aiTranslatePct > 0
                  ? `翻译中 ${aiTranslatePct}%`
                  : 'AI 翻译中...'
                : 'AI 翻译字幕'
            }}
          </span>
        </button>
      </div>
    </template>

    <!-- 标签二：外观样式与音频延迟 -->
    <template v-else>
      <div class="sp-slider-row">
        <div class="sp-slider-head">
          <span class="sp-label">字幕字号</span>
          <button
            type="button"
            class="sp-val-btn"
            title="点击恢复默认 1.0x"
            @click="emit('apply-style', { subScale: 1.0 }, '字号已恢复默认')"
          >
            {{ state.subScale.toFixed(1) }}x
          </button>
        </div>
        <NSlider
          :value="state.subScale"
          :min="0.5"
          :max="2.0"
          :step="0.1"
          :tooltip="false"
          @update:value="(v: number) => emit('apply-style', { subScale: v })"
        />
      </div>

      <div class="sp-slider-row">
        <div class="sp-slider-head">
          <span class="sp-label">垂直位置</span>
          <button
            type="button"
            class="sp-val-btn"
            title="点击恢复默认 100%"
            @click="emit('apply-style', { subPos: 100 }, '位置已恢复默认')"
          >
            {{ state.subPos }}%
          </button>
        </div>
        <NSlider
          :value="state.subPos"
          :min="0"
          :max="100"
          :step="5"
          :tooltip="false"
          @update:value="(v: number) => emit('apply-style', { subPos: v })"
        />
      </div>

      <div class="sp-divider" />

      <div class="sp-row">
        <span class="sp-label">
          字幕延迟
          <span class="sp-delay-val">{{ (state.subDelay || 0) > 0 ? `+${(state.subDelay || 0).toFixed(1)}` : (state.subDelay || 0).toFixed(1) }}s</span>
        </span>
        <div class="sp-delay-group">
          <button type="button" class="sp-mini-btn" @click="emit('sub-delay', -0.1)">-0.1</button>
          <button type="button" class="sp-mini-btn" @click="emit('reset-sub-delay')">0</button>
          <button type="button" class="sp-mini-btn" @click="emit('sub-delay', 0.1)">+0.1</button>
        </div>
      </div>

      <template v-if="!systemPlayback">
        <div class="sp-divider" />

        <div class="sp-row col">
          <span class="sp-label">ASS 样式覆盖</span>
          <div class="sp-segment">
            <button
              v-for="opt in subOverrideOptions"
              :key="opt.id"
              type="button"
              class="sp-seg-btn"
              :class="{ active: (state.subAssOverride || 'no') === opt.id }"
              @click="emit('apply-style', { subAssOverride: opt.id }, `ASS 覆盖：${opt.label}`)"
            >
              {{ opt.label }}
            </button>
          </div>
        </div>

        <div class="sp-row">
          <span class="sp-label">优先黑边显示</span>
          <NSwitch
            size="small"
            :value="state.subUseMargins"
            @update:value="
              (v: boolean) =>
                emit('apply-style', { subUseMargins: v }, v ? '字幕优先显示在黑边' : '字幕显示在画面内')
            "
          />
        </div>

        <div class="sp-divider" />

        <div class="sp-row">
          <span class="sp-label">
            音频延迟
            <span class="sp-delay-val">{{ audioDelayMs > 0 ? `+${audioDelayMs}` : audioDelayMs }}ms</span>
          </span>
          <div class="sp-delay-group">
            <button type="button" class="sp-mini-btn" @click="emit('audio-delay', -0.05)">-50</button>
            <button type="button" class="sp-mini-btn" @click="emit('reset-audio-delay')">0</button>
            <button type="button" class="sp-mini-btn" @click="emit('audio-delay', 0.05)">+50</button>
          </div>
        </div>
      </template>
    </template>
  </div>
</template>

<style scoped>
.sub-panel {
  width: min(304px, calc(100vw - 36px));
  max-height: min(440px, calc(100vh - 130px));
  padding: 12px;
  box-sizing: border-box;
  border-radius: 12px;
  background: rgba(15, 23, 42, 0.94);
  border: 1px solid rgba(255, 255, 255, 0.12);
  backdrop-filter: blur(16px);
  box-shadow: 0 12px 32px rgba(0, 0, 0, 0.45);
  display: flex;
  flex-direction: column;
  gap: 10px;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.sub-panel > * {
  flex-shrink: 0;
}

.sp-tabs {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 4px;
  padding: 3px;
  border-radius: 9px;
  background: rgba(255, 255, 255, 0.06);
}

.sp-tab-btn {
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
  gap: 5px;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.sp-tab-btn:hover:not(.active) {
  background: rgba(255, 255, 255, 0.08);
  color: #ffffff;
}

.sp-tab-btn.active {
  background: #4f46e5;
  color: #ffffff;
  font-weight: 600;
}

.sp-tab-count {
  min-width: 16px;
  height: 16px;
  padding: 0 5px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.18);
  font-size: 10px;
  line-height: 16px;
  font-variant-numeric: tabular-nums;
}

.sp-slot-bar {
  display: flex;
  align-items: center;
  gap: 6px;
}

.sp-slot-btn {
  flex: 1;
  height: 25px;
  border-radius: 7px;
  border: 1px solid rgba(255, 255, 255, 0.1);
  background: rgba(255, 255, 255, 0.04);
  color: #94a3b8;
  font-size: 11.5px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  cursor: pointer;
  transition: background-color 0.14s ease, color 0.14s ease, border-color 0.14s ease;
}

.sp-slot-btn:hover:not(.active) {
  background: rgba(255, 255, 255, 0.08);
  color: #e2e8f0;
}

.sp-slot-btn.active {
  background: rgba(79, 70, 229, 0.28);
  border-color: rgba(129, 140, 248, 0.45);
  color: #ffffff;
  font-weight: 600;
}

.sp-slot-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: #818cf8;
}

.sp-track-list {
  display: block;
  max-height: 176px;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.sp-track-empty {
  padding: 10px 8px;
  text-align: center;
  font-size: 12px;
  color: rgba(255, 255, 255, 0.48);
}

.sp-track-btn {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  min-height: 29px;
  box-sizing: border-box;
  text-align: left;
  padding: 5px 8px;
  border: none;
  border-radius: 7px;
  background: transparent;
  color: #cbd5e1;
  font-size: 12px;
  line-height: 18px;
  cursor: pointer;
  transition: background-color 0.14s ease, color 0.14s ease;
}

.sp-track-btn + .sp-track-empty {
  padding: 10px 8px;
  text-align: center;
  font-size: 12px;
  color: rgba(255, 255, 255, 0.48);
}

.sp-track-btn {
  margin-top: 2px;
}

.sp-track-btn:hover {
  background: rgba(255, 255, 255, 0.08);
  color: #ffffff;
}

.sp-track-btn.active {
  background: rgba(79, 70, 229, 0.35);
  color: #ffffff;
  font-weight: 600;
}

.sp-track-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sp-ext-badge {
  flex-shrink: 0;
  padding: 0 5px;
  height: 16px;
  line-height: 16px;
  border-radius: 4px;
  background: rgba(129, 140, 248, 0.2);
  color: #c7d2fe;
  font-size: 10px;
  font-weight: 500;
}

.sp-track-check {
  flex-shrink: 0;
  color: #a5b4fc;
}

.sp-divider {
  height: 1px;
  background: rgba(255, 255, 255, 0.08);
}

.sp-action-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 6px;
}

.sp-action-btn {
  height: 30px;
  padding: 0 8px;
  border-radius: 8px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: rgba(255, 255, 255, 0.05);
  color: #e2e8f0;
  font-size: 11.5px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  cursor: pointer;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  transition: background-color 0.14s ease, border-color 0.14s ease, color 0.14s ease;
}

.sp-action-btn:hover:not(:disabled) {
  background: rgba(79, 70, 229, 0.28);
  border-color: rgba(129, 140, 248, 0.5);
  color: #ffffff;
}

.sp-action-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.sp-slider-row {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.sp-slider-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.sp-val-btn {
  border: none;
  background: transparent;
  padding: 0 2px;
  color: #a5b4fc;
  font-size: 11.5px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  cursor: pointer;
}

.sp-val-btn:hover {
  color: #ffffff;
  text-decoration: underline;
}

.sp-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.sp-row.col {
  flex-direction: column;
  align-items: stretch;
  gap: 6px;
}

.sp-label {
  font-size: 12px;
  color: #e2e8f0;
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.sp-delay-val {
  color: #a5b4fc;
  font-size: 11.5px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.sp-segment {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 4px;
  background: rgba(255, 255, 255, 0.06);
  padding: 3px;
  border-radius: 8px;
}

.sp-seg-btn {
  height: 26px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: #cbd5e1;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.sp-seg-btn:hover:not(.active) {
  background: rgba(255, 255, 255, 0.08);
  color: #ffffff;
}

.sp-seg-btn.active {
  background: #4f46e5;
  color: #ffffff;
  font-weight: 600;
}

.sp-delay-group {
  display: inline-flex;
  gap: 4px;
}

.sp-mini-btn {
  min-width: 34px;
  height: 24px;
  padding: 0 7px;
  border-radius: 6px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: rgba(255, 255, 255, 0.07);
  color: #e2e8f0;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  cursor: pointer;
  transition: background-color 0.14s ease, border-color 0.14s ease;
}

.sp-mini-btn:hover {
  background: rgba(79, 70, 229, 0.35);
  border-color: rgba(129, 140, 248, 0.45);
  color: #ffffff;
}
</style>
