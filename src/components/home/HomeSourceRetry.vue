<script setup lang="ts">
import { NButton } from 'naive-ui'

defineProps<{
  sourceName: string
  pending: boolean
}>()
const emit = defineEmits<{ retry: [] }>()
</script>

<template>
  <!-- 来源失败时保留同一位置的海报和重试入口。 -->
  <div class="source-retry">
    <span role="status">{{ sourceName }}{{ pending ? '正在重试' : '暂时无法刷新' }}</span>
    <NButton size="tiny" secondary :loading="pending" :aria-label="`重试刷新${sourceName}`" @click="emit('retry')">
      重试
    </NButton>
  </div>
</template>

<style scoped>
.source-retry {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-block: 4px 12px;
  color: var(--ink-secondary);
  font-size: 13px;
}
</style>
