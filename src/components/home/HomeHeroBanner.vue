<script setup lang="ts">
import { homeArtworkURL } from '../../utils/imageURL'
import { stableHash } from '../../utils/stableHash'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useDocumentVisibility, useIntervalFn, usePreferredReducedMotion, useTimeoutFn } from '@vueuse/core'
import { NIcon } from 'naive-ui'
import { ChevronBackOutline, ChevronForwardOutline, PlayOutline, Star } from '@vicons/ionicons5'
import type { MediaItem } from '../../mygo'
import { useMonetColor } from '../../composables/useMonetColor'

const props = withDefaults(
  defineProps<{
    items: MediaItem[]
    isDark: boolean
    autoPlay?: boolean
    autoPlaySec?: number
    active?: boolean
  }>(),
  {
    autoPlay: true,
    autoPlaySec: 8,
    active: true,
  },
)

const emit = defineEmits<{
  'open-detail': [sourceId: string, itemId: string]
}>()

// 首页 Hero 独立随机种子：每次启动随机抽选 8 部不同作品，不受下方媒体库排序规则影响
const heroRandomSeed = ref(Math.floor(Math.random() * 0x7fffffff) + 1)
const activeSlide = ref(0)
// 锁定本轮已展示的 Hero 作品顺序，避免冷启动快照渲染后因后台远端全量数据返回而触发二次洗牌与首屏跳变
const lockedHeroKeys = ref<string[]>([])

function heroItemKey(it: MediaItem): string {
  return `${it.sourceId}:${it.id}`
}

const heroPool = computed(() => {
  // 优先从全部作品中挑选拥有横版高清剧照（backdropUrl）的作品，避免竖版封面强行横铺导致发糊
  const withBackdrop = props.items.filter((it) => Boolean(it.backdropUrl))
  return withBackdrop.length > 0 ? withBackdrop : props.items.filter((it) => Boolean(it.posterUrl))
})

watch(
  heroPool,
  (pool) => {
    if (pool.length === 0) {
      lockedHeroKeys.value = []
      return
    }
    const poolKeys = new Set(pool.map(heroItemKey))
    // 保留仍存在于新池中的已锁定作品，维持原顺序，仅原位刷新其最新元数据
    const kept = lockedHeroKeys.value.filter((k) => poolKeys.has(k))
    const targetCount = Math.min(8, pool.length)
    if (kept.length >= targetCount) {
      lockedHeroKeys.value = kept.slice(0, targetCount)
      return
    }
    const keptSet = new Set(kept)
    const seed = heroRandomSeed.value
    const extras = pool
      .filter((it) => !keptSet.has(heroItemKey(it)))
      .sort((a, b) => stableHash(heroItemKey(a), seed) - stableHash(heroItemKey(b), seed))
      .slice(0, targetCount - kept.length)
      .map(heroItemKey)
    lockedHeroKeys.value = [...kept, ...extras]
  },
  { immediate: true },
)

const heroCandidates = computed(() => {
  if (lockedHeroKeys.value.length === 0) return []
  const byKey = new Map<string, MediaItem>()
  for (const it of heroPool.value) {
    byKey.set(heroItemKey(it), it)
  }
  const out: MediaItem[] = []
  for (const k of lockedHeroKeys.value) {
    const it = byKey.get(k)
    if (it) out.push(it)
  }
  return out
})

const currentHero = computed(() => heroCandidates.value[activeSlide.value] ?? null)
const documentVisibility = useDocumentVisibility()
const reducedMotion = usePreferredReducedMotion()
const heroVisible = computed(() => props.active && documentVisibility.value === 'visible')
const heroEffectsActive = computed(() => heroVisible.value && reducedMotion.value !== 'reduce')
const { ambientImageUrl, applyMonetFromUrl } = useMonetColor()
let appliedHeroAmbient = ''
const heroLowRes = ref(false)
// 双层交叉淡入淡出背景槽位，切换 Hero 剧照时预加载后平滑过渡（零硬切闪烁）
const heroBgSlots = ref<[string, string]>(['', ''])
const heroBgLowRes = ref<[boolean, boolean]>([false, false])
const activeHeroBgSlot = ref<0 | 1>(0)
let heroBgSwitchSeq = 0

function setHeroBackdrop(src: string, fallbackLowRes: boolean) {
  const curSlot = activeHeroBgSlot.value
  const curSrc = heroBgSlots.value[curSlot]
  if (!src) {
    heroBgSwitchSeq++
    heroBgSlots.value = ['', '']
    heroBgLowRes.value = [false, false]
    heroLowRes.value = false
    return
  }
  if (!curSrc || curSrc === src) {
    const nextSlots: [string, string] = [...heroBgSlots.value] as [string, string]
    const nextLow: [boolean, boolean] = [...heroBgLowRes.value] as [boolean, boolean]
    nextSlots[curSlot] = src
    nextLow[curSlot] = fallbackLowRes
    heroBgSlots.value = nextSlots
    heroBgLowRes.value = nextLow
    heroLowRes.value = fallbackLowRes
    return
  }

  const seq = ++heroBgSwitchSeq
  const nextSlot: 0 | 1 = curSlot === 0 ? 1 : 0
  const commit = (lowRes: boolean) => {
    if (seq !== heroBgSwitchSeq) return
    const nextSlots: [string, string] = [...heroBgSlots.value] as [string, string]
    const nextLow: [boolean, boolean] = [...heroBgLowRes.value] as [boolean, boolean]
    nextSlots[nextSlot] = src
    nextLow[nextSlot] = lowRes
    heroBgSlots.value = nextSlots
    heroBgLowRes.value = nextLow
    heroLowRes.value = lowRes
    requestAnimationFrame(() => {
      if (seq !== heroBgSwitchSeq) return
      activeHeroBgSlot.value = nextSlot
    })
  }

  const requestURL = homeArtworkURL(src, 'backdrop')
  if (!requestURL) {
    commit(fallbackLowRes)
    return
  }
  const preloader = new Image()
  preloader.fetchPriority = 'high'
  preloader.decoding = 'async'
  preloader.onload = () => {
    const low =
      preloader.naturalWidth > 0 && preloader.naturalHeight > 0
        ? preloader.naturalWidth < preloader.naturalHeight || preloader.naturalWidth < 900
        : fallbackLowRes
    commit(low)
  }
  preloader.onerror = () => commit(fallbackLowRes)
  preloader.src = requestURL
}

watch(
  [currentHero, heroVisible],
  ([hero, visible]) => {
    // 隐藏时使尚未完成的预加载失效，回来后再同步当前轮播图。
    if (!visible) {
      heroBgSwitchSeq++
      return
    }
    const src = hero?.backdropUrl || hero?.posterUrl || ''
    const fallbackLowRes = Boolean(hero && !hero.backdropUrl)
    setHeroBackdrop(src, fallbackLowRes)
    appliedHeroAmbient = homeArtworkURL(src, 'backdrop') ?? ''
    applyMonetFromUrl(appliedHeroAmbient)
  },
  { immediate: true },
)

function handleHeroBackdropLoad(e: Event, slotIdx: 0 | 1) {
  const img = e.target as HTMLImageElement | null
  if (!img || !img.naturalWidth || !img.naturalHeight) return
  const low = img.naturalWidth < img.naturalHeight || img.naturalWidth < 900
  const nextLow: [boolean, boolean] = [...heroBgLowRes.value] as [boolean, boolean]
  nextLow[slotIdx] = low
  heroBgLowRes.value = nextLow
  if (slotIdx === activeHeroBgSlot.value) {
    heroLowRes.value = low
    schedulePrewarmHeroImages()
  }
}

// 后台串行预热本轮其余 7 张 Hero 剧照与 Logo（延迟触发，不与首屏抢带宽，失活或卸载时立即中止）
const prewarmedUrls = new Set<string>()
let prewarmToken = 0
const { start: startPrewarmTimer, stop: stopPrewarmTimer } = useTimeoutFn(
  () => {
    const token = prewarmToken
    if (!heroEffectsActive.value) return

    const list = heroCandidates.value
    const len = list.length
    if (len <= 1) return

    // 从下一张开始环形排入预热队列，优先保证即将切换的剧照提前落盘缓存
    const queue: string[] = []
    for (let offset = 1; offset < len; offset++) {
      const it = list[(activeSlide.value + offset) % len]
      const bg = homeArtworkURL(it?.backdropUrl || it?.posterUrl, 'backdrop')
      const logo = homeArtworkURL(it?.logoUrl, 'card')
      if (bg && !prewarmedUrls.has(bg)) queue.push(bg)
      if (logo && !prewarmedUrls.has(logo)) queue.push(logo)
    }
    if (queue.length === 0) return

    let idx = 0
    const next = () => {
      if (token !== prewarmToken || !heroEffectsActive.value || idx >= queue.length) return
      const url = queue[idx++]
      if (!url || prewarmedUrls.has(url)) {
        next()
        return
      }
      // 后续轮播的预热请求不抢占当前海报和播放连接。
      const img = new Image()
      img.fetchPriority = 'low'
      img.decoding = 'async'
      const done = () => {
        prewarmedUrls.add(url)
        if (token === prewarmToken && heroEffectsActive.value) {
          setTimeout(next, 120)
        }
      }
      img.onload = done
      img.onerror = done
      img.src = url
    }
    next()
  },
  1200,
  { immediate: false },
)

function cancelPrewarmHeroImages() {
  prewarmToken++
  stopPrewarmTimer()
}

function schedulePrewarmHeroImages() {
  cancelPrewarmHeroImages()
  if (!heroEffectsActive.value || heroCandidates.value.length <= 1) return
  startPrewarmTimer()
}

watch(
  () => [heroEffectsActive.value, heroCandidates.value.length],
  () => {
    if (!heroEffectsActive.value) {
      cancelPrewarmHeroImages()
    } else if (heroCandidates.value.length > 1) {
      schedulePrewarmHeroImages()
    }
  },
)

watch(heroCandidates, (list) => {
  if (activeSlide.value >= list.length) activeSlide.value = 0
})

function stepHero(delta: number) {
  const len = heroCandidates.value.length
  if (len <= 1) return
  activeSlide.value = (activeSlide.value + delta + len) % len
}

// Hero 自动轮播（鼠标悬停暂停）
const heroHovering = ref(false)
const heroAutoMs = computed(() => Math.max(3, props.autoPlaySec || 8) * 1000)
const { pause: pauseHeroAuto, resume: resumeHeroAuto } = useIntervalFn(
  () => {
    stepHero(1)
  },
  heroAutoMs,
  { immediate: false },
)

watch(
  () => [heroEffectsActive.value, props.autoPlay, heroCandidates.value.length, heroHovering.value],
  () => {
    if (!heroEffectsActive.value || !props.autoPlay || heroHovering.value || heroCandidates.value.length <= 1) {
      pauseHeroAuto()
      return
    }
    resumeHeroAuto()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  // 撤掉当前轮播写入的底图，并让尚未完成的图片回调失效。
  heroBgSwitchSeq++
  cancelPrewarmHeroImages()
  if (appliedHeroAmbient && ambientImageUrl.value === appliedHeroAmbient) ambientImageUrl.value = ''
})
</script>

<template>
  <section
    v-if="currentHero"
    class="hero-stage"
    :class="isDark ? 'is-dark' : 'is-light'"
    @mouseenter="heroHovering = true"
    @mouseleave="heroHovering = false"
  >
    <img
      v-if="heroBgSlots[0]"
      class="hero-backdrop"
      decoding="async"
      :class="{ 'is-active': activeHeroBgSlot === 0, 'is-ambient': heroBgLowRes[0] }"
      :src="homeArtworkURL(heroBgSlots[0], 'backdrop')"
      alt=""
      fetchpriority="high"
      @load="handleHeroBackdropLoad($event, 0)"
    />
    <img
      v-if="heroBgSlots[1]"
      class="hero-backdrop"
      decoding="async"
      :class="{ 'is-active': activeHeroBgSlot === 1, 'is-ambient': heroBgLowRes[1] }"
      :src="homeArtworkURL(heroBgSlots[1], 'backdrop')"
      alt=""
      fetchpriority="high"
      @load="handleHeroBackdropLoad($event, 1)"
    />
    <div class="hero-scrim" />

    <!-- 竖图或低清背景降级时，右侧清晰展示原比例高清海报 -->
    <div
      v-if="heroLowRes && currentHero.posterUrl"
      class="hero-poster-showcase"
      @click="emit('open-detail', currentHero.sourceId, currentHero.id)"
    >
      <img fetchpriority="high" decoding="async" :src="homeArtworkURL(currentHero.posterUrl, 'poster')" :alt="currentHero.title" />
    </div>

    <button v-if="heroCandidates.length > 1" type="button" class="hero-arrow left" @click="stepHero(-1)">
      <NIcon :size="20"><ChevronBackOutline /></NIcon>
    </button>
    <button v-if="heroCandidates.length > 1" type="button" class="hero-arrow right" @click="stepHero(1)">
      <NIcon :size="20"><ChevronForwardOutline /></NIcon>
    </button>

    <Transition name="hero-content-fade" mode="out-in">
      <div :key="currentHero.sourceId + ':' + currentHero.id" class="hero-content">
        <img v-if="homeArtworkURL(currentHero.logoUrl, 'card')" class="hero-logo" data-image-fallback="title" :src="homeArtworkURL(currentHero.logoUrl, 'card')" :alt="currentHero.title" fetchpriority="high" />
        <h1 class="hero-title">{{ currentHero.title }}</h1>

        <div class="hero-meta">
          <span v-if="currentHero.year">{{ currentHero.year }}</span>
          <span v-if="currentHero.rating > 0" class="hero-rating">
            <NIcon :size="14" color="#f59e0b"><Star /></NIcon>
            {{ currentHero.rating.toFixed(1) }}
          </span>
          <span v-if="currentHero.genres.length">{{ currentHero.genres.slice(0, 3).join(' · ') }}</span>
          <span v-if="currentHero.episodeCount > 0">{{ currentHero.episodeCount }} 集</span>
        </div>

        <p v-if="currentHero.plot" class="hero-plot">{{ currentHero.plot }}</p>

        <div class="hero-actions">
          <button type="button" class="hero-play-btn" @click="emit('open-detail', currentHero.sourceId, currentHero.id)">
            <NIcon :size="18"><PlayOutline /></NIcon>
            进入剧场详情
          </button>
        </div>
      </div>
    </Transition>

    <!-- 轮播横条指示器：居中位于 Hero 最底部 -->
    <div v-if="heroCandidates.length > 1" class="hero-dots-center">
      <button
        v-for="(item, idx) in heroCandidates"
        :key="item.id"
        type="button"
        class="hero-dot"
        :class="{ active: idx === activeSlide }"
        @click="activeSlide = idx"
      />
    </div>
  </section>
</template>

<style scoped>
.hero-stage {
  position: relative;
  height: 100vh;
  min-height: 620px;
  max-height: 980px;
  overflow: hidden;
  display: flex;
  align-items: flex-end;
}

@media (prefers-reduced-motion: reduce) {
  .hero-stage .hero-backdrop,
  .hero-stage .hero-content,
  .hero-stage .hero-dot {
    transition: none;
  }
}

.hero-backdrop {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center 20%;
  -webkit-mask-image: linear-gradient(
    180deg,
    #000 0%,
    #000 34%,
    rgba(0, 0, 0, 0.84) 50%,
    rgba(0, 0, 0, 0.52) 64%,
    rgba(0, 0, 0, 0.22) 78%,
    rgba(0, 0, 0, 0.05) 89%,
    transparent 97%,
    transparent 100%
  );
  mask-image: linear-gradient(
    180deg,
    #000 0%,
    #000 34%,
    rgba(0, 0, 0, 0.84) 50%,
    rgba(0, 0, 0, 0.52) 64%,
    rgba(0, 0, 0, 0.22) 78%,
    rgba(0, 0, 0, 0.05) 89%,
    transparent 97%,
    transparent 100%
  );
  opacity: 0;
  transition: opacity 0.85s ease, filter 0.35s ease, transform 0.35s ease;
}

.hero-backdrop.is-active {
  opacity: 1;
}

.hero-backdrop.is-ambient {
  filter: blur(36px) saturate(1.22);
  transform: scale(1.14);
}

.hero-backdrop.is-active.is-ambient {
  opacity: 0.78;
}

.hero-content-fade-enter-active,
.hero-content-fade-leave-active {
  transition: opacity 0.32s ease, transform 0.32s ease;
}

.hero-content-fade-enter-from {
  opacity: 0;
  transform: translateY(8px);
}

.hero-content-fade-leave-to {
  opacity: 0;
  transform: translateY(-6px);
}

.hero-poster-showcase {
  position: absolute;
  right: 88px;
  bottom: 248px;
  z-index: 4;
  width: 210px;
  aspect-ratio: 2 / 3;
  border-radius: 16px;
  overflow: hidden;
  cursor: pointer;
  border: 1px solid rgba(255, 255, 255, 0.16);
  box-shadow: 0 24px 56px rgba(0, 0, 0, 0.46);
  transition: transform 0.22s ease, box-shadow 0.22s ease;
}

.hero-poster-showcase:hover {
  transform: translateY(-4px) scale(1.02);
  box-shadow: 0 30px 64px rgba(0, 0, 0, 0.56);
}

.hero-poster-showcase img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

@media (max-width: 960px) {
  .hero-poster-showcase {
    display: none;
  }
}

.hero-scrim {
  position: absolute;
  inset: 0;
  pointer-events: none;
  transition: background 0.4s ease;
}

.hero-stage.is-dark .hero-scrim {
  background:
    linear-gradient(
      180deg,
      rgba(11, 14, 20, 0.24) 0%,
      transparent 30%,
      rgba(11, 14, 20, 0.12) 60%,
      transparent 90%
    ),
    radial-gradient(
      ellipse 68% 58% at 18% 58%,
      rgba(11, 14, 20, 0.46) 0%,
      rgba(11, 14, 20, 0.16) 52%,
      transparent 80%
    );
}

.hero-stage.is-light .hero-scrim {
  background:
    linear-gradient(
      180deg,
      rgba(243, 245, 249, 0.16) 0%,
      transparent 30%,
      rgba(243, 245, 249, 0.22) 60%,
      transparent 90%
    ),
    radial-gradient(
      ellipse 66% 56% at 18% 58%,
      rgba(243, 245, 249, 0.62) 0%,
      rgba(243, 245, 249, 0.22) 50%,
      transparent 78%
    );
}

.hero-arrow {
  position: absolute;
  top: 40%;
  transform: translateY(-50%);
  z-index: 6;
  width: 38px;
  height: 38px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.18);
  background: rgba(15, 23, 42, 0.36);
  backdrop-filter: blur(12px);
  color: #fff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  opacity: 0;
  transition: opacity 0.2s ease, background 0.2s ease;
}

.hero-stage:hover .hero-arrow {
  opacity: 0.9;
}

.hero-arrow:hover {
  background: rgba(15, 23, 42, 0.65);
}

.hero-arrow.left {
  left: 20px;
}

.hero-arrow.right {
  right: 20px;
}

.hero-content {
  position: relative;
  z-index: 3;
  width: 100%;
  padding: 0 42px 262px;
  max-width: 780px;
  color: #f8fafc;
}

.hero-stage.is-light .hero-content {
  color: #1e293b;
}

.hero-logo {
  max-width: 320px;
  max-height: 92px;
  object-fit: contain;
  margin-bottom: 14px;
  filter: drop-shadow(0 6px 18px rgba(0, 0, 0, 0.28));
}

.hero-title {
  margin: 0 0 12px;
  font-size: 32px;
  font-weight: 800;
  text-shadow: 0 4px 20px rgba(0, 0, 0, 0.45);
}

.hero-stage.is-light .hero-title {
  color: #0f172a;
  text-shadow: 0 2px 14px rgba(255, 255, 255, 0.7);
}

.hero-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
  font-size: 13px;
  color: rgba(241, 245, 249, 0.9);
  margin-bottom: 10px;
}

.hero-stage.is-light .hero-meta {
  color: #334155;
  font-weight: 500;
}

.hero-rating {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-weight: 600;
}

.hero-plot {
  margin: 0 0 18px;
  font-size: 13.5px;
  line-height: 1.65;
  color: rgba(226, 232, 240, 0.88);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.hero-stage.is-light .hero-plot {
  color: #334155;
}

.hero-play-btn {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 10px 22px;
  border-radius: 12px;
  border: none;
  background: #ffffff;
  color: #0f172a;
  font-size: 14px;
  font-weight: 700;
  cursor: pointer;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.22);
}

.hero-stage.is-light .hero-play-btn {
  background: rgba(15, 23, 42, 0.86);
  color: #ffffff;
  box-shadow: 0 8px 22px rgba(15, 23, 42, 0.16);
}

.hero-dots-center {
  position: absolute;
  left: 50%;
  bottom: 224px;
  transform: translateX(-50%);
  z-index: 5;
  display: flex;
  align-items: center;
  gap: 8px;
}

.hero-dot {
  width: 14px;
  height: 3px;
  border-radius: 999px;
  border: none;
  padding: 0;
  background: rgba(255, 255, 255, 0.36);
  cursor: pointer;
  transition: all 0.22s ease;
}

.hero-dot.active {
  width: 24px;
  background: #ffffff;
}

.hero-stage.is-light .hero-dot {
  background: rgba(15, 23, 42, 0.22);
}

.hero-stage.is-light .hero-dot.active {
  background: rgba(15, 23, 42, 0.78);
}
</style>
