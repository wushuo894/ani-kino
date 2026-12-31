<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useEventListener } from '@vueuse/core'
import { NIcon } from 'naive-ui'
import {
  CheckmarkOutline,
  CloseOutline,
  CloudDownloadOutline,
  DocumentTextOutline,
  ImagesOutline,
  LockOpenOutline,
  SparklesOutline,
} from '@vicons/ionicons5'
import type { ForceScrapeOptions } from '../../mygo'
import { isComposingKey } from '../../utils/keyboard'

const props = defineProps<{
  show: boolean
  title: string
  submitting: boolean
  showIncludeLocked?: boolean
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  confirm: [options: ForceScrapeOptions]
}>()

const opts = ref<ForceScrapeOptions>({
  overwriteMetadata: true,
  overwriteNfo: false,
  overwriteImages: false,
  includeLocked: false,
})

watch(
  () => props.show,
  (vis) => {
    if (!vis) return
    opts.value = {
      overwriteMetadata: true,
      overwriteNfo: false,
      overwriteImages: false,
      includeLocked: false,
    }
  },
  // 异步组件首次挂载时弹窗已经打开。
  { immediate: true },
)

const selectedCount = computed(() => {
  let n = 0
  if (opts.value.overwriteMetadata) n++
  if (opts.value.overwriteNfo) n++
  if (opts.value.overwriteImages) n++
  return n
})

const hasSelection = computed(() => selectedCount.value > 0)

function handleClose() {
  if (props.submitting) return
  emit('update:show', false)
}

function handleConfirm() {
  if (!hasSelection.value || props.submitting) return
  emit('confirm', { ...opts.value })
}

useEventListener(window, 'keydown', (e: KeyboardEvent) => {
  if (!props.show || e.defaultPrevented || isComposingKey(e)) return
  if (e.key === 'Escape') {
    e.preventDefault()
    handleClose()
  }
})
</script>

<template>
  <Teleport to="body">
    <Transition name="fs-modal-fade" :duration="180">
      <div v-if="show" class="fs-layer">
        <div class="fs-mask" @mousedown="handleClose" />
        <div class="fs-card" role="dialog" aria-modal="true" :aria-label="title">
          <button
            type="button"
            class="fs-close"
            :disabled="submitting"
            aria-label="关闭"
            @click="handleClose"
          >
            <NIcon :size="15"><CloseOutline /></NIcon>
          </button>

          <div class="fs-head">
            <div class="fs-icon">
              <NIcon :size="20"><SparklesOutline /></NIcon>
            </div>
            <div class="fs-head-copy">
              <h3 class="fs-title">{{ title }}</h3>
              <p class="fs-sub">勾选需要重新拉取或覆盖的刮削内容</p>
            </div>
          </div>

          <div class="fs-options">
            <button
              type="button"
              class="fs-opt-card"
              :class="{ active: opts.overwriteMetadata }"
              role="checkbox"
              :aria-checked="opts.overwriteMetadata"
              :disabled="submitting"
              @click="opts.overwriteMetadata = !opts.overwriteMetadata"
            >
              <div class="fs-opt-ico">
                <NIcon :size="16"><CloudDownloadOutline /></NIcon>
              </div>
              <div class="fs-opt-text">
                <div class="fs-opt-title">强制重新拉取元数据</div>
                <div class="fs-opt-sub">忽略增量跳过与冷却期，从 TMDB 重新更新简介、评分与分集标题</div>
              </div>
              <span class="fs-check" :class="{ checked: opts.overwriteMetadata }">
                <NIcon v-if="opts.overwriteMetadata" :size="12"><CheckmarkOutline /></NIcon>
              </span>
            </button>

            <button
              type="button"
              class="fs-opt-card"
              :class="{ active: opts.overwriteNfo }"
              role="checkbox"
              :aria-checked="opts.overwriteNfo"
              :disabled="submitting"
              @click="opts.overwriteNfo = !opts.overwriteNfo"
            >
              <div class="fs-opt-ico">
                <NIcon :size="16"><DocumentTextOutline /></NIcon>
              </div>
              <div class="fs-opt-text">
                <div class="fs-opt-title">强制覆盖本地 .nfo</div>
                <div class="fs-opt-sub">重新生成并覆盖作品目录中的 movie.nfo / tvshow.nfo</div>
              </div>
              <span class="fs-check" :class="{ checked: opts.overwriteNfo }">
                <NIcon v-if="opts.overwriteNfo" :size="12"><CheckmarkOutline /></NIcon>
              </span>
            </button>

            <button
              type="button"
              class="fs-opt-card"
              :class="{ active: opts.overwriteImages }"
              role="checkbox"
              :aria-checked="opts.overwriteImages"
              :disabled="submitting"
              @click="opts.overwriteImages = !opts.overwriteImages"
            >
              <div class="fs-opt-ico">
                <NIcon :size="16"><ImagesOutline /></NIcon>
              </div>
              <div class="fs-opt-text">
                <div class="fs-opt-title">强制覆盖图片</div>
                <div class="fs-opt-sub">重新下载并覆盖海报（poster）、剧照（fanart）与分集封面</div>
              </div>
              <span class="fs-check" :class="{ checked: opts.overwriteImages }">
                <NIcon v-if="opts.overwriteImages" :size="12"><CheckmarkOutline /></NIcon>
              </span>
            </button>

            <div v-if="showIncludeLocked" class="fs-divider" />

            <button
              v-if="showIncludeLocked"
              type="button"
              class="fs-opt-card is-warn"
              :class="{ active: opts.includeLocked }"
              role="checkbox"
              :aria-checked="opts.includeLocked"
              :disabled="submitting"
              @click="opts.includeLocked = !opts.includeLocked"
            >
              <div class="fs-opt-ico">
                <NIcon :size="16"><LockOpenOutline /></NIcon>
              </div>
              <div class="fs-opt-text">
                <div class="fs-opt-title">包含已手动锁定的作品</div>
                <div class="fs-opt-sub">默认跳过此前手动指定 TMDB ID 的条目，防止误覆盖</div>
              </div>
              <span class="fs-check" :class="{ checked: opts.includeLocked }">
                <NIcon v-if="opts.includeLocked" :size="12"><CheckmarkOutline /></NIcon>
              </span>
            </button>
          </div>

          <div class="fs-footer">
            <span class="fs-hint">
              {{ hasSelection ? `已选择 ${selectedCount} 项覆盖操作` : '请至少选择一项操作' }}
            </span>
            <div class="fs-actions">
              <button type="button" class="fs-btn ghost" :disabled="submitting" @click="handleClose">
                取消
              </button>
              <button
                type="button"
                class="fs-btn primary"
                :disabled="!hasSelection || submitting"
                @click="handleConfirm"
              >
                <NIcon :size="14"><SparklesOutline /></NIcon>
                <span>{{ submitting ? '正在启动…' : '开始刮削' }}</span>
              </button>
            </div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.fs-layer {
  position: fixed;
  inset: 0;
  z-index: 3300;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.fs-mask {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.32);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
}

:root[data-appearance="dark"] .fs-mask {
  background: rgba(6, 10, 18, 0.56);
}

.fs-card {
  position: relative;
  z-index: 1;
  width: 468px;
  max-width: 92vw;
  border-radius: 20px;
  padding: 22px 22px 18px;
  color: var(--ink-primary);
  background: var(--bg-modal-surface, rgba(255, 255, 255, 0.92));
  border: 1px solid var(--border-subtle, rgba(15, 23, 42, 0.08));
  backdrop-filter: blur(28px) saturate(170%);
  -webkit-backdrop-filter: blur(28px) saturate(170%);
  box-shadow: 0 24px 60px rgba(15, 23, 42, 0.16);
  display: flex;
  flex-direction: column;
  gap: 16px;
}

:root[data-appearance="dark"] .fs-card {
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.48);
}

.fs-close {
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

.fs-close:hover:not(:disabled) {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.fs-head {
  display: flex;
  align-items: center;
  gap: 13px;
  padding-right: 26px;
}

.fs-icon {
  width: 42px;
  height: 42px;
  border-radius: 13px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--accent, #818cf8);
  background: radial-gradient(circle at 30% 30%, var(--accent-soft, rgba(99, 102, 241, 0.24)), rgba(99, 102, 241, 0.06));
  border: 1px solid color-mix(in srgb, var(--accent, #6366f1) 24%, transparent);
}

.fs-head-copy {
  min-width: 0;
}

.fs-title {
  margin: 0;
  font-size: 15.5px;
  font-weight: 700;
  line-height: 1.3;
  letter-spacing: -0.01em;
}

.fs-sub {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--ink-muted);
  line-height: 1.4;
}

.fs-options {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.fs-divider {
  height: 1px;
  margin: 2px 0;
  background: var(--border-subtle);
}

.fs-opt-card {
  width: 100%;
  text-align: left;
  display: flex;
  align-items: flex-start;
  gap: 11px;
  padding: 11px 12px;
  border-radius: 13px;
  border: 1px solid var(--border-subtle);
  background: color-mix(in srgb, var(--bg-nav-hover) 62%, transparent);
  color: inherit;
  cursor: pointer;
  transition: border-color 0.16s ease, background-color 0.16s ease, transform 0.14s ease;
}

.fs-opt-card:hover:not(:disabled) {
  border-color: var(--border-strong);
  background: var(--bg-nav-hover);
}

.fs-opt-card.active {
  border-color: color-mix(in srgb, var(--accent, #6366f1) 46%, transparent);
  background: color-mix(in srgb, var(--accent, #6366f1) 9%, transparent);
}

.fs-opt-card.is-warn.active {
  border-color: rgba(245, 158, 11, 0.45);
  background: rgba(245, 158, 11, 0.08);
}

.fs-opt-card:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.fs-opt-ico {
  width: 30px;
  height: 30px;
  border-radius: 9px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--ink-muted);
  background: color-mix(in srgb, var(--ink-primary) 5%, transparent);
  transition: color 0.16s ease, background-color 0.16s ease;
}

.fs-opt-card.active .fs-opt-ico {
  color: var(--accent, #6366f1);
  background: color-mix(in srgb, var(--accent, #6366f1) 14%, transparent);
}

.fs-opt-card.is-warn.active .fs-opt-ico {
  color: #f59e0b;
  background: rgba(245, 158, 11, 0.16);
}

.fs-opt-text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.fs-opt-title {
  font-size: 13px;
  font-weight: 650;
  color: var(--ink-primary);
  line-height: 1.35;
}

.fs-opt-sub {
  font-size: 11.5px;
  color: var(--ink-muted);
  line-height: 1.45;
}

.fs-check {
  width: 18px;
  height: 18px;
  margin-top: 2px;
  border-radius: 6px;
  flex-shrink: 0;
  border: 1.5px solid var(--border-strong);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: #fff;
  transition: background-color 0.16s ease, border-color 0.16s ease;
}

.fs-check.checked {
  background: var(--accent, #6366f1);
  border-color: var(--accent, #6366f1);
}

.fs-opt-card.is-warn .fs-check.checked {
  background: #f59e0b;
  border-color: #f59e0b;
}

.fs-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding-top: 2px;
}

.fs-hint {
  font-size: 12px;
  color: var(--ink-muted);
}

.fs-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.fs-btn {
  height: 34px;
  padding: 0 15px;
  border-radius: 10px;
  font-size: 13px;
  font-weight: 600;
  border: 1px solid transparent;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease, filter 0.15s ease, opacity 0.15s ease;
}

.fs-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.fs-btn.ghost {
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  border-color: var(--border-subtle);
}

.fs-btn.ghost:hover:not(:disabled) {
  color: var(--ink-primary);
  border-color: var(--border-strong);
}

.fs-btn.primary {
  background: var(--accent, #6366f1);
  color: #fff;
  box-shadow: 0 8px 20px rgba(99, 102, 241, 0.28);
}

.fs-btn.primary:hover:not(:disabled) {
  filter: brightness(1.06);
}

.fs-modal-fade-enter-active .fs-mask,
.fs-modal-fade-leave-active .fs-mask {
  transition: opacity 0.18s ease;
}

.fs-modal-fade-enter-active .fs-card,
.fs-modal-fade-leave-active .fs-card {
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease;
}

.fs-modal-fade-enter-from .fs-mask,
.fs-modal-fade-leave-to .fs-mask {
  opacity: 0;
}

.fs-modal-fade-enter-from .fs-card,
.fs-modal-fade-leave-to .fs-card {
  opacity: 0;
  transform: scale(0.96) translateY(6px);
}
</style>
