<script setup lang="ts">
import { homeArtworkURL } from '../../utils/imageURL'
import { computed } from 'vue'
import { NIcon } from 'naive-ui'
import {
  CloudDownloadOutline,
  FilmOutline,
  FolderOpenOutline,
  GridOutline,
  RadioOutline,
  SparklesOutline,
} from '@vicons/ionicons5'
import type { MediaShelf } from '../../mygo'

const VALID_STYLES = new Set([
  'wall',
  'slant',
  'fan',
  'strips',
  'coverflow',
  'filmstrip',
  'bento',
  'polaroid',
  'vinyl',
  'mosaic',
  'spotlight',
  'ticket',
  'minimal',
])

const props = withDefaults(
  defineProps<{
    shelf: MediaShelf
    styleMode?: string
    posters?: string[]
    ambient?: string
    forceArt?: boolean
    showTitle?: boolean
    showCount?: boolean
    totalCount?: number
    customSubtitle?: string
  }>(),
  {
    styleMode: 'wall',
    posters: () => [],
    ambient: '',
    forceArt: false,
    showTitle: true,
    showCount: true,
    totalCount: -1,
    customSubtitle: undefined,
  },
)

const displayCount = computed(() => {
  if (!props.showCount) return 0
  if (props.totalCount >= 0) return props.totalCount
  if (typeof props.shelf.totalCount === 'number' && props.shelf.totalCount > 0) {
    return props.shelf.totalCount
  }
  return props.shelf.items?.length || 0
})

const normalizedStyle = computed(() => {
  const s = props.styleMode || 'wall'
  return VALID_STYLES.has(s) ? s : 'wall'
})

const ANIRSS_SHELF_IDS = new Set(['recent', 'watching', 'ova', 'all'])

// 仅当媒体库属于本地/网盘/ANI-RSS（或显式启用预览 forceArt）且至少抽取到 2 张海报时启用多封面艺术样式
const isArtEligibleShelf = computed(
  () =>
    props.forceArt ||
    props.shelf.id.startsWith('local-dir:') ||
    props.shelf.sourceType === 'anirss' ||
    ANIRSS_SHELF_IDS.has(props.shelf.id),
)

const hasArtPosters = computed(() => isArtEligibleShelf.value && props.posters.length >= 2)

// 各种封面布局复用同一批代理地址，保留原始海报在布局中的位置。
const displayedPosters = computed(() => props.posters.map(url => homeArtworkURL(url, 'poster')))
const ambientUrl = computed(() => homeArtworkURL(props.ambient || props.posters[0], 'card'))

const slantSubLabel = computed(() => {
  if (props.customSubtitle !== undefined) {
    return props.customSubtitle.trim().toUpperCase()
  }
  switch (props.shelf.id) {
    case 'recent':
      return 'RECENT'
    case 'watching':
      return 'WATCHING'
    case 'ova':
      return 'MOVIE & OVA'
    case 'all':
      return 'SUBSCRIPTIONS'
  }
  const t = (props.shelf.title || '').toLowerCase()
  if (t.includes('动画电影') || t.includes('剧场')) return 'ANIMATION'
  if (t.includes('电影') || t.includes('movie') || t.includes('film')) return 'MOVIE'
  if (t.includes('番') || t.includes('动漫') || t.includes('动画') || t.includes('anime')) return 'ANIME'
  if (t.includes('纪录') || t.includes('doc')) return 'DOCUMENTARY'
  if (t.includes('综艺') || t.includes('show')) return 'VARIETY'
  if (t.includes('剧') || t.includes('tv') || t.includes('series')) return 'SERIES'
  return 'LIBRARY'
})

function posterAt(idx: number): string | undefined {
  const urls = displayedPosters.value
  return urls.length ? urls[idx % urls.length] : undefined
}

const iconCardMeta = computed(() => {
  switch (props.shelf.id) {
    case 'recent':
      return { variant: 'anirss-recent', icon: CloudDownloadOutline, sub: 'RECENT' }
    case 'watching':
      return { variant: 'anirss-watching', icon: SparklesOutline, sub: 'WATCHING' }
    case 'ova':
      return { variant: 'anirss-ova', icon: FilmOutline, sub: 'MOVIE & OVA' }
    case 'all':
      return { variant: 'anirss-all', icon: RadioOutline, sub: 'SUBSCRIPTIONS' }
  }
  if ((props.forceArt || props.shelf.id.startsWith('local-dir:')) && normalizedStyle.value === 'minimal') {
    const t = (props.shelf.title || '').toLowerCase()
    if (t.includes('电影') || t.includes('movie') || t.includes('ova') || t.includes('剧场')) {
      return { variant: 'anirss-ova', icon: FilmOutline, sub: 'MOVIES' }
    }
    if (t.includes('番') || t.includes('动') || t.includes('anime')) {
      return { variant: 'anirss-watching', icon: SparklesOutline, sub: 'ANIME' }
    }
    if (t.includes('剧') || t.includes('tv') || t.includes('series')) {
      return { variant: 'anirss-recent', icon: GridOutline, sub: 'SERIES' }
    }
    return { variant: 'anirss-all', icon: FolderOpenOutline, sub: 'LIBRARY' }
  }
  return null
})
</script>

<template>
  <div class="mm-cover-root">
    <!-- 1. 影院级倾斜 3 列交错 6 海报墙 -->
    <div v-if="normalizedStyle === 'wall' && hasArtPosters" class="mm-wall-card">
      <div class="mm-wall-grid" aria-hidden="true">
        <div class="mm-wall-col col-0">
          <img :src="displayedPosters[0]" alt="" loading="lazy" decoding="async" />
          <img :src="displayedPosters[3]" alt="" loading="lazy" decoding="async" />
        </div>
        <div class="mm-wall-col col-1">
          <img :src="displayedPosters[1]" alt="" loading="lazy" decoding="async" />
          <img :src="displayedPosters[4]" alt="" loading="lazy" decoding="async" />
        </div>
        <div class="mm-wall-col col-2">
          <img :src="displayedPosters[2]" alt="" loading="lazy" decoding="async" />
          <img :src="displayedPosters[5]" alt="" loading="lazy" decoding="async" />
        </div>
      </div>
      <div class="mm-scrim" aria-hidden="true" />
      <div v-if="showTitle" class="mm-copy">
        <span class="mm-title">{{ shelf.title }}</span>
        <span v-if="displayCount > 0" class="mm-count">{{ displayCount }} 部作品</span>
      </div>
    </div>

    <!-- 1b. 经典斜墙（银灰渐变底 + 左侧标题/薄荷竖条英文副标 + 右侧顺时针斜向 3×3 海报墙） -->
    <div v-else-if="normalizedStyle === 'slant' && hasArtPosters" class="mm-slant-card">
      <div class="mm-slant-grid" aria-hidden="true">
        <div class="mm-slant-col sc-0">
          <img :src="posterAt(0)" alt="" loading="lazy" decoding="async" />
          <img :src="posterAt(1)" alt="" loading="lazy" decoding="async" />
          <img :src="posterAt(2)" alt="" loading="lazy" decoding="async" />
        </div>
        <div class="mm-slant-col sc-1">
          <img :src="posterAt(3)" alt="" loading="lazy" decoding="async" />
          <img :src="posterAt(4)" alt="" loading="lazy" decoding="async" />
          <img :src="posterAt(5)" alt="" loading="lazy" decoding="async" />
        </div>
        <div class="mm-slant-col sc-2">
          <img :src="posterAt(6)" alt="" loading="lazy" decoding="async" />
          <img :src="posterAt(7)" alt="" loading="lazy" decoding="async" />
          <img :src="posterAt(8)" alt="" loading="lazy" decoding="async" />
        </div>
      </div>
      <div v-if="showTitle" class="mm-slant-copy">
        <span class="mm-slant-title">{{ shelf.title }}</span>
        <span v-if="slantSubLabel" class="mm-slant-sub">
          <i class="mm-slant-bar" aria-hidden="true" />
          <span>{{ slantSubLabel }}</span>
        </span>
        <span v-if="displayCount > 0" class="mm-slant-count">{{ displayCount }} 部作品</span>
      </div>
    </div>

    <!-- 2. 莫奈模糊底图 + 右侧 3 张斜向层叠扇形海报 -->
    <div v-else-if="normalizedStyle === 'fan' && hasArtPosters" class="mm-fan-card">
      <img v-if="ambientUrl" :src="ambientUrl" alt="" class="mm-ambient-bg" loading="lazy" decoding="async" aria-hidden="true" />
      <div class="mm-fan-scrim" aria-hidden="true" />
      <div v-if="showTitle" class="mm-fan-copy">
        <span class="mm-fan-title">{{ shelf.title }}</span>
        <span v-if="displayCount > 0" class="mm-fan-count">{{ displayCount }} 部作品</span>
      </div>
      <div class="mm-fan-stack" aria-hidden="true">
        <img
          v-for="(poster, pIdx) in displayedPosters.slice(0, 3)"
          :key="poster + '-' + pIdx"
          :src="poster"
          alt=""
          class="mm-fan-poster"
          :class="`slot-${pIdx}`"
          loading="lazy" decoding="async"
        />
      </div>
    </div>

    <!-- 3. 斜切百叶窗 4 联切片海报 -->
    <div v-else-if="normalizedStyle === 'strips' && hasArtPosters" class="mm-strips-card">
      <div class="mm-strips-row" aria-hidden="true">
        <div
          v-for="(poster, pIdx) in displayedPosters.slice(0, 4)"
          :key="poster + '-strip-' + pIdx"
          class="mm-strip-cell"
          :class="`strip-${pIdx}`"
        >
          <img :src="poster" alt="" loading="lazy" decoding="async" />
        </div>
      </div>
      <div class="mm-scrim" aria-hidden="true" />
      <div v-if="showTitle" class="mm-copy">
        <span class="mm-title">{{ shelf.title }}</span>
        <span v-if="displayCount > 0" class="mm-count">{{ displayCount }} 部作品</span>
      </div>
    </div>

    <!-- 4. 3D 立体画廊（Apple Cover Flow 透视） -->
    <div v-else-if="normalizedStyle === 'coverflow' && hasArtPosters" class="mm-flow-card">
      <img v-if="ambientUrl" :src="ambientUrl" alt="" class="mm-ambient-bg" loading="lazy" decoding="async" aria-hidden="true" />
      <div class="mm-flow-stage" aria-hidden="true">
        <img :src="displayedPosters[1]" alt="" class="mm-flow-poster flow-left" loading="lazy" decoding="async" />
        <img :src="displayedPosters[0]" alt="" class="mm-flow-poster flow-center" loading="lazy" decoding="async" />
        <img :src="displayedPosters[2]" alt="" class="mm-flow-poster flow-right" loading="lazy" decoding="async" />
      </div>
      <div class="mm-scrim" aria-hidden="true" />
      <div v-if="showTitle" class="mm-copy">
        <span class="mm-title">{{ shelf.title }}</span>
        <span v-if="displayCount > 0" class="mm-count">{{ displayCount }} 部作品</span>
      </div>
    </div>

    <!-- 5. 电影胶片（上下齿孔 + 3 格胶片帧） -->
    <div v-else-if="normalizedStyle === 'filmstrip' && hasArtPosters" class="mm-film-card">
      <div class="mm-film-sprockets" aria-hidden="true" />
      <div class="mm-film-frames" aria-hidden="true">
        <img
          v-for="(poster, pIdx) in displayedPosters.slice(0, 3)"
          :key="poster + '-film-' + pIdx"
          :src="poster"
          alt=""
          loading="lazy" decoding="async"
        />
      </div>
      <div class="mm-film-sprockets" aria-hidden="true" />
      <div class="mm-scrim" aria-hidden="true" />
      <div v-if="showTitle" class="mm-copy">
        <span class="mm-title">{{ shelf.title }}</span>
        <span v-if="displayCount > 0" class="mm-count">{{ displayCount }} 部作品</span>
      </div>
    </div>

    <!-- 6. 杂志拼贴（左 1 大 + 右 2 小不对称 Bento） -->
    <div v-else-if="normalizedStyle === 'bento' && hasArtPosters" class="mm-bento-card">
      <div class="mm-bento-grid" aria-hidden="true">
        <div class="mm-bento-main">
          <img :src="displayedPosters[0]" alt="" loading="lazy" decoding="async" />
        </div>
        <div class="mm-bento-side">
          <div class="mm-bento-sub">
            <img :src="displayedPosters[1]" alt="" loading="lazy" decoding="async" />
          </div>
          <div class="mm-bento-sub">
            <img :src="displayedPosters[2]" alt="" loading="lazy" decoding="async" />
          </div>
        </div>
      </div>
      <div class="mm-scrim" aria-hidden="true" />
      <div v-if="showTitle" class="mm-copy">
        <span class="mm-title">{{ shelf.title }}</span>
        <span v-if="displayCount > 0" class="mm-count">{{ displayCount }} 部作品</span>
      </div>
    </div>

    <!-- 7. 拍立得散落（氛围底图 + 3 张白边拍立得相纸） -->
    <div v-else-if="normalizedStyle === 'polaroid' && hasArtPosters" class="mm-polaroid-card">
      <img v-if="ambientUrl" :src="ambientUrl" alt="" class="mm-ambient-bg" loading="lazy" decoding="async" aria-hidden="true" />
      <div class="mm-polaroid-stage" aria-hidden="true">
        <div class="mm-polaroid-frame pol-2">
          <img :src="displayedPosters[2]" alt="" loading="lazy" decoding="async" />
        </div>
        <div class="mm-polaroid-frame pol-1">
          <img :src="displayedPosters[1]" alt="" loading="lazy" decoding="async" />
        </div>
        <div class="mm-polaroid-frame pol-0">
          <img :src="displayedPosters[0]" alt="" loading="lazy" decoding="async" />
        </div>
      </div>
      <div class="mm-scrim" aria-hidden="true" />
      <div v-if="showTitle" class="mm-copy">
        <span class="mm-title">{{ shelf.title }}</span>
        <span v-if="displayCount > 0" class="mm-count">{{ displayCount }} 部作品</span>
      </div>
    </div>

    <!-- 8. 黑胶唱片（左侧标题 + 右侧封套与半露黑胶碟片） -->
    <div v-else-if="normalizedStyle === 'vinyl' && hasArtPosters" class="mm-vinyl-card">
      <img v-if="ambientUrl" :src="ambientUrl" alt="" class="mm-ambient-bg" loading="lazy" decoding="async" aria-hidden="true" />
      <div class="mm-fan-scrim" aria-hidden="true" />
      <div v-if="showTitle" class="mm-fan-copy">
        <span class="mm-fan-title">{{ shelf.title }}</span>
        <span v-if="displayCount > 0" class="mm-fan-count">{{ displayCount }} 部作品</span>
      </div>
      <div class="mm-vinyl-rig" aria-hidden="true">
        <div class="mm-vinyl-disc">
          <img :src="displayedPosters[1]" alt="" class="mm-vinyl-label" loading="lazy" decoding="async" />
          <span class="mm-vinyl-hole" />
        </div>
        <div class="mm-vinyl-sleeve">
          <img :src="displayedPosters[0]" alt="" loading="lazy" decoding="async" />
        </div>
      </div>
    </div>

    <!-- 9. 工整六宫格（2×3 影院海报矩阵） -->
    <div v-else-if="normalizedStyle === 'mosaic' && hasArtPosters" class="mm-mosaic-card">
      <div class="mm-mosaic-grid" aria-hidden="true">
        <img
          v-for="(poster, pIdx) in displayedPosters.slice(0, 6)"
          :key="poster + '-mosaic-' + pIdx"
          :src="poster"
          alt=""
          loading="lazy" decoding="async"
        />
      </div>
      <div class="mm-scrim" aria-hidden="true" />
      <div v-if="showTitle" class="mm-copy">
        <span class="mm-title">{{ shelf.title }}</span>
        <span v-if="displayCount > 0" class="mm-count">{{ displayCount }} 部作品</span>
      </div>
    </div>

    <!-- 10. 聚光卡叠（莫奈光晕 + 右侧齐平立体卡叠） -->
    <div v-else-if="normalizedStyle === 'spotlight' && hasArtPosters" class="mm-spot-card">
      <img v-if="ambientUrl" :src="ambientUrl" alt="" class="mm-ambient-bg" loading="lazy" decoding="async" aria-hidden="true" />
      <div class="mm-spot-scrim" aria-hidden="true" />
      <div v-if="showTitle" class="mm-fan-copy">
        <span class="mm-fan-title">{{ shelf.title }}</span>
        <span v-if="displayCount > 0" class="mm-fan-count">{{ displayCount }} 部作品</span>
      </div>
      <div class="mm-spot-deck" aria-hidden="true">
        <img :src="displayedPosters[2]" alt="" class="mm-spot-card-item deck-2" loading="lazy" decoding="async" />
        <img :src="displayedPosters[1]" alt="" class="mm-spot-card-item deck-1" loading="lazy" decoding="async" />
        <img :src="displayedPosters[0]" alt="" class="mm-spot-card-item deck-0" loading="lazy" decoding="async" />
      </div>
    </div>

    <!-- 11. 影院票根（左主视觉双拼 + 右侧撕裂副券） -->
    <div v-else-if="normalizedStyle === 'ticket' && hasArtPosters" class="mm-ticket-card">
      <div class="mm-ticket-main">
        <div class="mm-ticket-posters" aria-hidden="true">
          <img :src="displayedPosters[0]" alt="" loading="lazy" decoding="async" />
          <img :src="displayedPosters[1]" alt="" loading="lazy" decoding="async" />
        </div>
        <div class="mm-scrim" aria-hidden="true" />
        <div v-if="showTitle" class="mm-copy mm-ticket-copy">
          <span class="mm-title">{{ shelf.title }}</span>
        </div>
      </div>
      <div class="mm-ticket-stub" aria-hidden="true">
        <template v-if="displayCount > 0">
          <span class="mm-ticket-tag">CINEMA</span>
          <span class="mm-ticket-num">{{ displayCount }}</span>
          <span class="mm-ticket-unit">TITLES</span>
        </template>
        <template v-else>
          <span class="mm-ticket-tag">ADMIT ONE</span>
          <span class="mm-ticket-word">CINEMA</span>
          <span class="mm-ticket-unit">LIBRARY</span>
        </template>
        <span class="mm-ticket-barcode" />
      </div>
    </div>

    <!-- 12. 极简渐变图文卡（ANI-RSS 或选择 minimal 样式的媒体库） -->
    <div v-else-if="iconCardMeta" class="mm-icon-card" :class="iconCardMeta.variant">
      <div v-if="showTitle" class="mm-icon-copy">
        <span v-if="customSubtitle !== undefined ? customSubtitle.trim() : iconCardMeta.sub" class="mm-icon-sub">
          {{ customSubtitle !== undefined ? customSubtitle.trim().toUpperCase() : iconCardMeta.sub }}
        </span>
        <span class="mm-icon-name">{{ shelf.title }}</span>
        <span v-if="displayCount > 0" class="mm-icon-count">{{ displayCount }} 部作品</span>
      </div>
      <NIcon :size="58" class="mm-icon-glyph">
        <component :is="iconCardMeta.icon" />
      </NIcon>
    </div>

    <!-- Emby / Jellyfin / Plex 服务端自带封面兜底 -->
    <img v-else-if="shelf.coverUrl" :src="homeArtworkURL(shelf.coverUrl, 'card')" :alt="shelf.title" class="mm-single-img" loading="lazy" decoding="async" />
    <div v-else class="mm-fallback">{{ shelf.title }}</div>
  </div>
</template>

<style scoped>
.mm-cover-root {
  position: relative;
  width: 100%;
  height: 100%;
  overflow: hidden;
}

.mm-single-img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.mm-fallback {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 18px;
  font-weight: 800;
  color: #ffffff;
}

.mm-ambient-bg {
  position: absolute;
  inset: -16px;
  width: calc(100% + 32px);
  height: calc(100% + 32px);
  object-fit: cover;
  filter: blur(20px) saturate(1.45) brightness(0.68);
  transform: scale(1.06);
  pointer-events: none;
}

.mm-scrim {
  position: absolute;
  inset: 0;
  z-index: 2;
  background:
    radial-gradient(ellipse at 18% 92%, rgba(9, 12, 22, 0.86) 0%, rgba(9, 12, 22, 0.36) 54%, rgba(9, 12, 22, 0.14) 100%),
    linear-gradient(180deg, rgba(8, 11, 20, 0.08) 0%, rgba(8, 11, 20, 0.62) 100%);
  pointer-events: none;
}

.mm-copy {
  position: absolute;
  left: 14px;
  right: 14px;
  bottom: 11px;
  z-index: 3;
  display: flex;
  flex-direction: column;
  gap: 1px;
  pointer-events: none;
}

.mm-title {
  font-size: 17px;
  font-weight: 800;
  color: #ffffff;
  line-height: 1.2;
  letter-spacing: -0.01em;
  text-shadow: 0 2px 12px rgba(0, 0, 0, 0.65);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.mm-count {
  font-size: 10.5px;
  font-weight: 500;
  color: rgba(255, 255, 255, 0.82);
  text-shadow: 0 1px 8px rgba(0, 0, 0, 0.55);
}

/* 1. 倾斜海报墙 */
.mm-wall-card {
  position: relative;
  width: 100%;
  height: 100%;
  background: #0d111d;
}

.mm-wall-grid {
  position: absolute;
  inset: -26px -14px;
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 6px;
  transform: rotate(-14deg) scale(1.04);
  filter: saturate(1.12) brightness(0.84);
  transition: transform 0.35s cubic-bezier(0.22, 1, 0.36, 1), filter 0.35s ease;
  pointer-events: none;
}

.mm-cover-root:hover .mm-wall-grid,
:global(.view-cover-card:hover) .mm-wall-grid {
  transform: rotate(-12deg) scale(1.1);
  filter: saturate(1.22) brightness(0.95);
}

.mm-wall-col {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.mm-wall-col.col-0 {
  transform: translateY(-6px);
}

.mm-wall-col.col-1 {
  transform: translateY(12px);
}

.mm-wall-col.col-2 {
  transform: translateY(-14px);
}

.mm-wall-col img {
  width: 100%;
  aspect-ratio: 2 / 3;
  object-fit: cover;
  border-radius: 6px;
  box-shadow: 0 6px 14px rgba(0, 0, 0, 0.42);
  display: block;
}

/* 1b. 经典斜墙 */
.mm-slant-card {
  position: relative;
  width: 100%;
  height: 100%;
  background: linear-gradient(112deg, #787b80 0%, #9fa2a7 44%, #84888e 100%);
  overflow: hidden;
}

.mm-slant-card::before {
  content: '';
  position: absolute;
  inset: 0;
  background: radial-gradient(circle at 30% 26%, rgba(255, 255, 255, 0.14) 0%, rgba(255, 255, 255, 0) 64%);
  pointer-events: none;
}

.mm-slant-grid {
  position: absolute;
  left: 44%;
  right: -12%;
  top: -34%;
  bottom: -34%;
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 5px;
  transform: rotate(16deg);
  transition: transform 0.35s cubic-bezier(0.22, 1, 0.36, 1);
  pointer-events: none;
}

.mm-cover-root:hover .mm-slant-grid,
:global(.view-cover-card:hover) .mm-slant-grid {
  transform: rotate(14deg) scale(1.05);
}

.mm-slant-col {
  display: flex;
  flex-direction: column;
  gap: 5px;
}

.mm-slant-col.sc-0 {
  transform: translateY(-3px);
}

.mm-slant-col.sc-1 {
  transform: translateY(8px);
}

.mm-slant-col.sc-2 {
  transform: translateY(-10px);
}

.mm-slant-col img {
  width: 100%;
  aspect-ratio: 2 / 3;
  object-fit: cover;
  border-radius: 5px;
  box-shadow: 0 5px 12px rgba(0, 0, 0, 0.38);
  display: block;
}

.mm-slant-copy {
  position: absolute;
  left: 8%;
  top: 50%;
  transform: translateY(-50%);
  z-index: 3;
  max-width: 38%;
  display: flex;
  flex-direction: column;
  gap: 4px;
  pointer-events: none;
}

.mm-slant-title {
  font-size: 17px;
  font-weight: 800;
  color: #ffffff;
  line-height: 1.15;
  text-shadow: 0 2px 8px rgba(0, 0, 0, 0.18);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.mm-slant-sub {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 8.5px;
  font-weight: 300;
  letter-spacing: 0.28em;
  color: rgba(255, 255, 255, 0.8);
  line-height: 1.2;
}

.mm-slant-bar {
  display: inline-block;
  width: 3px;
  height: 9px;
  border-radius: 1.5px;
  background: #a3d5ce;
  flex-shrink: 0;
}

.mm-slant-count {
  margin-top: 1px;
  font-size: 9.5px;
  font-weight: 500;
  color: rgba(255, 255, 255, 0.68);
}

/* 2. 扇形层叠 */
.mm-fan-card {
  position: relative;
  width: 100%;
  height: 100%;
  background: linear-gradient(135deg, #1b2238 0%, #0f1422 100%);
}

.mm-fan-scrim {
  position: absolute;
  inset: 0;
  background: linear-gradient(
    105deg,
    rgba(10, 14, 24, 0.82) 0%,
    rgba(10, 14, 24, 0.46) 52%,
    rgba(10, 14, 24, 0.22) 100%
  );
  pointer-events: none;
}

.mm-fan-copy {
  position: absolute;
  left: 14px;
  bottom: 13px;
  z-index: 4;
  max-width: 96px;
  display: flex;
  flex-direction: column;
  gap: 2px;
  pointer-events: none;
}

.mm-fan-title {
  font-size: 16px;
  font-weight: 800;
  color: #ffffff;
  line-height: 1.2;
  letter-spacing: -0.01em;
  text-shadow: 0 2px 10px rgba(0, 0, 0, 0.45);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.mm-fan-count {
  font-size: 10.5px;
  font-weight: 500;
  color: rgba(255, 255, 255, 0.78);
  text-shadow: 0 1px 6px rgba(0, 0, 0, 0.4);
}

.mm-fan-stack {
  position: absolute;
  right: 8px;
  top: 0;
  bottom: 0;
  width: 118px;
  z-index: 2;
  pointer-events: none;
}

.mm-fan-poster {
  position: absolute;
  width: 62px;
  height: 92px;
  border-radius: 7px;
  object-fit: cover;
  box-shadow: 0 8px 18px rgba(0, 0, 0, 0.48);
  transition: transform 0.28s cubic-bezier(0.22, 1, 0.36, 1), filter 0.28s ease;
}

.mm-fan-poster.slot-0 {
  right: 40px;
  top: 17px;
  z-index: 3;
  transform: rotate(-7deg);
}

.mm-fan-poster.slot-1 {
  right: 17px;
  top: 14px;
  z-index: 2;
  transform: rotate(3deg) scale(0.95);
  filter: brightness(0.92);
}

.mm-fan-poster.slot-2 {
  right: -4px;
  top: 20px;
  z-index: 1;
  transform: rotate(13deg) scale(0.88);
  filter: brightness(0.8);
}

.mm-cover-root:hover .mm-fan-poster.slot-0,
:global(.view-cover-card:hover) .mm-fan-poster.slot-0 {
  transform: rotate(-10deg) translate(-3px, -3px) scale(1.03);
}

.mm-cover-root:hover .mm-fan-poster.slot-1,
:global(.view-cover-card:hover) .mm-fan-poster.slot-1 {
  transform: rotate(3deg) translateY(-4px) scale(0.98);
  filter: brightness(0.98);
}

.mm-cover-root:hover .mm-fan-poster.slot-2,
:global(.view-cover-card:hover) .mm-fan-poster.slot-2 {
  transform: rotate(16deg) translate(4px, -2px) scale(0.92);
  filter: brightness(0.9);
}

/* 3. 斜切切片 */
.mm-strips-card {
  position: relative;
  width: 100%;
  height: 100%;
  background: #0b0f1a;
}

.mm-strips-row {
  position: absolute;
  inset: -6px -18px;
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 3px;
  transform: skewX(-10deg);
  pointer-events: none;
}

.mm-strip-cell {
  position: relative;
  overflow: hidden;
  background: #141a2b;
  transition: transform 0.3s cubic-bezier(0.22, 1, 0.36, 1), filter 0.3s ease;
  filter: saturate(1.1) brightness(0.86);
}

.mm-strip-cell img {
  width: 132%;
  height: 100%;
  margin-left: -16%;
  object-fit: cover;
  object-position: center top;
  transform: skewX(10deg);
  display: block;
}

.mm-cover-root:hover .mm-strip-cell,
:global(.view-cover-card:hover) .mm-strip-cell {
  filter: saturate(1.22) brightness(0.98);
}

.mm-cover-root:hover .mm-strip-cell.strip-0,
.mm-cover-root:hover .mm-strip-cell.strip-2,
:global(.view-cover-card:hover) .mm-strip-cell.strip-0,
:global(.view-cover-card:hover) .mm-strip-cell.strip-2 {
  transform: translateY(-3px);
}

.mm-cover-root:hover .mm-strip-cell.strip-1,
.mm-cover-root:hover .mm-strip-cell.strip-3,
:global(.view-cover-card:hover) .mm-strip-cell.strip-1,
:global(.view-cover-card:hover) .mm-strip-cell.strip-3 {
  transform: translateY(3px);
}

/* 4. 3D 立体画廊 */
.mm-flow-card {
  position: relative;
  width: 100%;
  height: 100%;
  background: #0d111d;
}

.mm-flow-stage {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  perspective: 420px;
  pointer-events: none;
}

.mm-flow-poster {
  position: absolute;
  width: 68px;
  height: 100px;
  border-radius: 7px;
  object-fit: cover;
  box-shadow: 0 10px 22px rgba(0, 0, 0, 0.55);
  transition: transform 0.32s cubic-bezier(0.22, 1, 0.36, 1), filter 0.32s ease;
}

.mm-flow-poster.flow-center {
  z-index: 3;
  transform: translateY(-2px) translateZ(18px) scale(1.02);
}

.mm-flow-poster.flow-left {
  z-index: 2;
  transform: translateX(-54px) translateY(2px) rotateY(34deg) scale(0.86);
  filter: brightness(0.76);
}

.mm-flow-poster.flow-right {
  z-index: 2;
  transform: translateX(54px) translateY(2px) rotateY(-34deg) scale(0.86);
  filter: brightness(0.76);
}

.mm-cover-root:hover .mm-flow-poster.flow-center,
:global(.view-cover-card:hover) .mm-flow-poster.flow-center {
  transform: translateY(-5px) translateZ(26px) scale(1.07);
}

.mm-cover-root:hover .mm-flow-poster.flow-left,
:global(.view-cover-card:hover) .mm-flow-poster.flow-left {
  transform: translateX(-62px) translateY(1px) rotateY(28deg) scale(0.9);
  filter: brightness(0.9);
}

.mm-cover-root:hover .mm-flow-poster.flow-right,
:global(.view-cover-card:hover) .mm-flow-poster.flow-right {
  transform: translateX(62px) translateY(1px) rotateY(-28deg) scale(0.9);
  filter: brightness(0.9);
}

/* 5. 电影胶片 */
.mm-film-card {
  position: relative;
  width: 100%;
  height: 100%;
  background: #0a0c12;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
}

.mm-film-sprockets {
  position: relative;
  z-index: 1;
  height: 13px;
  flex-shrink: 0;
  background: repeating-linear-gradient(
    90deg,
    rgba(255, 255, 255, 0.22) 0 8px,
    transparent 8px 18px
  );
  background-position: 6px center;
  background-size: 100% 5px;
  background-repeat: no-repeat;
  opacity: 0.72;
  pointer-events: none;
}

.mm-film-frames {
  position: relative;
  z-index: 1;
  flex: 1;
  min-height: 0;
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 4px;
  padding: 0 4px;
  transition: transform 0.35s cubic-bezier(0.22, 1, 0.36, 1), filter 0.35s ease;
  filter: saturate(1.06) brightness(0.86);
  pointer-events: none;
}

.mm-film-frames img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center top;
  border-radius: 3px;
  display: block;
}

.mm-cover-root:hover .mm-film-frames,
:global(.view-cover-card:hover) .mm-film-frames {
  transform: scale(1.04);
  filter: saturate(1.18) brightness(0.98);
}

/* 6. 杂志拼贴 */
.mm-bento-card {
  position: relative;
  width: 100%;
  height: 100%;
  background: #0c101b;
}

.mm-bento-grid {
  position: absolute;
  inset: 0;
  display: grid;
  grid-template-columns: 1.38fr 1fr;
  gap: 3px;
  pointer-events: none;
}

.mm-bento-main,
.mm-bento-sub {
  overflow: hidden;
  background: #141a2b;
}

.mm-bento-side {
  display: grid;
  grid-template-rows: repeat(2, minmax(0, 1fr));
  gap: 3px;
}

.mm-bento-grid img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center top;
  filter: saturate(1.08) brightness(0.88);
  transition: transform 0.35s cubic-bezier(0.22, 1, 0.36, 1), filter 0.35s ease;
  display: block;
}

.mm-cover-root:hover .mm-bento-grid img,
:global(.view-cover-card:hover) .mm-bento-grid img {
  transform: scale(1.06);
  filter: saturate(1.18) brightness(0.98);
}

/* 7. 拍立得散落 */
.mm-polaroid-card {
  position: relative;
  width: 100%;
  height: 100%;
  background: #10141f;
}

.mm-polaroid-stage {
  position: absolute;
  inset: 0;
  pointer-events: none;
}

.mm-polaroid-frame {
  position: absolute;
  width: 28%;
  aspect-ratio: 3 / 4;
  padding: 4px 4px 12px;
  background: #f5f5f7;
  border-radius: 3px;
  box-shadow: 0 8px 18px rgba(0, 0, 0, 0.45);
  box-sizing: border-box;
  transition: transform 0.32s cubic-bezier(0.22, 1, 0.36, 1), filter 0.32s ease;
}

.mm-polaroid-frame img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
  border-radius: 1px;
}

.mm-polaroid-frame.pol-0 {
  left: 36%;
  top: 12%;
  z-index: 3;
  transform: rotate(-4deg);
}

.mm-polaroid-frame.pol-1 {
  right: 9%;
  top: 16%;
  z-index: 2;
  transform: rotate(11deg) scale(0.95);
  filter: brightness(0.92);
}

.mm-polaroid-frame.pol-2 {
  left: 11%;
  top: 18%;
  z-index: 1;
  transform: rotate(-15deg) scale(0.9);
  filter: brightness(0.84);
}

.mm-cover-root:hover .mm-polaroid-frame.pol-0,
:global(.view-cover-card:hover) .mm-polaroid-frame.pol-0 {
  transform: rotate(-1deg) translateY(-4px) scale(1.04);
}

.mm-cover-root:hover .mm-polaroid-frame.pol-1,
:global(.view-cover-card:hover) .mm-polaroid-frame.pol-1 {
  transform: rotate(15deg) translate(5px, -2px) scale(0.98);
  filter: brightness(0.98);
}

.mm-cover-root:hover .mm-polaroid-frame.pol-2,
:global(.view-cover-card:hover) .mm-polaroid-frame.pol-2 {
  transform: rotate(-19deg) translate(-5px, -2px) scale(0.94);
  filter: brightness(0.92);
}

/* 8. 黑胶唱片 */
.mm-vinyl-card {
  position: relative;
  width: 100%;
  height: 100%;
  background: linear-gradient(135deg, #161926 0%, #0b0e17 100%);
}

.mm-vinyl-rig {
  position: absolute;
  right: 8%;
  top: 50%;
  transform: translateY(-50%);
  width: 48%;
  aspect-ratio: 1.32 / 1;
  z-index: 2;
  pointer-events: none;
}

.mm-vinyl-sleeve {
  position: absolute;
  left: 0;
  top: 0;
  bottom: 0;
  aspect-ratio: 1 / 1;
  border-radius: 6px;
  overflow: hidden;
  z-index: 2;
  box-shadow: 0 10px 22px rgba(0, 0, 0, 0.55);
  transition: transform 0.34s cubic-bezier(0.22, 1, 0.36, 1);
}

.mm-vinyl-sleeve img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.mm-vinyl-disc {
  position: absolute;
  right: 0;
  top: 4%;
  bottom: 4%;
  aspect-ratio: 1 / 1;
  border-radius: 50%;
  z-index: 1;
  background:
    radial-gradient(circle at center, transparent 28%, rgba(255, 255, 255, 0.08) 29%, transparent 30%),
    repeating-radial-gradient(circle at center, #14161e 0px, #14161e 2px, #232734 3px, #14161e 4px);
  box-shadow: 0 6px 18px rgba(0, 0, 0, 0.58);
  display: flex;
  align-items: center;
  justify-content: center;
  transform: translateX(-8%);
  transition: transform 0.42s cubic-bezier(0.22, 1, 0.36, 1);
}

.mm-vinyl-label {
  width: 38%;
  height: 38%;
  border-radius: 50%;
  object-fit: cover;
  display: block;
}

.mm-vinyl-hole {
  position: absolute;
  width: 8%;
  height: 8%;
  border-radius: 50%;
  background: #0b0e17;
}

.mm-cover-root:hover .mm-vinyl-disc,
:global(.view-cover-card:hover) .mm-vinyl-disc {
  transform: translateX(8%) rotate(38deg);
}

.mm-cover-root:hover .mm-vinyl-sleeve,
:global(.view-cover-card:hover) .mm-vinyl-sleeve {
  transform: translateX(-3px) scale(1.02);
}

/* 9. 工整六宫格 */
.mm-mosaic-card {
  position: relative;
  width: 100%;
  height: 100%;
  background: #0a0d16;
}

.mm-mosaic-grid {
  position: absolute;
  inset: 0;
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  grid-template-rows: repeat(2, minmax(0, 1fr));
  gap: 3px;
  padding: 3px;
  box-sizing: border-box;
  pointer-events: none;
  transition: transform 0.35s cubic-bezier(0.22, 1, 0.36, 1), filter 0.35s ease;
  filter: saturate(1.08) brightness(0.86);
}

.mm-mosaic-grid img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center top;
  border-radius: 4px;
  display: block;
}

.mm-cover-root:hover .mm-mosaic-grid,
:global(.view-cover-card:hover) .mm-mosaic-grid {
  transform: scale(1.04);
  filter: saturate(1.2) brightness(0.98);
}

/* 10. 聚光卡叠 */
.mm-spot-card {
  position: relative;
  width: 100%;
  height: 100%;
  background: linear-gradient(135deg, #171c2e 0%, #0c101b 100%);
}

.mm-spot-scrim {
  position: absolute;
  inset: 0;
  background:
    radial-gradient(circle at 74% 50%, rgba(255, 255, 255, 0.14) 0%, rgba(10, 14, 24, 0) 52%),
    linear-gradient(100deg, rgba(10, 14, 24, 0.84) 0%, rgba(10, 14, 24, 0.42) 56%, rgba(10, 14, 24, 0.2) 100%);
  pointer-events: none;
}

.mm-spot-deck {
  position: absolute;
  right: 7%;
  top: 50%;
  transform: translateY(-50%);
  width: 44%;
  height: 76%;
  z-index: 2;
  pointer-events: none;
}

.mm-spot-card-item {
  position: absolute;
  top: 50%;
  height: 100%;
  aspect-ratio: 2 / 3;
  border-radius: 7px;
  object-fit: cover;
  box-shadow: 0 10px 22px rgba(0, 0, 0, 0.52);
  transition: transform 0.32s cubic-bezier(0.22, 1, 0.36, 1), filter 0.32s ease;
}

.mm-spot-card-item.deck-0 {
  right: 26%;
  z-index: 3;
  transform: translateY(-50%);
}

.mm-spot-card-item.deck-1 {
  right: 12%;
  z-index: 2;
  transform: translateY(-50%) scale(0.9);
  filter: brightness(0.78);
}

.mm-spot-card-item.deck-2 {
  right: 0;
  z-index: 1;
  transform: translateY(-50%) scale(0.8);
  filter: brightness(0.6);
}

.mm-cover-root:hover .mm-spot-card-item.deck-0,
:global(.view-cover-card:hover) .mm-spot-card-item.deck-0 {
  transform: translateY(-53%) translateX(-4px) scale(1.04);
}

.mm-cover-root:hover .mm-spot-card-item.deck-1,
:global(.view-cover-card:hover) .mm-spot-card-item.deck-1 {
  transform: translateY(-50%) translateX(2px) scale(0.93);
  filter: brightness(0.9);
}

.mm-cover-root:hover .mm-spot-card-item.deck-2,
:global(.view-cover-card:hover) .mm-spot-card-item.deck-2 {
  transform: translateY(-48%) translateX(6px) scale(0.84);
  filter: brightness(0.76);
}

/* 11. 影院票根 */
.mm-ticket-card {
  position: relative;
  width: 100%;
  height: 100%;
  display: flex;
  background: #111522;
}

.mm-ticket-main {
  position: relative;
  flex: 1;
  min-width: 0;
  height: 100%;
  overflow: hidden;
}

.mm-ticket-posters {
  position: absolute;
  inset: 0;
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 2px;
  pointer-events: none;
  filter: saturate(1.1) brightness(0.88);
  transition: transform 0.35s cubic-bezier(0.22, 1, 0.36, 1), filter 0.35s ease;
}

.mm-ticket-posters img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center top;
  display: block;
}

.mm-ticket-copy {
  left: 12px;
  right: 10px;
  bottom: 10px;
}

.mm-ticket-stub {
  position: relative;
  width: 28%;
  min-width: 52px;
  height: 100%;
  flex-shrink: 0;
  background: linear-gradient(160deg, #1b2236 0%, #111624 100%);
  border-left: 1.5px dashed rgba(255, 255, 255, 0.22);
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 2px;
  padding: 8px 4px;
  box-sizing: border-box;
  pointer-events: none;
}

.mm-ticket-stub::before,
.mm-ticket-stub::after {
  content: '';
  position: absolute;
  left: -7px;
  width: 12px;
  height: 12px;
  border-radius: 50%;
  background: #0a0d14;
}

.mm-ticket-stub::before {
  top: -6px;
}

.mm-ticket-stub::after {
  bottom: -6px;
}

.mm-ticket-tag {
  font-size: 7.5px;
  font-weight: 700;
  letter-spacing: 0.14em;
  color: rgba(255, 255, 255, 0.55);
}

.mm-ticket-num {
  font-size: 20px;
  font-weight: 800;
  line-height: 1.05;
  color: #ffffff;
  font-variant-numeric: tabular-nums;
}

.mm-ticket-word {
  font-size: 10px;
  font-weight: 800;
  letter-spacing: 0.08em;
  line-height: 1.25;
  color: #ffffff;
}

.mm-ticket-unit {
  font-size: 7px;
  font-weight: 600;
  letter-spacing: 0.1em;
  color: rgba(255, 255, 255, 0.5);
}

.mm-ticket-barcode {
  margin-top: 6px;
  width: 72%;
  height: 8px;
  opacity: 0.36;
  background: repeating-linear-gradient(
    90deg,
    #ffffff 0 1.5px,
    transparent 1.5px 3px,
    #ffffff 3px 4px,
    transparent 4px 6px
  );
}

.mm-cover-root:hover .mm-ticket-posters,
:global(.view-cover-card:hover) .mm-ticket-posters {
  transform: scale(1.05);
  filter: saturate(1.22) brightness(0.98);
}

/* 12. 极简渐变图文卡 */
.mm-icon-card {
  position: relative;
  width: 100%;
  height: 100%;
  padding: 16px 18px;
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  overflow: hidden;
  box-sizing: border-box;
}

.mm-icon-card::before {
  content: '';
  position: absolute;
  width: 156px;
  height: 156px;
  right: -34px;
  top: -42px;
  border-radius: 999px;
  background: radial-gradient(circle, rgba(255, 255, 255, 0.24) 0%, rgba(255, 255, 255, 0) 72%);
  pointer-events: none;
}

.mm-icon-copy {
  position: relative;
  z-index: 2;
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.mm-icon-sub {
  font-size: 9.5px;
  font-weight: 700;
  letter-spacing: 0.12em;
  color: rgba(255, 255, 255, 0.68);
  line-height: 1.2;
}

.mm-icon-name {
  font-size: 19px;
  font-weight: 800;
  letter-spacing: -0.01em;
  color: #ffffff;
  line-height: 1.22;
  text-shadow: 0 2px 10px rgba(0, 0, 0, 0.18);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.mm-icon-count {
  margin-top: 2px;
  font-size: 11px;
  font-weight: 500;
  color: rgba(255, 255, 255, 0.78);
}

.mm-icon-glyph {
  position: absolute;
  right: 12px;
  top: 12px;
  z-index: 1;
  color: rgba(255, 255, 255, 0.26);
  transform: rotate(-8deg);
  transition: transform 0.24s ease, color 0.24s ease;
  pointer-events: none;
}

.mm-cover-root:hover .mm-icon-glyph,
:global(.view-cover-card:hover) .mm-icon-glyph {
  color: rgba(255, 255, 255, 0.36);
  transform: rotate(-4deg) scale(1.06);
}

.mm-icon-card.anirss-recent {
  background: linear-gradient(135deg, #2563eb 0%, #0891b2 100%);
}

.mm-icon-card.anirss-watching {
  background: linear-gradient(135deg, #5b4ef0 0%, #9333ea 100%);
}

.mm-icon-card.anirss-ova {
  background: linear-gradient(135deg, #ea580c 0%, #db2777 100%);
}

.mm-icon-card.anirss-all {
  background: linear-gradient(135deg, #0d9488 0%, #2563eb 100%);
}
</style>
