<script setup lang="ts">
import { NButton } from 'naive-ui'

defineProps<{
  hasPrevious: boolean
  hasNext: boolean
  loading: boolean
  nextLabel?: string
}>()

const emit = defineEmits<{
  previous: []
  next: []
}>()
</script>

<template>
  <div v-if="hasPrevious || hasNext" class="shelf-pages">
    <NButton size="small" secondary :disabled="!hasPrevious || loading" @click="emit('previous')">
      上一页
    </NButton>
    <NButton size="small" secondary :disabled="!hasNext || loading" @click="emit('next')">
      {{ nextLabel || '下一页' }}
    </NButton>
  </div>
</template>

<style scoped>
.shelf-pages {
  display: flex;
  justify-content: center;
  gap: 12px;
  margin-top: 20px;
}
</style>
