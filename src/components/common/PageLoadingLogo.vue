<script setup lang="ts">
import LoadingLogo from './LoadingLogo.vue'

defineProps<{
  show: boolean
  label: string
  compact?: boolean
}>()
</script>

<template>
  <!-- 独立淡出加载图标，页面内容可以同时显示。 -->
  <Transition name="page-loading">
    <div
      v-if="show"
      class="page-loading-stage"
      :class="{ 'page-loading-compact': compact }"
      role="status"
    >
      <span class="page-loading-status">{{ label }}</span>
      <LoadingLogo />
    </div>
  </Transition>
</template>

<style scoped>
/* 加载层覆盖页面可视区域，退出时不占据内容布局。 */
.page-loading-stage {
  position: absolute;
  inset: 0;
  z-index: 2;
  display: grid;
  place-items: center;
  pointer-events: none;
}

.page-loading-status {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
}

.page-loading-compact {
  --loading-logo-size: 72px;
}

@media (prefers-reduced-motion: no-preference) {
  .page-loading-leave-active {
    --loading-logo-play-state: paused;
    transition: opacity 140ms ease-out;
  }

  .page-loading-leave-to {
    opacity: 0;
  }
}
</style>
