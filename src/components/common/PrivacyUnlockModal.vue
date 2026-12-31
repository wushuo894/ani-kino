<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { useEventListener, useTimeoutFn } from '@vueuse/core'
import { NIcon } from 'naive-ui'
import {
  CloseOutline,
  EyeOutline,
  FingerPrintOutline,
  LockClosedOutline,
  LockOpenOutline,
} from '@vicons/ionicons5'
import PinCodeInput from './PinCodeInput.vue'
import { App, type PrivacyStatus } from '../../mygo'

const props = defineProps<{
  show: boolean
  lockEnabled: boolean
  hiddenCount: number
  biometricAvailable?: boolean
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  unlocked: [status: PrivacyStatus]
}>()

const pin = ref('')
const submitting = ref(false)
const biometricPending = ref(false)
const errMsg = ref('')
const shaking = ref(false)
const pinRef = ref<InstanceType<typeof PinCodeInput> | null>(null)
// 待弹窗入场完成后自动唤起 macOS 触控 ID，取消时自动聚焦回 4 位密码格
const { start: startAutoBiometric, stop: stopAutoBiometric } = useTimeoutFn(
  () => {
    if (props.show && props.lockEnabled && props.biometricAvailable) {
      void handleBiometricUnlock()
    }
  },
  140,
  { immediate: false },
)

watch(
  () => props.show,
  async (vis) => {
    stopAutoBiometric()
    if (!vis) return
    pin.value = ''
    errMsg.value = ''
    shaking.value = false
    await nextTick()
    if (props.lockEnabled) {
      if (props.biometricAvailable) {
        startAutoBiometric()
      } else {
        pinRef.value?.focus()
      }
    }
  },
  // 异步组件首次挂载时弹窗已经打开。
  { immediate: true },
)

async function handleBiometricUnlock() {
  if (submitting.value || biometricPending.value || !props.biometricAvailable) return
  biometricPending.value = true
  errMsg.value = ''
  try {
    const status = await App.unlockPrivacyWithBiometric()
    if (!props.show) return
    emit('unlocked', status)
    emit('update:show', false)
  } catch (err: any) {
    if (!props.show) return
    const msg = String(err?.message || '')
    if (!msg.includes('biometric_cancelled')) {
      errMsg.value = msg || '触控 ID 验证未通过，请改用 4 位数字密码'
    }
    await nextTick()
    pinRef.value?.focus()
  } finally {
    biometricPending.value = false
  }
}

function triggerShake() {
  shaking.value = false
  window.requestAnimationFrame(() => {
    shaking.value = true
    window.setTimeout(() => {
      shaking.value = false
    }, 380)
  })
}

async function handleUnlock(codeOverride?: string) {
  if (submitting.value) return
  const code = (codeOverride ?? pin.value).trim()
  if (props.lockEnabled && code.length < 4) {
    errMsg.value = '请输入 4 位数字密码'
    triggerShake()
    return
  }
  submitting.value = true
  errMsg.value = ''
  try {
    const status = await App.unlockPrivacy(code)
    emit('unlocked', status)
    emit('update:show', false)
  } catch (err: any) {
    errMsg.value = err?.message || '密码不正确，请重新输入'
    pin.value = ''
    triggerShake()
    await nextTick()
    pinRef.value?.focus()
  } finally {
    submitting.value = false
  }
}

useEventListener(window, 'keydown', (e: KeyboardEvent) => {
  if (!props.show) return
  if (e.key === 'Escape') {
    e.preventDefault()
    emit('update:show', false)
  } else if (e.key === 'Enter' && !props.lockEnabled && !submitting.value) {
    e.preventDefault()
    handleUnlock('')
  }
})
</script>

<template>
  <Teleport to="body">
    <Transition name="privacy-fade" :duration="180">
      <div
        v-if="show"
        class="privacy-layer"
      >
        <div
          class="privacy-mask"
          @mousedown="emit('update:show', false)"
        />
        <div
          class="privacy-card"
          :class="{ 'is-pin-mode': lockEnabled }"
          role="dialog"
          aria-modal="true"
        >
          <button
            type="button"
            class="privacy-close"
            aria-label="关闭"
            @click="emit('update:show', false)"
          >
            <NIcon :size="15"><CloseOutline /></NIcon>
          </button>

          <div class="privacy-emblem">
            <div class="privacy-emblem-ring" />
            <div class="privacy-emblem-core">
              <NIcon :size="24">
                <LockClosedOutline v-if="lockEnabled" />
                <EyeOutline v-else />
              </NIcon>
            </div>
          </div>

          <h3 class="privacy-title">
            {{ lockEnabled ? '解锁隐私播放源' : '显示已隐藏播放源' }}
          </h3>

          <div class="privacy-meta-pill">
            <span class="privacy-meta-dot" />
            <span>{{ hiddenCount }} 个已隐藏播放源</span>
            <span class="privacy-meta-sep">·</span>
            <span>重启后自动{{ lockEnabled ? '锁定' : '隐藏' }}</span>
          </div>

          <p class="privacy-desc">
            <template v-if="lockEnabled">
              请输入 4 位数字密码以在本次会话中显示
            </template>
            <template v-else>
              当前未设置隐私锁密码，确认后将在本次会话中临时显示，可在设置中开启密码保护
            </template>
          </p>

          <div v-if="lockEnabled" class="privacy-pin-section">
            <PinCodeInput
              ref="pinRef"
              v-model="pin"
              :length="4"
              :disabled="submitting"
              :shake="shaking"
              @complete="handleUnlock"
            />
            <div class="privacy-feedback">
              <span v-if="errMsg" class="privacy-err">{{ errMsg }}</span>
              <span v-else-if="biometricPending" class="privacy-hint">等待触控 ID 验证...</span>
              <span v-else-if="submitting" class="privacy-hint">正在验证密码...</span>
              <span v-else class="privacy-hint">输满 4 位自动解锁</span>
            </div>
            <button
              v-if="biometricAvailable"
              type="button"
              class="privacy-bio-btn"
              :disabled="biometricPending || submitting"
              @click="handleBiometricUnlock"
            >
              <NIcon :size="16"><FingerPrintOutline /></NIcon>
              <span>{{ biometricPending ? '正在验证触控 ID...' : '使用触控 ID 解锁' }}</span>
            </button>
          </div>

          <div v-else class="privacy-actions">
            <button type="button" class="privacy-btn ghost" @click="emit('update:show', false)">
              取消
            </button>
            <button
              type="button"
              class="privacy-btn primary"
              :disabled="submitting"
              @click="handleUnlock('')"
            >
              <NIcon :size="15"><LockOpenOutline /></NIcon>
              <span>{{ submitting ? '处理中...' : '临时显示' }}</span>
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.privacy-layer {
  position: fixed;
  inset: 0;
  z-index: 3300;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.privacy-mask {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.34);
  backdrop-filter: blur(12px);
  -webkit-backdrop-filter: blur(12px);
}

/* 保留弹窗目标的 scoped 限定，避免深色样式被编译到页面根元素。 */
:root[data-appearance="dark"] .privacy-mask {
  background: rgba(5, 8, 16, 0.62);
}

.privacy-card {
  position: relative;
  z-index: 1;
  width: 360px;
  max-width: 92vw;
  padding: 32px 26px 24px;
  border-radius: 24px;
  text-align: center;
  overflow: hidden;
  color: var(--ink-primary);
  background: var(--bg-modal-surface, rgba(255, 255, 255, 0.92));
  border: 1px solid var(--border-subtle, rgba(15, 23, 42, 0.08));
  backdrop-filter: blur(30px) saturate(180%);
  -webkit-backdrop-filter: blur(30px) saturate(180%);
  box-shadow:
    0 24px 64px rgba(15, 23, 42, 0.16),
    0 4px 16px rgba(15, 23, 42, 0.06);
}

:root[data-appearance="dark"] .privacy-card {
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow:
    0 32px 80px rgba(0, 0, 0, 0.52),
    0 2px 10px rgba(0, 0, 0, 0.22);
}

.privacy-card.is-pin-mode {
  width: 396px;
}

.privacy-close {
  position: absolute;
  top: 14px;
  right: 14px;
  z-index: 2;
  width: 28px;
  height: 28px;
  border-radius: 999px;
  border: none;
  background: rgba(15, 23, 42, 0.05);
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background-color 0.16s ease, color 0.16s ease, transform 0.16s ease;
}

.privacy-close:hover {
  background: rgba(15, 23, 42, 0.1);
  color: var(--ink-primary);
}

:root[data-appearance="dark"] .privacy-close {
  background: rgba(148, 163, 184, 0.08);
}

:root[data-appearance="dark"] .privacy-close:hover {
  background: rgba(148, 163, 184, 0.18);
}

.privacy-close:active {
  transform: scale(0.92);
}

.privacy-emblem {
  position: relative;
  width: 64px;
  height: 64px;
  margin: 0 auto 16px;
  display: flex;
  align-items: center;
  justify-content: center;
}

.privacy-emblem-ring {
  position: absolute;
  inset: 0;
  border-radius: 999px;
  border: 1px solid var(--accent-border, rgba(79, 70, 229, 0.28));
  background: radial-gradient(
    circle at 50% 35%,
    var(--accent-soft, rgba(79, 70, 229, 0.14)),
    transparent 72%
  );
}

.privacy-emblem-core {
  position: relative;
  width: 48px;
  height: 48px;
  border-radius: 999px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--accent, #4f46e5);
  background: linear-gradient(
    145deg,
    color-mix(in srgb, var(--accent) 18%, #ffffff),
    color-mix(in srgb, var(--accent) 8%, #ffffff)
  );
  box-shadow:
    inset 0 1px 1px rgba(255, 255, 255, 0.9),
    0 8px 20px rgba(79, 70, 229, 0.14);
}

:root[data-appearance="dark"] .privacy-emblem-core {
  color: var(--accent, #a5b4fc);
  background: linear-gradient(
    145deg,
    var(--accent-soft, rgba(129, 140, 248, 0.28)),
    rgba(99, 102, 241, 0.08)
  );
  box-shadow:
    inset 0 1px 1px rgba(255, 255, 255, 0.22),
    0 8px 20px rgba(99, 102, 241, 0.18);
}

.privacy-title {
  position: relative;
  margin: 0;
  font-size: 17.5px;
  font-weight: 700;
  letter-spacing: -0.015em;
  line-height: 1.3;
  color: var(--ink-primary);
}

.privacy-meta-pill {
  position: relative;
  margin: 10px auto 0;
  padding: 4px 11px;
  border-radius: 999px;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 11.5px;
  font-weight: 500;
  color: var(--ink-secondary);
  background: rgba(15, 23, 42, 0.045);
  border: 1px solid var(--border-subtle);
}

:root[data-appearance="dark"] .privacy-meta-pill {
  background: rgba(148, 163, 184, 0.1);
  border-color: rgba(148, 163, 184, 0.12);
}

.privacy-meta-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: var(--accent, #4f46e5);
  box-shadow: 0 0 8px var(--accent, #4f46e5);
}

.privacy-meta-sep {
  opacity: 0.45;
}

.privacy-desc {
  position: relative;
  margin: 12px 0 22px;
  font-size: 12.5px;
  line-height: 1.65;
  color: var(--ink-muted);
}

.privacy-pin-section {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 12px;
}

.privacy-feedback {
  min-height: 18px;
  font-size: 12px;
}

.privacy-hint {
  color: var(--ink-muted);
}

.privacy-err {
  color: #ef4444;
  font-weight: 500;
}

:root[data-appearance="dark"] .privacy-err {
  color: #f87171;
}

.privacy-bio-btn {
  margin-top: 2px;
  height: 36px;
  padding: 0 16px;
  border-radius: 999px;
  border: 1px solid var(--accent-border, rgba(79, 70, 229, 0.28));
  background: var(--accent-soft, rgba(79, 70, 229, 0.1));
  color: var(--accent, #4f46e5);
  font-size: 12.5px;
  font-weight: 600;
  font-family: inherit;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  cursor: pointer;
  transition: background-color 0.16s ease, transform 0.14s ease, opacity 0.16s ease;
}

.privacy-bio-btn:hover:not(:disabled) {
  background: color-mix(in srgb, var(--accent) 18%, transparent);
}

.privacy-bio-btn:active:not(:disabled) {
  transform: scale(0.97);
}

.privacy-bio-btn:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.privacy-actions {
  position: relative;
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}

.privacy-btn {
  height: 40px;
  padding: 0 16px;
  border-radius: 12px;
  border: none;
  font-size: 13.5px;
  font-weight: 600;
  font-family: inherit;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  cursor: pointer;
  transition: background-color 0.16s ease, filter 0.16s ease, transform 0.14s ease, box-shadow 0.16s ease;
}

.privacy-btn:active {
  transform: scale(0.975);
}

.privacy-btn:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.privacy-btn.ghost {
  background: rgba(15, 23, 42, 0.055);
  color: var(--ink-secondary);
  border: 1px solid var(--border-subtle);
}

.privacy-btn.ghost:hover {
  background: rgba(15, 23, 42, 0.1);
  color: var(--ink-primary);
}

:root[data-appearance="dark"] .privacy-btn.ghost {
  background: rgba(148, 163, 184, 0.12);
  border-color: rgba(148, 163, 184, 0.1);
}

:root[data-appearance="dark"] .privacy-btn.ghost:hover {
  background: rgba(148, 163, 184, 0.2);
}

.privacy-btn.primary {
  background: linear-gradient(135deg, var(--accent, #4f46e5), #6366f1);
  color: #ffffff;
  box-shadow:
    inset 0 1px 0 rgba(255, 255, 255, 0.26),
    0 6px 16px rgba(79, 70, 229, 0.28);
}

.privacy-btn.primary:hover {
  filter: brightness(1.06);
  box-shadow:
    inset 0 1px 0 rgba(255, 255, 255, 0.3),
    0 8px 20px rgba(79, 70, 229, 0.36);
}

.privacy-fade-enter-active .privacy-mask,
.privacy-fade-leave-active .privacy-mask {
  transition: opacity 0.18s ease;
}

.privacy-fade-enter-active .privacy-card,
.privacy-fade-leave-active .privacy-card {
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease;
}

.privacy-fade-enter-from .privacy-mask,
.privacy-fade-leave-to .privacy-mask {
  opacity: 0;
}

.privacy-fade-enter-from .privacy-card,
.privacy-fade-leave-to .privacy-card {
  opacity: 0;
  transform: scale(0.94) translateY(10px);
}
</style>
