<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { ChevronDownOutline } from '@vicons/ionicons5'
import { NIcon, NSpin } from 'naive-ui'
import SourceChoicePopover, { type SourceChoice } from '../common/SourceChoicePopover.vue'
import SourceTypeIcon from '../common/SourceTypeIcon.vue'
import { App, type MediaItem, type MediaSource } from '../../mygo'
import { alternateWorkMatch, sourceWorkDescription } from '../../utils/alternateMediaSources'
import { isIndexedSourceType } from '../../utils/sourceTypes'

const props = defineProps<{ item: MediaItem; sources: MediaSource[]; visible?: boolean }>()
const emit = defineEmits<{ select: [item: MediaItem] }>()
const sourcesWithDetailMetadata = new Set(['anirss', 'emby', 'jellyfin', 'plex', 'fnos', 'zspace'])
const open = ref(false)
const pending = ref(true)
const partialFailure = ref(false)
const results = shallowRef<MediaItem[]>([])
const currentSourceName = computed(() => props.sources.find(source => source.id === props.item.sourceId)?.name || props.item.sourceId)
const otherSources = computed(() => props.sources.filter(source => source.id !== props.item.sourceId))
const otherSourceIDs = computed(() => JSON.stringify(otherSources.value.map(source => source.id).sort()))
let requestId = 0

const matches = computed(() => {
  const sources = new Map(otherSources.value.map(source => [source.id, source.name]))
  const found = new Map<string, { key: string; item: MediaItem; source: string; score: number }>()
  for (const item of results.value) {
    const source = sources.get(item.sourceId)
    if (source === undefined) continue
    const score = alternateWorkMatch(props.item, item)
    if (!score) continue
    const key = JSON.stringify([item.sourceId, item.id])
    if (!found.has(key)) found.set(key, { key, item, source, score })
  }
  return [...found.values()].sort((a, b) => b.score - a.score)
})

const sourceChoices = computed<SourceChoice[]>(() => [
  { key: 'current', name: currentSourceName.value, sourceType: props.item.sourceType,
    description: sourceWorkDescription(props.item), badge: '当前', current: true },
  ...matches.value.map(match => ({ key: match.key, name: match.source, sourceType: match.item.sourceType,
    description: sourceWorkDescription(match.item) })),
])

// 详情就绪后在后台并发搜索，有匹配项就可以切换。
async function searchOtherSources() {
  const id = ++requestId
  pending.value = true
  partialFailure.value = false
  results.value = []
  const current = props.item
  const titles = new Set([current.title, current.originalTitle].map(title => title?.trim()).filter(Boolean))
  const targets = otherSources.value
  const searches: (() => Promise<{ items: MediaItem[]; failedSources: number }>)[] = []
  if (targets.some(source => isIndexedSourceType(source.type))) {
    searches.push(async () => ({ items: await App.listLocalSearchItems(), failedSources: 0 }))
  }
  const checkedItems = new Set<string>()
  // 分开请求每个远端源，让快源的结果无需等待慢源，也跳过当前源。
  async function searchRemote(sourceId: string, title: string) {
    const result = await App.searchRemoteItemsWithStatus(sourceId, title)
    if (id !== requestId) return result
    // 搜索结果可能缺少详情才提供的 ID，补查候选后再按统一标准匹配。
    const candidates = result.items.filter(item => {
      if (!sourcesWithDetailMetadata.has(item.sourceType) || item.sourceId === current.sourceId || alternateWorkMatch(current, item)) return false
      if (item.sourceType !== 'anirss' && !((current.tmdbId && !item.tmdbId) || (current.bangumiId && !item.bangumiId))) return false
      if (!otherSources.value.some(source => source.id === item.sourceId)) return false
      const key = JSON.stringify([item.sourceId, item.id])
      if (checkedItems.has(key)) return false
      checkedItems.add(key)
      return true
    })
    if (candidates.length) {
      results.value = [...results.value, ...result.items]
      for (let offset = 0; offset < candidates.length && id === requestId; offset += 4) {
        const details = await Promise.allSettled(candidates.slice(offset, offset + 4)
          .map(item => App.getPlayDetail(item.sourceId, item.id)))
        if (id !== requestId) return result
        for (const detail of details) {
          if (detail.status === 'fulfilled') results.value = [...results.value, detail.value.item]
          else partialFailure.value = true
        }
      }
    }
    return result
  }
  for (const source of targets) {
    if (isIndexedSourceType(source.type)) continue
    for (const title of titles) searches.push(() => searchRemote(source.id, title))
  }
  // 有作品 ID 时直接检查 ANI-RSS 订阅，覆盖片名完全不同且搜不到的情况。
  if (current.tmdbId || current.bangumiId) {
    for (const source of otherSources.value.filter(source => source.type === 'anirss')) {
      searches.push(async () => ({ items: await App.listItems(source.id), failedSources: 0 }))
    }
  }
  await Promise.all(searches.map(async search => {
    try {
      const result = await search()
      if (id !== requestId) return
      results.value = [...results.value, ...(result.items || [])]
      if (result.failedSources > 0) partialFailure.value = true
    } catch {
      if (id === requestId) partialFailure.value = true
    }
  }))
  if (id === requestId) pending.value = false
}

// 只允许打开仍然可见的播放源，避免隐私状态变化后打开旧结果。
function selectSource(index: number) {
  const item = matches.value[index - 1]?.item
  if (!item || !otherSources.value.some(source => source.id === item.sourceId)) return
  open.value = false
  emit('select', item)
}

// 页面离开或播放源可见性变化时，让旧查询失效。
watch([() => props.visible, () => props.item.id, () => props.item.sourceId, otherSourceIDs], () => {
  open.value = false
  requestId++
  if (props.visible !== false && otherSources.value.length) void searchOtherSources()
  else results.value = []
}, { immediate: true })
onBeforeUnmount(() => { requestId++ })
</script>

<template>
  <!-- 查到其他来源后才显示切换入口，单来源时不占用详情页空间。 -->
  <SourceChoicePopover v-if="matches.length" v-model:show="open" :options="sourceChoices" @select="selectSource">
    <template #trigger>
      <button
        type="button"
        class="alternate-source-trigger"
        :class="{ open }"
        :title="currentSourceName"
        :aria-expanded="open"
        :aria-label="`切换播放源，当前为 ${currentSourceName}`"
      >
        <SourceTypeIcon :type="item.sourceType" :size="16" :radius="8" />
        <span class="alternate-source-name">{{ currentSourceName }}</span>
        <span class="alternate-source-count" aria-hidden="true">
          <span>+{{ matches.length }}</span>
          <NIcon :size="11"><ChevronDownOutline /></NIcon>
        </span>
      </button>
    </template>
    <div v-if="pending || partialFailure" class="alternate-source-status" role="status">
      <NSpin v-if="pending" :size="13" />
      {{ pending ? '正在查找其他播放源' : '部分播放源查询失败' }}
    </div>
  </SourceChoicePopover>
</template>

<style scoped>
.alternate-source-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.alternate-source-count,
.alternate-source-status {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.alternate-source-count {
  flex: none;
  color: rgba(226, 232, 240, 0.8);
  font-size: 10px;
  font-variant-numeric: tabular-nums;
}

.alternate-source-status {
  padding: 5px 8px;
  color: var(--ink-secondary);
  font-size: 11px;
}
</style>
