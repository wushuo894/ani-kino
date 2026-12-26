<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useEventListener } from '@vueuse/core'
import { NIcon } from 'naive-ui'
import { CloseOutline, CutOutline, RefreshOutline, SparklesOutline } from '@vicons/ionicons5'

const props = defineProps<{
  show: boolean
  appVersion: string
  platformLabel: string
  engineSummary: string
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
}>()

interface AnimeQuote {
  text: string
  from: string
}

const QUOTES: AnimeQuote[] = [
  { text: '只要记住你的名字，不管你在世界的哪个地方，我一定会去见你。', from: '你的名字。' },
  { text: '勇者辛美尔的话，一定会这么做的。', from: '葬送的芙莉莲' },
  { text: '我们所度过的每个平凡的日常，也许就是连续发生的奇迹。', from: '日常' },
  { text: '能哭的地方，只有厕所和爸爸的怀里。', from: 'CLANNAD' },
  { text: '错的不是我，是这个世界。', from: '东京食尸鬼' },
  { text: '我想成为哪怕只有一瞬间也能闪耀光芒的人。', from: '吹响！上低音号' },
  { text: '银河铁道没有终点，下一站依然是星辰大海。', from: 'AniKino 深夜放映厅' },
  { text: '愿每一帧热爱，都被温柔以待。', from: 'AniKino Cinema' },
]

const ticketNo = ref('')
const seatLabel = ref('')
const quoteIndex = ref(0)
const torn = ref(false)
const confettiBurst = ref<{ id: number; tx: number; ty: number; rot: number; color: string }[]>([])

// 3D 倾斜与全息反光坐标
const tiltX = ref(0)
const tiltY = ref(0)
const glareX = ref(50)
const glareY = ref(50)
const hovering = ref(false)

const currentQuote = computed(() => QUOTES[quoteIndex.value % QUOTES.length])
const todayText = computed(() => {
  const d = new Date()
  const y = d.getFullYear()
  const m = String(d.getMonth() + 1).padStart(2, '0')
  const day = String(d.getDate()).padStart(2, '0')
  return `${y}.${m}.${day}`
})

function rollTicket() {
  const num = String(Math.floor(1000 + Math.random() * 9000))
  ticketNo.value = `AK-${new Date().getFullYear()}-${num}`
  const rows = ['A', 'B', 'C', 'D', 'F', 'G']
  const row = rows[Math.floor(Math.random() * rows.length)]
  const col = String(Math.floor(1 + Math.random() * 14)).padStart(2, '0')
  seatLabel.value = `VIP · ${row}排${col}座`
  quoteIndex.value = Math.floor(Math.random() * QUOTES.length)
  torn.value = false
  confettiBurst.value = []
}

watch(
  () => props.show,
  (vis) => {
    if (vis) {
      rollTicket()
      tiltX.value = 0
      tiltY.value = 0
      hovering.value = false
    }
  },
)

function handleCardMove(e: MouseEvent) {
  const el = e.currentTarget as HTMLElement | null
  if (!el) return
  const rect = el.getBoundingClientRect()
  const px = (e.clientX - rect.left) / rect.width
  const py = (e.clientY - rect.top) / rect.height
  hovering.value = true
  tiltY.value = (px - 0.5) * 18
  tiltX.value = (0.5 - py) * 14
  glareX.value = Math.round(px * 100)
  glareY.value = Math.round(py * 100)
}

function handleCardLeave() {
  hovering.value = false
  tiltX.value = 0
  tiltY.value = 0
  glareX.value = 50
  glareY.value = 50
}

function handleTearStub() {
  if (torn.value) return
  torn.value = true
  const colors = ['#818cf8', '#38bdf8', '#fbbf24', '#f472b6', '#34d399', '#fb7185']
  confettiBurst.value = Array.from({ length: 24 }, (_, idx) => ({
    id: idx,
    tx: (Math.random() - 0.5) * 240,
    ty: -60 - Math.random() * 160,
    rot: (Math.random() - 0.5) * 520,
    color: colors[idx % colors.length],
  }))
}

const ticketStyle = computed(() => ({
  transform: `perspective(1000px) rotateX(${tiltX.value.toFixed(2)}deg) rotateY(${tiltY.value.toFixed(2)}deg)`,
  '--glare-x': `${glareX.value}%`,
  '--glare-y': `${glareY.value}%`,
}))

useEventListener(window, 'keydown', (e: KeyboardEvent) => {
  if (props.show && e.key === 'Escape') {
    e.preventDefault()
    emit('update:show', false)
  }
})
</script>

<template>
  <Teleport to="body">
    <Transition name="ticket-fade">
      <div
        v-if="show"
        class="ticket-mask"
      >
        <div class="ticket-stage">
          <div
            class="ticket-3d"
            :class="{ 'is-hovering': hovering }"
            :style="ticketStyle"
            @mousemove="handleCardMove"
            @mouseleave="handleCardLeave"
          >
            <!-- 左侧主票面 -->
            <div class="ticket-main">
              <div class="ticket-holo-glare" aria-hidden="true" />
              <div class="ticket-head">
                <div class="ticket-brand">
                  <img src="/favicon.svg" alt="AniKino" class="ticket-logo" draggable="false" />
                  <div>
                    <div class="ticket-cinema">ANIKINO CINEMA</div>
                    <div class="ticket-sub">EXCLUSIVE COMMEMORATIVE PASS</div>
                  </div>
                </div>
                <span class="ticket-admit">ADMIT ONE</span>
              </div>

              <div class="ticket-quote-box">
                <p class="ticket-quote">“{{ currentQuote.text }}”</p>
                <div class="ticket-from">——《{{ currentQuote.from }}》</div>
              </div>

              <div class="ticket-meta-grid">
                <div class="ticket-meta-item">
                  <span class="tm-label">场次日期</span>
                  <span class="tm-val">{{ todayText }}</span>
                </div>
                <div class="ticket-meta-item">
                  <span class="tm-label">专属席位</span>
                  <span class="tm-val">{{ seatLabel }}</span>
                </div>
                <div class="ticket-meta-item">
                  <span class="tm-label">放映设备</span>
                  <span class="tm-val">{{ platformLabel }} · v{{ appVersion }}</span>
                </div>
                <div class="ticket-meta-item">
                  <span class="tm-label">放映内核</span>
                  <span class="tm-val">{{ engineSummary }}</span>
                </div>
              </div>
            </div>

            <!-- 虚线撕票口与副券 -->
            <div
              class="ticket-perf"
              :class="{ 'is-torn': torn }"
              title="点击沿虚线撕下副券检票入场"
              @click="handleTearStub"
            >
              <span class="perf-notch top" />
              <span class="perf-line" />
              <span v-if="!torn" class="perf-scissor">
                <NIcon :size="13"><CutOutline /></NIcon>
              </span>
              <span class="perf-notch bottom" />

              <!-- 撕票彩纸屑 -->
              <span
                v-for="c in confettiBurst"
                :key="c.id"
                class="ticket-confetti"
                :style="{
                  '--tx': `${c.tx}px`,
                  '--ty': `${c.ty}px`,
                  '--rot': `${c.rot}deg`,
                  background: c.color,
                }"
              />
            </div>

            <div
              class="ticket-stub"
              :class="{ 'is-torn': torn }"
              @click="handleTearStub"
            >
              <div class="stub-top">
                <NIcon :size="14" class="stub-star"><SparklesOutline /></NIcon>
                <span>{{ torn ? '已检票' : '副券' }}</span>
              </div>
              <div class="stub-no">{{ ticketNo }}</div>
              <div class="stub-barcode" aria-hidden="true">
                <span v-for="n in 16" :key="n" :style="{ height: `${8 + ((n * 17) % 14)}px` }" />
              </div>
              <div class="stub-tip">{{ torn ? '祝观影愉快' : '点击撕票' }}</div>
            </div>
          </div>

          <div class="ticket-controls">
            <button type="button" class="ticket-ctrl-btn" @click="rollTicket">
              <NIcon :size="14"><RefreshOutline /></NIcon>
              <span>再抽一张</span>
            </button>
            <button type="button" class="ticket-ctrl-btn" @click="emit('update:show', false)">
              <NIcon :size="15"><CloseOutline /></NIcon>
              <span>收起票根</span>
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.ticket-mask {
  position: fixed;
  inset: 0;
  z-index: 3400;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  background: rgba(6, 10, 18, 0.64);
  backdrop-filter: blur(12px);
  -webkit-backdrop-filter: blur(12px);
}

.ticket-stage {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 18px;
}

.ticket-3d {
  display: flex;
  align-items: stretch;
  width: 580px;
  max-width: 92vw;
  transition: transform 0.22s cubic-bezier(0.22, 1, 0.36, 1);
  transform-style: preserve-3d;
  user-select: none;
  -webkit-user-select: none;
}

.ticket-3d.is-hovering {
  transition: transform 0.06s linear;
}

.ticket-main {
  position: relative;
  flex: 1;
  min-width: 0;
  padding: 22px 24px;
  border-radius: 20px 0 0 20px;
  overflow: hidden;
  color: #f8fafc;
  background:
    radial-gradient(circle at 12% 14%, rgba(99, 102, 241, 0.34), transparent 52%),
    radial-gradient(circle at 88% 84%, rgba(6, 182, 212, 0.24), transparent 50%),
    linear-gradient(135deg, #161c2e 0%, #0e1322 100%);
  box-shadow:
    0 24px 60px rgba(0, 0, 0, 0.5),
    inset 0 1px 0 rgba(255, 255, 255, 0.16);
}

.ticket-holo-glare {
  position: absolute;
  inset: 0;
  pointer-events: none;
  opacity: 0.34;
  background: radial-gradient(
    circle 220px at var(--glare-x, 50%) var(--glare-y, 50%),
    rgba(255, 255, 255, 0.48),
    rgba(129, 140, 248, 0.18) 38%,
    rgba(56, 189, 248, 0.1) 60%,
    transparent 78%
  );
  mix-blend-mode: screen;
}

.ticket-head {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.ticket-brand {
  display: flex;
  align-items: center;
  gap: 10px;
}

.ticket-logo {
  width: 34px;
  height: 34px;
  border-radius: 9px;
}

.ticket-cinema {
  font-size: 13.5px;
  font-weight: 800;
  letter-spacing: 0.1em;
}

.ticket-sub {
  font-size: 9.5px;
  letter-spacing: 0.12em;
  color: rgba(203, 213, 225, 0.65);
}

.ticket-admit {
  font-size: 10px;
  font-weight: 800;
  letter-spacing: 0.12em;
  padding: 4px 10px;
  border-radius: 999px;
  color: #fde68a;
  background: linear-gradient(135deg, rgba(245, 158, 11, 0.25), rgba(251, 191, 36, 0.12));
  border: 1px solid rgba(251, 191, 36, 0.45);
}

.ticket-quote-box {
  position: relative;
  margin: 18px 0 16px;
  padding: 12px 14px;
  border-radius: 12px;
  background: rgba(255, 255, 255, 0.05);
}

.ticket-quote {
  margin: 0;
  font-size: 13.5px;
  line-height: 1.65;
  color: #f1f5f9;
}

.ticket-from {
  margin-top: 6px;
  text-align: right;
  font-size: 11.5px;
  color: rgba(165, 180, 252, 0.85);
}

.ticket-meta-grid {
  position: relative;
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px 14px;
}

.ticket-meta-item {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.tm-label {
  font-size: 10px;
  color: rgba(148, 163, 184, 0.72);
  letter-spacing: 0.04em;
}

.tm-val {
  font-size: 12px;
  font-weight: 600;
  color: #e2e8f0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ticket-perf {
  position: relative;
  width: 18px;
  flex-shrink: 0;
  background: linear-gradient(180deg, #13192b, #0e1322);
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.perf-line {
  width: 0;
  height: calc(100% - 26px);
  border-left: 2px dashed rgba(148, 163, 184, 0.35);
}

.perf-notch {
  position: absolute;
  left: 50%;
  width: 18px;
  height: 18px;
  border-radius: 999px;
  background: rgba(6, 10, 18, 0.85);
  transform: translateX(-50%);
}

.perf-notch.top {
  top: -9px;
}

.perf-notch.bottom {
  bottom: -9px;
}

.perf-scissor {
  position: absolute;
  top: 50%;
  left: 50%;
  transform: translate(-50%, -50%) rotate(-90deg);
  width: 22px;
  height: 22px;
  border-radius: 999px;
  background: #1e293b;
  color: #fde68a;
  display: flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.4);
}

.ticket-stub {
  width: 126px;
  flex-shrink: 0;
  padding: 18px 14px;
  border-radius: 0 20px 20px 0;
  color: #f8fafc;
  background:
    radial-gradient(circle at 80% 20%, rgba(244, 63, 94, 0.25), transparent 60%),
    linear-gradient(160deg, #1b2238 0%, #101626 100%);
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: space-between;
  text-align: center;
  cursor: pointer;
  box-shadow:
    0 24px 60px rgba(0, 0, 0, 0.5),
    inset 0 1px 0 rgba(255, 255, 255, 0.14);
  transition: transform 0.52s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.45s ease;
}

.ticket-stub.is-torn {
  transform: translate(22px, 16px) rotate(11deg);
  opacity: 0.86;
}

.stub-top {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 11px;
  font-weight: 700;
  color: #fbbf24;
}

.stub-no {
  font-size: 11px;
  font-weight: 700;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  letter-spacing: 0.04em;
  color: #e2e8f0;
}

.stub-barcode {
  display: flex;
  align-items: flex-end;
  gap: 2.5px;
  height: 24px;
  opacity: 0.75;
}

.stub-barcode span {
  width: 2.5px;
  border-radius: 1px;
  background: #cbd5e1;
}

.stub-tip {
  font-size: 10.5px;
  color: rgba(203, 213, 225, 0.72);
}

.ticket-confetti {
  position: absolute;
  top: 50%;
  left: 50%;
  width: 6px;
  height: 10px;
  border-radius: 2px;
  pointer-events: none;
  animation: confetti-fly 0.9s cubic-bezier(0.16, 1, 0.3, 1) forwards;
}

@keyframes confetti-fly {
  0% {
    opacity: 1;
    transform: translate(-50%, -50%) scale(1) rotate(0deg);
  }
  100% {
    opacity: 0;
    transform: translate(calc(-50% + var(--tx)), calc(-50% + var(--ty))) scale(0.6) rotate(var(--rot));
  }
}

.ticket-controls {
  display: flex;
  align-items: center;
  gap: 10px;
}

.ticket-ctrl-btn {
  height: 34px;
  padding: 0 16px;
  border-radius: 999px;
  border: none;
  background: rgba(255, 255, 255, 0.12);
  color: #f8fafc;
  font-size: 12.5px;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  cursor: pointer;
  backdrop-filter: blur(16px);
  transition: background-color 0.16s ease, transform 0.14s ease;
}

.ticket-ctrl-btn:hover {
  background: rgba(255, 255, 255, 0.2);
  transform: translateY(-1px);
}

.ticket-fade-enter-active,
.ticket-fade-leave-active {
  transition: opacity 0.2s ease;
}

.ticket-fade-enter-from,
.ticket-fade-leave-to {
  opacity: 0;
}
</style>
