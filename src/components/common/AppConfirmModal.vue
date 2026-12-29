<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { useEventListener } from '@vueuse/core'
import { NIcon } from 'naive-ui'
import {
  AlertCircleOutline,
  CheckmarkOutline,
  InformationCircleOutline,
  WarningOutline,
} from '@vicons/ionicons5'
import { confirmDialogState, resolveConfirmDialog } from '../../composables/useConfirmDialog'
import { isComposingKey } from '../../utils/keyboard'

const dialog = ref<HTMLElement | null>(null)
const cancelButton = ref<HTMLButtonElement | null>(null)
let previousFocus: HTMLElement | null = null

// 默认聚焦取消按钮，关闭后返回打开弹窗的位置。
watch(() => confirmDialogState.show, async (show) => {
  if (show) {
    previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    await nextTick()
    if (confirmDialogState.show) cancelButton.value?.focus({ preventScroll: true })
  } else {
    if (previousFocus?.isConnected) previousFocus.focus({ preventScroll: true })
    previousFocus = null
  }
})

// 确认弹窗打开时将 Tab 留在弹窗内，Enter 交给当前按钮原生处理。
useEventListener(window, 'keydown', (e: KeyboardEvent) => {
  if (!confirmDialogState.show || e.defaultPrevented || isComposingKey(e)) return
  if (e.key === 'Escape') {
    e.preventDefault()
    resolveConfirmDialog('cancel')
  } else if (e.key === 'Tab') {
    const controls = dialog.value?.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled)')
    if (!controls?.length) return
    const first = controls[0]
    const last = controls[controls.length - 1]
    if (!dialog.value?.contains(document.activeElement) || document.activeElement === (e.shiftKey ? first : last)) {
      e.preventDefault()
      const next = e.shiftKey ? last : first
      next.focus()
    }
  } else if (e.key === 'Enter' && !dialog.value?.contains(document.activeElement) && !confirmDialogState.secondaryText) {
    e.preventDefault()
    resolveConfirmDialog('confirm')
  }
})
</script>

<template>
  <Teleport to="body">
    <Transition name="ak-confirm-fade" :duration="180">
      <div
        v-if="confirmDialogState.show"
        class="ak-confirm-layer"
      >
        <div
          class="ak-confirm-mask"
          @mousedown="resolveConfirmDialog('cancel')"
        />
        <div
          ref="dialog"
          class="ak-confirm-card"
          role="dialog"
          aria-modal="true"
          :aria-label="confirmDialogState.title"
        >
          <div class="ak-confirm-body">
            <div class="ak-confirm-icon" :class="`is-${confirmDialogState.tone}`">
              <NIcon :size="22">
                <AlertCircleOutline v-if="confirmDialogState.tone === 'danger'" />
                <WarningOutline v-else-if="confirmDialogState.tone === 'warning'" />
                <InformationCircleOutline v-else />
              </NIcon>
            </div>
            <div class="ak-confirm-copy">
              <h3 class="ak-confirm-title">{{ confirmDialogState.title }}</h3>
              <p class="ak-confirm-desc">{{ confirmDialogState.content }}</p>
            </div>
          </div>

          <label v-if="confirmDialogState.checkboxLabel" class="ak-confirm-check">
            <input
              v-model="confirmDialogState.checkboxChecked"
              type="checkbox"
              class="ak-confirm-check-input"
            />
            <span class="ak-confirm-check-box" :class="{ checked: confirmDialogState.checkboxChecked }">
              <NIcon v-if="confirmDialogState.checkboxChecked" :size="12"><CheckmarkOutline /></NIcon>
            </span>
            <span class="ak-confirm-check-label">{{ confirmDialogState.checkboxLabel }}</span>
          </label>

          <div class="ak-confirm-actions">
            <button
              ref="cancelButton"
              type="button"
              class="ak-cbtn ghost"
              @click="resolveConfirmDialog('cancel')"
            >
              {{ confirmDialogState.cancelText }}
            </button>
            <button
              v-if="confirmDialogState.secondaryText"
              type="button"
              class="ak-cbtn"
              :class="confirmDialogState.secondaryTone === 'danger' ? 'danger-soft' : 'soft'"
              @click="resolveConfirmDialog('secondary')"
            >
              {{ confirmDialogState.secondaryText }}
            </button>
            <button
              type="button"
              class="ak-cbtn"
              :class="confirmDialogState.tone === 'danger' ? 'danger' : 'primary'"
              @click="resolveConfirmDialog('confirm')"
            >
              {{ confirmDialogState.confirmText }}
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.ak-confirm-layer {
  position: fixed;
  inset: 0;
  z-index: 3200;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.ak-confirm-mask {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.32);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
}

:root[data-appearance="dark"] .ak-confirm-mask {
  background: rgba(6, 10, 18, 0.56);
}

.ak-confirm-card {
  position: relative;
  z-index: 1;
  width: 420px;
  max-width: 92vw;
  border-radius: 20px;
  padding: 22px 22px 18px;
  color: var(--ink-primary);
  background: var(--bg-modal-surface, rgba(255, 255, 255, 0.92));
  border: 1px solid var(--border-subtle, rgba(15, 23, 42, 0.08));
  backdrop-filter: blur(28px) saturate(170%);
  -webkit-backdrop-filter: blur(28px) saturate(170%);
  box-shadow: 0 24px 60px rgba(15, 23, 42, 0.16);
}

:root[data-appearance="dark"] .ak-confirm-card {
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.48);
}

.ak-confirm-body {
  display: flex;
  align-items: flex-start;
  gap: 14px;
}

.ak-confirm-icon {
  width: 42px;
  height: 42px;
  border-radius: 14px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
}

.ak-confirm-icon.is-info {
  color: var(--accent, #818cf8);
  background: radial-gradient(circle at 30% 30%, var(--accent-soft, rgba(99, 102, 241, 0.24)), rgba(99, 102, 241, 0.06));
}

.ak-confirm-icon.is-warning {
  color: #fbbf24;
  background: radial-gradient(circle at 30% 30%, rgba(245, 158, 11, 0.24), rgba(245, 158, 11, 0.06));
}

.ak-confirm-icon.is-danger {
  color: #f87171;
  background: radial-gradient(circle at 30% 30%, rgba(248, 113, 113, 0.24), rgba(248, 113, 113, 0.06));
}

.ak-confirm-copy {
  flex: 1;
  min-width: 0;
  padding-top: 2px;
}

.ak-confirm-title {
  margin: 0;
  font-size: 15.5px;
  font-weight: 700;
  line-height: 1.35;
  letter-spacing: -0.01em;
}

.ak-confirm-desc {
  margin: 7px 0 0;
  font-size: 13px;
  line-height: 1.65;
  color: var(--ink-secondary);
  white-space: pre-line;
  word-break: break-word;
}

.ak-confirm-check {
  margin-top: 16px;
  display: inline-flex;
  align-items: center;
  gap: 8px;
  cursor: pointer;
  user-select: none;
  -webkit-user-select: none;
}

.ak-confirm-check-input {
  position: absolute;
  opacity: 0;
  width: 0;
  height: 0;
  pointer-events: none;
}

.ak-confirm-check-box {
  width: 16px;
  height: 16px;
  border-radius: 5px;
  border: 1.5px solid var(--border-strong, rgba(15, 23, 42, 0.22));
  background: rgba(15, 23, 42, 0.03);
  color: #ffffff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}

:root[data-appearance="dark"] .ak-confirm-check-box {
  border-color: rgba(148, 163, 184, 0.35);
  background: rgba(148, 163, 184, 0.08);
}

.ak-confirm-check-box.checked {
  border-color: var(--accent, #4f46e5);
  background: var(--accent, #4f46e5);
}

.ak-confirm-check-label {
  font-size: 12.5px;
  color: var(--ink-secondary);
  line-height: 1.4;
}

.ak-confirm-check:hover .ak-confirm-check-label {
  color: var(--ink-primary);
}

.ak-confirm-actions {
  margin-top: 18px;
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
}

.ak-cbtn {
  height: 34px;
  padding: 0 16px;
  border-radius: 10px;
  border: none;
  font-size: 13px;
  font-weight: 600;
  font-family: inherit;
  cursor: pointer;
  transition: background-color 0.16s ease, filter 0.16s ease, transform 0.14s ease;
}

.ak-cbtn:active {
  transform: scale(0.98);
}

.ak-cbtn.ghost {
  background: rgba(15, 23, 42, 0.06);
  color: var(--ink-secondary);
}

.ak-cbtn.ghost:hover {
  background: rgba(15, 23, 42, 0.11);
  color: var(--ink-primary);
}

:root[data-appearance="dark"] .ak-cbtn.ghost {
  background: rgba(148, 163, 184, 0.12);
}

:root[data-appearance="dark"] .ak-cbtn.ghost:hover {
  background: rgba(148, 163, 184, 0.2);
}

.ak-cbtn.soft {
  background: var(--accent-soft, rgba(79, 70, 229, 0.14));
  color: var(--accent, #4f46e5);
}

.ak-cbtn.soft:hover {
  background: var(--accent-soft, rgba(79, 70, 229, 0.22));
}

.ak-cbtn.danger-soft {
  background: rgba(239, 68, 68, 0.12);
  color: #dc2626;
}

.ak-cbtn.danger-soft:hover {
  background: rgba(239, 68, 68, 0.2);
  color: #b91c1c;
}

:root[data-appearance="dark"] .ak-cbtn.danger-soft {
  background: rgba(248, 113, 113, 0.15);
  color: #fca5a5;
}

:root[data-appearance="dark"] .ak-cbtn.danger-soft:hover {
  background: rgba(248, 113, 113, 0.25);
  color: #fecaca;
}

.ak-cbtn.primary {
  background: var(--accent, #6366f1);
  color: #ffffff;
  box-shadow: 0 4px 14px rgba(99, 102, 241, 0.35);
}

.ak-cbtn.primary:hover {
  filter: brightness(1.08);
}

.ak-cbtn.danger {
  background: linear-gradient(135deg, #ef4444, #dc2626);
  color: #ffffff;
  box-shadow: 0 4px 14px rgba(239, 68, 68, 0.35);
}

.ak-cbtn.danger:hover {
  filter: brightness(1.08);
}

.ak-confirm-fade-enter-active .ak-confirm-mask,
.ak-confirm-fade-leave-active .ak-confirm-mask {
  transition: opacity 0.18s ease;
}

.ak-confirm-fade-enter-active .ak-confirm-card,
.ak-confirm-fade-leave-active .ak-confirm-card {
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease;
}

.ak-confirm-fade-enter-from .ak-confirm-mask,
.ak-confirm-fade-leave-to .ak-confirm-mask {
  opacity: 0;
}

.ak-confirm-fade-enter-from .ak-confirm-card,
.ak-confirm-fade-leave-to .ak-confirm-card {
  opacity: 0;
  transform: scale(0.95) translateY(6px);
}
</style>
