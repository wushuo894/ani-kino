<script setup lang="ts">
import { homeArtworkURL } from '../../utils/imageURL'
import { computed, ref, watch } from 'vue'
import { NIcon } from 'naive-ui'
import { PlayOutline, Star } from '@vicons/ionicons5'
import HorizontalShelf from '../common/HorizontalShelf.vue'
import type { MediaItem, ScheduleDay } from '../../mygo'

const props = withDefaults(
  defineProps<{
    schedule: ScheduleDay[]
    showRatingBadge?: boolean
    topClass?: string
    order?: number
  }>(),
  {
    showRatingBadge: true,
    topClass: '',
    order: 0,
  },
)

const emit = defineEmits<{
  'open-detail': [sourceId: string, itemId: string]
  'quick-play': [sourceId: string, itemId: string, episodeId: string]
  contextmenu: [event: MouseEvent, item: MediaItem]
}>()

const selectedScheduleWeekday = ref<number | null>(null)

watch(
  () => props.schedule,
  (days) => {
    if (!days || days.length === 0) {
      selectedScheduleWeekday.value = null
      return
    }
    if (selectedScheduleWeekday.value !== null && days.some((d) => d.weekday === selectedScheduleWeekday.value)) {
      return
    }
    const today = days.find((d) => d.isToday)
    selectedScheduleWeekday.value = today ? today.weekday : days[0].weekday
  },
  { immediate: true },
)

const activeScheduleDay = computed<ScheduleDay | null>(() => {
  if (!props.schedule || props.schedule.length === 0) return null
  return (
    props.schedule.find((d) => d.weekday === selectedScheduleWeekday.value) ??
    props.schedule.find((d) => d.isToday) ??
    props.schedule[0]
  )
})

const scheduleSummaryText = computed(() => {
  const day = activeScheduleDay.value
  if (!day) return ''
  const total = day.items.length
  if (day.isToday) {
    const updated = day.items.filter((x) => x.updatedToday).length
    if (total === 0) return '今日暂无更新'
    return updated > 0 ? `今日 ${total} 部 · ${updated} 部已更新` : `今日共 ${total} 部`
  }
  return total > 0 ? `${day.label}共 ${total} 部` : `${day.label}暂无更新`
})

function formatRelativeUpdate(ts: number): string {
  if (!ts || ts <= 0) return ''
  const diffMin = Math.floor((Date.now() - ts) / 60000)
  if (diffMin < 1) return '刚刚更新'
  if (diffMin < 60) return `${diffMin} 分钟前`
  const diffHour = Math.floor(diffMin / 60)
  if (diffHour < 24) return `${diffHour} 小时前`
  const diffDay = Math.floor(diffHour / 24)
  if (diffDay < 7) return `${diffDay} 天前`
  return ''
}
</script>

<template>
  <section
    class="shelf-section schedule-section"
    :class="topClass"
    :style="{ order }"
  >
    <div class="schedule-head">
      <div class="schedule-title-wrap">
        <h3>追番时间表</h3>
        <span v-if="scheduleSummaryText" class="schedule-summary-pill">{{ scheduleSummaryText }}</span>
      </div>
      <div class="schedule-day-tabs" role="tablist" aria-label="星期切换">
        <button
          v-for="day in schedule"
          :key="day.weekday"
          type="button"
          role="tab"
          class="schedule-day-btn"
          :class="{
            active: activeScheduleDay?.weekday === day.weekday,
            today: day.isToday,
            empty: day.items.length === 0,
          }"
          @click="selectedScheduleWeekday = day.weekday"
        >
          <span>{{ day.isToday ? '今日' : day.label }}</span>
          <span v-if="day.items.length > 0" class="day-count">{{ day.items.length }}</span>
        </button>
      </div>
    </div>

    <HorizontalShelf v-if="activeScheduleDay && activeScheduleDay.items.length > 0" :item-count="activeScheduleDay.items.length">
      <article
        v-for="entry in activeScheduleDay.items"
        :key="entry.item.sourceId + ':' + entry.item.id"
        class="schedule-card"
        :class="{ 'is-updated': entry.updatedToday }"
        @click="emit('open-detail', entry.item.sourceId, entry.item.id)"
        @contextmenu.prevent="emit('contextmenu', $event, entry.item)"
      >
        <div class="schedule-poster">
          <img
            v-if="entry.item.posterUrl || entry.item.backdropUrl"
            :src="homeArtworkURL(entry.item.posterUrl || entry.item.backdropUrl, 'poster')"
            :alt="entry.item.title"
            loading="lazy"
            decoding="async"
          />
          <div v-else class="poster-fallback">{{ entry.item.title.slice(0, 2) }}</div>
          <button
            type="button"
            class="schedule-play-btn"
            title="立即播放"
            @click.stop="emit('quick-play', entry.item.sourceId, entry.item.id, '')"
          >
            <NIcon :size="14"><PlayOutline /></NIcon>
          </button>
        </div>
        <div class="schedule-meta">
          <div class="schedule-top-row">
            <span v-if="entry.updatedToday" class="schedule-new-pill">今日已更</span>
            <span v-else-if="entry.subgroup" class="schedule-sub-pill">{{ entry.subgroup }}</span>
            <span v-if="showRatingBadge && entry.item.rating > 0" class="schedule-rating">
              <NIcon :size="11"><Star /></NIcon>
              {{ entry.item.rating.toFixed(1) }}
            </span>
          </div>
          <div class="schedule-item-title" :title="entry.item.title">{{ entry.item.title }}</div>
          <div class="schedule-ep-line">
            <span>
              {{
                entry.totalEpisode > 0
                  ? `第 ${entry.currentEpisode} / ${entry.totalEpisode} 集`
                  : entry.currentEpisode > 0
                    ? `更新至第 ${entry.currentEpisode} 集`
                    : '等待更新'
              }}
            </span>
            <span v-if="entry.updatedToday && entry.lastDownloadTime > 0" class="schedule-time-dot">
              · {{ formatRelativeUpdate(entry.lastDownloadTime) }}
            </span>
          </div>
        </div>
      </article>
    </HorizontalShelf>

    <div v-else class="schedule-empty-bar">
      {{ activeScheduleDay?.label || '当日' }}暂无在追番剧更新
    </div>
  </section>
</template>

<style scoped>
.schedule-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  flex-wrap: wrap;
  margin-bottom: 14px;
}

.schedule-title-wrap {
  display: inline-flex;
  align-items: center;
  gap: 10px;
}

.schedule-title-wrap h3 {
  margin: 0;
  font-size: 18px;
  font-weight: 700;
  letter-spacing: -0.01em;
  color: var(--ink-primary);
}

.schedule-summary-pill {
  font-size: 12px;
  font-weight: 500;
  color: var(--accent);
  background: var(--accent-soft);
  padding: 2px 10px;
  border-radius: 999px;
}

.schedule-day-tabs {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px;
  border-radius: 999px;
  background: var(--surface-subtle, rgba(255, 255, 255, 0.05));
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
}

.schedule-day-btn {
  border: none;
  background: transparent;
  color: var(--ink-secondary);
  font-size: 12.5px;
  font-weight: 500;
  padding: 5px 11px;
  border-radius: 999px;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  transition: background 0.16s ease, color 0.16s ease;
}

.schedule-day-btn.empty {
  opacity: 0.55;
}

.schedule-day-btn:hover {
  color: var(--ink-primary);
  background: rgba(129, 140, 248, 0.12);
}

.schedule-day-btn.active {
  background: var(--accent);
  color: #ffffff;
  opacity: 1;
}

.schedule-day-btn .day-count {
  font-size: 11px;
  opacity: 0.78;
}

.schedule-day-btn.active .day-count {
  opacity: 0.92;
}

.schedule-card {
  flex: 0 0 286px;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 10px;
  border-radius: 14px;
  background: var(--surface-card, rgba(255, 255, 255, 0.04));
  border: 1px solid var(--border-subtle, rgba(255, 255, 255, 0.08));
  cursor: pointer;
  transition: transform 0.18s ease, border-color 0.18s ease, background 0.18s ease;
}

.schedule-card:hover {
  transform: translateY(-2px);
  border-color: rgba(129, 140, 248, 0.42);
  background: var(--surface-hover, rgba(255, 255, 255, 0.07));
}

.schedule-card.is-updated {
  border-color: rgba(129, 140, 248, 0.34);
}

.schedule-poster {
  position: relative;
  flex: 0 0 64px;
  width: 64px;
  height: 92px;
  border-radius: 9px;
  overflow: hidden;
  background: rgba(15, 23, 42, 0.45);
}

.schedule-poster img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.poster-fallback {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 18px;
  font-weight: 800;
  color: var(--ink-muted);
}

.schedule-play-btn {
  position: absolute;
  inset: 0;
  margin: auto;
  width: 30px;
  height: 30px;
  border-radius: 999px;
  border: none;
  background: rgba(15, 23, 42, 0.78);
  color: #fff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  opacity: 0;
  transition: opacity 0.16s ease, transform 0.16s ease, background 0.16s ease;
}

.schedule-card:hover .schedule-play-btn {
  opacity: 1;
}

.schedule-play-btn:hover {
  background: var(--accent);
  transform: scale(1.06);
}

.schedule-meta {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.schedule-top-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

.schedule-new-pill {
  font-size: 11px;
  font-weight: 600;
  color: #ffffff;
  background: var(--accent);
  padding: 1px 7px;
  border-radius: 999px;
  white-space: nowrap;
}

.schedule-sub-pill {
  font-size: 11px;
  font-weight: 500;
  color: var(--ink-secondary);
  background: rgba(129, 140, 248, 0.12);
  padding: 1px 7px;
  border-radius: 999px;
  max-width: 130px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.schedule-rating {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  font-size: 11.5px;
  font-weight: 600;
  color: #fbbf24;
  flex-shrink: 0;
}

.schedule-item-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--ink-primary);
  line-height: 1.35;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.schedule-ep-line {
  font-size: 12px;
  color: var(--ink-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.schedule-time-dot {
  color: var(--accent);
  font-weight: 500;
}

.schedule-empty-bar {
  padding: 18px 20px;
  border-radius: 12px;
  font-size: 13px;
  color: var(--ink-muted);
  background: var(--surface-card, rgba(255, 255, 255, 0.03));
  border: 1px dashed var(--border-subtle, rgba(255, 255, 255, 0.08));
}
</style>
