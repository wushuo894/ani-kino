<script setup lang="ts">
import { LayersOutline } from '@vicons/ionicons5'
import { NIcon } from 'naive-ui'
import { computed, ref } from 'vue'
import type { MediaItem, MediaSource } from '../../mygo'
import { sourceWorkDescription } from '../../utils/alternateMediaSources'
import PosterCard from '../common/PosterCard.vue'
import SourceChoicePopover from '../common/SourceChoicePopover.vue'

const props = defineProps<{
  item: MediaItem
  alternatives: MediaItem[]
  sources: MediaSource[]
  currentSourceId: string
}>()
const emit = defineEmits<{ select: [item: MediaItem] }>()
const show = ref(false)

const options = computed(() => props.alternatives.map(item => ({
  key: JSON.stringify([item.sourceId, item.id]),
  name: props.sources.find(source => source.id === item.sourceId)?.name || item.sourceType,
  sourceType: item.sourceType,
  description: sourceWorkDescription(item),
})))
</script>

<template>
  <PosterCard :item="item" variant="shelf" :show-poster-badges="false" :show-rating-badge="true" @select="emit('select', $event)">
    <template v-if="options.length > 1 || item.sourceId !== currentSourceId" #cover-actions>
      <SourceChoicePopover v-if="options.length > 1" v-model:show="show" :options="options" @select="(i) => alternatives[i] && emit('select', alternatives[i])">
        <template #trigger>
          <button type="button" class="related-source-trigger" :aria-label="`选择播放源，共 ${options.length} 个`" :aria-expanded="show" @click.stop>
            <NIcon :size="13"><LayersOutline /></NIcon>
            <span>{{ options.length }} 源</span>
          </button>
        </template>
      </SourceChoicePopover>
      <span v-else class="related-source-trigger source-label" :title="options[0]?.name">{{ options[0]?.name }}</span>
    </template>
  </PosterCard>
</template>

<style scoped>
.related-source-trigger {
  position: absolute;
  top: 8px;
  left: 8px;
  z-index: 3;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px 7px;
  border: 1px solid rgba(255, 255, 255, 0.22);
  border-radius: 999px;
  color: #fff;
  background: rgba(15, 21, 33, 0.85);
  font-size: 11px;
  cursor: pointer;
}

.source-label {
  display: block;
  max-width: calc(100% - 16px);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  cursor: inherit;
}

.related-source-trigger:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
}
</style>
