<script setup lang="ts">
import { computed, ref } from 'vue'
import { NPopover, type GlobalThemeOverrides } from 'naive-ui'
import ClickAwayBackdrop from './ClickAwayBackdrop.vue'

defineOptions({
  inheritAttrs: false,
})

const props = withDefaults(
  defineProps<{
    /** 可选受控显隐；未传时自动使用组件内部非受控状态 */
    show?: boolean
    /** 是否在打开时启用全屏透明遮罩阻断点击穿透 */
    backdrop?: boolean
    /** 遮罩层级（Popover 自身层级自动为 backdropZIndex + 5） */
    backdropZIndex?: number
    raw?: boolean
    themeOverrides?: GlobalThemeOverrides['Popover']
  }>(),
  {
    show: undefined,
    backdrop: true,
    backdropZIndex: 2005,
  },
)

const emit = defineEmits<{
  'update:show': [value: boolean]
}>()

const innerShow = ref(false)

const isOpen = computed(() => (props.show !== undefined ? props.show : innerShow.value))

// Naive UI 的 raw 模式仍会绘制方形阴影，自定义面板自行绘制圆角阴影。
const popoverThemeOverrides = computed(() =>
  props.raw ? { boxShadow: 'none', ...props.themeOverrides } : props.themeOverrides,
)

function handleUpdateShow(val: boolean) {
  if (props.show === undefined) {
    innerShow.value = val
  }
  emit('update:show', val)
}

function closePopover() {
  handleUpdateShow(false)
}
</script>

<template>
  <ClickAwayBackdrop
    v-if="backdrop"
    :show="isOpen"
    :z-index="backdropZIndex"
    @close="closePopover"
  />
  <NPopover
    v-bind="$attrs"
    :raw="raw"
    :theme-overrides="popoverThemeOverrides"
    :show="isOpen"
    :z-index="backdrop ? backdropZIndex + 5 : undefined"
    @update:show="handleUpdateShow"
  >
    <template v-if="$slots.trigger" #trigger>
      <slot name="trigger" />
    </template>
    <template v-if="$slots.header" #header>
      <slot name="header" />
    </template>
    <template v-if="$slots.footer" #footer>
      <slot name="footer" />
    </template>
    <slot />
  </NPopover>
</template>
