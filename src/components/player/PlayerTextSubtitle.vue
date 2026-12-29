<script setup lang="ts">
import { computed, shallowRef, ref, watch } from 'vue'
import { useIntervalFn } from '@vueuse/core'
import { App, type PlayerSubtitleCue } from '../../mygo'

const props = defineProps<{
  revision: number
  positionSec: number
  speed: number
  paused: boolean
  seekRevision: number
  controlsVisible: boolean
  subDelay?: number
  subScale?: number
  subPos?: number
}>()

const captionStyle = computed(() => {
  const scale = Math.min(2.0, Math.max(0.5, props.subScale || 1.0))
  const pos = Math.min(100, Math.max(0, props.subPos ?? 100))
  // pos=100 位于底部 8%，pos 越小越靠近画面上方（最高距底 84%）。
  const bottomPct = 8 + (100 - pos) * 0.76
  const bottomValue = props.controlsVisible && bottomPct < 18 ? `max(${bottomPct.toFixed(1)}%, 94px)` : `${bottomPct.toFixed(1)}%`
  return {
    fontSize: `calc(clamp(14px, 3.2vmin, 42px) * ${scale.toFixed(2)})`,
    bottom: bottomValue,
  }
})

const cues = shallowRef<PlayerSubtitleCue[]>([])
const position = ref(props.positionSec)
let sampleAt = performance.now()

// 仅在外挂字幕轨变化时加载时间轴。切集和更快的点选响应优先于旧请求。
watch(() => props.revision, async (revision, _, onCleanup) => {
  let current = true
  onCleanup(() => { current = false })
  cues.value = []
  if (!revision) return
  try {
    const result = await App.getPlayerSubtitleCues(revision)
    if (current) cues.value = result ?? []
  } catch {
    // 此时可能已切集，清空的字幕层等待下一次轨道更新。
  }
}, { immediate: true })

// 从播放器的新采样校准挂钟，暂停、缓冲和拖动后停止沿用旧时间。
watch(() => [props.positionSec, props.paused, props.speed, props.seekRevision], () => {
  sampleAt = performance.now()
  position.value = props.positionSec
})
useIntervalFn(() => {
  if (!props.paused && cues.value.length) {
    position.value = props.positionSec + Math.min((performance.now() - sampleAt) / 1000, 0.75) * props.speed
  }
}, 40)

// 为重叠字幕保留区间终点索引，跳转后也能找到仍覆盖当前时间的较早字幕。
const endPrefix = computed(() => {
  let latest = 0
  return cues.value.map(cue => (latest = Math.max(latest, cue.endSec)))
})

const caption = computed(() => {
  const rows = cues.value
  const time = position.value - (props.subDelay || 0)
  let lo = 0
  let hi = rows.length
  while (lo < hi) {
    const mid = Math.floor((lo + hi) / 2)
    if (rows[mid].startSec <= time) lo = mid + 1
    else hi = mid
  }
  const visible: string[] = []
  for (let i = lo - 1; i >= 0 && endPrefix.value[i] > time; i--) {
    if (rows[i].endSec > time) visible.push(rows[i].text)
  }
  return visible.reverse().join('\n')
})
</script>

<template>
  <div v-if="caption" class="native-caption" :style="captionStyle">
    {{ caption }}
  </div>
</template>

<style scoped>
.native-caption {
  position: absolute;
  z-index: 4;
  inset-inline: 8%;
  bottom: 8%;
  color: #fff;
  text-align: center;
  white-space: pre-line;
  overflow-wrap: anywhere;
  font-size: clamp(14px, 3.2vmin, 42px);
  font-weight: 600;
  line-height: 1.3;
  text-shadow: 0 1px 3px #000, 1px 0 2px #000, -1px 0 2px #000, 0 -1px 2px #000;
  pointer-events: none;
}

.native-caption.controls-visible {
  bottom: max(8%, 94px);
}
</style>
