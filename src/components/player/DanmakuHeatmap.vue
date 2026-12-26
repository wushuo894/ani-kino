<script setup lang="ts">
import { computed } from 'vue'
import type { PlayerDanmakuPayload } from '../../mygo'

const props = defineProps<{
  payload: PlayerDanmakuPayload | null
  durationSec: number
  progressPct: number
  expanded?: boolean
}>()

const BUCKET_COUNT = 96
const VIEW_W = 1000
const VIEW_H = 100

/**
 * 将全片弹幕按时间分桶、三点平滑并生成柔和的二次贝塞尔 SVG 曲线（闭合填充路径 + 顶部描边路径）。
 * 仅在弹幕载荷或总时长变化时重算，播放进度推进时只更新 clipPath 宽度，零重绘开销。
 */
const curvePaths = computed<{ area: string; line: string } | null>(() => {
  const comments = props.payload?.comments
  const duration = props.durationSec
  if (!comments || comments.length === 0 || !Number.isFinite(duration) || duration <= 1) {
    return null
  }

  const buckets = new Float64Array(BUCKET_COUNT)
  const offset = props.payload?.offsetSec || 0
  const invDur = BUCKET_COUNT / duration

  for (let i = 0; i < comments.length; i++) {
    const t = comments[i].t + offset
    if (t < 0 || t > duration) continue
    let idx = Math.floor(t * invDur)
    if (idx >= BUCKET_COUNT) idx = BUCKET_COUNT - 1
    buckets[idx]++
  }

  // 三点加权平滑 [0.25, 0.5, 0.25]，消除单桶毛刺让高能曲线更柔和
  const smooth = new Float64Array(BUCKET_COUNT)
  let maxVal = 0
  for (let i = 0; i < BUCKET_COUNT; i++) {
    const prev = i > 0 ? buckets[i - 1] : buckets[i]
    const next = i < BUCKET_COUNT - 1 ? buckets[i + 1] : buckets[i]
    const val = prev * 0.25 + buckets[i] * 0.5 + next * 0.25
    smooth[i] = val
    if (val > maxVal) maxVal = val
  }
  if (maxVal <= 0) return null

  const stepX = VIEW_W / (BUCKET_COUNT - 1)
  const topPad = 10
  const usableH = VIEW_H - topPad - 2
  const pts: { x: number; y: number }[] = new Array(BUCKET_COUNT)

  for (let i = 0; i < BUCKET_COUNT; i++) {
    // 温和幂次压缩避免单个极端峰值把其余高能段压平
    const norm = Math.pow(smooth[i] / maxVal, 0.82)
    const y = VIEW_H - 2 - norm * usableH
    pts[i] = { x: i * stepX, y }
  }

  // 使用中点二次贝塞尔曲线串接所有采样点
  let line = `M ${pts[0].x.toFixed(1)} ${pts[0].y.toFixed(1)}`
  for (let i = 1; i < BUCKET_COUNT - 1; i++) {
    const midX = (pts[i].x + pts[i + 1].x) * 0.5
    const midY = (pts[i].y + pts[i + 1].y) * 0.5
    line += ` Q ${pts[i].x.toFixed(1)} ${pts[i].y.toFixed(1)}, ${midX.toFixed(1)} ${midY.toFixed(1)}`
  }
  const last = pts[BUCKET_COUNT - 1]
  line += ` L ${last.x.toFixed(1)} ${last.y.toFixed(1)}`

  const area = `${line} L ${VIEW_W} ${VIEW_H} L 0 ${VIEW_H} Z`
  return { area, line }
})

const playedClipWidth = computed(() => {
  const pct = Math.max(0, Math.min(100, props.progressPct || 0))
  return (pct / 100) * VIEW_W
})
</script>

<template>
  <div v-if="curvePaths" class="dm-heatmap-wrap" :class="{ expanded }" aria-hidden="true">
    <svg class="dm-heatmap-svg" :viewBox="`0 0 ${VIEW_W} ${VIEW_H}`" preserveAspectRatio="none">
      <defs>
        <linearGradient id="dm-heat-played-grad" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stop-color="var(--accent, #6366f1)" stop-opacity="0.72" />
          <stop offset="65%" stop-color="var(--accent, #6366f1)" stop-opacity="0.28" />
          <stop offset="100%" stop-color="var(--accent, #6366f1)" stop-opacity="0.04" />
        </linearGradient>
        <linearGradient id="dm-heat-rest-grad" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stop-color="#ffffff" stop-opacity="0.34" />
          <stop offset="70%" stop-color="#ffffff" stop-opacity="0.12" />
          <stop offset="100%" stop-color="#ffffff" stop-opacity="0.02" />
        </linearGradient>
        <clipPath id="dm-heat-played-clip">
          <rect x="0" y="0" :width="playedClipWidth" :height="VIEW_H" />
        </clipPath>
        <clipPath id="dm-heat-rest-clip">
          <rect :x="playedClipWidth" y="0" :width="VIEW_W - playedClipWidth" :height="VIEW_H" />
        </clipPath>
      </defs>

      <!-- 未播放区间：柔和白灰曲线 -->
      <g clip-path="url(#dm-heat-rest-clip)">
        <path :d="curvePaths.area" fill="url(#dm-heat-rest-grad)" />
        <path
          :d="curvePaths.line"
          fill="none"
          stroke="rgba(255, 255, 255, 0.48)"
          stroke-width="1.8"
          vector-effect="non-scaling-stroke"
        />
      </g>

      <!-- 已播放区间：主题强调色高亮曲线 -->
      <g clip-path="url(#dm-heat-played-clip)">
        <path :d="curvePaths.area" fill="url(#dm-heat-played-grad)" />
        <path
          :d="curvePaths.line"
          fill="none"
          stroke="var(--accent, #6366f1)"
          stroke-width="2"
          vector-effect="non-scaling-stroke"
        />
      </g>
    </svg>
  </div>
</template>

<style scoped>
.dm-heatmap-wrap {
  position: absolute;
  left: 0;
  right: 0;
  bottom: 16px;
  height: 28px;
  pointer-events: none;
  opacity: 0.88;
  transition: height 0.16s ease, opacity 0.16s ease;
}

.dm-heatmap-wrap.expanded {
  height: 36px;
  opacity: 1;
}

.dm-heatmap-svg {
  width: 100%;
  height: 100%;
  display: block;
  overflow: visible;
}
</style>
