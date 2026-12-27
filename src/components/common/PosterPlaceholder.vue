<script setup lang="ts">
import { ImageOutline } from '@vicons/ionicons5'
import { NIcon } from 'naive-ui'
</script>

<template>
  <div class="poster-placeholder" aria-hidden="true">
    <NIcon :size="24"><ImageOutline /></NIcon>
  </div>
</template>

<style scoped>
/* 占位填满当前封面区域，比例和圆角由外层封面决定。 */
.poster-placeholder {
  position: absolute;
  inset: 0;
  display: grid;
  place-items: center;
  pointer-events: none;
  color: var(--ink-muted);
  background: color-mix(in srgb, var(--bg-surface) 85%, var(--bg-canvas));
}

.poster-placeholder > .n-icon {
  opacity: 0.55;
}
</style>
