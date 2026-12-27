<script setup lang="ts">
import { ref } from 'vue'

const props = defineProps<{
  keys: string[]
  counts: Record<string, number>
  available?: string[]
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
  if (props.available && !scrubbing.value && hasLetter(letter)) emit('prefetch', letter)
}

function handlePointerDown(e: PointerEvent) {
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
    @pointerdown.prevent="handlePointerDown"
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
      @pointerenter="event => { if (event.pointerType === 'mouse') prefetchLetter(ch) }"
      @focus="prefetchLetter(ch)"
      @click="event => { if (event.detail === 0) emit('jump', ch, false) }"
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
  background: var(--bg-alpha-rail, rgba(20, 24, 34, 0.68));
  backdrop-filter: blur(14px);
  -webkit-backdrop-filter: blur(14px);
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.22);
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
  color: var(--ink-secondary, rgba(255, 255, 255, 0.78));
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
  background: rgba(124, 140, 255, 0.2);
  color: var(--ink-primary, #ffffff);
  transform: scale(1.1);
}

.alpha-rail-btn.empty {
  color: var(--ink-muted, rgba(255, 255, 255, 0.22));
  opacity: 0.45;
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
  background: var(--bg-alpha-bubble, rgba(20, 24, 34, 0.84));
  backdrop-filter: blur(16px);
  -webkit-backdrop-filter: blur(16px);
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.14));
  box-shadow: 0 12px 32px rgba(0, 0, 0, 0.34);
  color: var(--ink-primary, #ffffff);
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
