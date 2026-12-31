<script setup lang="ts">
import { NButton, NCheckbox, NCheckboxGroup, NModal } from 'naive-ui'
import type { MediaItem } from '../../mygo'
import { mediaKey as favoriteKey } from '../../composables/app/mediaList'
import SourceTypeIcon from '../common/SourceTypeIcon.vue'

// 父层保存重试列表，弹窗只负责本次来源选择。
defineProps<{
  favoriteRemovalTitle: string
  favoriteRemovalItems: MediaItem[]
  favoriteRemovalPending: boolean
  sourceNames: Map<string, string>
}>()
const favoriteRemovalShow = defineModel<boolean>('show', { required: true })
const favoriteRemovalSelected = defineModel<string[]>('selected', { required: true })
const emit = defineEmits<{ confirm: [] }>()
</script>

<template>
  <NModal
    v-model:show="favoriteRemovalShow"
    preset="card"
    class="favorite-removal-modal"
    title="取消收藏"
    :closable="!favoriteRemovalPending"
    :mask-closable="!favoriteRemovalPending"
    :close-on-esc="!favoriteRemovalPending"
  >
    <div class="favorite-removal-head">
      <p>选择要取消收藏《{{ favoriteRemovalTitle }}》的播放源。</p>
      <NButton
        text
        type="primary"
        size="small"
        :disabled="favoriteRemovalPending || favoriteRemovalSelected.length === favoriteRemovalItems.length"
        @click="favoriteRemovalSelected = favoriteRemovalItems.map(favoriteKey)"
      >
        全选
      </NButton>
    </div>
    <NCheckboxGroup v-model:value="favoriteRemovalSelected" :disabled="favoriteRemovalPending" class="favorite-removal-list">
      <NCheckbox v-for="item in favoriteRemovalItems" :key="favoriteKey(item)" :value="favoriteKey(item)" class="favorite-removal-source">
        <span class="favorite-removal-source-label">
          <SourceTypeIcon :type="item.sourceType" :size="20" :radius="10" />
          {{ sourceNames.get(item.sourceId) || item.sourceId }}
        </span>
      </NCheckbox>
    </NCheckboxGroup>
    <template #action>
      <div class="favorite-removal-actions">
        <NButton :disabled="favoriteRemovalPending" @click="favoriteRemovalShow = false">返回</NButton>
        <NButton
          type="error"
          :disabled="favoriteRemovalSelected.length === 0"
          :loading="favoriteRemovalPending"
          @click="emit('confirm')"
        >
          取消收藏{{ favoriteRemovalSelected.length ? `（${favoriteRemovalSelected.length}）` : '' }}
        </NButton>
      </div>
    </template>
  </NModal>
</template>

<style scoped>
.favorite-removal-modal {
  width: min(420px, calc(100vw - 32px));
  border-radius: 16px;
}

.favorite-removal-head,
.favorite-removal-actions {
  display: flex;
  align-items: center;
  gap: 12px;
}

.favorite-removal-head {
  justify-content: space-between;
  margin-bottom: 12px;
}

.favorite-removal-head p {
  margin: 0;
  color: var(--ink-secondary);
  overflow-wrap: anywhere;
}

.favorite-removal-list {
  display: grid;
  gap: 6px;
  max-height: 48vh;
  overflow-y: auto;
}

.favorite-removal-source {
  align-items: center;
  padding: 8px 10px;
  border-radius: 8px;
  background: var(--bg-nav-hover);
}

.favorite-removal-source-label {
  display: flex;
  align-items: center;
  gap: 8px;
  overflow-wrap: anywhere;
}

.favorite-removal-actions {
  justify-content: flex-end;
}
</style>
