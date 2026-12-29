<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import {
  AlertCircleOutline,
  ChevronForwardOutline,
  CloseOutline,
  CloudDownloadOutline,
  FolderOpenOutline,
  GlobeOutline,
  SpeedometerOutline,
  SyncOutline,
  TimeOutline,
} from '@vicons/ionicons5'
import { NIcon, NProgress } from 'naive-ui'
import { App, type PlaybackFailureNotice, type SourceLine, type SourceLineProbeResult } from '../../mygo'
import { formatClock } from '../../utils/format'

const props = defineProps<{
  failure: PlaybackFailureNotice
  backupLines: SourceLine[]
  probeMap?: Record<string, SourceLineProbeResult>
  probing?: boolean
  retrying?: boolean
}>()

const emit = defineEmits<{
  retry: [local?: boolean, lineId?: string]
  probe: []
  close: []
}>()

const missingAsset = computed<'libass' | 'ffmpeg' | ''>(() => {
  const msg = (props.failure?.message || '').toLowerCase()
  if (msg.includes('libass')) return 'libass'
  if (msg.includes('ffmpeg') || msg.includes('ffprobe')) return 'ffmpeg'
  return ''
})

const installingAsset = ref(false)
const installStage = ref('')
const installProgress = ref(0)
const installError = ref('')
let pollTimer: ReturnType<typeof setInterval> | null = null

function stopInstallPoll() {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

onBeforeUnmount(() => {
  stopInstallPoll()
})

async function handleInstallMissingAsset() {
  if (installingAsset.value || !missingAsset.value) return
  installingAsset.value = true
  installError.value = ''
  installProgress.value = 2
  installStage.value = missingAsset.value === 'libass' ? '正在准备下载 libass 与运行时组件...' : '正在准备下载 FFmpeg 媒体组件...'

  try {
    if (missingAsset.value === 'libass') {
      await App.downloadPlayerAVLibass()
    } else {
      await App.downloadPlayerAVAssets()
    }
  } catch (err: any) {
    installingAsset.value = false
    installError.value = err?.message || '启动组件下载失败'
    return
  }

  stopInstallPoll()
  pollTimer = setInterval(async () => {
    try {
      const st = await App.getPlayerStatus()
      installStage.value = st.downloadStage || installStage.value
      installProgress.value = st.downloadProgress || installProgress.value
      if (!st.downloading) {
        stopInstallPoll()
        installingAsset.value = false
        if (st.downloadError) {
          installError.value = st.downloadError
          return
        }
        const ok = missingAsset.value === 'libass' ? st.libassReady : st.ffmpegReady
        if (!ok) {
          installError.value = '组件下载已完成，但尚未检测到目标运行库，请前往设置页手动导入'
          return
        }
        emit('retry')
      }
    } catch {
      // 忽略单次轮询抖动
    }
  }, 400)
}

function handleCancelInstall() {
  stopInstallPoll()
  installingAsset.value = false
  installStage.value = ''
  installProgress.value = 0
  void App.cancelPlayerDownload().catch(() => {})
}

function shortHost(raw?: string): string {
  const s = (raw || '').trim()
  if (!s) return ''
  return s.replace(/^https?:\/\//i, '').replace(/\/+$/, '')
}

function pingClass(res?: SourceLineProbeResult): string {
  if (!res) return ''
  if (!res.ok) return 'is-err'
  if (res.latencyMs <= 120) return 'is-fast'
  if (res.latencyMs <= 350) return 'is-mid'
  return 'is-slow'
}
</script>

<template>
  <!-- 将中断状态、续播位置和恢复操作集中在同一张深色毛玻璃卡片。 -->
  <div class="recovery-overlay">
    <section class="recovery-panel" aria-labelledby="recovery-title">
      <header class="recovery-header">
        <span class="recovery-status-icon" aria-hidden="true">
          <NIcon :size="20"><AlertCircleOutline /></NIcon>
        </span>
        <div class="recovery-title-wrap">
          <h2 id="recovery-title">{{ failure.positionSec < 0 ? '无法开始播放' : '播放中断' }}</h2>
          <div v-if="failure.positionSec >= 0" class="recovery-position">
            <NIcon :size="13" aria-hidden="true"><TimeOutline /></NIcon>
            <span>中断位置</span>
            <strong>{{ formatClock(failure.positionSec) }}</strong>
          </div>
        </div>
        <button type="button" class="recovery-close" aria-label="关闭播放器" title="关闭播放器" @click="emit('close')">
          <NIcon :size="17" aria-hidden="true"><CloseOutline /></NIcon>
        </button>
      </header>

      <div class="recovery-error-box">
        <p class="recovery-message selectable-text" role="alert">{{ failure.message }}</p>
      </div>

      <div v-if="installingAsset || installError" class="recovery-install-box">
        <template v-if="installingAsset">
          <div class="recovery-install-head">
            <span class="recovery-install-stage">{{ installStage || '正在下载缺失组件...' }}</span>
            <button type="button" class="recovery-install-cancel" @click="handleCancelInstall">取消</button>
          </div>
          <NProgress type="line" :percentage="installProgress" :show-indicator="true" />
        </template>
        <p v-else-if="installError" class="recovery-install-err">{{ installError }}</p>
      </div>

      <div class="recovery-actions">
        <button
          v-if="missingAsset"
          type="button"
          class="recovery-button primary"
          :disabled="installingAsset || retrying"
          @click="handleInstallMissingAsset"
        >
          <NIcon :size="16" aria-hidden="true"><CloudDownloadOutline /></NIcon>
          <span>
            {{
              installingAsset
                ? '正在补全组件…'
                : missingAsset === 'libass'
                  ? '一键补全 libass 并重播'
                  : '一键补全 FFmpeg 并重播'
            }}
          </span>
        </button>
        <button
          type="button"
          class="recovery-button"
          :class="missingAsset ? 'secondary' : 'primary'"
          :disabled="retrying || installingAsset"
          @click="emit('retry')"
        >
          <NIcon :size="16" :class="{ 'is-spinning': retrying }" aria-hidden="true"><SyncOutline /></NIcon>
          <span>{{ retrying ? '正在重试…' : '重试播放' }}</span>
        </button>
        <button
          v-if="failure.hasLocalCopy"
          type="button"
          class="recovery-button secondary"
          :disabled="retrying || installingAsset"
          @click="emit('retry', true)"
        >
          <NIcon :size="16" aria-hidden="true"><FolderOpenOutline /></NIcon>
          <span>播放本地副本</span>
        </button>
      </div>

      <div v-if="backupLines.length" class="recovery-lines">
        <div class="recovery-lines-head">
          <h3>切换备用线路（保留进度续播）</h3>
          <button
            type="button"
            class="recovery-probe-btn"
            :disabled="probing || retrying"
            @click="emit('probe')"
          >
            <NIcon :size="12"><SpeedometerOutline /></NIcon>
            <span>{{ probing ? '测速中…' : '测速' }}</span>
          </button>
        </div>

        <ul class="recovery-lines-sheet">
          <li v-for="line in backupLines" :key="line.id">
            <button type="button" class="recovery-line" :disabled="retrying" @click="emit('retry', false, line.id)">
              <span class="recovery-line-icon" aria-hidden="true">
                <NIcon :size="15"><GlobeOutline /></NIcon>
              </span>
              <span class="recovery-line-main">
                <span class="recovery-line-top">
                  <span class="recovery-line-name">{{ line.name || '备用线路' }}</span>
                </span>
                <span v-if="line.url" class="recovery-line-url">{{ shortHost(line.url) }}</span>
              </span>
              <span v-if="probeMap?.[line.id]" class="recovery-line-ping" :class="pingClass(probeMap[line.id])">
                {{ probeMap[line.id].ok ? `${probeMap[line.id].latencyMs}ms` : '不可达' }}
              </span>
              <NIcon :size="14" class="line-chevron" aria-hidden="true"><ChevronForwardOutline /></NIcon>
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
  background:
    radial-gradient(ellipse 65% 55% at 50% 34%, color-mix(in srgb, var(--accent, #818cf8) 12%, #131824), #090c12 72%);
  cursor: default;
}

.recovery-panel {
  flex: 0 1 440px;
  min-width: 0;
  margin: auto;
  padding: 22px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  border-radius: 20px;
  background: rgba(18, 22, 33, 0.88);
  backdrop-filter: blur(26px) saturate(150%);
  -webkit-backdrop-filter: blur(26px) saturate(150%);
  box-shadow: 0 28px 72px rgba(0, 0, 0, 0.48);
  color: #f1f5f9;
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.recovery-header {
  display: flex;
  align-items: center;
  gap: 12px;
}

.recovery-status-icon {
  display: grid;
  width: 40px;
  height: 40px;
  flex: none;
  place-items: center;
  border: 1px solid rgba(251, 191, 36, 0.28);
  border-radius: 12px;
  background: rgba(245, 158, 11, 0.14);
  color: #fbbf24;
}

.recovery-title-wrap {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.recovery-header h2 {
  margin: 0;
  font-size: 17px;
  font-weight: 700;
  line-height: 1.25;
  color: #f8fafc;
}

.recovery-position {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: rgba(203, 213, 225, 0.72);
  font-size: 12px;
  line-height: 1.4;
}

.recovery-position strong {
  color: #e2e8f0;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.recovery-close {
  display: grid;
  width: 30px;
  height: 30px;
  flex: none;
  place-items: center;
  border: 0;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.06);
  color: rgba(203, 213, 225, 0.78);
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.recovery-close:hover {
  background: rgba(255, 255, 255, 0.14);
  color: #ffffff;
}

.recovery-error-box {
  padding: 11px 13px;
  border-radius: 12px;
  border: 1px solid rgba(255, 255, 255, 0.08);
  background: rgba(255, 255, 255, 0.04);
}

.recovery-message {
  max-height: 5.2em;
  margin: 0;
  overflow: auto;
  overflow-wrap: anywhere;
  color: rgba(226, 232, 240, 0.86);
  font-size: 12.5px;
  line-height: 1.62;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.recovery-install-box {
  padding: 12px 14px;
  border-radius: 12px;
  border: 1px solid rgba(255, 255, 255, 0.1);
  background: rgba(255, 255, 255, 0.04);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.recovery-install-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.recovery-install-stage {
  font-size: 12px;
  color: #e2e8f0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.recovery-install-cancel {
  padding: 2px 8px;
  border-radius: 6px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: transparent;
  color: #94a3b8;
  font-size: 11.5px;
  cursor: pointer;
  flex-shrink: 0;
}

.recovery-install-cancel:hover {
  color: #f87171;
  border-color: rgba(248, 113, 113, 0.4);
}

.recovery-install-err {
  margin: 0;
  font-size: 12px;
  color: #fca5a5;
  line-height: 1.45;
}

.recovery-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.recovery-button {
  flex: 1 1 132px;
  min-height: 38px;
  padding: 0 14px;
  border: 1px solid transparent;
  border-radius: 11px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  transition: filter 0.15s ease, background-color 0.15s ease, border-color 0.15s ease;
}

.recovery-button.primary {
  background: var(--accent, #818cf8);
  color: #ffffff;
}

.recovery-button.primary:hover:not(:disabled) {
  filter: brightness(1.08);
}

.recovery-button.secondary {
  border-color: rgba(255, 255, 255, 0.12);
  background: rgba(255, 255, 255, 0.06);
  color: #e2e8f0;
}

.recovery-button.secondary:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.11);
  border-color: rgba(255, 255, 255, 0.2);
}

.recovery-panel button:disabled {
  opacity: 0.55;
  cursor: default;
}

.recovery-panel button:focus-visible {
  outline: 2px solid var(--accent, #818cf8);
  outline-offset: 2px;
}

.recovery-lines {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.recovery-lines-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.recovery-lines-head h3 {
  margin: 0;
  color: rgba(203, 213, 225, 0.72);
  font-size: 12px;
  font-weight: 600;
}

.recovery-probe-btn {
  height: 24px;
  padding: 0 9px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: rgba(255, 255, 255, 0.05);
  color: rgba(226, 232, 240, 0.85);
  font-size: 11px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  cursor: pointer;
  transition: background-color 0.14s ease, border-color 0.14s ease, color 0.14s ease;
}

.recovery-probe-btn:hover:not(:disabled) {
  border-color: color-mix(in srgb, var(--accent, #818cf8) 55%, transparent);
  color: #ffffff;
  background: color-mix(in srgb, var(--accent, #818cf8) 18%, transparent);
}

.recovery-lines-sheet {
  margin: 0;
  padding: 0;
  list-style: none;
  border-radius: 13px;
  border: 1px solid rgba(255, 255, 255, 0.1);
  background: rgba(255, 255, 255, 0.035);
  overflow: hidden;
}

.recovery-lines-sheet li + li {
  border-top: 1px solid rgba(255, 255, 255, 0.07);
}

.recovery-line {
  width: 100%;
  padding: 10px 12px;
  border: 0;
  background: transparent;
  color: #f1f5f9;
  display: flex;
  align-items: center;
  gap: 10px;
  text-align: left;
  cursor: pointer;
  transition: background-color 0.14s ease;
}

.recovery-line:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.06);
}

.recovery-line-icon {
  width: 28px;
  height: 28px;
  border-radius: 8px;
  background: color-mix(in srgb, var(--accent, #818cf8) 18%, transparent);
  color: var(--accent, #a5b4fc);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.recovery-line-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.recovery-line-top {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.recovery-line-name {
  font-size: 13px;
  font-weight: 600;
  color: #f8fafc;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}


.recovery-line-url {
  font-size: 11px;
  color: rgba(148, 163, 184, 0.85);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.recovery-line-ping {
  flex-shrink: 0;
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.recovery-line-ping.is-fast {
  color: #34d399;
  background: rgba(16, 185, 129, 0.16);
}

.recovery-line-ping.is-mid {
  color: #facc15;
  background: rgba(250, 204, 21, 0.14);
}

.recovery-line-ping.is-slow,
.recovery-line-ping.is-err {
  color: #f87171;
  background: rgba(248, 113, 113, 0.14);
}

.line-chevron {
  flex-shrink: 0;
  color: rgba(148, 163, 184, 0.72);
}

@media (prefers-reduced-motion: no-preference) {
  .is-spinning {
    animation: recovery-spin 0.9s linear infinite;
  }
}

@keyframes recovery-spin {
  to {
    transform: rotate(360deg);
  }
}
</style>
