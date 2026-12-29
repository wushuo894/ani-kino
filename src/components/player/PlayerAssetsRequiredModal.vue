<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { NIcon, NProgress } from 'naive-ui'
import {
  AlertCircleOutline,
  CheckmarkCircle,
  CloseOutline,
  CloudDownloadOutline,
  CloudUploadOutline,
  HardwareChipOutline,
} from '@vicons/ionicons5'
import { App, type PlayerRuntimeStatus } from '../../mygo'
import {
  arePlayerAssetsComplete,
  getRequiredPlayerAssets,
  isAVPlayerPreferred,
} from '../../utils/playerAssets'
import PlayerAssetGuideModal from '../settings/PlayerAssetGuideModal.vue'

const props = defineProps<{
  show: boolean
  status: PlayerRuntimeStatus | null
  targetTitle?: string
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  'status-updated': [status: PlayerRuntimeStatus]
  ready: [status: PlayerRuntimeStatus]
}>()

const localStatus = ref<PlayerRuntimeStatus | null>(props.status)
const downloading = ref(false)
const downloadStage = ref('')
const downloadProgress = ref(0)
const downloadError = ref('')
const showManualImport = ref(false)
let pollTimer: ReturnType<typeof setInterval> | null = null

const isAV = computed(() => isAVPlayerPreferred(localStatus.value))
const engineLabel = computed(() => (isAV.value ? 'AVPlayer 原生内核' : 'libmpv 播放内核'))
const assetItems = computed(() => getRequiredPlayerAssets(localStatus.value))
const missingItems = computed(() => assetItems.value.filter(item => !item.ready))
const allReady = computed(() => arePlayerAssetsComplete(localStatus.value))

watch(
  () => props.status,
  (st) => {
    if (st) localStatus.value = st
  },
)

watch(
  () => props.show,
  async (visible) => {
    if (!visible) {
      stopPoll()
      return
    }
    downloadError.value = ''
    try {
      const st = await App.getPlayerStatus()
      applyStatus(st)
      if (arePlayerAssetsComplete(st)) {
        finishAndPlay(st)
        return
      }
      if (st.downloading) {
        downloading.value = true
        downloadStage.value = st.downloadStage || '正在下载播放组件...'
        downloadProgress.value = st.downloadProgress || 0
        startPoll()
      }
    } catch {
      // 沿用已有快照
    }
  },
)

onBeforeUnmount(() => {
  stopPoll()
})

function applyStatus(st: PlayerRuntimeStatus) {
  localStatus.value = st
  emit('status-updated', st)
}

function stopPoll() {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

function finishAndPlay(st: PlayerRuntimeStatus) {
  stopPoll()
  downloading.value = false
  emit('ready', st)
  emit('update:show', false)
}

function startPoll() {
  stopPoll()
  pollTimer = setInterval(async () => {
    try {
      const st = await App.getPlayerStatus()
      applyStatus(st)
      downloadStage.value = st.downloadStage || downloadStage.value
      downloadProgress.value = st.downloadProgress || downloadProgress.value
      if (!st.downloading) {
        stopPoll()
        downloading.value = false
        if (st.downloadError) {
          downloadError.value = st.downloadError
          return
        }
        if (arePlayerAssetsComplete(st)) {
          finishAndPlay(st)
        } else {
          downloadError.value = '下载已完成，但仍有组件未检测到，请重试或使用手动导入'
        }
      }
    } catch {
      // 忽略单次轮询抖动
    }
  }, 400)
}

async function handleOneClickComplete() {
  if (downloading.value) return
  const st = localStatus.value
  if (st && arePlayerAssetsComplete(st)) {
    finishAndPlay(st)
    return
  }

  downloading.value = true
  downloadError.value = ''
  downloadProgress.value = 2
  downloadStage.value = isAV.value
    ? '正在准备补全 AVPlayer 辅助组件...'
    : '正在准备补全 libmpv 内核与辅助组件...'

  try {
    if (isAV.value) {
      // AVPlayer 缺少 libass 时走瘦身补全（跳过用不到的 Anime4K 着色器）
      if (!st?.libassReady) {
        await App.downloadPlayerAVLibass()
      } else {
        await App.downloadPlayerAVAssets()
      }
    } else {
      await App.downloadPlayerAssets()
    }
    startPoll()
  } catch (err: any) {
    downloading.value = false
    downloadError.value = err?.message || '启动组件下载失败'
  }
}

async function handleCancelDownload() {
  stopPoll()
  downloading.value = false
  downloadStage.value = ''
  downloadProgress.value = 0
  try {
    await App.cancelPlayerDownload()
  } catch {
    // 忽略取消异常
  }
}

function handleClose() {
  if (downloading.value) return
  stopPoll()
  emit('update:show', false)
}

function handleManualStatusUpdated(st: PlayerRuntimeStatus) {
  applyStatus(st)
  downloadError.value = ''
  if (arePlayerAssetsComplete(st)) {
    showManualImport.value = false
    finishAndPlay(st)
  }
}
</script>

<template>
  <Teleport to="body">
    <Transition name="assets-modal-fade">
      <div
        v-if="show"
        class="assets-modal-mask"
        @mousedown.self="handleClose"
      >
        <div class="assets-modal-card" role="dialog" aria-modal="true" aria-labelledby="assets-modal-title">
          <button
            type="button"
            class="assets-modal-close"
            :disabled="downloading"
            aria-label="关闭"
            @click="handleClose"
          >
            <NIcon :size="15"><CloseOutline /></NIcon>
          </button>

          <div class="assets-modal-head">
            <div class="assets-modal-icon">
              <NIcon :size="20"><HardwareChipOutline /></NIcon>
            </div>
            <div class="assets-modal-head-text">
              <h3 id="assets-modal-title" class="assets-modal-title">播放前需补全运行组件</h3>
              <p class="assets-modal-sub">
                当前使用 <strong>{{ engineLabel }}</strong>，还缺少 {{ missingItems.length }} 项必需组件，补全后将自动进入播放{{ targetTitle ? `「${targetTitle}」` : '' }}。
              </p>
            </div>
          </div>

          <div class="assets-checklist">
            <div
              v-for="item in assetItems"
              :key="item.key"
              class="assets-item"
              :class="item.ready ? 'is-ready' : 'is-missing'"
            >
              <div class="assets-item-main">
                <span class="assets-item-icon" aria-hidden="true">
                  <NIcon :size="16">
                    <CheckmarkCircle v-if="item.ready" />
                    <AlertCircleOutline v-else />
                  </NIcon>
                </span>
                <div class="assets-item-info">
                  <div class="assets-item-name">{{ item.name }}</div>
                  <div class="assets-item-desc">{{ item.desc }}</div>
                </div>
              </div>
              <span class="assets-item-badge">
                {{ item.ready ? '已就绪' : '未安装' }}
              </span>
            </div>
          </div>

          <div v-if="downloading" class="assets-progress-box">
            <div class="assets-progress-head">
              <span class="assets-progress-stage">{{ downloadStage || '正在下载组件...' }}</span>
            </div>
            <NProgress type="line" :percentage="downloadProgress" :show-indicator="true" />
          </div>

          <div v-else-if="downloadError" class="assets-error-box" role="alert">
            {{ downloadError }}
          </div>

          <div class="assets-modal-footer">
            <button
              type="button"
              class="assets-btn subtle"
              :disabled="downloading"
              @click="showManualImport = true"
            >
              <NIcon :size="15"><CloudUploadOutline /></NIcon>
              <span>手动导入</span>
            </button>

            <div class="assets-footer-right">
              <button
                v-if="downloading"
                type="button"
                class="assets-btn danger"
                @click="handleCancelDownload"
              >
                取消下载
              </button>
              <template v-else>
                <button
                  type="button"
                  class="assets-btn ghost"
                  @click="handleClose"
                >
                  稍后再说
                </button>
                <button
                  type="button"
                  class="assets-btn primary"
                  @click="handleOneClickComplete"
                >
                  <NIcon :size="15"><CloudDownloadOutline /></NIcon>
                  <span>{{ allReady ? '立即播放' : downloadError ? '重试一键补全' : '一键补全并播放' }}</span>
                </button>
              </template>
            </div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>

  <PlayerAssetGuideModal
    v-model:show="showManualImport"
    :status="localStatus"
    :is-av-player="isAV"
    @status-updated="handleManualStatusUpdated"
  />
</template>

<style scoped>
.assets-modal-mask {
  position: fixed;
  inset: 0;
  z-index: 1800;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
  background: rgba(15, 23, 42, 0.34);
  backdrop-filter: blur(12px);
  -webkit-backdrop-filter: blur(12px);
}

:root[data-appearance="dark"] .assets-modal-mask {
  background: rgba(5, 8, 16, 0.62);
}

.assets-modal-card {
  position: relative;
  width: min(480px, 100%);
  padding: 22px 22px 20px;
  border-radius: 20px;
  background: var(--bg-modal-surface, rgba(255, 255, 255, 0.92));
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(28px) saturate(170%);
  -webkit-backdrop-filter: blur(28px) saturate(170%);
  box-shadow:
    0 24px 64px rgba(15, 23, 42, 0.16),
    0 4px 16px rgba(15, 23, 42, 0.06);
  color: var(--ink-primary);
  display: flex;
  flex-direction: column;
  gap: 16px;
}

:root[data-appearance="dark"] .assets-modal-card {
  box-shadow:
    0 32px 80px rgba(0, 0, 0, 0.52),
    0 2px 10px rgba(0, 0, 0, 0.22);
}

.assets-modal-close {
  position: absolute;
  top: 14px;
  right: 14px;
  width: 28px;
  height: 28px;
  border-radius: 50%;
  border: none;
  background: var(--bg-nav-hover);
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background 0.16s ease, color 0.16s ease;
}

.assets-modal-close:hover:not(:disabled) {
  background: color-mix(in srgb, var(--ink-primary) 10%, transparent);
  color: var(--ink-primary);
}

.assets-modal-close:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.assets-modal-head {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding-right: 26px;
}

.assets-modal-icon {
  width: 38px;
  height: 38px;
  border-radius: 11px;
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: color-mix(in srgb, var(--accent, #6366f1) 16%, transparent);
  color: var(--accent, #818cf8);
}

.assets-modal-head-text {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.assets-modal-title {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
  line-height: 1.3;
  color: var(--ink-primary);
}

.assets-modal-sub {
  margin: 0;
  font-size: 12.5px;
  line-height: 1.5;
  color: var(--ink-secondary);
}

.assets-modal-sub strong {
  color: var(--ink-primary);
  font-weight: 600;
}

.assets-checklist {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.assets-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 12px;
  border-radius: 12px;
  background: var(--bg-surface, rgba(255, 255, 255, 0.04));
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
}

.assets-item.is-missing {
  border-color: color-mix(in srgb, #f59e0b 32%, var(--border-subtle, rgba(255, 255, 255, 0.1)));
  background: color-mix(in srgb, #f59e0b 7%, var(--bg-surface, rgba(255, 255, 255, 0.03)));
}

.assets-item-main {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.assets-item-icon {
  display: inline-flex;
  flex-shrink: 0;
}

.assets-item.is-ready .assets-item-icon {
  color: #22c55e;
}

.assets-item.is-missing .assets-item-icon {
  color: #f59e0b;
}

.assets-item-info {
  min-width: 0;
}

.assets-item-name {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
  line-height: 1.3;
}

.assets-item-desc {
  font-size: 11.5px;
  color: var(--ink-muted);
  line-height: 1.4;
  margin-top: 1px;
}

.assets-item-badge {
  flex-shrink: 0;
  font-size: 11.5px;
  font-weight: 600;
  padding: 3px 8px;
  border-radius: 999px;
}

.assets-item.is-ready .assets-item-badge {
  color: #22c55e;
  background: color-mix(in srgb, #22c55e 14%, transparent);
}

.assets-item.is-missing .assets-item-badge {
  color: #f59e0b;
  background: color-mix(in srgb, #f59e0b 16%, transparent);
}

.assets-progress-box {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 10px 12px;
  border-radius: 12px;
  background: var(--bg-surface, rgba(255, 255, 255, 0.04));
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
}

.assets-progress-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.assets-progress-stage {
  font-size: 12px;
  color: var(--ink-secondary);
  line-height: 1.4;
}

.assets-error-box {
  padding: 10px 12px;
  border-radius: 10px;
  font-size: 12px;
  line-height: 1.5;
  color: #f87171;
  background: color-mix(in srgb, #ef4444 12%, transparent);
  border: 1px solid color-mix(in srgb, #ef4444 28%, transparent);
}

.assets-modal-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding-top: 2px;
}

.assets-footer-right {
  display: flex;
  align-items: center;
  gap: 8px;
}

.assets-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  height: 34px;
  padding: 0 14px;
  border-radius: 10px;
  font-size: 13px;
  font-weight: 600;
  border: none;
  cursor: pointer;
  transition: opacity 0.16s ease, background 0.16s ease, transform 0.12s ease;
}

.assets-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.assets-btn.primary {
  background: var(--accent, #6366f1);
  color: #ffffff;
}

.assets-btn.primary:hover:not(:disabled) {
  filter: brightness(1.08);
}

.assets-btn.ghost {
  background: transparent;
  color: var(--ink-secondary);
}

.assets-btn.ghost:hover:not(:disabled) {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.assets-btn.subtle {
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  border: 1px solid var(--border-subtle);
}

.assets-btn.subtle:hover:not(:disabled) {
  background: color-mix(in srgb, var(--ink-primary) 10%, transparent);
  color: var(--ink-primary);
}

.assets-btn.danger {
  background: color-mix(in srgb, #ef4444 16%, transparent);
  color: #f87171;
}

.assets-btn.danger:hover:not(:disabled) {
  background: color-mix(in srgb, #ef4444 24%, transparent);
}

.assets-modal-fade-enter-active,
.assets-modal-fade-leave-active {
  transition: opacity 0.18s ease;
}

.assets-modal-fade-enter-from,
.assets-modal-fade-leave-to {
  opacity: 0;
}
</style>
