<script setup lang="ts">
import { imageURL } from '../../utils/imageURL'
import { computed } from 'vue'
import HorizontalShelf from '../common/HorizontalShelf.vue'
import RelatedPosterCard from './RelatedPosterCard.vue'
import type { Actor, MediaItem, MediaSource, RelatedMedia } from '../../mygo'
import { groupCrossSourceWorks } from '../../utils/alternateMediaSources'

const props = defineProps<{
  actors?: Actor[]
  relatedMedia: RelatedMedia | null
  sourceId: string
  sources: MediaSource[]
}>()

const emit = defineEmits<{
  'filter-actor': [actorName: string]
  'open-detail': [sourceId: string, itemId: string, item: MediaItem]
}>()

// 仅显示当前仍可见的来源，分组复用全局的元数据身份判定。
const rows = computed(() => {
  const sources = new Set(props.sources.map(source => source.id))
  const groups = (items: MediaItem[] = []) => groupCrossSourceWorks(
    items.filter(item => sources.has(item.sourceId)), item => item,
  )
  const name = props.relatedMedia?.collectionName
  return [
    { key: 'series', title: name ? `所属系列 · ${name}` : '所属系列', groups: groups(props.relatedMedia?.collectionItems) },
    { key: 'similar', title: '相关与推荐', groups: groups(props.relatedMedia?.similarItems) },
  ].filter(row => row.groups.length)
})
</script>

<template>
  <!-- 演职员 / 声优表 -->
  <div v-if="actors && actors.length > 0" class="actors-section">
    <HorizontalShelf :item-count="actors.length">
      <div
        v-for="actor in actors"
        :key="actor.name"
        class="actor-card"
        @click="emit('filter-actor', actor.name)"
      >
        <div class="actor-avatar">
          <img v-if="actor.thumb" :src="imageURL(actor.thumb)" :alt="actor.name" loading="lazy" />
          <span v-else>{{ actor.name.slice(0, 1) }}</span>
        </div>
        <div class="actor-name" :title="actor.name">{{ actor.name }}</div>
        <div v-if="actor.role" class="actor-role" :title="actor.role">{{ actor.role }}</div>
      </div>
    </HorizontalShelf>
  </div>

  <div v-for="row in rows" :key="row.key" class="related-section">
    <div class="related-head">
      <span class="related-title">{{ row.title }}</span>
      <span class="related-count">{{ row.groups.length }} 部</span>
    </div>
    <HorizontalShelf :item-count="row.groups.length">
      <RelatedPosterCard
        v-for="group in row.groups"
        :key="JSON.stringify([group[0].sourceId, group[0].id])"
        :item="group[0]"
        :alternatives="group"
        :sources="sources"
        :current-source-id="sourceId"
        @select="(item) => emit('open-detail', item.sourceId, item.id, item)"
      />
    </HorizontalShelf>
  </div>
</template>

<style scoped>
.actors-section {
  margin-top: 28px;
}

.actor-card {
  flex: 0 0 100px;
  width: 100px;
  max-width: 100px;
  min-width: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  cursor: pointer;
  transition: transform 0.16s ease;
}

.actor-card:hover {
  transform: translateY(-2px);
}

.actor-avatar {
  width: 68px;
  height: 68px;
  border-radius: 999px;
  overflow: hidden;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 20px;
  font-weight: 700;
  color: var(--ink-muted);
}

.actor-avatar img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.actor-name {
  margin-top: 8px;
  width: 100%;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.actor-role {
  margin-top: 2px;
  width: 100%;
  font-size: 11px;
  color: var(--ink-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.related-section {
  margin-top: 26px;
}

.related-head {
  display: flex;
  align-items: baseline;
  gap: 10px;
  margin-bottom: 12px;
}

.related-title {
  font-size: 16px;
  font-weight: 700;
  color: rgba(248, 250, 252, 0.94);
  letter-spacing: -0.01em;
}

.related-count {
  font-size: 12px;
  color: rgba(203, 213, 225, 0.68);
}
</style>
