<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useDevicePixelRatio, useResizeObserver } from '@vueuse/core'
import type { DanmakuComment, PlayerDanmakuPayload } from '../../mygo'
import { changeDanmakuSpeed, danmakuPosition, syncDanmakuClock } from '../../utils/playbackTiming'
import {
  captureDanmaku, createDanmakuRenderer,
  type DanmakuBackend, type DanmakuRenderer, type DanmakuRendererMode, type DanmakuSprite,
} from '../../utils/danmakuRenderer'

const props = defineProps<{
  visible: boolean
  paused: boolean
  positionSec: number
  seekRevision: number
  speed: number
  rendererMode: DanmakuRendererMode
  payload: PlayerDanmakuPayload | null
}>()

const hostRef = ref<HTMLDivElement | null>(null)
const activeRenderer = ref<DanmakuBackend | null>(null)

interface ActiveDanmaku extends DanmakuSprite {
  mode: number
  startTime: number
  duration: number
  width: number
  row: number
  pad: number
}

const FONT_FAMILY = '"PingFang SC", "Noto Sans CJK SC", "Microsoft YaHei", sans-serif'
const MAX_ACTIVE = 140
const MAX_POOL_SIZE = MAX_ACTIVE
const FIXED_DURATION = 4.5
const MAX_SEEK_BACKFILL = 64
const MAX_SEEK_SCAN = 120

let rafId = 0
let renderer: DanmakuRenderer | null = null
let frameOpacity = 1
let hasVisibleFrame = false
let measureCanvas: HTMLCanvasElement | null = null
let measureCtx: CanvasRenderingContext2D | null = null
let cssWidth = 0
let cssHeight = 0
let dpr = 1
let lastRenderedFontSize = 0
let lastRenderedDpr = 0

// 首次收到进度变化前保持静止，后续绘制只读取时钟，不依赖渲染帧率。
let clock = syncDanmakuClock(null, props.positionSec, 0, 0)
let lastClockSec = 0
let frozenTimeSec: number | null = null

// 弹幕调度状态与离屏 Canvas 对象池（复用画布，避免高能区频繁创建销毁触发 GC）
let sortedComments: DanmakuComment[] = []
let cursor = 0
let pendingSeekBackfill = false
let activeList: ActiveDanmaku[] = []
const spritePool: HTMLCanvasElement[] = []
let scrollTrackLast: (ActiveDanmaku | null)[] = []
let topTrackEnd: number[] = []
let bottomTrackEnd: number[] = []
// 高能刷屏去重节流：记录近期已发射文本的计数窗口，避免满屏重复短句占满全部轨道
const recentTextCounts = new Map<string, { windowStart: number; count: number }>()

function formatColor(rgb: number): string {
  if (!rgb || rgb <= 0) return '#FFFFFF'
  return '#' + (rgb & 0xffffff).toString(16).padStart(6, '0')
}

function getEffectiveFontSize(): number {
  const base = props.payload?.fontSize || 38
  const scale = Math.max(0.52, Math.min(1.35, (cssHeight || 720) / 1080))
  return Math.round(base * scale)
}

function getScrollDuration(): number {
  const spd = props.payload?.speed || 1.0
  return 10.0 / Math.max(0.5, Math.min(2.0, spd))
}

function getLayoutMetrics() {
  const fontSize = getEffectiveFontSize()
  const lineHeight = Math.round(fontSize * 1.28)
  const topPadding = Math.max(16, Math.round(cssHeight * 0.03))
  const bottomSafe = Math.max(48, Math.round(cssHeight * 0.08))
  const areaPct = Math.max(25, Math.min(100, props.payload?.areaPct || 50))
  // 按真实屏幕高度比例计算下边界，仅在接近底部时避让字幕安全区，避免 25%/50%/75% 缩水或 100% 被硬截断
  const areaBottom = Math.min(cssHeight - bottomSafe, Math.round(cssHeight * (areaPct / 100)))
  const usableH = Math.max(lineHeight * 2, areaBottom - topPadding)
  const maxScrollTracks = Math.max(2, Math.min(36, Math.floor(usableH / lineHeight)))
  return { fontSize, lineHeight, topPadding, bottomSafe, maxScrollTracks }
}

function acquireSpriteCanvas(): HTMLCanvasElement {
  return spritePool.pop() || document.createElement('canvas')
}

// 释放轨道和图集位置，再将离屏画布交还对象池。
function releaseSprite(dm: ActiveDanmaku) {
  renderer?.release(dm.sprite)
  if (dm.mode !== 4 && dm.mode !== 5 && scrollTrackLast[dm.row] === dm) {
    scrollTrackLast[dm.row] = null
  }
  if (spritePool.length < MAX_POOL_SIZE) {
    spritePool.push(dm.sprite)
  } else {
    dm.sprite.width = 0
    dm.sprite.height = 0
  }
}

function drainSpritePool() {
  while (spritePool.length > 0) {
    const c = spritePool.pop()!
    c.width = 0
    c.height = 0
  }
}

function clearActiveList() {
  for (let i = 0; i < activeList.length; i++) {
    releaseSprite(activeList[i])
  }
  activeList.length = 0
}

function measureDanmakuWidth(text: string, fontSize: number): number {
  const font = `600 ${fontSize}px ${FONT_FAMILY}`
  if (!measureCtx) {
    measureCanvas = document.createElement('canvas')
    measureCanvas.width = 1
    measureCanvas.height = 1
    measureCtx = measureCanvas.getContext('2d')
  }
  if (!measureCtx) return Math.ceil(fontSize * text.length)
  measureCtx.font = font
  return Math.ceil(measureCtx.measureText(text).width)
}

// 描边和填充只绘制一次，两种渲染器共用相同的字体回退和排版。
function createDanmakuSprite(
  text: string,
  color: string,
  fontSize: number,
  textWidth: number,
): { sprite: HTMLCanvasElement; width: number; spriteW: number; spriteH: number; pad: number } {
  const font = `600 ${fontSize}px ${FONT_FAMILY}`
  const strokeW = Math.max(2, fontSize * 0.1)
  const pad = Math.ceil(strokeW) + 2
  const spriteW = textWidth + pad * 2
  const spriteH = Math.ceil(fontSize * 1.25) + pad * 2

  const off = acquireSpriteCanvas()
  const targetW = Math.max(1, Math.ceil(spriteW * dpr))
  const targetH = Math.max(1, Math.ceil(spriteH * dpr))
  // 若复用画布尺寸与目标一致，手动清空；尺寸不同时重设宽高会自动清空画布
  const needClear = off.width === targetW && off.height === targetH
  if (!needClear) {
    off.width = targetW
    off.height = targetH
  }

  const octx = off.getContext('2d')
  if (octx) {
    octx.setTransform(dpr, 0, 0, dpr, 0, 0)
    if (needClear) {
      octx.clearRect(0, 0, spriteW, spriteH)
    }
    octx.font = font
    octx.textBaseline = 'top'
    octx.lineJoin = 'round'
    octx.lineWidth = strokeW
    octx.strokeStyle = 'rgba(0, 0, 0, 0.82)'
    octx.fillStyle = color
    octx.strokeText(text, pad, pad)
    octx.fillText(text, pad, pad)
  }
  return { sprite: off, width: textWidth, spriteW, spriteH, pad }
}

function resetTracks() {
  const { maxScrollTracks } = getLayoutMetrics()
  clearActiveList()
  scrollTrackLast = new Array(maxScrollTracks).fill(null)
  topTrackEnd = new Array(Math.min(6, maxScrollTracks)).fill(-1e9)
  bottomTrackEnd = new Array(Math.min(6, maxScrollTracks)).fill(-1e9)
  recentTextCounts.clear()
}

// 高能区同文刷屏节流：同一文本在 1.2 秒窗口内最多放行 2 条，避免刷屏占满所有防重叠轨道
function allowTextBurst(text: string, nowSec: number): boolean {
  const key = text.trim()
  if (!key) return false
  if (recentTextCounts.size > 160) {
    for (const [k, v] of recentTextCounts) {
      if (nowSec - v.windowStart > 1.5) recentTextCounts.delete(k)
    }
  }
  const entry = recentTextCounts.get(key)
  if (!entry || nowSec - entry.windowStart > 1.2) {
    recentTextCounts.set(key, { windowStart: nowSec, count: 1 })
    return true
  }
  if (entry.count >= 2) {
    return false
  }
  entry.count++
  return true
}

function findStartIndex(targetTime: number): number {
  const offset = props.payload?.offsetSec || 0
  let lo = 0
  let hi = sortedComments.length
  while (lo < hi) {
    const mid = (lo + hi) >>> 1
    if (sortedComments[mid].t + offset < targetTime) {
      lo = mid + 1
    } else {
      hi = mid
    }
  }
  return lo
}

function seekTo(nowSec: number) {
  resetTracks()
  // 回溯整个在屏存活时间窗（默认滚动 10s / 固定 4.5s），让跳转首帧立即铺满当前本应在屏的弹幕
  const lookback = Math.max(getScrollDuration(), FIXED_DURATION)
  cursor = findStartIndex(Math.max(0, nowSec - lookback))
  pendingSeekBackfill = true
  lastClockSec = nowSec
}

// 暂停或缓冲时保留最后绘制位置，正常播放时由单调时钟连续推进。
function getCurrentTimeSec(wallNowMs: number): number {
  if (props.paused) {
    return frozenTimeSec ?? props.positionSec
  }
  return danmakuPosition(clock, wallNowMs)
}

/**
 * 为滚动弹幕分配一条数学上严格无碰撞（入场不重叠 + 全程不追尾）的轨道；
 * 当所有轨道均被占用时返回 -1（主动丢弃该条弹幕），彻底杜绝高密度场景下的重叠糊字。
 */
function pickScrollRow(nowSec: number, startSec: number, width: number, duration: number): number {
  const { maxScrollTracks } = getLayoutMetrics()
  if (scrollTrackLast.length !== maxScrollTracks) {
    scrollTrackLast = new Array(maxScrollTracks).fill(null)
  }

  const gap = Math.max(24, Math.round(cssWidth * 0.022))
  const curSpeed = (cssWidth + width) / duration
  const curLeftNow = cssWidth - curSpeed * Math.max(0, nowSec - startSec)

  for (let i = 0; i < maxScrollTracks; i++) {
    const prev = scrollTrackLast[i]
    if (!prev || nowSec >= prev.startTime + prev.duration) {
      return i
    }
    const prevElapsed = nowSec - prev.startTime
    const prevSpeed = (cssWidth + prev.width) / prev.duration
    const prevRightNow = cssWidth - prevSpeed * prevElapsed + prev.width

    // 1. 当前时刻前一条弹幕尾部必须已让出新弹幕左边缘 + 安全间距
    if (prevRightNow + gap > curLeftNow) {
      continue
    }
    // 2. 前一条完全离屏（右边缘到达 x=0）时，新弹幕左边缘仍须保持至少 gap 间距，保证匀速飞行全程永不追尾
    const prevRemain = prev.startTime + prev.duration - nowSec
    const curLeftAtPrevExit = curLeftNow - curSpeed * prevRemain
    if (curLeftAtPrevExit >= gap) {
      return i
    }
  }
  return -1
}

/**
 * 为顶部/底部固定弹幕分配空闲轨道；满轨时返回 -1 主动丢弃，防止固定弹幕互相叠字。
 */
function pickFixedRow(tracks: number[], nowSec: number): number {
  for (let i = 0; i < tracks.length; i++) {
    if (tracks[i] <= nowSec) return i
  }
  return -1
}

// 只在确实有弹幕需要展示时分配图形资源。切换画布不重置时间和轨道。
function mountRenderer(mode: DanmakuRendererMode) {
  const host = hostRef.value
  if (!host || cssWidth <= 0 || cssHeight <= 0) return
  renderer?.dispose()
  renderer = createDanmakuRenderer(
    mode, Math.round(cssWidth * dpr), Math.round(cssHeight * dpr), MAX_ACTIVE, fallbackToCanvas,
  )
  activeRenderer.value = renderer?.kind ?? null
  if (!renderer) {
    host.replaceChildren()
    return
  }
  renderer.canvas.style.cssText = 'display:block;width:100%;height:100%'
  host.replaceChildren(renderer.canvas)
}

// 即使暂停时上下文丢失，也要立即用上一帧的位置重绘，不能等待下一个进度事件。
function fallbackToCanvas() {
  if (renderer?.kind !== 'webgl2') return
  mountRenderer('canvas2d')
  renderer?.draw(activeList, frameOpacity, dpr)
}

// 图集容量不足或上传失败时，同一帧完整交给 2D，避免部分弹幕丢失。
function presentFrame() {
  // 空白区间只在最后一条弹幕消失时清屏一次，避免每帧向 GPU 提交空画面。
  if (!activeList.length && !hasVisibleFrame) return
  if (!renderer && activeList.length) mountRenderer(props.rendererMode)
  if (!renderer) return
  hasVisibleFrame = activeList.length > 0
  try {
    renderer.draw(activeList, frameOpacity, dpr)
  } catch (error) {
    if (renderer.kind !== 'webgl2') throw error
    console.warn('WebGL 2 弹幕绘制失败，改用 Canvas 2D', error)
    fallbackToCanvas()
  }
}

function stopLoop() {
  if (rafId) {
    window.cancelAnimationFrame(rafId)
    rafId = 0
  }
}

// 进度停止变化后，画到外推上限就停掉 rAF，直到收到新进度。
function canAnimate(wallNowMs: number): boolean {
  return Boolean(
    props.visible && !props.paused && props.payload && sortedComments.length > 0 &&
    clock.speed > 0 && wallNowMs - clock.wallMs < clock.limitMs,
  )
}

function startLoop() {
  if (rafId) return
  rafId = window.requestAnimationFrame(tick)
}

function drawFrame(wallNowMs: number) {
  if (cssWidth <= 0 || cssHeight <= 0) return

  if (!props.visible || !props.payload || sortedComments.length === 0) {
    if (activeList.length > 0) clearActiveList()
    presentFrame()
    return
  }

  const { fontSize, lineHeight, topPadding, bottomSafe } = getLayoutMetrics()
  // 窗口缩放或字号变化时重建离屏位图，保证清晰度与轨道高度一致
  if (lastRenderedFontSize !== fontSize || lastRenderedDpr !== dpr) {
    lastRenderedFontSize = fontSize
    lastRenderedDpr = dpr
    seekTo(getCurrentTimeSec(wallNowMs))
  }

  const positionSec = getCurrentTimeSec(wallNowMs)
  if (positionSec - lastClockSec > 1.2) {
    seekTo(positionSec)
  }
  // 超时恢复时若播放器落后于已绘制位置，仍不允许弹幕回退。
  const nowSec = Math.max(lastClockSec, positionSec)
  lastClockSec = nowSec

  const scrollDur = getScrollDuration()
  const fixedDur = FIXED_DURATION
  const offset = props.payload.offsetSec || 0

  frameOpacity = Math.max(0.2, Math.min(1, (props.payload.opacity || 80) / 100))

  // 辅助：尝试发射单条弹幕到严格无碰撞轨道（返回 true 表示成功入屏）
  const tryEmitComment = (item: DanmakuComment, startSec: number): boolean => {
    const dur = item.m === 4 || item.m === 5 ? fixedDur : scrollDur
    if (nowSec - startSec >= dur) return false
    if (!allowTextBurst(item.text, startSec)) return false

    // 先测宽并尝试分配严格无碰撞轨道；满轨时直接跳过，不创建离屏画布，彻底杜绝重叠
    const textWidth = measureDanmakuWidth(item.text, fontSize)
    let row = -1
    if (item.m === 5) {
      row = pickFixedRow(topTrackEnd, nowSec)
      if (row < 0) return false
      topTrackEnd[row] = startSec + dur
    } else if (item.m === 4) {
      row = pickFixedRow(bottomTrackEnd, nowSec)
      if (row < 0) return false
      bottomTrackEnd[row] = startSec + dur
    } else {
      row = pickScrollRow(nowSec, startSec, textWidth, dur)
      if (row < 0) return false
    }

    const color = formatColor(item.c)
    const { sprite, width, spriteW, spriteH, pad } = createDanmakuSprite(item.text, color, fontSize, textWidth)

    const dm: ActiveDanmaku = {
      drawX: 0,
      drawY: 0,
      mode: item.m,
      startTime: startSec,
      duration: dur,
      width,
      row,
      sprite,
      spriteW,
      spriteH,
      pad,
    }
    if (item.m !== 4 && item.m !== 5) {
      scrollTrackLast[row] = dm
    }
    activeList.push(dm)
    return true
  }

  // Seek 首帧瞬时回填：对 [T - lookback, T] 窗口内仍存活的弹幕按时间升序均匀排轨，直接呈现在屏内真实位置
  if (pendingSeekBackfill) {
    pendingSeekBackfill = false
    const endIdx = findStartIndex(nowSec + 0.001)
    const total = endIdx - cursor
    if (total > 0) {
      // 超高能区（窗口内超过 120 条）按等距步长均匀采样，保证屏幕左/中/右均衡分布且单帧耗时可控
      const step = total > MAX_SEEK_SCAN ? total / MAX_SEEK_SCAN : 1
      let emitted = 0
      let prevIdx = -1
      for (let pos = cursor; pos < endIdx; pos += step) {
        const idx = Math.floor(pos)
        if (idx === prevIdx || idx >= endIdx) continue
        prevIdx = idx
        if (activeList.length >= MAX_ACTIVE || emitted >= MAX_SEEK_BACKFILL) break
        const item = sortedComments[idx]
        const startSec = item.t + offset
        if (startSec > nowSec) break
        if (tryEmitComment(item, startSec)) {
          emitted++
        }
      }
    }
    cursor = Math.max(cursor, endIdx)
  } else {
    // 常规逐帧发射：从游标发射到达当前时间点的弹幕
    let emitted = 0
    while (cursor < sortedComments.length) {
      const item = sortedComments[cursor]
      const startSec = item.t + offset
      if (startSec > nowSec) break
      cursor++

      // 高密度弹幕池保护：避免单屏瞬间爆量造成卡顿或完全遮挡画面
      if (activeList.length >= MAX_ACTIVE || emitted >= 18) continue
      if (tryEmitComment(item, startSec)) {
        emitted++
      }
    }
  }

  // 先压缩活动列表并计算本帧位置，保留滚动方向的小数位。
  let writeIdx = 0
  for (let i = 0; i < activeList.length; i++) {
    const dm = activeList[i]
    const elapsed = nowSec - dm.startTime
    if (elapsed < 0 || elapsed >= dm.duration) {
      releaseSprite(dm)
      continue
    }

    activeList[writeIdx++] = dm

    let x = 0
    let y = 0
    if (dm.mode === 5) {
      x = (cssWidth - dm.width) * 0.5
      y = topPadding + dm.row * lineHeight
    } else if (dm.mode === 4) {
      x = (cssWidth - dm.width) * 0.5
      y = cssHeight - bottomSafe - (dm.row + 1) * lineHeight
    } else {
      const progress = elapsed / dm.duration
      x = cssWidth - (cssWidth + dm.width) * progress
      y = topPadding + dm.row * lineHeight
    }

    dm.drawX = x - dm.pad
    dm.drawY = Math.round((y - dm.pad) * dpr) / dpr
  }
  activeList.length = writeIdx
  presentFrame()
}

function tick(wallNowMs: number) {
  rafId = 0
  drawFrame(wallNowMs)
  if (canAnimate(wallNowMs)) {
    rafId = window.requestAnimationFrame(tick)
  }
}

function syncLoopAndRedraw() {
  if (!props.visible || !props.payload || sortedComments.length === 0) {
    stopLoop()
    clearActiveList()
    presentFrame()
    return
  }
  if (props.paused) {
    // 暂停态渲染单帧冻结画面后立刻停掉 rAF，实现 0% 待机开销
    stopLoop()
    drawFrame(performance.now())
    return
  }
  startLoop()
}

// 后端切换只替换内部画布。外层尺寸始终由播放器布局决定。
function resizeCanvas() {
  const host = hostRef.value
  if (!host) return
  const rect = host.getBoundingClientRect()
  if (rect.width <= 0 || rect.height <= 0) return
  cssWidth = rect.width
  cssHeight = rect.height
  dpr = Math.min(window.devicePixelRatio || 1, 2)
  if (renderer) {
    const canvas = renderer.canvas
    const w = Math.round(cssWidth * dpr)
    const h = Math.round(cssHeight * dpr)
    if (canvas.width !== w) canvas.width = w
    if (canvas.height !== h) canvas.height = h
  }
  if (props.visible && sortedComments.length) syncLoopAndRedraw()
}

// 合并时钟输入，避免暂停与进度同时更新时误把轮询校正当成跳转。
watch(
  () => [props.positionSec, props.paused, props.seekRevision, props.speed] as const,
  ([position, paused, seekRevision, rate], [prevPosition, wasPaused, prevSeekRevision, prevRate]) => {
    const nowMs = performance.now()
    const seeked = seekRevision !== prevSeekRevision
    if (paused) {
      if (!wasPaused) {
        frozenTimeSec = lastClockSec
        stopLoop()
      }
      // 已暂停的画布保持最后一帧，只有确认跳转或逐帧才移动。
      if (seeked) {
        frozenTimeSec = position
        seekTo(position)
        syncLoopAndRedraw()
      }
      return
    }

    const estimated = danmakuPosition(clock, nowMs)
    const positionChanged = position !== prevPosition
    // 快捷键调速可能先于下次进度回报，沿用当前帧，不能停掉绘制循环。
    if (!seeked && !wasPaused && !positionChanged && rate !== prevRate) {
      clock = changeDanmakuSpeed(clock, nowMs, rate || 1)
      syncLoopAndRedraw()
      return
    }
    const jumped = seeked || (!wasPaused && (position < prevPosition - 0.2 || position > estimated + 0.45))
    // 离开缓冲或暂停时，只有进度变化才重新启动外推。
    const anchor = wasPaused && !seeked && !positionChanged ? (frozenTimeSec ?? position) : position
    const speed = positionChanged || seeked ? props.speed || 1 : 0
    // 仅连续播放时平滑校准，跳转和恢复不沿用旧时钟的偏差。
    clock = syncDanmakuClock(jumped || wasPaused ? null : clock, anchor, nowMs, speed)
    frozenTimeSec = null
    if (jumped) {
      seekTo(position)
    }
    syncLoopAndRedraw()
  },
)

watch(
  () => props.payload,
  (nextPayload, previousPayload) => {
    const sameComments = Boolean(nextPayload && previousPayload && nextPayload.comments === previousPayload.comments)
    sortedComments = nextPayload?.comments ?? []
    if (nextPayload && previousPayload && nextPayload.comments === previousPayload.comments) {
      const onlyOpacityChanged =
        nextPayload.fontSize === previousPayload.fontSize &&
        nextPayload.areaPct === previousPayload.areaPct &&
        nextPayload.speed === previousPayload.speed &&
        nextPayload.offsetSec === previousPayload.offsetSec
      if (onlyOpacityChanged) {
        // 仅调整不透明度时直接重绘当前帧，避免清空并重排屏幕中正在滚动的弹幕。
        syncLoopAndRedraw()
        return
      }
    } else if (props.paused) {
      frozenTimeSec = props.positionSec
    }
    // 更换弹幕列表时按当前片源定位，同一列表调整排版样式时保留暂停帧。
    const position = getCurrentTimeSec(performance.now())
    seekTo(sameComments ? Math.max(lastClockSec, position) : position)
    syncLoopAndRedraw()
  },
  { immediate: true },
)

watch(
  () => props.visible,
  () => {
    if (props.visible) {
      seekTo(getCurrentTimeSec(performance.now()))
    }
    syncLoopAndRedraw()
  },
)

// 暂停或正在播放时均保留当前帧，切换渲染器不重新发射弹幕。
watch(() => props.rendererMode, (mode) => {
  if (!renderer) return
  mountRenderer(mode)
  presentFrame()
})

// 窗口跨屏时 CSS 尺寸可能不变，仍需按新的像素密度重新绘制文字。
const { pixelRatio } = useDevicePixelRatio()
watch(pixelRatio, resizeCanvas)
useResizeObserver(hostRef, resizeCanvas)

onMounted(() => {
  resizeCanvas()
})

onBeforeUnmount(() => {
  stopLoop()
  clearActiveList()
  drainSpritePool()
  if (measureCanvas) {
    measureCanvas.width = 0
    measureCanvas.height = 0
    measureCanvas = null
    measureCtx = null
  }
  renderer?.dispose()
  renderer = null
})

// 导出当前可见弹幕层的透明 PNG DataURL，供截图时与视频帧合成
function captureOverlayPNG(): string {
  if (!props.visible || !props.payload || activeList.length === 0) return ''
  const canvas = renderer?.canvas
  if (!canvas || canvas.width <= 0 || canvas.height <= 0) return ''
  try {
    return captureDanmaku(canvas, activeList, frameOpacity, dpr)
  } catch {
    return ''
  }
}

defineExpose({ captureOverlayPNG, activeRenderer })
</script>

<template>
  <div ref="hostRef" class="danmaku-canvas" aria-hidden="true" />
</template>

<style scoped>
.danmaku-canvas {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  pointer-events: none;
  z-index: 5;
}
</style>
