<script setup lang="ts">
import { ref, watch } from 'vue'
import { useEventListener } from '@vueuse/core'
import { NIcon, useMessage } from 'naive-ui'
import {
  BookOutline,
  CheckmarkOutline,
  CloseOutline,
  CopyOutline,
} from '@vicons/ionicons5'
import { imageURL } from '../../utils/imageURL'
import { isComposingKey } from '../../utils/keyboard'

const props = defineProps<{
  show: boolean
  title: string
  posterUrl?: string
  paragraphs: string[]
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
}>()

const message = useMessage()
const copied = ref(false)
let copyTimer: number | null = null

watch(
  () => props.show,
  (visible) => {
    if (!visible) {
      copied.value = false
      if (copyTimer !== null) {
        window.clearTimeout(copyTimer)
        copyTimer = null
      }
    }
  },
)

function closeModal() {
  emit('update:show', false)
}

async function copyPlot() {
  const text = props.paragraphs.join('\n\n').trim()
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    copied.value = true
    message.success('已复制剧情简介')
    if (copyTimer !== null) window.clearTimeout(copyTimer)
    copyTimer = window.setTimeout(() => {
      copied.value = false
      copyTimer = null
    }, 1800)
  } catch {
    message.error('复制失败')
  }
}

useEventListener(window, 'keydown', (e: KeyboardEvent) => {
  if (!props.show || e.defaultPrevented || isComposingKey(e)) return
  if (e.key === 'Escape') {
    e.preventDefault()
    closeModal()
  }
})
</script>

<template>
  <Teleport to="body">
    <Transition name="plot-modal-fade" :duration="180">
      <div v-if="show" class="plot-layer">
        <div class="plot-mask" @mousedown="closeModal" />
        <div class="plot-card" role="dialog" aria-modal="true" :aria-label="`${title} 剧情简介`">
          <div class="plot-head">
            <div class="plot-head-left">
              <div class="plot-eyebrow">
                <NIcon :size="13"><BookOutline /></NIcon>
                <span>剧情简介</span>
              </div>
              <h3 class="plot-title" :title="title">{{ title }}</h3>
            </div>
            <div class="plot-head-actions">
              <button
                v-if="paragraphs.length > 0"
                type="button"
                class="plot-icon-btn"
                :class="{ copied }"
                :title="copied ? '已复制' : '复制简介'"
                aria-label="复制剧情简介"
                @click="copyPlot"
              >
                <NIcon :size="15">
                  <CheckmarkOutline v-if="copied" />
                  <CopyOutline v-else />
                </NIcon>
              </button>
              <button
                type="button"
                class="plot-icon-btn"
                aria-label="关闭"
                @click="closeModal"
              >
                <NIcon :size="16"><CloseOutline /></NIcon>
              </button>
            </div>
          </div>

          <div class="plot-body">
            <div v-if="posterUrl" class="plot-poster-wrap">
              <img
                class="plot-poster"
                :src="imageURL(posterUrl)"
                :alt="title"
              />
            </div>
            <div class="plot-text selectable-text">
              <p v-for="(para, idx) in paragraphs" :key="idx">{{ para }}</p>
              <p v-if="paragraphs.length === 0" class="plot-empty">暂无剧情简介</p>
            </div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.plot-layer {
  position: fixed;
  inset: 0;
  z-index: 3200;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}

.plot-mask {
  position: absolute;
  inset: 0;
  background: rgba(15, 23, 42, 0.32);
  backdrop-filter: blur(8px);
  -webkit-backdrop-filter: blur(8px);
}

:root[data-appearance="dark"] .plot-mask {
  background: rgba(6, 10, 18, 0.56);
}

.plot-card {
  position: relative;
  z-index: 1;
  width: min(640px, 92vw);
  max-height: min(76vh, 600px);
  border-radius: 20px;
  padding: 20px 22px 22px;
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

:root[data-appearance="dark"] .plot-card {
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.5);
}

.plot-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 14px;
  padding-bottom: 12px;
  border-bottom: 1px solid var(--border-subtle);
}

.plot-head-left {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.plot-eyebrow {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 11.5px;
  font-weight: 600;
  color: var(--accent, #6366f1);
  letter-spacing: 0.02em;
}

.plot-title {
  margin: 0;
  font-size: 16.5px;
  font-weight: 700;
  line-height: 1.3;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.plot-head-actions {
  display: flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.plot-icon-btn {
  width: 30px;
  height: 30px;
  border-radius: 9px;
  border: none;
  background: transparent;
  color: var(--ink-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.plot-icon-btn:hover {
  background: var(--bg-nav-hover);
  color: var(--ink-primary);
}

.plot-icon-btn.copied {
  color: #10b981;
}

.plot-body {
  display: flex;
  gap: 20px;
  min-height: 0;
  flex: 1;
}

.plot-poster-wrap {
  flex-shrink: 0;
}

.plot-poster {
  width: 136px;
  height: 204px;
  border-radius: 12px;
  object-fit: cover;
  display: block;
  border: 1px solid var(--border-subtle);
  box-shadow: 0 12px 28px rgba(15, 23, 42, 0.18);
}

.plot-text {
  flex: 1;
  min-width: 0;
  overflow-y: auto;
  padding-right: 6px;
  font-size: 14px;
  line-height: 1.85;
  color: var(--ink-secondary);
}

.plot-text p {
  margin: 0 0 12px;
}

.plot-text p:last-child {
  margin-bottom: 0;
}

.plot-empty {
  color: var(--ink-muted);
}

@media (max-width: 520px) {
  .plot-body {
    flex-direction: column;
  }

  .plot-poster {
    width: 100px;
    height: 150px;
  }
}

.plot-modal-fade-enter-active .plot-mask,
.plot-modal-fade-leave-active .plot-mask {
  transition: opacity 0.18s ease;
}

.plot-modal-fade-enter-active .plot-card,
.plot-modal-fade-leave-active .plot-card {
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease;
}

.plot-modal-fade-enter-from .plot-mask,
.plot-modal-fade-leave-to .plot-mask {
  opacity: 0;
}

.plot-modal-fade-enter-from .plot-card,
.plot-modal-fade-leave-to .plot-card {
  opacity: 0;
  transform: scale(0.96) translateY(6px);
}
</style>
