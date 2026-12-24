<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch, type Component } from 'vue'
import { NIcon } from 'naive-ui'

export interface ContextMenuItem {
  key: string
  label?: string
  icon?: Component
  iconColor?: string
  type?: 'item' | 'divider'
  disabled?: boolean
}

const props = defineProps<{
  show: boolean
  x: number
  y: number
  title?: string
  subtitle?: string
  items: ContextMenuItem[]
}>()

const emit = defineEmits<{
  'update:show': [val: boolean]
  select: [key: string]
}>()

const menuRef = ref<HTMLElement | null>(null)
const posX = ref(0)
const posY = ref(0)

function close() {
  if (props.show) emit('update:show', false)
}

function adjustPosition() {
  const pad = 10
  let left = props.x
  let top = props.y
  const el = menuRef.value
  if (el) {
    const rect = el.getBoundingClientRect()
    const vw = window.innerWidth
    const vh = window.innerHeight
    if (left + rect.width + pad > vw) {
      left = Math.max(pad, vw - rect.width - pad)
    }
    if (top + rect.height + pad > vh) {
      top = Math.max(pad, vh - rect.height - pad)
    }
  }
  posX.value = left
  posY.value = top
}

watch(
  () => [props.show, props.x, props.y],
  ([visible]) => {
    if (visible) {
      posX.value = props.x
      posY.value = props.y
      nextTick(adjustPosition)
    }
  },
)

function handleItemClick(item: ContextMenuItem) {
  if (item.disabled || item.type === 'divider') return
  emit('update:show', false)
  emit('select', item.key)
}

function handleGlobalKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') close()
}

function handleGlobalPointerDown(e: MouseEvent) {
  if (!props.show) return
  if (menuRef.value && menuRef.value.contains(e.target as Node)) return
  close()
}

onMounted(() => {
  window.addEventListener('keydown', handleGlobalKeydown)
  window.addEventListener('mousedown', handleGlobalPointerDown, true)
  window.addEventListener('wheel', close, { passive: true })
  window.addEventListener('resize', close)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', handleGlobalKeydown)
  window.removeEventListener('mousedown', handleGlobalPointerDown, true)
  window.removeEventListener('wheel', close)
  window.removeEventListener('resize', close)
})

const menuStyle = computed(() => ({
  left: `${posX.value}px`,
  top: `${posY.value}px`,
}))
</script>

<template>
  <Teleport to="body">
    <Transition name="ctx-pop">
      <div
        v-if="show"
        ref="menuRef"
        class="ctx-menu"
        :style="menuStyle"
        @contextmenu.prevent
      >
        <div v-if="title" class="ctx-header">
          <div class="ctx-title">{{ title }}</div>
          <div v-if="subtitle" class="ctx-subtitle">{{ subtitle }}</div>
        </div>

        <div class="ctx-list">
          <template v-for="item in items" :key="item.key">
            <div v-if="item.type === 'divider'" class="ctx-divider" />
            <button
              v-else
              type="button"
              class="ctx-item"
              :disabled="item.disabled"
              @click="handleItemClick(item)"
            >
              <span v-if="item.icon" class="ctx-item-icon" :style="item.iconColor ? { color: item.iconColor } : undefined">
                <NIcon :size="15">
                  <component :is="item.icon" />
                </NIcon>
              </span>
              <span class="ctx-item-label">{{ item.label }}</span>
            </button>
          </template>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.ctx-menu {
  position: fixed;
  z-index: 9999;
  min-width: 196px;
  max-width: 248px;
  padding: 6px;
  border-radius: 14px;
  background: color-mix(in srgb, var(--bg-surface-strong) 84%, transparent);
  backdrop-filter: blur(26px) saturate(180%);
  -webkit-backdrop-filter: blur(26px) saturate(180%);
  border: 1px solid var(--border-strong);
  box-shadow:
    0 18px 42px rgba(0, 0, 0, 0.28),
    0 4px 14px rgba(0, 0, 0, 0.12);
  transform-origin: top left;
  user-select: none;
  -webkit-user-select: none;
}

.ctx-header {
  padding: 6px 10px 8px;
  margin-bottom: 4px;
  border-bottom: 1px solid var(--border-subtle);
}

.ctx-title {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ctx-subtitle {
  margin-top: 2px;
  font-size: 11px;
  color: var(--ink-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ctx-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.ctx-divider {
  height: 1px;
  margin: 4px 8px;
  background: var(--border-subtle);
}

.ctx-item {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 10px;
  border: none;
  border-radius: 9px;
  background: transparent;
  color: var(--ink-primary);
  font-size: 13px;
  font-weight: 500;
  font-family: inherit;
  text-align: left;
  cursor: pointer;
  transition: background 0.14s ease, color 0.14s ease;
}

.ctx-item:hover:not(:disabled) {
  background: var(--accent-soft);
  color: var(--ink-primary);
}

.ctx-item:active:not(:disabled) {
  transform: scale(0.985);
}

.ctx-item:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.ctx-item-icon {
  width: 18px;
  height: 18px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--ink-secondary);
  flex-shrink: 0;
  transition: color 0.14s ease;
}

.ctx-item:hover .ctx-item-icon {
  color: var(--accent);
}

.ctx-item-label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ctx-pop-enter-active,
.ctx-pop-leave-active {
  transition: opacity 0.14s cubic-bezier(0.22, 1, 0.36, 1), transform 0.14s cubic-bezier(0.22, 1, 0.36, 1);
}

.ctx-pop-enter-from,
.ctx-pop-leave-to {
  opacity: 0;
  transform: scale(0.95) translateY(-3px);
}
</style>
