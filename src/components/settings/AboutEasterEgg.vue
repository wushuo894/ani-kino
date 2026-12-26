<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref } from 'vue'
import { NIcon } from 'naive-ui'
import { CloseOutline, PaperPlaneOutline, SparklesOutline } from '@vicons/ionicons5'

interface Particle {
  x: number
  y: number
  vx: number
  vy: number
  size: number
  rot: number
  vrot: number
  alpha: number
  life: number
  maxLife: number
  kind: 'emoji' | 'dot' | 'star'
  emoji?: string
  color: string
}

interface EasterDanmaku {
  id: number
  text: string
  color: string
  mode: 'scroll' | 'top' | 'bottom'
  x: number
  y: number
  speed: number
  fontSize: number
  bornAt: number
  duration: number
  mine?: boolean
}

const canvasRef = ref<HTMLCanvasElement | null>(null)
const danmakuActive = ref(false)
const userInput = ref('')
const inputRef = ref<HTMLInputElement | null>(null)

let rafId = 0
let lastTs = 0
let nextDmId = 1
const particles: Particle[] = []
const danmakus: EasterDanmaku[] = []
const pendingTimers: number[] = []

const EMOJI_POOL = ['🍿', '🎬', '✨', '🎞️', '⭐', '💜', '🩵']
const COLOR_POOL = ['#818cf8', '#38bdf8', '#f472b6', '#fbbf24', '#34d399', '#fb7185', '#ffffff']

const PRESET_DANMAKU: { text: string; color: string; mode?: 'scroll' | 'top' | 'bottom' }[] = [
  { text: '前方高能反应！剧场彩蛋已开启 🎬', color: '#fbbf24', mode: 'top' },
  { text: '这画质开了 Anime4K 吧？太清了！', color: '#ffffff' },
  { text: '零 CGO 纯 Go 写的原生桌面影院 ✨', color: '#38bdf8' },
  { text: '今晚再看一集就睡（第 12 集）', color: '#f472b6' },
  { text: '爆米花已备好 🍿🍿🍿', color: '#fde68a' },
  { text: '弹幕护体！！！', color: '#34d399' },
  { text: '60fps Canvas 丝滑起飞 ~', color: '#a5b4fc' },
  { text: '4K 杜比视界金标太帅了', color: '#fbbf24' },
  { text: '追番人的终极快乐 🎞️', color: '#ffffff' },
  { text: '完结撒花 ★,°*:.☆(￣▽￣)/$:*.°★*', color: '#f472b6', mode: 'bottom' },
  { text: 'OP 这么好听当然不能跳过！', color: '#38bdf8' },
  { text: '谢谢你发现这个小彩蛋 ♥', color: '#fb7185' },
  { text: '欢迎在下方发射你的专属弹幕 ~', color: '#fde68a', mode: 'top' },
  { text: '这辈子都是 AniKino 影院人！', color: '#a5b4fc' },
  { text: '再来一集！再来一集！', color: '#ffffff' },
  { text: 'libmpv + Anime4K 永远的神', color: '#34d399' },
]

function resizeCanvas() {
  const c = canvasRef.value
  if (!c) return
  const dpr = Math.min(window.devicePixelRatio || 1, 2)
  const w = window.innerWidth
  const h = window.innerHeight
  if (c.width !== Math.round(w * dpr) || c.height !== Math.round(h * dpr)) {
    c.width = Math.round(w * dpr)
    c.height = Math.round(h * dpr)
    c.style.width = `${w}px`
    c.style.height = `${h}px`
  }
}

function spawnParticles(x: number, y: number, count: number, power = 1) {
  for (let i = 0; i < count; i++) {
    const angle = -Math.PI / 2 + (Math.random() - 0.5) * Math.PI * 1.35
    const speed = (220 + Math.random() * 340) * power
    const roll = Math.random()
    const kind: Particle['kind'] = roll < 0.42 ? 'emoji' : roll < 0.72 ? 'star' : 'dot'
    particles.push({
      x,
      y,
      vx: Math.cos(angle) * speed,
      vy: Math.sin(angle) * speed - 60 * power,
      size: kind === 'emoji' ? 16 + Math.random() * 10 : 4 + Math.random() * 5,
      rot: Math.random() * Math.PI * 2,
      vrot: (Math.random() - 0.5) * 8,
      alpha: 1,
      life: 0,
      maxLife: 1.05 + Math.random() * 0.75,
      kind,
      emoji: EMOJI_POOL[Math.floor(Math.random() * EMOJI_POOL.length)],
      color: COLOR_POOL[Math.floor(Math.random() * COLOR_POOL.length)],
    })
  }
  ensureLoop()
}

function pushDanmaku(text: string, color: string, mode: 'scroll' | 'top' | 'bottom' = 'scroll', mine = false) {
  const vw = window.innerWidth
  const vh = window.innerHeight
  const fontSize = mine ? 24 : 18 + Math.floor(Math.random() * 5)
  let y = 84 + Math.random() * Math.max(180, vh * 0.52)
  if (mode === 'top') {
    y = 76 + (nextDmId % 3) * 34
  } else if (mode === 'bottom') {
    y = vh - 140 - (nextDmId % 2) * 34
  }
  danmakus.push({
    id: nextDmId++,
    text,
    color,
    mode,
    x: mode === 'scroll' ? vw + 24 : vw / 2,
    y,
    speed: 145 + Math.random() * 95,
    fontSize,
    bornAt: performance.now(),
    duration: mode === 'scroll' ? 12000 : 3800,
    mine,
  })
  ensureLoop()
}

function startDanmakuCarnival(originX: number, originY: number) {
  danmakuActive.value = true
  // 开场礼花大爆发
  spawnParticles(originX, originY, 36, 1.35)
  spawnParticles(window.innerWidth * 0.2, window.innerHeight * 0.25, 18, 1.05)
  spawnParticles(window.innerWidth * 0.8, window.innerHeight * 0.25, 18, 1.05)

  // 错峰发射一波精选剧场弹幕
  PRESET_DANMAKU.forEach((item, idx) => {
    const tid = window.setTimeout(() => {
      if (!danmakuActive.value) return
      pushDanmaku(item.text, item.color, item.mode || 'scroll', false)
    }, idx * 340)
    pendingTimers.push(tid)
  })

  void nextTick(() => {
    inputRef.value?.focus()
  })
}

function sendUserDanmaku() {
  const text = userInput.value.trim()
  if (!text) return
  const color = COLOR_POOL[Math.floor(Math.random() * (COLOR_POOL.length - 1))]
  pushDanmaku(text, color, 'scroll', true)
  spawnParticles(window.innerWidth / 2, window.innerHeight - 68, 10, 0.85)
  userInput.value = ''
}

function closeCarnival() {
  danmakuActive.value = false
  danmakus.length = 0
  while (pendingTimers.length > 0) {
    const tid = pendingTimers.pop()
    if (tid) window.clearTimeout(tid)
  }
}

function drawStar(ctx: CanvasRenderingContext2D, r: number) {
  ctx.beginPath()
  for (let i = 0; i < 5; i++) {
    const a1 = (i * 2 * Math.PI) / 5 - Math.PI / 2
    const a2 = a1 + Math.PI / 5
    if (i === 0) ctx.moveTo(Math.cos(a1) * r, Math.sin(a1) * r)
    else ctx.lineTo(Math.cos(a1) * r, Math.sin(a1) * r)
    ctx.lineTo(Math.cos(a2) * (r * 0.45), Math.sin(a2) * (r * 0.45))
  }
  ctx.closePath()
  ctx.fill()
}

function tick(ts: number) {
  const dt = lastTs ? Math.min(0.05, (ts - lastTs) / 1000) : 0.016
  lastTs = ts

  const c = canvasRef.value
  if (!c) {
    rafId = 0
    return
  }
  resizeCanvas()
  const ctx = c.getContext('2d')
  if (!ctx) {
    rafId = 0
    return
  }

  const dpr = Math.min(window.devicePixelRatio || 1, 2)
  ctx.save()
  ctx.scale(dpr, dpr)
  ctx.clearRect(0, 0, window.innerWidth, window.innerHeight)

  // 1. 更新并渲染物理粒子喷泉
  const gravity = 860
  for (let i = particles.length - 1; i >= 0; i--) {
    const p = particles[i]
    p.life += dt
    if (p.life >= p.maxLife) {
      particles.splice(i, 1)
      continue
    }
    p.vy += gravity * dt
    p.vx *= 0.992
    p.x += p.vx * dt
    p.y += p.vy * dt
    p.rot += p.vrot * dt
    const ratio = p.life / p.maxLife
    p.alpha = ratio > 0.65 ? Math.max(0, 1 - (ratio - 0.65) / 0.35) : 1

    ctx.save()
    ctx.globalAlpha = p.alpha
    ctx.translate(p.x, p.y)
    ctx.rotate(p.rot)
    if (p.kind === 'emoji' && p.emoji) {
      ctx.font = `${Math.round(p.size)}px "Apple Color Emoji", "Segoe UI Emoji", "Noto Color Emoji", sans-serif`
      ctx.textAlign = 'center'
      ctx.textBaseline = 'middle'
      ctx.fillText(p.emoji, 0, 0)
    } else if (p.kind === 'star') {
      ctx.fillStyle = p.color
      drawStar(ctx, p.size)
    } else {
      ctx.fillStyle = p.color
      ctx.beginPath()
      ctx.arc(0, 0, p.size * 0.6, 0, Math.PI * 2)
      ctx.fill()
    }
    ctx.restore()
  }

  // 2. 更新并渲染剧场弹幕层
  const now = performance.now()
  for (let i = danmakus.length - 1; i >= 0; i--) {
    const dm = danmakus[i]
    const elapsed = now - dm.bornAt
    if (dm.mode === 'scroll') {
      dm.x -= dm.speed * dt
    }

    ctx.save()
    ctx.font = `700 ${dm.fontSize}px -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", sans-serif`
    ctx.textBaseline = 'middle'
    const textW = ctx.measureText(dm.text).width

    if ((dm.mode === 'scroll' && dm.x + textW < -40) || (dm.mode !== 'scroll' && elapsed > dm.duration)) {
      ctx.restore()
      danmakus.splice(i, 1)
      continue
    }

    ctx.textAlign = dm.mode === 'scroll' ? 'left' : 'center'
    ctx.lineJoin = 'round'
    ctx.lineWidth = 3.5
    ctx.strokeStyle = 'rgba(0, 0, 0, 0.72)'
    ctx.strokeText(dm.text, dm.x, dm.y)

    ctx.fillStyle = dm.color
    ctx.fillText(dm.text, dm.x, dm.y)

    // 用户自己发射的弹幕加上一圈精致高亮底框
    if (dm.mine) {
      const padX = 10
      const boxH = dm.fontSize + 10
      const boxX = dm.mode === 'scroll' ? dm.x - padX : dm.x - textW / 2 - padX
      ctx.strokeStyle = 'rgba(255, 255, 255, 0.85)'
      ctx.lineWidth = 1.6
      ctx.beginPath()
      ctx.roundRect(boxX, dm.y - boxH / 2, textW + padX * 2, boxH, 999)
      ctx.stroke()
    }
    ctx.restore()
  }

  ctx.restore()

  if (particles.length > 0 || danmakus.length > 0) {
    rafId = window.requestAnimationFrame(tick)
  } else {
    rafId = 0
    lastTs = 0
  }
}

function ensureLoop() {
  if (!rafId) {
    lastTs = 0
    rafId = window.requestAnimationFrame(tick)
  }
}

/** 供关于页 Logo 点击调用：触发物理粒子喷泉，达标时同时开启剧场弹幕狂欢。 */
function triggerBurst(x: number, y: number, combo: number) {
  const count = Math.min(26, 9 + combo * 2)
  const power = Math.min(1.35, 0.88 + combo * 0.08)
  spawnParticles(x, y, count, power)

  if (combo === 5 && !danmakuActive.value) {
    startDanmakuCarnival(x, y)
  } else if (combo > 5 && combo % 5 === 0) {
    // 连击每满 5 次再来一发礼花 + 额外弹幕
    spawnParticles(x, y, 28, 1.3)
    const picked = PRESET_DANMAKU[Math.floor(Math.random() * PRESET_DANMAKU.length)]
    pushDanmaku(picked.text, picked.color, 'scroll', false)
  }
}

onBeforeUnmount(() => {
  closeCarnival()
  particles.length = 0
  if (rafId) {
    window.cancelAnimationFrame(rafId)
    rafId = 0
  }
})

defineExpose({ triggerBurst, closeCarnival })
</script>

<template>
  <Teleport to="body">
    <canvas ref="canvasRef" class="easter-egg-canvas" aria-hidden="true" />

    <Transition name="easter-bar-pop">
      <div v-if="danmakuActive" class="easter-dm-bar">
        <span class="easter-dm-badge">
          <NIcon :size="14"><SparklesOutline /></NIcon>
          <span>剧场弹幕</span>
        </span>
        <input
          ref="inputRef"
          v-model="userInput"
          type="text"
          maxlength="40"
          class="easter-dm-input"
          placeholder="发一条弹幕一起热闹一下..."
          @keydown.enter="sendUserDanmaku"
          @keydown.esc="closeCarnival"
        />
        <button
          type="button"
          class="easter-dm-send"
          :disabled="!userInput.trim()"
          title="发射弹幕"
          @click="sendUserDanmaku"
        >
          <NIcon :size="14"><PaperPlaneOutline /></NIcon>
          <span>发射</span>
        </button>
        <button
          type="button"
          class="easter-dm-close"
          title="关闭彩蛋"
          @click="closeCarnival"
        >
          <NIcon :size="15"><CloseOutline /></NIcon>
        </button>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.easter-egg-canvas {
  position: fixed;
  inset: 0;
  z-index: 3500;
  pointer-events: none;
}

.easter-dm-bar {
  position: fixed;
  left: 50%;
  bottom: 26px;
  transform: translateX(-50%);
  z-index: 3510;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 8px 6px 12px;
  border-radius: 999px;
  width: min(480px, 90vw);
  color: #f8fafc;
  background: rgba(16, 20, 32, 0.84);
  backdrop-filter: blur(22px) saturate(170%);
  -webkit-backdrop-filter: blur(22px) saturate(170%);
  box-shadow:
    0 18px 44px rgba(0, 0, 0, 0.46),
    inset 0 1px 0 rgba(255, 255, 255, 0.12);
}

.easter-dm-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12px;
  font-weight: 700;
  color: #fbbf24;
  white-space: nowrap;
  flex-shrink: 0;
}

.easter-dm-input {
  flex: 1;
  min-width: 0;
  height: 30px;
  padding: 0 10px;
  border-radius: 999px;
  border: none;
  outline: none;
  background: rgba(255, 255, 255, 0.08);
  color: #ffffff;
  font-size: 12.5px;
  font-family: inherit;
}

.easter-dm-input::placeholder {
  color: rgba(203, 213, 225, 0.6);
}

.easter-dm-send {
  height: 30px;
  padding: 0 12px;
  border-radius: 999px;
  border: none;
  background: var(--accent, #6366f1);
  color: #ffffff;
  font-size: 12px;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  cursor: pointer;
  flex-shrink: 0;
  transition: filter 0.15s ease, opacity 0.15s ease;
}

.easter-dm-send:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.easter-dm-send:hover:not(:disabled) {
  filter: brightness(1.1);
}

.easter-dm-close {
  width: 28px;
  height: 28px;
  border-radius: 999px;
  border: none;
  background: transparent;
  color: rgba(203, 213, 225, 0.78);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  flex-shrink: 0;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.easter-dm-close:hover {
  background: rgba(255, 255, 255, 0.12);
  color: #ffffff;
}

.easter-bar-pop-enter-active,
.easter-bar-pop-leave-active {
  transition: opacity 0.22s ease, transform 0.24s cubic-bezier(0.22, 1, 0.36, 1);
}

.easter-bar-pop-enter-from,
.easter-bar-pop-leave-to {
  opacity: 0;
  transform: translate(-50%, 14px);
}
</style>
