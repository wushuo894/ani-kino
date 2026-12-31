<script setup lang="ts">
import { ref, watch } from 'vue'
import { useEventListener } from '@vueuse/core'
import { NIcon } from 'naive-ui'
import {
  CheckmarkOutline,
  CloseOutline,
  DocumentTextOutline,
  ImagesOutline,
  ShieldCheckmarkOutline,
  TrashOutline,
} from '@vicons/ionicons5'
import { isComposingKey } from '../../utils/keyboard'

const props = defineProps<{
  show: boolean
  title: string
  subTitle?: string
  submitting?: boolean
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  confirm: [payload: { deleteNfo: boolean; deleteImages: boolean }]
}>()

const deleteNfo = ref(true)
const deleteImages = ref(true)

watch(
  () => props.show,
  (visible) => {
    if (visible) {
      deleteNfo.value = true
      deleteImages.value = true
    }
  },
  // 异步组件首次挂载时弹窗已经打开。
  { immediate: true },
)

function handleClose() {
  if (props.submitting) return
  emit('update:show', false)
}

function handleConfirm() {
  if (props.submitting || (!deleteNfo.value && !deleteImages.value)) return
  emit('confirm', {
    deleteNfo: deleteNfo.value,
    deleteImages: deleteImages.value,
  })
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
    <Transition name="dm-modal-fade" :duration="180">
      <div v-if="show" class="dm-layer">
        <div class="dm-mask" @mousedown="handleClose" />
        <div class="dm-card" role="dialog" aria-modal="true" :aria-label="title">
          <button
            type="button"
            class="dm-close"
            :disabled="submitting"
            aria-label="关闭"
            @click="handleClose"
          >
            <NIcon :size="15"><CloseOutline /></NIcon>
          </button>

          <div class="dm-head">
            <div class="dm-icon">
              <NIcon :size="20"><TrashOutline /></NIcon>
            </div>
            <div class="dm-head-copy">
              <h3 class="dm-title">{{ title }}</h3>
              <p v-if="subTitle" class="dm-sub">{{ subTitle }}</p>
            </div>
          </div>

          <div class="dm-notice">
            <NIcon :size="16" class="dm-notice-ico"><ShieldCheckmarkOutline /></NIcon>
            <span>仅删除磁盘上的刮削元数据文件，绝不会删除任何视频、外挂字幕或弹幕文件。</span>
          </div>

          <div class="dm-options">
            <button
              type="button"
              class="dm-opt-card"
              :class="{ active: deleteNfo }"
              role="checkbox"
              :aria-checked="deleteNfo"
              :disabled="submitting"
              @click="deleteNfo = !deleteNfo"
            >
              <div class="dm-opt-ico">
                <NIcon :size="16"><DocumentTextOutline /></NIcon>
              </div>
              <div class="dm-opt-text">
                <div class="dm-opt-title">删除本地 .nfo 文件</div>
                <div class="dm-opt-sub">包含 movie.nfo、tvshow.nfo、season.nfo 与单集/同名 .nfo</div>
              </div>
              <span class="dm-check" :class="{ checked: deleteNfo }">
                <NIcon v-if="deleteNfo" :size="12"><CheckmarkOutline /></NIcon>
              </span>
            </button>

            <button
              type="button"
              class="dm-opt-card"
              :class="{ active: deleteImages }"
              role="checkbox"
              :aria-checked="deleteImages"
              :disabled="submitting"
              @click="deleteImages = !deleteImages"
            >
              <div class="dm-opt-ico">
                <NIcon :size="16"><ImagesOutline /></NIcon>
              </div>
              <div class="dm-opt-text">
                <div class="dm-opt-title">删除本地刮削图片</div>
                <div class="dm-opt-sub">包含 poster、fanart*、clearlogo 与单集 -thumb 封面图</div>
              </div>
              <span class="dm-check" :class="{ checked: deleteImages }">
                <NIcon v-if="deleteImages" :size="12"><CheckmarkOutline /></NIcon>
              </span>
            </button>
          </div>

          <div class="dm-footer">
            <button type="button" class="dm-btn ghost" :disabled="submitting" @click="handleClose">
              取消
            </button>
            <button
              type="button"
              class="dm-btn danger"
              :disabled="submitting || (!deleteNfo && !deleteImages)"
              @click="handleConfirm"
            >
              <NIcon :size="14"><TrashOutline /></NIcon>
              <span>{{ submitting ? '正在清除…' : '确认删除' }}</span>
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.dm-layer {
  position: fixed;
  inset: 0;
  z-index: 3300;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.dm-mask {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.32);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
}

:root[data-appearance="dark"] .dm-mask {
  background: rgba(6, 10, 18, 0.56);
}

.dm-card {
  position: relative;
  z-index: 1;
  width: 456px;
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
  gap: 14px;
}

:root[data-appearance="dark"] .dm-card {
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.48);
}

.dm-close {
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

.dm-close:hover:not(:disabled) {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.dm-head {
  display: flex;
  align-items: center;
  gap: 13px;
  padding-right: 26px;
}

.dm-icon {
  width: 42px;
  height: 42px;
  border-radius: 13px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #f87171;
  background: radial-gradient(circle at 30% 30%, rgba(248, 113, 113, 0.24), rgba(248, 113, 113, 0.06));
  border: 1px solid rgba(248, 113, 113, 0.26);
}

.dm-head-copy {
  min-width: 0;
}

.dm-title {
  margin: 0;
  font-size: 15.5px;
  font-weight: 700;
  line-height: 1.3;
  letter-spacing: -0.01em;
}

.dm-sub {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--ink-muted);
  line-height: 1.4;
}

.dm-notice {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 10px 12px;
  border-radius: 12px;
  font-size: 12px;
  line-height: 1.5;
  color: #b45309;
  background: rgba(245, 158, 11, 0.1);
  border: 1px solid rgba(245, 158, 11, 0.24);
}

:root[data-appearance="dark"] .dm-notice {
  color: #fbbf24;
  background: rgba(251, 191, 36, 0.1);
  border-color: rgba(251, 191, 36, 0.24);
}

.dm-notice-ico {
  flex-shrink: 0;
  margin-top: 1px;
}

.dm-options {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.dm-opt-card {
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
  transition: border-color 0.16s ease, background-color 0.16s ease;
}

.dm-opt-card:hover:not(:disabled) {
  border-color: var(--border-strong);
  background: var(--bg-nav-hover);
}

.dm-opt-card.active {
  border-color: rgba(239, 68, 68, 0.42);
  background: rgba(239, 68, 68, 0.08);
}

.dm-opt-card:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.dm-opt-ico {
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

.dm-opt-card.active .dm-opt-ico {
  color: #ef4444;
  background: rgba(239, 68, 68, 0.14);
}

:root[data-appearance="dark"] .dm-opt-card.active .dm-opt-ico {
  color: #f87171;
}

.dm-opt-text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.dm-opt-title {
  font-size: 13px;
  font-weight: 650;
  color: var(--ink-primary);
  line-height: 1.35;
}

.dm-opt-sub {
  font-size: 11.5px;
  color: var(--ink-muted);
  line-height: 1.45;
}

.dm-check {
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

.dm-check.checked {
  background: #ef4444;
  border-color: #ef4444;
}

.dm-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  padding-top: 2px;
}

.dm-btn {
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

.dm-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.dm-btn.ghost {
  background: var(--bg-nav-hover);
  color: var(--ink-secondary);
  border-color: var(--border-subtle);
}

.dm-btn.ghost:hover:not(:disabled) {
  color: var(--ink-primary);
  border-color: var(--border-strong);
}

.dm-btn.danger {
  background: #ef4444;
  color: #fff;
  box-shadow: 0 8px 20px rgba(239, 68, 68, 0.28);
}

.dm-btn.danger:hover:not(:disabled) {
  filter: brightness(1.06);
}

.dm-modal-fade-enter-active .dm-mask,
.dm-modal-fade-leave-active .dm-mask {
  transition: opacity 0.18s ease;
}

.dm-modal-fade-enter-active .dm-card,
.dm-modal-fade-leave-active .dm-card {
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease;
}

.dm-modal-fade-enter-from .dm-mask,
.dm-modal-fade-leave-to .dm-mask {
  opacity: 0;
}

.dm-modal-fade-enter-from .dm-card,
.dm-modal-fade-leave-to .dm-card {
  opacity: 0;
  transform: scale(0.96) translateY(6px);
}
</style>
