<script setup lang="ts">
import { homeArtworkURL, imageURL } from '../../utils/imageURL'
import { computed, ref, watch } from 'vue'
import { NIcon } from 'naive-ui'
import { CheckmarkOutline, Star } from '@vicons/ionicons5'
import PosterPlaceholder from './PosterPlaceholder.vue'
import type { MediaItem } from '../../mygo'

export type ArtworkView = 'poster' | 'thumb' | 'logo' | 'banner'

const props = withDefaults(
  defineProps<{
    item: MediaItem
    variant?: 'grid' | 'shelf'
    artworkView?: ArtworkView
    homePreview?: boolean
    priority?: boolean
    showPosterBadges?: boolean
    showRatingBadge?: boolean
    showOriginalTitle?: boolean
    alphaAnchor?: string
    alphaHighlight?: boolean
    alphaFirstHighlight?: boolean
  }>(),
  {
    variant: 'grid',
    artworkView: 'poster',
    showPosterBadges: true,
    showRatingBadge: true,
    showOriginalTitle: false,
    alphaAnchor: undefined,
    alphaHighlight: false,
    alphaFirstHighlight: false,
  },
)

const mode = computed(() => props.variant === 'grid' ? props.artworkView : 'poster')
const failedArtwork = ref<string[]>([])
const imageChoices = computed(() => {
  const { posterUrl, backdropUrl, thumbUrl, bannerUrl } = props.item
  const urls = mode.value === 'thumb' ? [thumbUrl, backdropUrl, posterUrl]
    : mode.value === 'logo' ? [backdropUrl, thumbUrl]
      : mode.value === 'banner' ? [bannerUrl, backdropUrl, thumbUrl, posterUrl]
        : [posterUrl || backdropUrl]
  const resolveCover = props.homePreview ? (url: string | undefined) => homeArtworkURL(url, 'poster') : imageURL
  return [...new Set(urls.map(resolveCover).filter((url): url is string => Boolean(url)))]
})
const remainingArtwork = computed(() => imageChoices.value.filter(url => !failedArtwork.value.includes(url)))
const coverUrl = computed(() => remainingArtwork.value[0])
const settledCover = ref<string>()
watch(coverUrl, () => { settledCover.value = undefined })

// 图片下载或解码期间显示同款占位，失败时仍沿用原有换图和全局兜底。
function settleCover(event: Event) {
  const img = event.currentTarget as HTMLImageElement
  if (img.getAttribute('src') === coverUrl.value) settledCover.value = coverUrl.value
}

watch([() => props.item.id, () => props.item.sourceId, mode], () => { failedArtwork.value = [] })

// 横版视图优先换另一张可用图片，最后一张失败时交给全局占位。
function handleArtworkError(event: Event) {
  settleCover(event)
  if (coverUrl.value && remainingArtwork.value.length > 1) failedArtwork.value.push(coverUrl.value)
}

const emit = defineEmits<{
  select: [item: MediaItem]
  contextmenu: [event: MouseEvent, item: MediaItem]
}>()
</script>

<template>
  <article
    :class="[
      variant === 'shelf' ? 'shelf-poster-card' : 'poster-card',
      {
        'alpha-match-highlight': alphaHighlight,
        'alpha-first-highlight': alphaFirstHighlight,
        'poster-card-wide': mode !== 'poster',
        'poster-card-banner': mode === 'banner',
        'poster-card-logo': mode === 'logo',
      },
    ]"
    :data-alpha-anchor="alphaAnchor"
    @click="emit('select', item)"
    @contextmenu.prevent="emit('contextmenu', $event, item)"
  >
    <div :class="variant === 'shelf' ? 'shelf-poster-frame' : 'poster-frame'">
      <img
        v-if="coverUrl"
        :key="coverUrl"
        :src="coverUrl"
        :alt="mode === 'logo' ? '' : item.title"
        :loading="priority ? 'eager' : 'lazy'"
        :fetchpriority="priority ? 'high' : 'auto'"
        decoding="async"
        @load="settleCover"
        @error="handleArtworkError"
      />
      <div v-else-if="mode !== 'logo'" class="poster-fallback">{{ item.title.slice(0, 2) }}</div>

      <PosterPlaceholder v-if="variant === 'grid' && coverUrl && coverUrl !== settledCover" />

      <div v-if="mode === 'logo'" class="poster-logo-label">
        <img v-if="imageURL(item.logoUrl)" :key="item.logoUrl" :src="imageURL(item.logoUrl)" :alt="item.title" loading="lazy" decoding="async" class="poster-logo-image" />
        <span class="poster-logo-title" :title="item.title">{{ item.title }}</span>
      </div>

      <span v-if="showPosterBadges && item.played" class="poster-played-badge" title="已看">
        <NIcon :size="11"><CheckmarkOutline /></NIcon>
      </span>
      <span
        v-else-if="showPosterBadges && item.mediaType === 'series' && item.episodeCount > 0"
        class="poster-circle-badge"
      >
        {{ item.episodeCount }}
      </span>
      <span v-if="showRatingBadge && item.rating > 0" class="poster-rating-pill">
        <NIcon :size="10"><Star /></NIcon>
        {{ item.rating.toFixed(1) }}
      </span>
      <slot name="cover-actions" />
    </div>

    <div :class="variant === 'shelf' ? 'shelf-poster-info' : 'poster-info'">
      <div v-if="mode !== 'logo'" :class="variant === 'shelf' ? 'shelf-poster-title' : 'poster-title-2line'" :title="item.title">
        {{ item.title }}
      </div>
      <div
        v-if="showOriginalTitle && item.originalTitle && item.originalTitle !== item.title"
        class="poster-orig-title"
        :title="item.originalTitle"
      >
        {{ item.originalTitle }}
      </div>
      <div :class="variant === 'shelf' ? 'shelf-poster-year' : 'poster-sub'">{{ item.year || '' }}</div>
    </div>
  </article>
</template>

<style scoped>
/* 首页横向 2:3 竖版海报卡 */
.shelf-poster-card {
  flex: 0 0 148px;
  width: 148px;
  max-width: 148px;
  min-width: 0;
  cursor: pointer;
  transition: transform 0.18s ease;
}

.shelf-poster-card:hover {
  transform: translateY(-4px);
}

.shelf-poster-frame {
  position: relative;
  width: 148px;
  height: 222px;
  border-radius: 10px;
  overflow: hidden;
  background: var(--bg-surface);
  box-shadow: 0 10px 26px rgba(0, 0, 0, 0.22);
}

.shelf-poster-frame img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
  transition: transform 0.3s ease;
}

.shelf-poster-card:hover .shelf-poster-frame img {
  transform: scale(1.04);
}

.shelf-poster-info {
  padding: 8px 2px 0;
}

.shelf-poster-title {
  font-size: 13px;
  font-weight: 500;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.shelf-poster-year {
  margin-top: 2px;
  font-size: 11.5px;
  color: var(--ink-muted);
}

/* 二级媒体库网格海报卡 */
.poster-card {
  cursor: pointer;
  transition: transform 0.2s ease;
  content-visibility: auto;
  contain-intrinsic-size: 180px 300px;
}

.poster-card:hover {
  transform: translateY(-4px);
}

.poster-frame {
  position: relative;
  aspect-ratio: 2 / 3;
  border-radius: 13px;
  overflow: hidden;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  box-shadow: 0 10px 26px rgba(0, 0, 0, 0.16);
}

.poster-frame > img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.poster-card-wide .poster-frame {
  aspect-ratio: 16 / 9;
}

.poster-card-banner .poster-frame {
  aspect-ratio: 5 / 1;
}

.poster-card-logo .poster-frame {
  background: linear-gradient(145deg, var(--bg-surface-strong), var(--bg-canvas));
}

.poster-logo-label {
  position: absolute;
  inset: 0;
  display: grid;
  place-items: center;
  padding: 18px 24px;
  background: linear-gradient(180deg, rgba(10, 14, 23, 0.18), rgba(10, 14, 23, 0.66));
  color: #f8fafc;
}

.poster-logo-image {
  width: 82%;
  height: 74%;
  min-height: 0;
  object-fit: contain;
  filter: drop-shadow(0 3px 8px rgba(0, 0, 0, 0.4));
}

.poster-logo-image[data-image-failed],
.poster-logo-image:not([data-image-failed]) + .poster-logo-title {
  display: none;
}

.poster-logo-title {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  text-align: center;
  font-size: 15px;
  font-weight: 700;
}

.poster-fallback {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 28px;
  font-weight: 800;
  color: var(--ink-muted);
}

.poster-circle-badge {
  position: absolute;
  top: 7px;
  right: 7px;
  min-width: 22px;
  height: 22px;
  padding: 0 6px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.94);
  color: #0f172a;
  font-size: 11px;
  font-weight: 700;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.28);
}

.poster-played-badge {
  position: absolute;
  top: 7px;
  right: 7px;
  width: 21px;
  height: 21px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.94);
  color: #111827;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.28);
}

.poster-rating-pill {
  position: absolute;
  left: 7px;
  bottom: 7px;
  display: inline-flex;
  align-items: center;
  gap: 3px;
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  color: #fbbf24;
  background: rgba(15, 23, 42, 0.84);
}

.poster-info {
  padding: 9px 2px 0;
}

.poster-title-2line {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-primary);
  line-height: 1.35;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.poster-orig-title {
  margin-top: 2px;
  font-size: 11.5px;
  color: var(--ink-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.poster-sub {
  margin-top: 2px;
  font-size: 11.5px;
  color: var(--ink-muted);
}

.poster-card.alpha-match-highlight .poster-frame {
  box-shadow:
    0 0 0 2px var(--accent),
    0 10px 26px var(--accent-border);
  transition: box-shadow 0.28s ease, transform 0.28s ease;
}

.poster-card.alpha-match-highlight .poster-title-2line {
  color: var(--accent);
  transition: color 0.24s ease;
}

.poster-card.alpha-first-highlight .poster-frame {
  animation: alpha-first-pulse 0.55s cubic-bezier(0.22, 1, 0.36, 1);
}

@keyframes alpha-first-pulse {
  0% {
    transform: scale(1);
  }
  42% {
    transform: scale(1.045) translateY(-3px);
  }
  100% {
    transform: scale(1);
  }
}
</style>
