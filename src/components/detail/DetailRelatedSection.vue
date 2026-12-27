<script setup lang="ts">
import HorizontalShelf from '../common/HorizontalShelf.vue'
import type { Actor, RelatedMedia } from '../../mygo'

defineProps<{
  actors?: Actor[]
  relatedMedia: RelatedMedia | null
}>()

const emit = defineEmits<{
  'filter-actor': [actorName: string]
  'open-detail': [sourceId: string, itemId: string]
}>()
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
          <img v-if="actor.thumb" :src="actor.thumb" :alt="actor.name" loading="lazy" />
          <span v-else>{{ actor.name.slice(0, 1) }}</span>
        </div>
        <div class="actor-name" :title="actor.name">{{ actor.name }}</div>
        <div v-if="actor.role" class="actor-role" :title="actor.role">{{ actor.role }}</div>
      </div>
    </HorizontalShelf>
  </div>

  <!-- 所属系列 / 合集作品 -->
  <div
    v-if="relatedMedia && relatedMedia.collectionItems.length > 0"
    class="related-section"
  >
    <div class="related-head">
      <span class="related-title">所属系列 · {{ relatedMedia.collectionName }}</span>
      <span class="related-count">{{ relatedMedia.collectionItems.length }} 部相关</span>
    </div>
    <HorizontalShelf :item-count="relatedMedia.collectionItems.length">
      <article
        v-for="rel in relatedMedia.collectionItems"
        :key="'col:' + rel.sourceId + ':' + rel.id"
        class="related-card"
        @click="emit('open-detail', rel.sourceId, rel.id)"
      >
        <div class="related-poster">
          <img v-if="rel.posterUrl" :src="rel.posterUrl" :alt="rel.title" loading="lazy" />
          <div v-else class="related-poster-empty">{{ rel.title.slice(0, 2) }}</div>
          <span v-if="rel.rating > 0" class="related-rating">★ {{ rel.rating.toFixed(1) }}</span>
        </div>
        <div class="related-card-title" :title="rel.title">{{ rel.title }}</div>
        <div v-if="rel.year" class="related-card-year">{{ rel.year }}</div>
      </article>
    </HorizontalShelf>
  </div>

  <!-- 相关与推荐作品 -->
  <div
    v-if="relatedMedia && relatedMedia.similarItems.length > 0"
    class="related-section"
  >
    <div class="related-head">
      <span class="related-title">相关与推荐</span>
      <span class="related-count">{{ relatedMedia.similarItems.length }} 部</span>
    </div>
    <HorizontalShelf :item-count="relatedMedia.similarItems.length">
      <article
        v-for="rel in relatedMedia.similarItems"
        :key="'sim:' + rel.sourceId + ':' + rel.id"
        class="related-card"
        @click="emit('open-detail', rel.sourceId, rel.id)"
      >
        <div class="related-poster">
          <img v-if="rel.posterUrl" :src="rel.posterUrl" :alt="rel.title" loading="lazy" />
          <div v-else class="related-poster-empty">{{ rel.title.slice(0, 2) }}</div>
          <span v-if="rel.rating > 0" class="related-rating">★ {{ rel.rating.toFixed(1) }}</span>
        </div>
        <div class="related-card-title" :title="rel.title">{{ rel.title }}</div>
        <div v-if="rel.year" class="related-card-year">{{ rel.year }}</div>
      </article>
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

.related-card {
  width: 142px;
  flex-shrink: 0;
  cursor: pointer;
  transition: transform 0.2s cubic-bezier(0.22, 1, 0.36, 1);
}

.related-card:hover {
  transform: translateY(-4px);
}

.related-poster {
  position: relative;
  width: 142px;
  aspect-ratio: 2 / 3;
  border-radius: 12px;
  overflow: hidden;
  background: rgba(255, 255, 255, 0.08);
  border: 1px solid rgba(255, 255, 255, 0.1);
  box-shadow: 0 10px 26px rgba(0, 0, 0, 0.32);
}

.related-poster img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.related-poster-empty {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 20px;
  font-weight: 700;
  color: rgba(226, 232, 240, 0.6);
}

.related-rating {
  position: absolute;
  left: 7px;
  bottom: 7px;
  padding: 2px 7px;
  border-radius: 999px;
  background: rgba(15, 23, 42, 0.78);
  backdrop-filter: blur(8px);
  color: #fbbf24;
  font-size: 11px;
  font-weight: 700;
}

.related-card-title {
  margin-top: 8px;
  font-size: 13px;
  font-weight: 600;
  color: #f1f5f9;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.related-card-year {
  margin-top: 2px;
  font-size: 11.5px;
  color: rgba(203, 213, 225, 0.68);
}
</style>
