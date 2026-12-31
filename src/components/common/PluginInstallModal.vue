<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useEventListener } from '@vueuse/core'
import { NIcon } from 'naive-ui'
import {
  ArchiveOutline,
  ArrowForwardOutline,
  ChatbubbleEllipsesOutline,
  CloseOutline,
  ColorPaletteOutline,
  DocumentTextOutline,
  ExtensionPuzzleOutline,
  PersonOutline,
  ServerOutline,
  ShieldCheckmarkOutline,
  SparklesOutline,
} from '@vicons/ionicons5'
import {
  pluginInstallDialogState,
  resolvePluginInstallDialog,
} from '../../composables/usePluginInstallDialog'
import { formatFileSize } from '../../utils/format'
import { isComposingKey } from '../../utils/keyboard'

const cancelButton = ref<HTMLButtonElement | null>(null)
const preview = computed(() => pluginInstallDialogState.preview)
const manifest = computed(() => preview.value?.manifest)

const pluginTypeMap: Record<string, { label: string; tone: string }> = {
  source: { label: '媒体源', tone: 'blue' },
  scraper: { label: '刮削源', tone: 'violet' },
  subtitle: { label: '字幕源', tone: 'emerald' },
  danmaku: { label: '弹幕源', tone: 'amber' },
  theme: { label: '主题换肤', tone: 'rose' },
  shader: { label: '着色器', tone: 'cyan' },
}

const typeMeta = computed(() => {
  const raw = (manifest.value?.type || '').toLowerCase()
  return pluginTypeMap[raw] || { label: manifest.value?.type || '扩展插件', tone: 'violet' }
})

const normalizedVersion = computed(() => {
  const v = (manifest.value?.version || '').trim()
  return v ? `v${v.replace(/^v/i, '')}` : '未知版本'
})

const normalizedInstalledVersion = computed(() => {
  const v = (preview.value?.installedVersion || '').trim()
  return v ? `v${v.replace(/^v/i, '')}` : ''
})

const fileSizeText = computed(() => {
  const size = preview.value?.fileSize || 0
  return size > 0 ? formatFileSize(size) : ''
})

watch(
  () => pluginInstallDialogState.show,
  async (show) => {
    if (!show) return
    await nextTick()
    if (pluginInstallDialogState.show) {
      cancelButton.value?.focus({ preventScroll: true })
    }
  },
  // 异步组件首次挂载时弹窗已经打开。
  { immediate: true },
)

useEventListener(window, 'keydown', (e: KeyboardEvent) => {
  if (!pluginInstallDialogState.show || e.defaultPrevented || isComposingKey(e)) return
  if (e.key === 'Escape') {
    e.preventDefault()
    resolvePluginInstallDialog(false)
  }
})
</script>

<template>
  <Teleport to="body">
    <Transition name="ak-plugin-modal-fade" :duration="180">
      <div
        v-if="pluginInstallDialogState.show && preview && manifest"
        class="ak-plugin-layer"
      >
        <div
          class="ak-plugin-mask"
          @mousedown="resolvePluginInstallDialog(false)"
        />
        <div
          class="ak-plugin-card"
          role="dialog"
          aria-modal="true"
          :aria-label="preview.installed ? '确认更新本地插件' : '确认安装本地插件'"
        >
          <button
            type="button"
            class="ak-plugin-close"
            aria-label="关闭"
            @click="resolvePluginInstallDialog(false)"
          >
            <NIcon :size="15"><CloseOutline /></NIcon>
          </button>

          <!-- 顶部插件图标与标题 -->
          <div class="ak-plugin-head">
            <div class="ak-plugin-avatar" :class="`tone-${typeMeta.tone}`">
              <img
                v-if="preview.iconDataUrl"
                :src="preview.iconDataUrl"
                :alt="manifest.name || manifest.id"
                class="ak-plugin-avatar-img"
              />
              <NIcon v-else :size="26">
                <ServerOutline v-if="manifest.type === 'source'" />
                <SparklesOutline v-else-if="manifest.type === 'scraper' || manifest.type === 'shader'" />
                <DocumentTextOutline v-else-if="manifest.type === 'subtitle'" />
                <ChatbubbleEllipsesOutline v-else-if="manifest.type === 'danmaku'" />
                <ColorPaletteOutline v-else-if="manifest.type === 'theme'" />
                <ExtensionPuzzleOutline v-else />
              </NIcon>
            </div>

            <div class="ak-plugin-title-col">
              <h3 class="ak-plugin-name">{{ manifest.name || manifest.id }}</h3>
              <div class="ak-plugin-badges">
                <span class="ak-plugin-badge type" :class="`tone-${typeMeta.tone}`">
                  {{ typeMeta.label }}
                </span>
                <span v-if="preview.installed" class="ak-plugin-badge version is-upgrade">
                  <span>{{ normalizedInstalledVersion || '旧版' }}</span>
                  <NIcon :size="11"><ArrowForwardOutline /></NIcon>
                  <span>{{ normalizedVersion }}</span>
                </span>
                <span v-else class="ak-plugin-badge version">
                  {{ normalizedVersion }}
                </span>
              </div>
            </div>
          </div>

          <!-- 插件简介 -->
          <p v-if="manifest.description" class="ak-plugin-desc">
            {{ manifest.description }}
          </p>

          <!-- 详细信息卡片 -->
          <div class="ak-plugin-meta-box">
            <div v-if="manifest.author" class="ak-plugin-meta-row">
              <span class="ak-plugin-meta-label">
                <NIcon :size="13"><PersonOutline /></NIcon>
                作者
              </span>
              <span class="ak-plugin-meta-val">{{ manifest.author }}</span>
            </div>
            <div class="ak-plugin-meta-row">
              <span class="ak-plugin-meta-label">
                <NIcon :size="13"><ExtensionPuzzleOutline /></NIcon>
                插件 ID
              </span>
              <code class="ak-plugin-meta-code" :title="manifest.id">{{ manifest.id }}</code>
            </div>
            <div class="ak-plugin-meta-row">
              <span class="ak-plugin-meta-label">
                <NIcon :size="13"><ArchiveOutline /></NIcon>
                安装包
              </span>
              <span class="ak-plugin-meta-val mono" :title="preview.fileName">
                {{ preview.fileName }}<template v-if="fileSizeText"> · {{ fileSizeText }}</template>
              </span>
            </div>
          </div>

          <!-- 安全提示条 -->
          <div class="ak-plugin-notice">
            <NIcon :size="15" class="ak-plugin-notice-icon"><ShieldCheckmarkOutline /></NIcon>
            <span>
              <template v-if="preview.installed">
                将覆盖当前已安装版本并保留插件配置，请仅安装来源可信的插件包。
              </template>
              <template v-else>
                本地来源插件包，请确认文件来源可信后再继续安装。
              </template>
            </span>
          </div>

          <!-- 底部操作按钮 -->
          <div class="ak-plugin-actions">
            <button
              ref="cancelButton"
              type="button"
              class="ak-plugin-btn secondary"
              @click="resolvePluginInstallDialog(false)"
            >
              取消
            </button>
            <button
              type="button"
              class="ak-plugin-btn primary"
              @click="resolvePluginInstallDialog(true)"
            >
              {{ preview.installed ? '确认覆盖更新' : '确认安装' }}
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.ak-plugin-layer {
  position: fixed;
  inset: 0;
  z-index: 9600;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.ak-plugin-mask {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.32);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
}

:root[data-appearance="dark"] .ak-plugin-mask {
  background: rgba(6, 10, 18, 0.56);
}

.ak-plugin-card {
  position: relative;
  z-index: 1;
  width: 100%;
  max-width: 448px;
  padding: 22px 22px 18px;
  border-radius: 20px;
  color: var(--ink-primary);
  background: var(--bg-modal-surface, rgba(255, 255, 255, 0.92));
  border: 1px solid var(--border-subtle, rgba(15, 23, 42, 0.08));
  box-shadow: 0 24px 60px rgba(15, 23, 42, 0.16);
  backdrop-filter: blur(28px) saturate(170%);
  -webkit-backdrop-filter: blur(28px) saturate(170%);
  display: flex;
  flex-direction: column;
  gap: 14px;
}

:root[data-appearance="dark"] .ak-plugin-card {
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.48);
}

.ak-plugin-close {
  position: absolute;
  top: 14px;
  right: 14px;
  width: 28px;
  height: 28px;
  border-radius: 8px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.ak-plugin-close:hover {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.ak-plugin-head {
  display: flex;
  align-items: center;
  gap: 14px;
  padding-right: 26px;
}

.ak-plugin-avatar {
  width: 54px;
  height: 54px;
  border-radius: 14px;
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 1px solid var(--border-subtle);
  background: var(--accent-soft);
  color: var(--accent);
  overflow: hidden;
  box-shadow: 0 6px 16px rgba(99, 102, 241, 0.12);
}

.ak-plugin-avatar.tone-blue {
  background: rgba(59, 130, 246, 0.12);
  color: #3b82f6;
}
.ak-plugin-avatar.tone-emerald {
  background: rgba(16, 185, 129, 0.12);
  color: #10b981;
}
.ak-plugin-avatar.tone-amber {
  background: rgba(245, 158, 11, 0.14);
  color: #f59e0b;
}
.ak-plugin-avatar.tone-rose {
  background: rgba(244, 63, 94, 0.12);
  color: #f43f5e;
}
.ak-plugin-avatar.tone-cyan {
  background: rgba(6, 182, 212, 0.12);
  color: #06b6d4;
}

.ak-plugin-avatar-img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.ak-plugin-title-col {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.ak-plugin-name {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
  line-height: 1.3;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ak-plugin-badges {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.ak-plugin-badge {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  line-height: 1.5;
}

.ak-plugin-badge.type {
  background: var(--accent-soft);
  color: var(--accent);
}
.ak-plugin-badge.type.tone-blue {
  background: rgba(59, 130, 246, 0.12);
  color: #3b82f6;
}
.ak-plugin-badge.type.tone-emerald {
  background: rgba(16, 185, 129, 0.12);
  color: #10b981;
}
.ak-plugin-badge.type.tone-amber {
  background: rgba(245, 158, 11, 0.14);
  color: #d97706;
}
.ak-plugin-badge.type.tone-rose {
  background: rgba(244, 63, 94, 0.12);
  color: #e11d48;
}
.ak-plugin-badge.type.tone-cyan {
  background: rgba(6, 182, 212, 0.12);
  color: #0891b2;
}

.ak-plugin-badge.version {
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.ak-plugin-badge.version.is-upgrade {
  background: rgba(16, 185, 129, 0.12);
  color: #10b981;
}

.ak-plugin-desc {
  margin: 0;
  font-size: 13px;
  line-height: 1.6;
  color: var(--ink-secondary);
  display: -webkit-box;
  -webkit-line-clamp: 3;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.ak-plugin-meta-box {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 11px 13px;
  border-radius: 12px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-nav-hover);
}

.ak-plugin-meta-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  font-size: 12px;
}

.ak-plugin-meta-label {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: var(--ink-muted);
  flex-shrink: 0;
}

.ak-plugin-meta-val,
.ak-plugin-meta-code {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--ink-primary);
  font-weight: 500;
}

.ak-plugin-meta-code,
.ak-plugin-meta-val.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11.5px;
  color: var(--ink-secondary);
}

.ak-plugin-notice {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 9px 11px;
  border-radius: 10px;
  background: rgba(245, 158, 11, 0.1);
  border: 1px solid rgba(245, 158, 11, 0.22);
  color: var(--ink-secondary);
  font-size: 12px;
  line-height: 1.5;
}

.ak-plugin-notice-icon {
  color: #f59e0b;
  flex-shrink: 0;
  margin-top: 1px;
}

.ak-plugin-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  margin-top: 2px;
}

.ak-plugin-btn {
  height: 34px;
  padding: 0 16px;
  border-radius: 10px;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  border: 1px solid transparent;
  transition: transform 0.12s ease, background-color 0.15s ease, border-color 0.15s ease, opacity 0.15s ease;
}

.ak-plugin-btn:active {
  transform: scale(0.98);
}

.ak-plugin-btn.secondary {
  background: var(--bg-nav-hover);
  border-color: var(--border-subtle);
  color: var(--ink-secondary);
}

.ak-plugin-btn.secondary:hover {
  color: var(--ink-primary);
  border-color: var(--border-strong);
}

.ak-plugin-btn.primary {
  background: var(--accent);
  color: #fff;
  box-shadow: 0 6px 16px rgba(99, 102, 241, 0.26);
}

.ak-plugin-btn.primary:hover {
  filter: brightness(1.06);
}

.ak-plugin-modal-fade-enter-active .ak-plugin-mask,
.ak-plugin-modal-fade-leave-active .ak-plugin-mask {
  transition: opacity 0.18s ease;
}
.ak-plugin-modal-fade-enter-active .ak-plugin-card,
.ak-plugin-modal-fade-leave-active .ak-plugin-card {
  transition: transform 0.18s cubic-bezier(0.16, 1, 0.3, 1), opacity 0.18s ease;
}
.ak-plugin-modal-fade-enter-from .ak-plugin-mask,
.ak-plugin-modal-fade-leave-to .ak-plugin-mask {
  opacity: 0;
}
.ak-plugin-modal-fade-enter-from .ak-plugin-card,
.ak-plugin-modal-fade-leave-to .ak-plugin-card {
  transform: scale(0.96) translateY(6px);
  opacity: 0;
}
</style>
