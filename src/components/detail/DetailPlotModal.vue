<script setup lang="ts">
import { NModal } from 'naive-ui'
import { imageURL } from '../../utils/imageURL'

defineProps<{
  show: boolean
  title: string
  posterUrl?: string
  paragraphs: string[]
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
}>()
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="title"
    style="width: min(620px, 90vw)"
    @update:show="(v) => emit('update:show', v)"
  >
    <div class="plot-modal-body">
      <img
        v-if="posterUrl"
        class="plot-modal-poster"
        :src="imageURL(posterUrl)"
        :alt="title"
      />
      <div class="plot-modal-text selectable-text">
        <p v-for="(para, idx) in paragraphs" :key="idx">{{ para }}</p>
        <p v-if="paragraphs.length === 0">暂无剧情简介</p>
      </div>
    </div>
  </NModal>
</template>

<style scoped>
.plot-modal-body {
  display: flex;
  gap: 18px;
  max-height: 60vh;
}

.plot-modal-poster {
  width: 132px;
  height: 196px;
  border-radius: 10px;
  object-fit: cover;
  flex-shrink: 0;
}

.plot-modal-text {
  overflow-y: auto;
  font-size: 14px;
  line-height: 1.8;
  color: var(--ink-secondary);
}

.plot-modal-text p {
  margin: 0 0 10px;
}
</style>
