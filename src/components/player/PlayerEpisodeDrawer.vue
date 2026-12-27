<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { NIcon } from 'naive-ui'
import { CheckmarkOutline, CloseOutline } from '@vicons/ionicons5'
import type { EpisodeItem } from '../../mygo'

const props = defineProps<{
  show: boolean
  episodes: EpisodeItem[]
  currentEpisode: EpisodeItem | null
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  select: [episode: EpisodeItem]
}>()

// 右侧选集抽屉按季分组（正片各季升序，特别篇 Season 0 排在最后）
const drawerSeasons = computed(() => {
  const map = new Map<number, { season: number; title: string; count: number }>()
  for (const ep of props.episodes) {
    const s = ep.season
    const existing = map.get(s)
    if (existing) {
      existing.count++
    } else {
      map.set(s, {
        season: s,
        title: ep.seasonTitle || (s === 0 ? '特别篇' : `第 ${s} 季`),
        count: 1,
      })
    }
  }
  return Array.from(map.values()).sort((a, b) => {
    if (a.season === 0) return 1
    if (b.season === 0) return -1
    return a.season - b.season
  })
})

const drawerSeason = ref<number>(1)
const drawerListRef = ref<HTMLElement | null>(null)

async function scrollActiveEpisodeIntoView(smooth = false) {
  await nextTick()
  const list = drawerListRef.value
  if (!list) return
  const active = list.querySelector<HTMLElement>('.drawer-ep-item.active')
  if (!active) return
  const maxScroll = Math.max(0, list.scrollHeight - list.clientHeight)
  const targetTop = Math.max(
    0,
    Math.min(maxScroll, active.offsetTop - (list.clientHeight - active.offsetHeight) / 2),
  )
  list.scrollTo({ top: targetTop, behavior: smooth ? 'smooth' : 'auto' })
}

watch(
  [() => props.currentEpisode, () => props.show],
  ([ep, open], [, prevOpen]) => {
    if (ep) {
      drawerSeason.value = ep.season
    } else if (open && drawerSeasons.value.length > 0) {
      drawerSeason.value = drawerSeasons.value[0].season
    }
    if (open) {
      void scrollActiveEpisodeIntoView(Boolean(prevOpen))
    }
  },
  { immediate: true },
)

const visibleDrawerEpisodes = computed<EpisodeItem[]>(() => {
  if (drawerSeasons.value.length <= 1) return props.episodes
  return props.episodes.filter((ep) => ep.season === drawerSeason.value)
})

function isCurrentDrawerEpisode(ep: EpisodeItem): boolean {
  const cur = props.currentEpisode
  if (!cur) return false
  return ep.id === cur.id || (ep.season === cur.season && ep.episode === cur.episode)
}
</script>

<template>
  <aside v-if="show" class="episode-drawer">
    <div class="drawer-head">
      <span>
        剧集列表（{{
          drawerSeasons.length > 1
            ? `${visibleDrawerEpisodes.length} / ${episodes.length} 集`
            : `${episodes.length} 集`
        }}）
      </span>
      <button type="button" class="drawer-close-btn" @click="emit('update:show', false)">
        <NIcon :size="16"><CloseOutline /></NIcon>
      </button>
    </div>
    <div v-if="drawerSeasons.length > 1" class="drawer-seasons" role="tablist" aria-label="切换季">
      <button
        v-for="s in drawerSeasons"
        :key="s.season"
        type="button"
        role="tab"
        class="drawer-season-pill"
        :class="{ active: drawerSeason === s.season }"
        :aria-selected="drawerSeason === s.season"
        @click="drawerSeason = s.season"
      >
        <span>{{ s.title }}</span>
        <span
          v-if="currentEpisode && currentEpisode.season === s.season"
          class="drawer-season-dot"
          title="当前播放季"
        />
      </button>
    </div>
    <div ref="drawerListRef" class="drawer-list">
      <button
        v-for="ep in visibleDrawerEpisodes"
        :key="ep.id"
        type="button"
        class="drawer-ep-item"
        :class="{ active: isCurrentDrawerEpisode(ep) }"
        @click="emit('select', ep)"
      >
        <span class="drawer-ep-num">EP {{ ep.episode }}</span>
        <span class="drawer-ep-title">{{ ep.episodeTitle }}</span>
        <NIcon v-if="ep.played" :size="14" class="drawer-ep-done"><CheckmarkOutline /></NIcon>
      </button>
    </div>
  </aside>
</template>

<style scoped>
.episode-drawer {
  position: absolute;
  top: 72px;
  right: 20px;
  bottom: 108px;
  z-index: 20;
  width: 286px;
  border-radius: 16px;
  background: rgba(15, 20, 30, 0.84);
  backdrop-filter: blur(24px);
  border: 1px solid rgba(255, 255, 255, 0.14);
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.drawer-head {
  padding: 12px 14px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.1);
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 13px;
  font-weight: 700;
  color: #ffffff;
}

.drawer-close-btn {
  width: 28px;
  height: 28px;
  border-radius: 8px;
  border: none;
  background: transparent;
  color: rgba(241, 245, 249, 0.85);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.drawer-close-btn:hover {
  background: rgba(255, 255, 255, 0.12);
  color: #ffffff;
}

.drawer-seasons {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 8px 12px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.08);
  overflow-x: auto;
  scrollbar-width: none;
  flex-shrink: 0;
}

.drawer-seasons::-webkit-scrollbar {
  display: none;
}

.drawer-season-pill {
  height: 26px;
  padding: 0 10px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: rgba(255, 255, 255, 0.05);
  color: rgba(226, 232, 240, 0.78);
  font-size: 12px;
  font-weight: 600;
  white-space: nowrap;
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
  transition: background 0.14s ease, border-color 0.14s ease, color 0.14s ease;
}

.drawer-season-pill:hover {
  background: rgba(255, 255, 255, 0.12);
  color: #ffffff;
}

.drawer-season-pill.active {
  background: rgba(129, 140, 248, 0.28);
  border-color: rgba(129, 140, 248, 0.62);
  color: #ffffff;
}

.drawer-season-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: #818cf8;
  flex-shrink: 0;
}

.drawer-list {
  flex: 1;
  overflow-y: auto;
  padding: 8px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.drawer-ep-item {
  width: 100%;
  box-sizing: border-box;
  padding: 9px 10px;
  border-radius: 10px;
  border: 1px solid transparent;
  background: transparent;
  color: rgba(241, 245, 249, 0.86);
  font-size: 12.5px;
  line-height: 1.4;
  display: flex;
  align-items: baseline;
  gap: 8px;
  text-align: left;
  cursor: pointer;
}

.drawer-ep-item:hover {
  background: rgba(255, 255, 255, 0.08);
}

.drawer-ep-item.active {
  background: rgba(129, 140, 248, 0.24);
  border-color: rgba(129, 140, 248, 0.5);
  color: #ffffff;
  font-weight: 600;
}

.drawer-ep-num {
  min-width: 38px;
  font-size: 11px;
  font-weight: 700;
  line-height: 1;
  font-variant-numeric: tabular-nums;
  color: #a5b4fc;
  flex-shrink: 0;
}

.drawer-ep-title {
  flex: 1;
  min-width: 0;
  line-height: 1.4;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.drawer-ep-done {
  align-self: center;
  color: #94a3b8;
  flex-shrink: 0;
}
</style>
