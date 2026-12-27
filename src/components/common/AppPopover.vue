<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import { NPopover, type GlobalThemeOverrides } from 'naive-ui'
import ClickAwayBackdrop from './ClickAwayBackdrop.vue'
import { isComposingKey } from '../../utils/keyboard'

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
    keyboardMenu?: boolean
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
const menuId = useId()
let previousFocus: HTMLElement | null = null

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

// Teleport 后也能在当前菜单内定位可操作项目，排除禁用项。
function menuButtons() {
  return Array.from(document.getElementById(menuId)?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)') ?? [])
}

watch(isOpen, async (open) => {
  if (!props.keyboardMenu) return
  if (open) {
    previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    await nextTick()
    if (isOpen.value) menuButtons()[0]?.focus({ preventScroll: true })
  } else {
    const active = document.activeElement
    if (document.getElementById(menuId)?.contains(active) && previousFocus?.isConnected) {
      previousFocus.focus({ preventScroll: true })
    }
    previousFocus = null
  }
})

// 菜单内使用方向键和首尾键移动。Esc 关闭当前菜单并交还焦点。
function handleMenuKey(event: KeyboardEvent) {
  if (!props.keyboardMenu || isComposingKey(event)) return
  if (event.key === 'Escape') {
    event.preventDefault()
    event.stopPropagation()
    closePopover()
    return
  }
  const buttons = menuButtons()
  if (!buttons.length) return
  const index = buttons.findIndex(button => button === document.activeElement)
  let next: number
  if (event.key === 'ArrowDown') next = (index + 1) % buttons.length
  else if (event.key === 'ArrowUp') next = index <= 0 ? buttons.length - 1 : index - 1
  else if (event.key === 'Home') next = 0
  else if (event.key === 'End') next = buttons.length - 1
  else return
  event.preventDefault()
  event.stopPropagation()
  buttons[next].focus()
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
    :id="keyboardMenu ? menuId : $attrs.id as string | undefined"
    :raw="raw"
    :theme-overrides="popoverThemeOverrides"
    :show="isOpen"
    :z-index="backdrop ? backdropZIndex + 5 : undefined"
    @update:show="handleUpdateShow"
    @keydown="handleMenuKey"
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
