<script setup lang="ts">
import { ref } from 'vue'

const props = defineProps<{
  keys: string[]
  counts: Record<string, number>
  available?: string[]
  clickOnly?: boolean
  activeKey: string
  toastLetter: string
}>()

const emit = defineEmits<{
  jump: [letter: string, instant: boolean]
  'scrub-end': []
  prefetch: [letter: string]
}>()

const scrubbing = ref(false)

// 原生索引只返回存在的字母，本地索引仍可显示作品数量。
function hasLetter(letter: string) {
  return props.available?.includes(letter) ?? Boolean(props.counts[letter])
}

function pickLetterFromPoint(clientX: number, clientY: number): string {
  const el = document.elementFromPoint(clientX, clientY) as HTMLElement | null
  return el?.dataset?.alphaKey || ''
}

// 鼠标经过或键盘聚焦时提前取得服务端位置，拖动中由实际跳转接管。
function prefetchLetter(letter: string) {
  if (props.clickOnly) return
  if (props.available && !scrubbing.value && hasLetter(letter)) emit('prefetch', letter)
}

function handlePointerDown(e: PointerEvent) {
  // Jellyfin 点击后重新查询列表，拖动或经过字母时不发请求。
  if (props.clickOnly) return
  e.preventDefault()
  const letter = pickLetterFromPoint(e.clientX, e.clientY)
  if (!letter || !hasLetter(letter)) return
  scrubbing.value = true
  ;(e.currentTarget as HTMLElement | null)?.setPointerCapture?.(e.pointerId)
  emit('jump', letter, false)
}

function handlePointerMove(e: PointerEvent) {
  if (!scrubbing.value) return
  const letter = pickLetterFromPoint(e.clientX, e.clientY)
  if (letter && letter !== props.activeKey && hasLetter(letter)) {
    emit('jump', letter, true)
  }
}

function handlePointerEnd() {
  if (!scrubbing.value) return
  scrubbing.value = false
  emit('scrub-end')
}
</script>

<template>
  <nav
    class="alpha-index-rail"
    aria-label="按标题首字母快速定位"
    @pointerdown="handlePointerDown"
    @pointermove="handlePointerMove"
    @pointerup="handlePointerEnd"
    @pointercancel="handlePointerEnd"
  >
    <button
      v-for="ch in keys"
      :key="ch"
      type="button"
      class="alpha-rail-btn"
      :data-alpha-key="ch"
      :class="{
        empty: !hasLetter(ch),
      }"
      :disabled="!hasLetter(ch)"
      :aria-current="ch === activeKey && hasLetter(ch) ? 'true' : undefined"
      @pointerenter="event => { if (event.pointerType === 'mouse') prefetchLetter(ch) }"
      @focus="prefetchLetter(ch)"
      @click="event => { if (clickOnly || event.detail === 0) emit('jump', ch, false) }"
      :title="available ? ch : counts[ch] ? `${ch}（${counts[ch]} 部）` : `${ch}（无作品）`"
    >
      {{ ch }}
    </button>
  </nav>

  <Transition name="alpha-toast-fade">
    <div v-if="toastLetter" class="alpha-toast-bubble" aria-hidden="true">
      {{ toastLetter }}
    </div>
  </Transition>
</template>

<style scoped>
.alpha-index-rail {
  position: fixed;
  right: 8px;
  top: 52%;
  transform: translateY(-50%);
  z-index: 60;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 1px;
  padding: 5px 3px;
  border-radius: 999px;
  background: var(--bg-alpha-rail);
  backdrop-filter: blur(14px);
  -webkit-backdrop-filter: blur(14px);
  border: 1px solid var(--border-strong);
  box-shadow: 0 8px 24px var(--alpha-index-shadow);
  max-height: calc(100vh - 120px);
  overflow-y: auto;
  scrollbar-width: none;
  touch-action: none;
  user-select: none;
}

.alpha-index-rail::-webkit-scrollbar {
  display: none;
}

.alpha-rail-btn {
  width: 20px;
  height: 18px;
  padding: 0;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 10.5px;
  font-weight: 600;
  line-height: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  flex-shrink: 0;
  transition: background 0.14s ease, color 0.14s ease, transform 0.14s ease;
}

.alpha-rail-btn:hover:not(:disabled) {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
  transform: scale(1.1);
}

.alpha-rail-btn[aria-current='true'] {
  background: var(--accent-soft);
  color: var(--ink-primary);
  box-shadow: inset 0 0 0 1px var(--accent-border);
}

.alpha-rail-btn:focus-visible {
  outline: 1px solid var(--accent);
  outline-offset: -1px;
}

.alpha-rail-btn.empty {
  color: var(--ink-muted);
  cursor: default;
}

.alpha-toast-bubble {
  position: fixed;
  right: 46px;
  top: 52%;
  transform: translateY(-50%);
  z-index: 65;
  width: 54px;
  height: 54px;
  border-radius: 16px;
  background: var(--bg-alpha-bubble);
  backdrop-filter: blur(16px);
  -webkit-backdrop-filter: blur(16px);
  border: 1px solid var(--border-strong);
  box-shadow: 0 12px 32px var(--alpha-index-shadow);
  color: var(--ink-primary);
  font-size: 24px;
  font-weight: 800;
  display: flex;
  align-items: center;
  justify-content: center;
  pointer-events: none;
}

.alpha-toast-fade-enter-active,
.alpha-toast-fade-leave-active {
  transition: opacity 0.16s ease, transform 0.16s ease;
}

.alpha-toast-fade-enter-from,
.alpha-toast-fade-leave-to {
  opacity: 0;
  transform: translateY(-50%) scale(0.88);
}
</style>
