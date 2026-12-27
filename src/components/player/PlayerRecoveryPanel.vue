<script setup lang="ts">
import { AlertCircleOutline, ChevronForwardOutline, CloseOutline, FolderOpenOutline, GlobeOutline, SyncOutline, TimeOutline } from '@vicons/ionicons5'
import { NIcon } from 'naive-ui'
import type { PlaybackFailureNotice, SourceLine } from '../../mygo'
import { formatClock } from '../../utils/format'

defineProps<{
  failure: PlaybackFailureNotice
  backupLines: SourceLine[]
  retrying?: boolean
}>()

const emit = defineEmits<{
  retry: [local?: boolean, lineId?: string]
  close: []
}>()
</script>

<template>
  <!-- 将中断状态、续播位置和恢复操作集中在同一张卡片。 -->
  <div class="recovery-overlay">
    <section class="recovery-panel" aria-labelledby="recovery-title">
      <header class="recovery-header">
        <span class="recovery-status-icon" aria-hidden="true">
          <NIcon :size="24"><AlertCircleOutline /></NIcon>
        </span>
        <h2 id="recovery-title">播放中断</h2>
        <button type="button" class="recovery-close" aria-label="关闭播放器" title="关闭播放器" @click="emit('close')">
          <NIcon :size="20" aria-hidden="true"><CloseOutline /></NIcon>
        </button>
      </header>

      <p class="recovery-message selectable-text" role="alert">{{ failure.message }}</p>
      <div class="recovery-position">
        <NIcon :size="15" aria-hidden="true"><TimeOutline /></NIcon>
        <span>中断位置</span>
        <strong>{{ formatClock(failure.positionSec) }}</strong>
      </div>

      <div class="recovery-actions">
        <button type="button" class="recovery-button primary" :disabled="retrying" @click="emit('retry')">
          <NIcon :size="17" :class="{ 'is-spinning': retrying }" aria-hidden="true"><SyncOutline /></NIcon>
          {{ retrying ? '正在重试…' : '重试播放' }}
        </button>
        <button v-if="failure.hasLocalCopy" type="button" class="recovery-button secondary" :disabled="retrying" @click="emit('retry', true)">
          <NIcon :size="17" aria-hidden="true"><FolderOpenOutline /></NIcon>
          播放本地副本
        </button>
      </div>

      <div v-if="backupLines.length" class="recovery-lines">
        <h3>切换线路</h3>
        <ul>
          <li v-for="line in backupLines" :key="line.id">
            <button type="button" class="recovery-line" :disabled="retrying" @click="emit('retry', false, line.id)">
              <NIcon :size="17" aria-hidden="true"><GlobeOutline /></NIcon>
              <span>{{ line.name || '备用线路' }}</span>
              <NIcon :size="15" class="line-chevron" aria-hidden="true"><ChevronForwardOutline /></NIcon>
            </button>
          </li>
        </ul>
      </div>
    </section>
  </div>
</template>

<style scoped>
.recovery-overlay {
  position: absolute;
  inset: 0;
  z-index: 20;
  display: flex;
  overflow: auto;
  padding: clamp(16px, 5vh, 48px) clamp(14px, 4vw, 36px);
  background: radial-gradient(ellipse at 50% 40%, #171a29 0%, #0c1018 54%, #090c12 100%);
  cursor: default;
}

.recovery-panel {
  flex: 0 1 420px;
  min-width: 0;
  margin: auto;
  padding: clamp(16px, 4vw, 24px);
  border: 1px solid rgba(204, 209, 250, 0.14);
  border-radius: 20px;
  background: linear-gradient(155deg, #212535 0%, #181d29 46%, #131824 100%);
  box-shadow: 0 24px 70px rgba(0, 0, 0, 0.38), inset 0 1px rgba(255, 255, 255, 0.035);
  color: #f2f4fb;
}

.recovery-header {
  display: flex;
  align-items: center;
  gap: 12px;
}

.recovery-status-icon {
  display: grid;
  width: 42px;
  height: 42px;
  flex: none;
  place-items: center;
  border: 1px solid rgba(255, 200, 136, 0.19);
  border-radius: 13px;
  background: rgba(222, 154, 82, 0.13);
  color: #ffce97;
}

.recovery-header h2 {
  flex: 1;
  margin: 0;
  font-size: 21px;
  font-weight: 650;
  line-height: 1.3;
}

.recovery-close {
  display: grid;
  width: 32px;
  height: 32px;
  flex: none;
  place-items: center;
  margin-inline-end: -4px;
  border: 0;
  border-radius: 9px;
  background: transparent;
  color: #aab4ca;
  cursor: pointer;
}

.recovery-close:hover {
  background: rgba(255, 255, 255, 0.08);
  color: #fff;
}

.recovery-message {
  max-height: 5em;
  margin: 14px 0 8px;
  overflow: auto;
  overflow-wrap: anywhere;
  color: #bfc8db;
  font-size: 13px;
  line-height: 1.65;
}

.recovery-position {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: #9daac3;
  font-size: 12px;
  line-height: 1.5;
}

.recovery-position strong {
  margin-inline-start: 2px;
  color: #e4e9f8;
  font-weight: 650;
  font-variant-numeric: tabular-nums;
}

.recovery-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 20px;
}

.recovery-button,
.recovery-line {
  display: flex;
  min-height: 40px;
  align-items: center;
  gap: 8px;
  padding: 8px 12px;
  border: 1px solid transparent;
  border-radius: 10px;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
}

.recovery-button {
  flex: 1 1 132px;
  justify-content: center;
}

.recovery-button.primary {
  border-color: #9b9ff9;
  background: #a5a9ff;
  color: #151632;
}

.recovery-button.primary:hover:not(:disabled) {
  background: #bbc0ff;
}

.recovery-button.secondary,
.recovery-line {
  border-color: rgba(219, 228, 255, 0.12);
  background: rgba(216, 225, 255, 0.04);
  color: #e2e8fa;
}

.recovery-button.secondary:hover:not(:disabled),
.recovery-line:hover:not(:disabled) {
  background: rgba(216, 225, 255, 0.10);
}

.recovery-panel button:disabled {
  opacity: 0.58;
  cursor: default;
}

.recovery-panel button:focus-visible {
  outline: 2px solid #c6ccff;
  outline-offset: 3px;
}

.recovery-lines {
  margin-top: 16px;
  padding-top: 14px;
  border-top: 1px solid rgba(219, 228, 255, 0.10);
}

.recovery-lines h3 {
  margin: 0 0 8px;
  color: #aab6cd;
  font-size: 12px;
  font-weight: 550;
}

.recovery-lines ul {
  display: grid;
  gap: 6px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.recovery-line {
  width: 100%;
  text-align: start;
}

.recovery-line .n-icon {
  flex: none;
  color: #b3baff;
}

.recovery-line span {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}

.recovery-line .line-chevron {
  color: #909cb6;
}

@media (prefers-reduced-motion: no-preference) {
  .is-spinning {
    animation: recovery-spin 0.9s linear infinite;
  }
}

@keyframes recovery-spin {
  to { transform: rotate(360deg); }
}
</style>
