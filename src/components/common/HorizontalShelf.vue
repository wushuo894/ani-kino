<script setup lang="ts">
import { nextTick, onMounted, ref, watch } from 'vue'
import { useResizeObserver } from '@vueuse/core'
import { NIcon } from 'naive-ui'
import { ChevronBackOutline, ChevronForwardOutline } from '@vicons/ionicons5'

const props = defineProps<{
  itemCount: number
}>()

const MAX_FADE_LEFT = 72
const MAX_FADE_RIGHT = 96

const trackRef = ref<HTMLElement | null>(null)
const canLeft = ref(false)
const canRight = ref(false)
const hasMask = ref(false)

let lastLeftFade = -1
let lastRightFade = -1

function updateEdges() {
  const el = trackRef.value
  if (!el) {
    canLeft.value = false
    canRight.value = false
    hasMask.value = false
    return
  }
  const scrollLeft = el.scrollLeft
  const rightRemain = Math.max(0, el.scrollWidth - el.clientWidth - scrollLeft)

  canLeft.value = scrollLeft > 4
  canRight.value = rightRemain > 4

  // 按实际滚动距离平滑插值渐隐宽度，消除起止瞬间的跳变感
  const leftFade = scrollLeft <= 1 ? 0 : Math.min(MAX_FADE_LEFT, Math.round(scrollLeft * 1.15))
  const rightFade = rightRemain <= 1 ? 0 : Math.min(MAX_FADE_RIGHT, Math.round(rightRemain * 1.15))

  if (leftFade !== lastLeftFade) {
    lastLeftFade = leftFade
    el.style.setProperty('--fade-l', `${leftFade}px`)
  }
  if (rightFade !== lastRightFade) {
    lastRightFade = rightFade
    el.style.setProperty('--fade-r', `${rightFade}px`)
  }
  hasMask.value = leftFade > 0 || rightFade > 0
}

function scrollByPage(direction: -1 | 1) {
  const el = trackRef.value
  if (!el) return
  const step = Math.max(320, Math.floor(el.clientWidth * 0.78))
  el.scrollBy({ left: direction * step, behavior: 'smooth' })
}

// 仅横向滚动轨道使目标元素居中进入视野（不牵动外层页面垂直滚动位置）
function scrollToSelector(selector: string, smooth = false) {
  const track = trackRef.value
  if (!track) return
  const target = track.querySelector<HTMLElement>(selector)
  if (!target) return
  const trackRect = track.getBoundingClientRect()
  const targetRect = target.getBoundingClientRect()
  const maxScroll = Math.max(0, track.scrollWidth - track.clientWidth)
  const rawLeft = track.scrollLeft + (targetRect.left - trackRect.left) - (track.clientWidth - targetRect.width) / 2
  const nextLeft = Math.max(0, Math.min(maxScroll, rawLeft))
  track.scrollTo({ left: nextLeft, behavior: smooth ? 'smooth' : 'auto' })
  requestAnimationFrame(updateEdges)
}

defineExpose({
  scrollToSelector,
  updateEdges,
})

watch(
  () => props.itemCount,
  async () => {
    await nextTick()
    updateEdges()
  },
  { immediate: true },
)

onMounted(() => {
  requestAnimationFrame(updateEdges)
})

useResizeObserver(trackRef, updateEdges)
</script>

<template>
  <div class="h-shelf-wrap">
    <div
      ref="trackRef"
      class="h-shelf-track"
      :class="{ 'has-edge-mask': hasMask }"
      @scroll.passive="updateEdges"
    >
      <slot />
    </div>

    <!-- 悬停时显示的左右翻页按钮 -->
    <button
      v-if="canLeft"
      type="button"
      class="shelf-nav-btn left"
      aria-label="向左滚动"
      @click="scrollByPage(-1)"
    >
      <NIcon :size="16"><ChevronBackOutline /></NIcon>
    </button>
    <button
      v-if="canRight"
      type="button"
      class="shelf-nav-btn right"
      aria-label="向右滚动"
      @click="scrollByPage(1)"
    >
      <NIcon :size="16"><ChevronForwardOutline /></NIcon>
    </button>
  </div>
</template>

<style scoped>
.h-shelf-wrap {
  position: relative;
  /* 全宽贴边延伸：左右突破父级 42px 内边距直达窗口边缘 */
  margin: 0 -42px;
}

.h-shelf-track {
  --fade-l: 0px;
  --fade-r: 0px;
  display: flex;
  align-items: flex-start;
  gap: 14px;
  overflow-x: auto;
  padding: 28px 42px 24px;
  margin-top: -26px;
  margin-bottom: -18px;
  scrollbar-width: none;
}

/* 多段非线性缓动羽化：兼容深浅色、主题插件与动态背景，且随滚动距离丝滑伸缩 */
.h-shelf-track.has-edge-mask {
  -webkit-mask-image: linear-gradient(
    90deg,
    rgba(0, 0, 0, 0) 0px,
    rgba(0, 0, 0, 0.12) calc(var(--fade-l) * 0.22),
    rgba(0, 0, 0, 0.45) calc(var(--fade-l) * 0.48),
    rgba(0, 0, 0, 0.82) calc(var(--fade-l) * 0.76),
    #000 var(--fade-l),
    #000 calc(100% - var(--fade-r)),
    rgba(0, 0, 0, 0.82) calc(100% - var(--fade-r) * 0.76),
    rgba(0, 0, 0, 0.45) calc(100% - var(--fade-r) * 0.48),
    rgba(0, 0, 0, 0.12) calc(100% - var(--fade-r) * 0.22),
    rgba(0, 0, 0, 0) 100%
  );
  mask-image: linear-gradient(
    90deg,
    rgba(0, 0, 0, 0) 0px,
    rgba(0, 0, 0, 0.12) calc(var(--fade-l) * 0.22),
    rgba(0, 0, 0, 0.45) calc(var(--fade-l) * 0.48),
    rgba(0, 0, 0, 0.82) calc(var(--fade-l) * 0.76),
    #000 var(--fade-l),
    #000 calc(100% - var(--fade-r)),
    rgba(0, 0, 0, 0.82) calc(100% - var(--fade-r) * 0.76),
    rgba(0, 0, 0, 0.45) calc(100% - var(--fade-r) * 0.48),
    rgba(0, 0, 0, 0.12) calc(100% - var(--fade-r) * 0.22),
    rgba(0, 0, 0, 0) 100%
  );
}

.h-shelf-track::-webkit-scrollbar {
  display: none;
}

.shelf-nav-btn {
  position: absolute;
  top: 42%;
  z-index: 6;
  width: 36px;
  height: 36px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.2);
  background: rgba(15, 20, 30, 0.54);
  backdrop-filter: blur(16px) saturate(160%);
  -webkit-backdrop-filter: blur(16px) saturate(160%);
  box-shadow:
    0 6px 20px rgba(0, 0, 0, 0.28),
    inset 0 1px 0 rgba(255, 255, 255, 0.14);
  color: #ffffff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  opacity: 0;
  transition:
    opacity 0.22s ease,
    transform 0.22s cubic-bezier(0.22, 1, 0.36, 1),
    background 0.18s ease,
    border-color 0.18s ease;
}

.shelf-nav-btn.left {
  left: 12px;
  transform: translate(-4px, -50%);
}

.shelf-nav-btn.right {
  right: 12px;
  transform: translate(4px, -50%);
}

.h-shelf-wrap:hover .shelf-nav-btn {
  opacity: 1;
  transform: translate(0, -50%);
}

.shelf-nav-btn:hover {
  background: rgba(15, 20, 30, 0.78);
  border-color: rgba(255, 255, 255, 0.34);
  transform: translate(0, -50%) scale(1.07);
}

.shelf-nav-btn:active {
  transform: translate(0, -50%) scale(0.95);
}

:global([data-theme='light']) .shelf-nav-btn {
  background: rgba(255, 255, 255, 0.76);
  border-color: rgba(15, 23, 42, 0.12);
  color: #0f172a;
  box-shadow:
    0 6px 18px rgba(15, 23, 42, 0.14),
    inset 0 1px 0 rgba(255, 255, 255, 0.8);
}

:global([data-theme='light']) .shelf-nav-btn:hover {
  background: rgba(255, 255, 255, 0.94);
  border-color: rgba(15, 23, 42, 0.22);
}
</style>
