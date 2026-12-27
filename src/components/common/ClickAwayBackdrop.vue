<script setup lang="ts">
const props = withDefaults(
  defineProps<{
    show: boolean
    /** 遮罩层级，应略低于对应浮层、高于页面主体 */
    zIndex?: number
    /** 是否挂载到 body（位于独立定位容器内的浮层可设为 false） */
    teleport?: boolean
  }>(),
  {
    zIndex: 2005,
    teleport: true,
  },
)

const emit = defineEmits<{
  close: []
}>()

function handleDismiss() {
  if (props.show) {
    emit('close')
  }
}
</script>

<template>
  <Teleport v-if="teleport" to="body">
    <!-- 全屏透明遮罩：点击浮层外任意区域仅关闭浮层，彻底阻断事件穿透到底层元素 -->
    <div
      v-if="show"
      class="click-away-backdrop"
      :style="{ zIndex }"
      @mousedown.prevent.stop="handleDismiss"
      @click.prevent.stop="handleDismiss"
      @contextmenu.prevent.stop="handleDismiss"
    />
  </Teleport>
  <div
    v-else-if="show"
    class="click-away-backdrop"
    :style="{ zIndex }"
    @mousedown.prevent.stop="handleDismiss"
    @click.prevent.stop="handleDismiss"
    @contextmenu.prevent.stop="handleDismiss"
  />
</template>

<style scoped>
.click-away-backdrop {
  position: fixed;
  inset: 0;
  background: transparent;
}
</style>
