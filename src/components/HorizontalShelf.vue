<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { NIcon } from 'naive-ui'
import { ChevronBackOutline, ChevronForwardOutline } from '@vicons/ionicons5'

const props = defineProps<{
  itemCount: number
}>()

const trackRef = ref<HTMLElement | null>(null)
const canLeft = ref(false)
const canRight = ref(false)

function updateEdges() {
  const el = trackRef.value
  if (!el) {
    canLeft.value = false
    canRight.value = false
    return
  }
  canLeft.value = el.scrollLeft > 4
  canRight.value = el.scrollLeft + el.clientWidth < el.scrollWidth - 4
}

function scrollByPage(direction: -1 | 1) {
  const el = trackRef.value
  if (!el) return
  const step = Math.max(320, Math.floor(el.clientWidth * 0.78))
  el.scrollBy({ left: direction * step, behavior: 'smooth' })
}

watch(
  () => props.itemCount,
  async () => {
    await nextTick()
    updateEdges()
  },
  { immediate: true },
)

onMounted(() => {
  window.addEventListener('resize', updateEdges)
  nextTick(updateEdges)
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', updateEdges)
})
</script>

<template>
  <div class="h-shelf-wrap">
    <div ref="trackRef" class="h-shelf-track" @scroll="updateEdges">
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
  margin: 0 -42px;
}

.h-shelf-track {
  display: flex;
  align-items: flex-start;
  gap: 14px;
  overflow-x: auto;
  padding: 28px 42px 24px;
  margin-top: -26px;
  margin-bottom: -18px;
  scrollbar-width: none;
}

.h-shelf-track::-webkit-scrollbar {
  display: none;
}

.shelf-nav-btn {
  position: absolute;
  top: 42%;
  transform: translateY(-50%);
  z-index: 6;
  width: 34px;
  height: 34px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.16);
  background: rgba(15, 20, 30, 0.56);
  backdrop-filter: blur(12px);
  color: #ffffff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  opacity: 0;
  transition: opacity 0.18s ease, background 0.18s ease;
}

.h-shelf-wrap:hover .shelf-nav-btn {
  opacity: 1;
}

.shelf-nav-btn:hover {
  background: rgba(15, 20, 30, 0.82);
}

.shelf-nav-btn.left {
  left: 14px;
}

.shelf-nav-btn.right {
  right: 14px;
}
</style>
